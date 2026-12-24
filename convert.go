package copilot

import (
	"encoding/json"
	"fmt"
	"strings"

	sdk "github.com/microsoft/copilot-sdk/go/v2"
	"go.laravel.com/ai"
)

// historyPrompt renders the conversation history as a single prompt for
// a disposable session. The Laravel loop owns the history and passes it
// on every step, so the session itself keeps no state.
func historyPrompt(messages []ai.Message) (string, error) {
	if len(messages) == 0 {
		return "", &ai.ProviderError{Provider: "copilot", Message: "no messages in request"}
	}
	// A single user message needs no framing.
	if len(messages) == 1 && messages[0].Role == ai.RoleUser {
		if err := rejectAttachments(messages[0]); err != nil {
			return "", err
		}
		return messages[0].Text(), nil
	}

	var b strings.Builder
	b.WriteString("Continue the following conversation. Tool results shown are already available; do not repeat a tool call whose result is shown. Respond to the last user message, calling tools only if still needed.\n")
	for _, msg := range messages {
		if err := rejectAttachments(msg); err != nil {
			return "", err
		}
		switch msg.Role {
		case ai.RoleSystem:
			writeTurn(&b, "System", msg.Text())
		case ai.RoleUser:
			writeTurn(&b, "User", msg.Text())
		case ai.RoleAssistant:
			if text := msg.Text(); text != "" {
				writeTurn(&b, "Assistant", text)
			}
			for _, call := range msg.ToolCalls() {
				writeTurn(&b, "Assistant", fmt.Sprintf("(called tool %s with %s)", call.Name, rawOrEmpty(call.Arguments)))
			}
		case ai.RoleTool:
			for _, res := range msg.ToolResults() {
				label := fmt.Sprintf("Tool result (%s)", res.Name)
				if res.IsError {
					label = fmt.Sprintf("Tool error (%s)", res.Name)
				}
				writeTurn(&b, label, rawOrEmpty(res.Output))
			}
		}
	}
	return b.String(), nil
}

func writeTurn(b *strings.Builder, label, text string) {
	b.WriteString("\n")
	b.WriteString(label)
	b.WriteString(": ")
	b.WriteString(text)
	b.WriteString("\n")
}

func rawOrEmpty(raw []byte) string {
	if len(raw) == 0 {
		return "{}"
	}
	return string(raw)
}

func rejectAttachments(msg ai.Message) error {
	for _, part := range msg.Parts {
		if part.Kind == ai.PartAttachment {
			return &ai.ProviderError{
				Provider: "copilot",
				Message:  "attachments are not supported by the Copilot provider yet",
			}
		}
	}
	return nil
}

// convertTools maps Laravel tool specs to terminal SDK tools: a call
// ends the turn and is captured for the Laravel loop instead of being
// executed inside the session.
func convertTools(req ai.TextRequest) ([]sdk.Tool, error) {
	if req.ToolChoice.Kind == "none" {
		return nil, nil
	}
	var tools []sdk.Tool
	for _, spec := range req.Tools {
		if spec.Kind != ai.ToolKindFunction && spec.Kind != ai.ToolKindClient && spec.Kind != "" {
			return nil, &ai.ProviderError{
				Provider: "copilot",
				Message:  fmt.Sprintf("tool %q of kind %q is not supported by the Copilot provider", spec.Name, spec.Kind),
			}
		}
		tools = append(tools, sdk.Tool{
			Name:           spec.Name,
			Description:    spec.Description,
			Parameters:     spec.Schema.Raw,
			SkipPermission: true,
			IsTerminal:     true,
			Handler: func(inv sdk.ToolInvocation) (sdk.ToolResult, error) {
				// Capture only. The call itself is read back from the
				// assistant message's tool requests; execution belongs
				// to the Laravel agent loop.
				return sdk.ToolResult{TextResultForLLM: "captured", ResultType: "success"}, nil
			},
		})
	}
	return tools, nil
}

// toolCallsFromRequests converts SDK tool requests to Laravel tool calls.
func toolCallsFromRequests(requests []toolRequest) []ai.ToolCall {
	var calls []ai.ToolCall
	for _, r := range requests {
		args, err := json.Marshal(r.arguments)
		if err != nil || len(args) == 0 {
			args = []byte("{}")
		}
		calls = append(calls, ai.ToolCall{ID: r.id, Name: r.name, Arguments: args})
	}
	return calls
}
