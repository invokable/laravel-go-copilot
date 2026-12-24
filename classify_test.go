package copilot

import (
	"context"
	"errors"
	"testing"
	"time"

	sdk "github.com/microsoft/copilot-sdk/go/v2"
	"github.com/microsoft/copilot-sdk/go/v2/rpc"
	"go.laravel.com/ai"
)

func classifyRequest() ai.ClassificationRequest {
	return ai.ClassificationRequest{
		Model: "gpt-6-luna-decisions",
		Input: ai.ClassificationInput{Text: "The production server is down."},
		Questions: []ai.Question{
			{Key: "urgent", Kind: ai.QuestionBoolean, Instructions: "Is this urgent?",
				TrueDescription: "Customers are affected", FalseDescription: "Cosmetic only"},
			{Key: "team", Kind: ai.QuestionChoice, Instructions: "Which team?",
				Options: []ai.ChoiceOption{{Key: "platform", Description: "Infrastructure"}, {Key: "billing"}}},
			{Key: "severity", Kind: ai.QuestionScore, Instructions: "How severe?",
				Levels: []string{"low", "medium", "high"}},
		},
	}
}

func TestClassify(t *testing.T) {
	input := int64(372)
	fake := &fakeRunner{askResult: &rpc.DecisionsAskResult{
		Model: "gpt-6-luna-decisions",
		Answers: []rpc.DecisionAnswer{
			&rpc.DecisionAnswerBoolean{Name: "urgent", Probability: 0.77},
			&rpc.DecisionAnswerChoice{
				Name: "team", Value: "platform", Confidence: 0.6,
				Probabilities: []rpc.DecisionOptionProbability{
					{Value: "platform", Probability: 0.8},
					{Value: "billing", Probability: 0.2},
				},
			},
			&rpc.DecisionAnswerScore{
				Name: "severity", Level: "high", Score: 1.4, Confidence: 0.5,
				Probabilities: []rpc.DecisionLevelProbability{
					{Label: "low", Probability: 0.1},
					{Label: "medium", Probability: 0.4},
					{Label: "high", Probability: 0.5},
				},
			},
		},
		Usage: &rpc.DecisionUsage{InputTokens: 372, OutputTokens: 0, CachedInputTokens: &input},
	}}
	p := testProvider(fake)
	if got := p.DefaultClassificationModel(); got != "gpt-6-luna-decisions" {
		t.Errorf("DefaultClassificationModel = %q", got)
	}
	resp, err := p.Classify(context.Background(), classifyRequest())
	if err != nil {
		t.Fatal(err)
	}
	urgent, err := resp.Answers.Boolean("urgent")
	if err != nil || urgent.Probability != 0.77 || !urgent.IsTrue() {
		t.Errorf("urgent = %+v, %v", urgent, err)
	}
	team, err := resp.Answers.Choice("team")
	if err != nil || team.Choice != "platform" || team.Probability != 0.8 || team.Confidence != 0.6 {
		t.Errorf("team = %+v, %v", team, err)
	}
	severity, err := resp.Answers.Score("severity")
	if err != nil || severity.Score != 1.4 || len(severity.Probabilities) != 3 ||
		severity.Probabilities[2] != 0.5 || severity.Legend[2] != "high" {
		t.Errorf("severity = %+v, %v", severity, err)
	}
	if resp.Model != "gpt-6-luna-decisions" || resp.Usage.InputTokens != 372 || resp.Usage.CacheReadTokens != 372 {
		t.Errorf("resp = %+v", resp)
	}

	// The request conversion carries criteria, descriptions, levels.
	ask := fake.lastAsk
	if ask == nil || ask.Model == nil || *ask.Model != "gpt-6-luna-decisions" {
		t.Fatalf("ask = %+v", ask)
	}
	if ctx, ok := ask.Context.(rpc.DecisionContextText); !ok || ctx.Text != "The production server is down." {
		t.Errorf("context = %#v", ask.Context)
	}
	boolean, ok := ask.Questions[0].(rpc.DecisionQuestionBoolean)
	if !ok || boolean.WhenTrue == nil || *boolean.WhenTrue != "Customers are affected" ||
		boolean.WhenFalse == nil || *boolean.WhenFalse != "Cosmetic only" {
		t.Errorf("boolean question = %#v", ask.Questions[0])
	}
	choice, ok := ask.Questions[1].(rpc.DecisionQuestionChoice)
	if !ok || len(choice.Options) != 2 || choice.Options[0].Description == nil ||
		*choice.Options[0].Description != "Infrastructure" || choice.Options[1].Description != nil {
		t.Errorf("choice question = %#v", ask.Questions[1])
	}
	score, ok := ask.Questions[2].(rpc.DecisionQuestionScore)
	if !ok || len(score.Levels) != 3 || score.Levels[2].Label != "high" {
		t.Errorf("score question = %#v", ask.Questions[2])
	}
}

