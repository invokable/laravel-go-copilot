//go:build integration

package copilot

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"go.laravel.com/ai"
)

// Integration tests talk to a real Copilot runtime and consume AI
// credits. Run manually only:
//
//	COPILOT_CLI_PATH=/path/to/copilot go test -tags integration -run Integration -v
//
// Set COPILOT_CONNECTION=inprocess to exercise the in-process runtime
// instead of a spawned stdio process.
func integrationProvider(t *testing.T) *provider {
	t.Helper()
	o := Options{
		Model:               "gpt-6-luna",
		CheapestModel:       "gpt-6-luna",
		SmartestModel:       "gpt-6-luna",
		ClassificationModel: "gpt-6-luna-decisions",
		Connection:          Connection(os.Getenv("COPILOT_CONNECTION")),
		BaseDirectory:       t.TempDir(),
		CLIPath:             os.Getenv("COPILOT_CLI_PATH"),
	}
	if o.Connection == "" {
		o.Connection = ConnectionStdio
	}
	return &provider{options: o, runner: newSDKRunner(o)}
}

func TestIntegrationPlain(t *testing.T) {
	p := integrationProvider(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	step, err := p.GenerateText(ctx, ai.TextRequest{
		Model:    "gpt-6-luna",
		Messages: []ai.Message{ai.UserMessage("Reply with exactly: ok")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(step.Text), "ok") {
		t.Errorf("text = %q", step.Text)
	}
	t.Logf("usage=%+v finish=%s", step.Usage, step.FinishReason)
}

func TestIntegrationToolRoundTrip(t *testing.T) {
	p := integrationProvider(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tools := []ai.ToolSpec{{
		Kind: ai.ToolKindFunction, Name: "get_weather", Description: "Get the current weather for a city.",
		Schema: ai.Schema{Raw: map[string]any{
			"type":       "object",
			"properties": map[string]any{"city": map[string]any{"type": "string"}},
			"required":   []string{"city"},
		}},
	}}
	step, err := p.GenerateText(ctx, ai.TextRequest{
		Model:    "gpt-6-luna",
		Messages: []ai.Message{ai.UserMessage("What is the weather in Fukuoka right now? Use the get_weather tool.")},
		Tools:    tools,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(step.ToolCalls) != 1 || step.ToolCalls[0].Name != "get_weather" {
		t.Fatalf("tool calls = %+v", step.ToolCalls)
	}
	call := step.ToolCalls[0]
	step2, err := p.GenerateText(ctx, ai.TextRequest{
		Model: "gpt-6-luna",
		Messages: []ai.Message{
			ai.UserMessage("What is the weather in Fukuoka right now? Use the get_weather tool."),
			{Role: ai.RoleAssistant, Parts: []ai.ContentPart{ai.ToolCallPart(call)}},
			ai.ToolMessage(ai.ToolResult{CallID: call.ID, Name: call.Name, Output: []byte(`"Sunny, 15 degrees Celsius"`)}),
			ai.UserMessage("So should I bring an umbrella?"),
		},
		Tools: tools,
	})
	if err != nil {
		t.Fatal(err)
	}
	if step2.Text == "" || len(step2.ToolCalls) != 0 {
		t.Errorf("second step = %+v", step2)
	}
	t.Logf("final=%q", step2.Text)
}

func TestIntegrationStream(t *testing.T) {
	p := integrationProvider(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var text strings.Builder
	for chunk, err := range p.StreamText(ctx, ai.TextRequest{
		Model:    "gpt-6-luna",
		Messages: []ai.Message{ai.UserMessage("Count from 1 to 5, one number per line.")},
	}) {
		if err != nil {
			t.Fatal(err)
		}
		if chunk.Kind == ai.ChunkTextDelta {
			text.WriteString(chunk.Delta)
		}
	}
	if !strings.Contains(text.String(), "5") {
		t.Errorf("streamed = %q", text.String())
	}
}

func TestIntegrationClassify(t *testing.T) {
	p := integrationProvider(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	resp, err := p.Classify(ctx, ai.ClassificationRequest{
		Model: p.DefaultClassificationModel(),
		Input: ai.ClassificationInput{Text: "The production server is down and customers cannot log in."},
		Questions: []ai.Question{
			ai.BooleanQuestion("urgent", "Is this urgent?"),
			ai.ChoiceQuestion("team", "Which team should handle this?",
				ai.Option("platform"), ai.Option("billing")),
			ai.ScoreQuestion("severity", "How severe is this?", "low", "medium", "high"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	urgent, err := resp.Answers.Boolean("urgent")
	if err != nil || !urgent.IsTrue() {
		t.Errorf("urgent = %+v, %v", urgent, err)
	}
	team, err := resp.Answers.Choice("team")
	if err != nil || team.Choice != "platform" {
		t.Errorf("team = %+v, %v", team, err)
	}
	severity, err := resp.Answers.Score("severity")
	if err != nil || severity.Score <= 1 {
		t.Errorf("severity = %+v, %v", severity, err)
	}
	t.Logf("model=%s usage=%+v urgent=%.2f team=%s severity=%.2f",
		resp.Model, resp.Usage, urgent.Probability, team.Choice, severity.Score)
}
