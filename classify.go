package copilot

import (
	"context"
	"fmt"
	"github.com/microsoft/copilot-sdk/go/v2/rpc"
	"go.laravel.com/ai"
)

var _ ai.ClassificationProvider = (*provider)(nil)

// DefaultClassificationModel returns the decision model used when a
// classification request does not name one.
func (p *provider) DefaultClassificationModel() string {
	return p.options.ClassificationModel
}

// Classify evaluates boolean, choice, and score questions with a
// Copilot decision model (decisions.ask). It is sessionless: no
// Copilot session is created. Attachments are not supported, and a
// question the model refuses is omitted from the answers, matching
// the PHP package (laravel-copilot-sdk).
func (p *provider) Classify(ctx context.Context, req ai.ClassificationRequest) (*ai.ClassificationProviderResponse, error) {
	ask, err := decisionsAskRequest(req)
	if err != nil {
		return nil, err
	}
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	result, err := p.runner.ask(ctx, ask)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ai.ErrCancelled
		}
		return nil, err
	}
	return classificationResponse(req, result), nil
}

// decisionsAskRequest converts a Laravel classification request to a
// decisions.ask request.
func decisionsAskRequest(req ai.ClassificationRequest) (*rpc.DecisionsAskRequest, error) {
	if len(req.Input.Attachments) > 0 {
		return nil, &ai.ProviderError{
			Provider: "copilot",
			Message:  "attachments are not supported by the Copilot classification provider",
		}
	}
	questions := make([]rpc.DecisionQuestion, 0, len(req.Questions))
	for _, q := range req.Questions {
		question, err := decisionQuestion(q)
		if err != nil {
			return nil, err
		}
		questions = append(questions, question)
	}
	ask := &rpc.DecisionsAskRequest{
		Context:   decisionContext(req.Input),
		Questions: questions,
	}
	if req.Model != "" {
		ask.Model = &req.Model
	}
	if req.Timeout > 0 {
		// The runtime accepts 250-30000 ms; clamp instead of failing
		// a request whose Laravel timeout sits outside that range.
		ms := int32(min(max(req.Timeout.Milliseconds(), 250), 30000))
		ask.TimeoutMs = &ms
	}
	// Provider options forwarded to decisions.ask, as in the PHP
	// package. Other options and headers have no counterpart here.
	if v, ok := req.ProviderOptions["selectionId"].(string); ok && v != "" {
		ask.SelectionID = &v
	}
	if v, ok := req.ProviderOptions["gitHubToken"].(string); ok && v != "" {
		ask.GitHubToken = &v
	}
	if v, ok := req.ProviderOptions["purpose"].(string); ok && v != "" {
		ask.Purpose = &v
	}
	return ask, nil
}

// decisionContext maps the classification input to decisions.ask
// context: plain text stays text, structured input becomes JSON.
func decisionContext(input ai.ClassificationInput) rpc.DecisionContext {
	if !input.HasContext {
		return rpc.DecisionContextText{Text: input.Text}
	}
	switch value := input.StateValue().(type) {
	case map[string]any:
		return rpc.DecisionContextJSON{Value: value}
	case []any:
		return rpc.DecisionContextJSON{Value: value}
	case []map[string]any:
		return rpc.DecisionContextJSON{Value: value}
	default:
		// JSON context must be an object or an array of objects, so
		// wrap scalar state instead of letting the runtime reject it.
		return rpc.DecisionContextJSON{Value: map[string]any{"value": value}}
	}
}

func decisionQuestion(q ai.Question) (rpc.DecisionQuestion, error) {
	switch q.Kind {
	case ai.QuestionBoolean:
		question := rpc.DecisionQuestionBoolean{
			Name:         q.Key,
			Instructions: q.Instructions,
		}
		if q.TrueDescription != "" {
			question.WhenTrue = &q.TrueDescription
		}
		if q.FalseDescription != "" {
			question.WhenFalse = &q.FalseDescription
		}
		return question, nil
	case ai.QuestionChoice:
		question := rpc.DecisionQuestionChoice{
			Name:         q.Key,
			Instructions: q.Instructions,
		}
		for _, opt := range q.Options {
			option := rpc.DecisionOption{Value: opt.Key}
			if opt.Description != "" {
				option.Description = &opt.Description
			}
			question.Options = append(question.Options, option)
		}
		return question, nil
	case ai.QuestionScore:
		question := rpc.DecisionQuestionScore{
			Name:         q.Key,
			Instructions: q.Instructions,
		}
		for _, level := range q.Levels {
			question.Levels = append(question.Levels, rpc.DecisionLevel{Label: level})
		}
		return question, nil
	default:
		return nil, &ai.ProviderError{
			Provider: "copilot",
			Message:  fmt.Sprintf("unsupported classification question kind %q", q.Kind),
		}
	}
}

