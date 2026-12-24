package copilot

import (
	"context"
	"fmt"
	"sync"

	sdk "github.com/microsoft/copilot-sdk/go/v2"
	"github.com/microsoft/copilot-sdk/go/v2/rpc"
	"go.laravel.com/ai"
)

// runner is the seam between the provider and the Copilot runtime.
// Tests substitute a fake; CI never touches a real runtime.
type runner interface {
	run(ctx context.Context, req runRequest, onEvent func(stepEvent)) (runResult, error)
	ask(ctx context.Context, req *rpc.DecisionsAskRequest) (*rpc.DecisionsAskResult, error)
}

type runRequest struct {
	model           string
	instructions    string
	prompt          string
	tools           []sdk.Tool
	streaming       bool
	reasoningEffort string
	responseSchema  map[string]any
}

type toolRequest struct {
	id        string
	name      string
	arguments any
}

type runResult struct {
	text       string
	reasoning  string
	toolCalls  []ai.ToolCall
	usage      ai.Usage
	finish     string
	responseID string
	model      string
}

func (r runResult) finishReason() ai.FinishReason {
	if len(r.toolCalls) > 0 {
		return ai.FinishToolCalls
	}
	switch r.finish {
	case "length", "max_tokens":
		return ai.FinishLength
	case "content_filter":
		return ai.FinishContentFilter
	case "stop", "":
		return ai.FinishStop
	default:
		return ai.FinishOther
	}
}

func (r runResult) step(requestedModel string) ai.TextStep {
	model := r.model
	if model == "" {
		model = requestedModel
	}
	return ai.TextStep{
		Text:         r.text,
		Reasoning:    r.reasoning,
		ToolCalls:    r.toolCalls,
		Usage:        r.usage,
		FinishReason: r.finishReason(),
		ResponseID:   r.responseID,
		Model:        model,
		Provider:     "copilot",
	}
}

type stepEventKind int

const (
	eventTextDelta stepEventKind = iota
	eventReasoningDelta
)

type stepEvent struct {
	kind  stepEventKind
	delta string
}

// sdkRunner drives the official Copilot SDK. One client is started
// lazily and shared; each step gets a disposable session.
type sdkRunner struct {
	options Options

	mu     sync.Mutex
	client *sdk.Client
}

func newSDKRunner(o Options) *sdkRunner { return &sdkRunner{options: o} }

func (r *sdkRunner) ensureClient(ctx context.Context) (*sdk.Client, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != nil {
		return r.client, nil
	}
	opts := &sdk.ClientOptions{Mode: sdk.ModeEmpty}
	switch r.options.Connection {
	case ConnectionInProcess:
		opts.Runtime = sdk.InProcessConnection{BaseDirectory: r.options.BaseDirectory}
	case ConnectionTCP:
		opts.Runtime = sdk.TCPConnection{Host: r.options.TCPHost, Port: r.options.TCPPort}
	case ConnectionStdio, "":
		opts.Runtime = sdk.SpawnedStdioConnection{
			BaseDirectory: r.options.BaseDirectory,
			Path:          r.options.CLIPath,
		}
	default:
		return nil, &ai.ProviderError{
			Provider: "copilot",
			Message:  fmt.Sprintf("unknown COPILOT_CONNECTION %q (want stdio, inprocess, or tcp)", r.options.Connection),
		}
	}
	if r.options.Token != "" {
		opts.GitHub.Token = r.options.Token
		useLoggedIn := false
		opts.GitHub.UseLoggedInUser = &useLoggedIn
	}
	client := sdk.NewClient(opts)
	if err := client.Start(ctx); err != nil {
		return nil, convertError(err)
	}
	r.client = client
	return client, nil
}

