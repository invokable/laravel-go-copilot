package copilot

import (
	"context"
	"fmt"
	"iter"
	"strings"

	"go.laravel.com/ai"
)

// provider implements ai.TextProvider and ai.ClassificationProvider
// (decisions.ask, see classify.go) on the same type, so one
// registration serves both AI_PROVIDER and
// AI_CLASSIFICATION_PROVIDER.
type provider struct {
	options Options
	runner  runner
}

var _ ai.TextProvider = (*provider)(nil)

func (p *provider) Name() string { return "copilot" }

// DefaultModel resolves a model tier to a Copilot model ID.
func (p *provider) DefaultModel(model ai.Model) string {
	switch model.String() {
	case "cheapest":
		return p.options.CheapestModel
	case "smartest":
		return p.options.SmartestModel
	case "balanced", "":
		return p.options.Model
	default:
		return model.String()
	}
}

// GenerateText executes a single model step in a disposable Copilot
// session. Tool calls are captured, not executed: they come back in
// TextStep.ToolCalls for the Laravel agent loop to run.
func (p *provider) GenerateText(ctx context.Context, req ai.TextRequest) (ai.TextStep, error) {
	run, err := p.prepare(req, false)
	if err != nil {
		return ai.TextStep{}, err
	}
	ctx, cancel := withTimeout(ctx, req)
	defer cancel()
	res, err := p.runner.run(ctx, run, nil)
	if err != nil {
		return ai.TextStep{}, err
	}
	return res.step(req.Model), nil
}

// StreamText executes a single streaming model step.
func (p *provider) StreamText(ctx context.Context, req ai.TextRequest) iter.Seq2[ai.StreamChunk, error] {
	return func(yield func(ai.StreamChunk, error) bool) {
		run, err := p.prepare(req, true)
		if err != nil {
			yield(ai.StreamChunk{}, err)
			return
		}
		ctx, cancel := withTimeout(ctx, req)
		defer cancel()

		type item struct {
			chunk ai.StreamChunk
			err   error
		}
		items := make(chan item, 16)
		go func() {
			defer close(items)
			send := func(it item) {
				select {
				case items <- it:
				case <-ctx.Done():
				}
			}
			res, err := p.runner.run(ctx, run, func(ev stepEvent) {
				switch ev.kind {
				case eventTextDelta:
					send(item{chunk: ai.StreamChunk{Kind: ai.ChunkTextDelta, Delta: ev.delta, Model: req.Model}})
				case eventReasoningDelta:
					send(item{chunk: ai.StreamChunk{Kind: ai.ChunkReasoningDelta, Delta: ev.delta, Model: req.Model}})
				}
			})
			if err != nil {
				send(item{err: err})
				return
			}
			for _, call := range res.toolCalls {
				c := call
				send(item{chunk: ai.StreamChunk{Kind: ai.ChunkToolCall, CallID: c.ID, ToolName: c.Name, ToolCall: &c, Model: req.Model}})
			}
			usage := res.usage
			send(item{chunk: ai.StreamChunk{Kind: ai.ChunkUsage, Usage: &usage, Model: req.Model}})
			send(item{chunk: ai.StreamChunk{Kind: ai.ChunkFinish, FinishReason: res.finishReason(), ResponseID: res.responseID, Model: req.Model}})
		}()
		for it := range items {
			if !yield(it.chunk, it.err) {
				cancel()
				for range items {
				}
				return
			}
		}
	}
}

func withTimeout(ctx context.Context, req ai.TextRequest) (context.Context, context.CancelFunc) {
	if req.Timeout > 0 {
		return context.WithTimeout(ctx, req.Timeout)
	}
	return ctx, func() {}
}

// prepare converts a TextRequest into a runner request.
func (p *provider) prepare(req ai.TextRequest, streaming bool) (runRequest, error) {
	prompt, err := historyPrompt(req.Messages)
	if err != nil {
		return runRequest{}, err
	}
	tools, err := convertTools(req)
	if err != nil {
		return runRequest{}, err
	}
	run := runRequest{
		model:           req.Model,
		instructions:    instructions(req),
		prompt:          prompt,
		tools:           tools,
		streaming:       streaming,
		reasoningEffort: reasoningEffort(req.Reasoning),
	}
	if req.OutputSchema != nil && len(req.OutputSchema.Raw) > 0 {
		run.responseSchema = req.OutputSchema.Raw
	}
	return run, nil
}

// instructions combines the request instructions with tool-choice
// guidance. The runtime has no hard tool-choice forcing, so required
// and named choices are expressed as instructions (a documented
// limitation).
func instructions(req ai.TextRequest) string {
	var parts []string
	if strings.TrimSpace(req.Instructions) != "" {
		parts = append(parts, req.Instructions)
	}
	switch req.ToolChoice.Kind {
	case "required":
		parts = append(parts, "You must call at least one of the available tools in this step. Do not answer with plain text instead of a tool call.")
	case "tool":
		parts = append(parts, fmt.Sprintf("You must call the %q tool in this step. Do not answer with plain text instead of that tool call.", req.ToolChoice.Name))
	}
	return strings.Join(parts, "\n\n")
}

func reasoningEffort(e ai.ReasoningEffort) string {
	switch e {
	case ai.ReasoningMinimal:
		return "low"
	case ai.ReasoningLow, ai.ReasoningMedium, ai.ReasoningHigh, ai.ReasoningMax:
		return string(e)
	default:
		return ""
	}
}