// classificationResponse converts a decisions.ask result to Laravel
// answers. Refused and unknown answers are omitted.
func classificationResponse(req ai.ClassificationRequest, result *rpc.DecisionsAskResult) *ai.ClassificationProviderResponse {
	levels := make(map[string][]string, len(req.Questions))
	for _, q := range req.Questions {
		if q.Kind == ai.QuestionScore {
			levels[q.Key] = q.Levels
		}
	}
	answers := make(ai.ClassificationAnswers, len(result.Answers))
	for _, answer := range result.Answers {
		// The SDK unmarshals answers as pointers; accept values too
		// so hand-built results (tests) work the same.
		switch a := answer.(type) {
		case *rpc.DecisionAnswerBoolean:
			ans := ai.NewBooleanAnswer(a.Probability)
			answers[a.Name] = ai.ClassificationAnswer{Kind: ai.QuestionBoolean, Boolean: &ans}
		case rpc.DecisionAnswerBoolean:
			ans := ai.NewBooleanAnswer(a.Probability)
			answers[a.Name] = ai.ClassificationAnswer{Kind: ai.QuestionBoolean, Boolean: &ans}
		case *rpc.DecisionAnswerChoice:
			ans := choiceAnswer(*a)
			answers[a.Name] = ai.ClassificationAnswer{Kind: ai.QuestionChoice, Choice: &ans}
		case rpc.DecisionAnswerChoice:
			ans := choiceAnswer(a)
			answers[a.Name] = ai.ClassificationAnswer{Kind: ai.QuestionChoice, Choice: &ans}
		case *rpc.DecisionAnswerScore:
			ans := scoreAnswer(*a, levels[a.Name])
			answers[a.Name] = ai.ClassificationAnswer{Kind: ai.QuestionScore, Score: &ans}
		case rpc.DecisionAnswerScore:
			ans := scoreAnswer(a, levels[a.Name])
			answers[a.Name] = ai.ClassificationAnswer{Kind: ai.QuestionScore, Score: &ans}
		}
	}
	model := result.Model
	if model == "" {
		model = req.Model
	}
	return &ai.ClassificationProviderResponse{
		Answers: answers,
		Usage:   decisionUsage(result.Usage),
		Model:   model,
	}
}

func choiceAnswer(a rpc.DecisionAnswerChoice) ai.ChoiceAnswer {
	probabilities := make(map[string]float64, len(a.Probabilities))
	for _, p := range a.Probabilities {
		probabilities[p.Value] = p.Probability
	}
	return ai.ChoiceAnswer{
		Choice:        a.Value,
		Probability:   probabilities[a.Value],
		Confidence:    a.Confidence,
		Probabilities: probabilities,
	}
}

func scoreAnswer(a rpc.DecisionAnswerScore, levels []string) ai.ScoreAnswer {
	byLabel := make(map[string]float64, len(a.Probabilities))
	for _, p := range a.Probabilities {
		byLabel[p.Label] = p.Probability
	}
	legend := levels
	if len(legend) == 0 {
		for _, p := range a.Probabilities {
			legend = append(legend, p.Label)
		}
	}
	probabilities := make([]float64, len(legend))
	for i, label := range legend {
		probabilities[i] = byLabel[label]
	}
	return ai.ScoreAnswer{
		Score:         a.Score,
		Confidence:    a.Confidence,
		Probabilities: probabilities,
		Legend:        legend,
	}
}

func decisionUsage(u *rpc.DecisionUsage) ai.Usage {
	if u == nil {
		return ai.Usage{}
	}
	usage := ai.Usage{
		InputTokens:  uint64(max(u.InputTokens, 0)),
		OutputTokens: uint64(max(u.OutputTokens, 0)),
	}
	if u.CachedInputTokens != nil {
		usage.CacheReadTokens = uint64(max(*u.CachedInputTokens, 0))
	}
	if u.CacheWriteTokens != nil {
		usage.CacheWriteTokens = uint64(max(*u.CacheWriteTokens, 0))
	}
	if u.ReasoningTokens != nil {
		usage.ReasoningTokens = uint64(max(*u.ReasoningTokens, 0))
	}
	return usage
}
