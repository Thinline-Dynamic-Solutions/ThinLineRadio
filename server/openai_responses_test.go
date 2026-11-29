// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"testing"
)

func TestOpenAIModelAcceptsTemperature(t *testing.T) {
	cases := map[string]bool{
		"gpt-4o-mini": true, "gpt-4.1": true, "gpt-3.5-turbo": true, "llama3": true,
		"gpt-5": false, "gpt-5.5": false, "gpt-6.2-sol": false, "gpt-10-x": false, "o3": false,
	}
	for model, want := range cases {
		if got := openAIModelAcceptsTemperature(model); got != want {
			t.Errorf("%s: got %v want %v", model, got, want)
		}
	}
}

func TestOpenAIResponsesRoundTrip(t *testing.T) {
	body := []byte(`{"status":"completed","output":[
		{"type":"reasoning","id":"rs_1","encrypted_content":"abc","summary":[]},
		{"type":"function_call","call_id":"call_1","name":"db_query","arguments":"{\"sql\":\"SELECT 1\"}"}
	]}`)
	msg, err := parseOpenAIResponsesOutput(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID != "call_1" || msg.ToolCalls[0].Function.Name != "db_query" {
		t.Fatalf("tool call not parsed: %+v", msg.ToolCalls)
	}
	if len(msg.reasoningItems) != 1 {
		t.Fatalf("reasoning item not kept")
	}

	history := []OpenAIChatMessage{
		{Role: "system", Content: "be useful"},
		{Role: "user", Content: "count calls"},
		*msg,
		{Role: "tool", ToolCallID: "call_1", Content: `{"rows":[[1]]}`},
	}
	instructions, input := openAIResponsesInput(history)
	if instructions != "be useful" {
		t.Fatalf("instructions = %q", instructions)
	}
	raw, _ := json.Marshal(input)
	var items []map[string]any
	json.Unmarshal(raw, &items)
	if len(items) != 4 {
		t.Fatalf("want 4 input items, got %d: %s", len(items), raw)
	}
	if items[1]["type"] != "reasoning" || items[2]["type"] != "function_call" || items[3]["type"] != "function_call_output" {
		t.Fatalf("unexpected items: %s", raw)
	}

	text, err := parseOpenAIResponsesOutput([]byte(`{"output":[{"type":"message","content":[{"type":"output_text","text":"done"}]}]}`))
	if err != nil || text.Content != "done" {
		t.Fatalf("text output: %v %+v", err, text)
	}
}
