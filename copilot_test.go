package copilot

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/microsoft/copilot-sdk/go/v2/rpc"
	laravel "go.laravel.com"
	"go.laravel.com/ai"
	"go.laravel.com/config"
)

// fakeRunner stands in for the Copilot runtime in tests.
type fakeRunner struct {
	result runResult
	err    error
	events []stepEvent
	last   runRequest

	askResult *rpc.DecisionsAskResult
	askErr    error
	lastAsk   *rpc.DecisionsAskRequest
}

func (f *fakeRunner) ask(ctx context.Context, req *rpc.DecisionsAskRequest) (*rpc.DecisionsAskResult, error) {
	f.lastAsk = req
	return f.askResult, f.askErr
}

func (f *fakeRunner) run(ctx context.Context, req runRequest, onEvent func(stepEvent)) (runResult, error) {
	f.last = req
	if onEvent != nil {
		for _, ev := range f.events {
			onEvent(ev)
		}
	}
	return f.result, f.err
}

func testProvider(fake *fakeRunner) *provider {
	return &provider{
		options: Options{Model: "auto", CheapestModel: "gpt-6-luna", SmartestModel: "gpt-6.2-astra", ClassificationModel: "gpt-6-luna-decisions"},
		runner:  fake,
	}
}

func TestDefaultModel(t *testing.T) {
	p := testProvider(&fakeRunner{})
	cases := map[ai.Model]string{
		ai.Cheapest:         "gpt-6-luna",
		ai.Balanced:         "auto",
		ai.Smartest:         "gpt-6.2-astra",
		ai.ModelID("gpt-x"): "gpt-x",
		{}:                  "auto",
	}
	for model, want := range cases {
		if got := p.DefaultModel(model); got != want {
			t.Errorf("DefaultModel(%q) = %q, want %q", model, got, want)
		}
	}
}