func (r *sdkRunner) run(ctx context.Context, req runRequest, onEvent func(stepEvent)) (runResult, error) {
	client, err := r.ensureClient(ctx)
	if err != nil {
		return runResult{}, err
	}

	opts := &sdk.CreateSessionOptions{Model: req.model}
	opts.Tools.Definitions = req.tools
	if len(req.tools) == 0 {
		opts.Tools.AvailableTools = []string{}
	} else {
		set := sdk.NewToolSet()
		for _, tool := range req.tools {
			set.AddCustom(tool.Name)
		}
		opts.Tools.AvailableTools = set.ToSlice()
	}
	opts.Permissions.OnRequest = sdk.PermissionHandler.ApproveAll
	if req.instructions != "" {
		opts.SystemMessage = &sdk.SystemMessageConfig{Mode: "append", Content: req.instructions}
	}
	if req.streaming {
		opts.Events.Streaming = sdk.Bool(true)
	}
	if req.reasoningEffort != "" {
		opts.Inference.ReasoningEffort = req.reasoningEffort
	}

	session, err := client.CreateSession(ctx, opts)
	if err != nil {
		return runResult{}, convertError(err)
	}
	defer session.Disconnect()

	var mu sync.Mutex
	var result runResult
	var sessionErr *rpc.SessionErrorData
	unsubscribe := session.On(func(ev sdk.SessionEvent) {
		mu.Lock()
		defer mu.Unlock()
		switch d := ev.Data.(type) {
		case *rpc.AssistantMessageDeltaData:
			if onEvent != nil && d.DeltaContent != "" {
				onEvent(stepEvent{kind: eventTextDelta, delta: d.DeltaContent})
			}
		case *rpc.AssistantReasoningDeltaData:
			if onEvent != nil && d.DeltaContent != "" {
				onEvent(stepEvent{kind: eventReasoningDelta, delta: d.DeltaContent})
			}
		case *rpc.AssistantUsageData:
			result.usage = result.usage.Add(usageFromEvent(d))
			if d.FinishReason != nil {
				result.finish = *d.FinishReason
			}
		case *rpc.SessionErrorData:
			sessionErr = d
		}
	})
	defer unsubscribe()

	msg := sdk.MessageOptions{Prompt: req.prompt}
	if len(req.responseSchema) > 0 {
		msg.ResponseSchema = req.responseSchema
	}
	resp, err := session.SendAndWait(ctx, msg)
	mu.Lock()
	defer mu.Unlock()
	if sessionErr != nil {
		return runResult{}, convertSessionError(sessionErr)
	}
	if err != nil {
		if ctx.Err() != nil {
			return runResult{}, ai.ErrCancelled
		}
		return runResult{}, convertError(err)
	}
	if resp != nil {
		if d, ok := resp.Data.(*rpc.AssistantMessageData); ok {
			result.text = d.Content
			result.responseID = d.MessageID
			if d.ReasoningText != nil {
				result.reasoning = *d.ReasoningText
			}
			if d.Model != nil {
				result.model = *d.Model
			}
			var requests []toolRequest
			for _, tr := range d.ToolRequests {
				requests = append(requests, toolRequest{id: tr.ToolCallID, name: tr.Name, arguments: tr.Arguments})
			}
			result.toolCalls = toolCallsFromRequests(requests)
		}
	}
	return result, nil
}

// ask runs a sessionless decisions.ask request on the shared client.
func (r *sdkRunner) ask(ctx context.Context, req *rpc.DecisionsAskRequest) (*rpc.DecisionsAskResult, error) {
	client, err := r.ensureClient(ctx)
	if err != nil {
		return nil, err
	}
	result, err := client.Decisions().Ask(ctx, req)
	if err != nil {
		return nil, convertDecisionError(err)
	}
	return result, nil
}

func usageFromEvent(d *rpc.AssistantUsageData) ai.Usage {
	var u ai.Usage
	if d.InputTokens != nil {
		u.InputTokens = uint64(max(*d.InputTokens, 0))
	}
	if d.OutputTokens != nil {
		u.OutputTokens = uint64(max(*d.OutputTokens, 0))
	}
	if d.CacheReadTokens != nil {
		u.CacheReadTokens = uint64(max(*d.CacheReadTokens, 0))
	}
	if d.CacheWriteTokens != nil {
		u.CacheWriteTokens = uint64(max(*d.CacheWriteTokens, 0))
	}
	if d.ReasoningTokens != nil {
		u.ReasoningTokens = uint64(max(*d.ReasoningTokens, 0))
	}
	return u
}