func TestClassifyRefusedOmitted(t *testing.T) {
	fake := &fakeRunner{askResult: &rpc.DecisionsAskResult{
		Model: "gpt-6-luna-decisions",
		Answers: []rpc.DecisionAnswer{
			&rpc.DecisionAnswerRefused{Name: "urgent"},
			rpc.DecisionAnswerChoice{Name: "team", Value: "billing"},
		},
	}}
	p := testProvider(fake)
	resp, err := p.Classify(context.Background(), classifyRequest())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := resp.Answers["urgent"]; ok {
		t.Error("refused answer was not omitted")
	}
	if _, err := resp.Answers.Choice("team"); err != nil {
		t.Errorf("team answer missing: %v", err)
	}
}

func TestClassifyRejectsAttachments(t *testing.T) {
	p := testProvider(&fakeRunner{})
	req := classifyRequest()
	req.Input.Attachments = []ai.Attachment{{MediaType: "image/png", Data: "aGk="}}
	if _, err := p.Classify(context.Background(), req); err == nil {
		t.Error("attachment was not rejected")
	}
}

func TestClassifyJSONContextAndOptions(t *testing.T) {
	fake := &fakeRunner{askResult: &rpc.DecisionsAskResult{Model: "m"}}
	p := testProvider(fake)
	req := classifyRequest()
	req.Input = ai.ClassificationInput{
		Text: "Server down", Context: map[string]any{"region": "ap-northeast-1"}, HasContext: true,
	}
	req.Timeout = time.Minute
	req.ProviderOptions = map[string]any{"selectionId": "sel", "purpose": "routing", "other": 1}
	if _, err := p.Classify(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	ask := fake.lastAsk
	ctx, ok := ask.Context.(rpc.DecisionContextJSON)
	if !ok {
		t.Fatalf("context = %#v", ask.Context)
	}
	value, ok := ctx.Value.(map[string]any)
	if !ok || value["text"] != "Server down" || value["region"] != "ap-northeast-1" {
		t.Errorf("json context = %#v", ctx.Value)
	}
	if ask.TimeoutMs == nil || *ask.TimeoutMs != 30000 {
		t.Errorf("timeout not clamped: %v", ask.TimeoutMs)
	}
	if ask.SelectionID == nil || *ask.SelectionID != "sel" || ask.Purpose == nil || *ask.Purpose != "routing" {
		t.Errorf("provider options not forwarded: %+v", ask)
	}
}

func TestDecisionErrorConversion(t *testing.T) {
	retry := int64(1500)
	status := int32(503)
	cases := []struct {
		kind rpc.DecisionErrorKind
		data rpc.DecisionErrorData
		want any
	}{
		{rpc.DecisionErrorKindRateLimited, rpc.DecisionErrorData{RetryAfterMs: &retry}, &ai.RateLimitedError{}},
		{rpc.DecisionErrorKindOverloaded, rpc.DecisionErrorData{StatusCode: &status}, &ai.OverloadedError{}},
		{rpc.DecisionErrorKindUnauthenticated, rpc.DecisionErrorData{}, &ai.ProviderError{}},
		{rpc.DecisionErrorKindInvalidRequest, rpc.DecisionErrorData{}, &ai.ProviderError{}},
		{rpc.DecisionErrorKindUnavailable, rpc.DecisionErrorData{}, &ai.ProviderError{}},
	}
	for _, c := range cases {
		c.data.Kind = c.kind
		err := convertDecisionError(&sdk.DecisionError{Kind: c.kind, Data: c.data})
		switch c.want.(type) {
		case *ai.RateLimitedError:
			var target *ai.RateLimitedError
			if !errors.As(err, &target) || target.RetryAfter != 1500*time.Millisecond {
				t.Errorf("%s: got %T %+v", c.kind, err, target)
			}
		case *ai.OverloadedError:
			var target *ai.OverloadedError
			if !errors.As(err, &target) || target.Status != 503 {
				t.Errorf("%s: got %T %+v", c.kind, err, target)
			}
		case *ai.ProviderError:
			var target *ai.ProviderError
			if !errors.As(err, &target) || target.Code != string(c.kind) {
				t.Errorf("%s: got %T %+v", c.kind, err, target)
			}
			wantRetryable := c.kind == rpc.DecisionErrorKindUnavailable
			if target.Retryable != wantRetryable {
				t.Errorf("%s: retryable = %v, want %v", c.kind, target.Retryable, wantRetryable)
			}
		}
	}
}