func TestGenerateText(t *testing.T) {
	fake := &fakeRunner{result: runResult{
		text:  "hello",
		usage: ai.Usage{InputTokens: 10, OutputTokens: 2},
	}}
	p := testProvider(fake)
	step, err := p.GenerateText(context.Background(), ai.TextRequest{
		Model:    "gpt-6-luna",
		Messages: []ai.Message{ai.UserMessage("hi")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if step.Text != "hello" || step.FinishReason != ai.FinishStop || step.Provider != "copilot" {
		t.Errorf("unexpected step: %+v", step)
	}
	if fake.last.prompt != "hi" {
		t.Errorf("prompt = %q, want bare user message", fake.last.prompt)
	}
}

func TestGenerateTextToolCalls(t *testing.T) {
	fake := &fakeRunner{result: runResult{
		toolCalls: toolCallsFromRequests([]toolRequest{
			{id: "call_1", name: "get_weather", arguments: map[string]any{"city": "Fukuoka"}},
		}),
	}}
	p := testProvider(fake)
	step, err := p.GenerateText(context.Background(), ai.TextRequest{
		Model:    "gpt-6-luna",
		Messages: []ai.Message{ai.UserMessage("weather?")},
		Tools: []ai.ToolSpec{{
			Kind: ai.ToolKindFunction, Name: "get_weather", Description: "Weather",
			Schema: ai.Schema{Raw: map[string]any{"type": "object"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if step.FinishReason != ai.FinishToolCalls || len(step.ToolCalls) != 1 {
		t.Fatalf("unexpected step: %+v", step)
	}
	if string(step.ToolCalls[0].Arguments) != `{"city":"Fukuoka"}` {
		t.Errorf("arguments = %s", step.ToolCalls[0].Arguments)
	}
	if len(fake.last.tools) != 1 || !fake.last.tools[0].IsTerminal || !fake.last.tools[0].SkipPermission {
		t.Errorf("tool not registered as terminal capture: %+v", fake.last.tools)
	}
}

func TestStreamText(t *testing.T) {
	fake := &fakeRunner{
		events: []stepEvent{
			{kind: eventTextDelta, delta: "he"},
			{kind: eventTextDelta, delta: "llo"},
		},
		result: runResult{text: "hello", usage: ai.Usage{OutputTokens: 2}},
	}
	p := testProvider(fake)
	var kinds []ai.StreamChunkKind
	var text strings.Builder
	for chunk, err := range p.StreamText(context.Background(), ai.TextRequest{
		Model:    "gpt-6-luna",
		Messages: []ai.Message{ai.UserMessage("hi")},
	}) {
		if err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, chunk.Kind)
		text.WriteString(chunk.Delta)
	}
	if text.String() != "hello" {
		t.Errorf("streamed text = %q", text.String())
	}
	want := []ai.StreamChunkKind{ai.ChunkTextDelta, ai.ChunkTextDelta, ai.ChunkUsage, ai.ChunkFinish}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Errorf("kinds = %v, want %v", kinds, want)
			break
		}
	}
	if !fake.last.streaming {
		t.Error("streaming flag not passed to runner")
	}
}

func TestHistoryPrompt(t *testing.T) {
	prompt, err := historyPrompt([]ai.Message{
		ai.UserMessage("weather in Fukuoka?"),
		{Role: ai.RoleAssistant, Parts: []ai.ContentPart{ai.ToolCallPart(ai.ToolCall{
			ID: "call_1", Name: "get_weather", Arguments: []byte(`{"city":"Fukuoka"}`),
		})}},
		ai.ToolMessage(ai.ToolResult{CallID: "call_1", Name: "get_weather", Output: []byte(`"Sunny, 15C"`)}),
		ai.UserMessage("umbrella?"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"User: weather in Fukuoka?", "called tool get_weather", "Tool result (get_weather)", "User: umbrella?"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestRejectsHostedToolsAndAttachments(t *testing.T) {
	p := testProvider(&fakeRunner{})
	_, err := p.GenerateText(context.Background(), ai.TextRequest{
		Messages: []ai.Message{ai.UserMessage("hi")},
		Tools:    []ai.ToolSpec{{Kind: ai.ToolKindWebSearch, Name: "web_search"}},
	})
	if err == nil {
		t.Error("hosted tool was not rejected")
	}
	_, err = p.GenerateText(context.Background(), ai.TextRequest{
		Messages: []ai.Message{ai.UserMessage("hi", ai.FromBytes([]byte{1}, "image/png"))},
	})
	if err == nil {
		t.Error("attachment was not rejected")
	}
}

func TestToolChoiceNoneAndRequired(t *testing.T) {
	fake := &fakeRunner{result: runResult{text: "ok"}}
	p := testProvider(fake)
	req := ai.TextRequest{
		Messages:   []ai.Message{ai.UserMessage("hi")},
		Tools:      []ai.ToolSpec{{Kind: ai.ToolKindFunction, Name: "t"}},
		ToolChoice: ai.ToolChoiceNone,
	}
	if _, err := p.GenerateText(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if len(fake.last.tools) != 0 {
		t.Error("ToolChoiceNone still registered tools")
	}
	req.ToolChoice = ai.ToolChoiceRequired
	if _, err := p.GenerateText(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fake.last.instructions, "must call at least one") {
		t.Errorf("required guidance missing: %q", fake.last.instructions)
	}
}

func TestErrorConversion(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		data *rpc.SessionErrorData
		want any
	}{
		{&rpc.SessionErrorData{ErrorType: "rate_limit", Message: "slow down"}, &ai.RateLimitedError{}},
		{&rpc.SessionErrorData{ErrorType: "session_limits", ErrorCode: str("ai_credit_soft_cap_exhausted"), Message: "cap"}, &ai.InsufficientCreditsError{}},
		{&rpc.SessionErrorData{ErrorType: "quota", Message: "quota"}, &ai.InsufficientCreditsError{}},
		{&rpc.SessionErrorData{ErrorType: "capacity", Message: "full"}, &ai.OverloadedError{}},
		{&rpc.SessionErrorData{ErrorType: "authentication", Message: "no"}, &ai.ProviderError{}},
	}
	for _, c := range cases {
		err := convertSessionError(c.data)
		switch c.want.(type) {
		case *ai.RateLimitedError:
			var target *ai.RateLimitedError
			if !errors.As(err, &target) {
				t.Errorf("%s: got %T", c.data.ErrorType, err)
			}
		case *ai.InsufficientCreditsError:
			var target *ai.InsufficientCreditsError
			if !errors.As(err, &target) {
				t.Errorf("%s: got %T", c.data.ErrorType, err)
			}
		case *ai.OverloadedError:
			var target *ai.OverloadedError
			if !errors.As(err, &target) {
				t.Errorf("%s: got %T", c.data.ErrorType, err)
			}
		case *ai.ProviderError:
			var target *ai.ProviderError
			if !errors.As(err, &target) || target.Retryable {
				t.Errorf("%s: got %T retryable=%v", c.data.ErrorType, err, target != nil && target.Retryable)
			}
		}
	}

	err := convertError(errors.New(`Model "nope" is not available.`))
	var pe *ai.ProviderError
	if !errors.As(err, &pe) || pe.Retryable {
		t.Errorf("model error: got %T", err)
	}
	err = convertError(errors.New("Authentication failed: Bad credentials"))
	if !errors.As(err, &pe) || pe.Retryable {
		t.Errorf("auth error: got %T", err)
	}
}

func TestRegister(t *testing.T) {
	app, err := laravel.New(laravel.Options{
		Config:   config.Default(),
		Env:      config.NewEnv(map[string]string{"COPILOT_MODEL_CHEAPEST": "cheap-x"}),
		Packages: []laravel.Package{New()},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
}
