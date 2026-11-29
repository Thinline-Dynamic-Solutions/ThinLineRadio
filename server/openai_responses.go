// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// openAIUsesResponsesAPI reports whether requests should go to /v1/responses.
// Newer OpenAI models only allow function tools there; other compatible
// endpoints generally only offer /v1/chat/completions.
func openAIUsesResponsesAPI(baseURL string) bool {
	return strings.HasPrefix(strings.ToLower(baseURL), "https://api.openai.com")
}

// openAIResponsesInput converts chat messages to Responses API input items.
// System messages become instructions.
func openAIResponsesInput(messages []OpenAIChatMessage) (string, []any) {
	var instructions []string
	input := make([]any, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case "system":
			instructions = append(instructions, m.Content)
		case "tool":
			input = append(input, map[string]any{"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Content})
		case "assistant":
			for _, item := range m.reasoningItems {
				input = append(input, item)
			}
			if strings.TrimSpace(m.Content) != "" {
				input = append(input, map[string]any{"role": "assistant", "content": m.Content})
			}
			for _, tc := range m.ToolCalls {
				input = append(input, map[string]any{"type": "function_call", "call_id": tc.ID, "name": tc.Function.Name, "arguments": tc.Function.Arguments})
			}
		default:
			input = append(input, map[string]any{"role": m.Role, "content": m.Content})
		}
	}
	return strings.Join(instructions, "\n\n"), input
}

func (controller *Controller) openAIResponsesCompletion(baseURL, apiKey, model string, messages []OpenAIChatMessage, tools []openAIToolDef) (*OpenAIChatMessage, error) {
	instructions, input := openAIResponsesInput(messages)
	payload := map[string]any{
		"model": model,
		"input": input,
		"store": false,
	}
	if instructions != "" {
		payload["instructions"] = instructions
	}
	if openAIModelAcceptsTemperature(model) {
		payload["temperature"] = 0.3
	} else {
		payload["reasoning"] = map[string]string{"effort": "medium"}
		payload["include"] = []string{"reasoning.encrypted_content"}
	}
	if len(tools) > 0 {
		defs := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			defs = append(defs, map[string]any{
				"type":        "function",
				"name":        t.Function.Name,
				"description": t.Function.Description,
				"parameters":  t.Function.Parameters,
			})
		}
		payload["tools"] = defs
		payload["tool_choice"] = "auto"
	}

	body, _ := json.Marshal(payload)
	req, err := http.NewRequest(http.MethodPost, baseURL+"/v1/responses", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	client := &http.Client{Timeout: 300 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai status %d: %s", resp.StatusCode, string(respBody))
	}
	return parseOpenAIResponsesOutput(respBody)
}

func parseOpenAIResponsesOutput(body []byte) (*OpenAIChatMessage, error) {
	var parsed struct {
		Status string            `json:"status"`
		Output []json.RawMessage `json:"output"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, fmt.Errorf("openai error: %s", parsed.Error.Message)
	}

	msg := &OpenAIChatMessage{Role: "assistant"}
	var text []string
	for _, raw := range parsed.Output {
		var item struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Content   []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(raw, &item) != nil {
			continue
		}
		switch item.Type {
		case "reasoning":
			msg.reasoningItems = append(msg.reasoningItems, raw)
		case "function_call":
			tc := OpenAIToolCall{ID: item.CallID, Type: "function"}
			tc.Function.Name = item.Name
			tc.Function.Arguments = item.Arguments
			msg.ToolCalls = append(msg.ToolCalls, tc)
		case "message":
			for _, c := range item.Content {
				if c.Type == "output_text" {
					text = append(text, c.Text)
				}
			}
		}
	}
	msg.Content = strings.Join(text, "")
	if msg.Content == "" && len(msg.ToolCalls) == 0 {
		return nil, fmt.Errorf("openai returned no output (status %q)", parsed.Status)
	}
	return msg, nil
}
