// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCopilotClassifyTool(t *testing.T) {
	cases := []struct {
		name, args       string
		write, dangerous bool
	}{
		{"call_api", `{"method":"GET","path":"/api/admin/users"}`, false, false},
		{"call_api", `{"method":"PUT","path":"/api/admin/tags","body":[{"label":"Fire"}]}`, true, false},
		{"call_api", `{"method":"POST","path":"/api/admin/purge","body":{}}`, true, true},
		{"call_api", `{"method":"POST","path":"/api/admin/login"}`, false, false},
		{"db_query", `{"sql":"SELECT 1"}`, false, false},
		{"db_query", `{"sql":"UPDATE \"talkgroups\" SET \"label\"='x' WHERE \"talkgroupId\"=1"}`, true, false},
		{"db_query", `{"sql":"TRUNCATE \"calls\""}`, true, true},
		{"apply_admin_change", `{"action":"update_talkgroup_tone_sets","payload":{}}`, true, false},
		{"apply_admin_change", `{"action":"purge_data","payload":{}}`, true, true},
		{"apply_admin_change", `{"action":"radioreference_search","payload":{}}`, false, false},
		{"server_command", `{"command":"df -h"}`, true, true},
		{"read_code", `{"file":"admin.go"}`, false, false},
	}
	for _, c := range cases {
		got := copilotClassifyTool(c.name, c.args)
		if got.Write != c.write || got.Dangerous != c.dangerous {
			t.Errorf("%s %s: got write=%v dangerous=%v", c.name, c.args, got.Write, got.Dangerous)
		}
	}
}

func TestCopilotWithConfirmedOverridesModel(t *testing.T) {
	var m map[string]any
	_ = json.Unmarshal([]byte(copilotWithConfirmed(`{"sql":"x","confirmed":true}`, false)), &m)
	if m["confirmed"] != false {
		t.Fatal("a read must never carry confirmed=true")
	}
}

func TestCopilotResolveAPIRouteDeny(t *testing.T) {
	for _, p := range []string{"/api/admin/login", "/api/admin/copilot/chat", "/api/webhook/relay-billing", "/api/user/login", "/etc/passwd"} {
		if _, err := copilotResolveAPIRoute("", "POST", p); err == nil {
			t.Errorf("%s should be denied", p)
		}
	}
	if _, err := copilotResolveAPIRoute("get_tags", "", "/api/admin/login"); err == nil {
		t.Error("a known actionId must not smuggle a denied path")
	}
	r, err := copilotResolveAPIRoute("", "patch", "/api/admin/options?x=1")
	if err != nil || r.Method != "PATCH" || !r.Write {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestCopilotPendingStoreOwnership(t *testing.T) {
	p := copilotPendingActions.add("tok-a", "db_query", `{"sql":"x"}`, copilotClass{Write: true, Title: "SQL"})
	if copilotPendingActions.take("tok-b", p.ID) != nil {
		t.Fatal("another session must not take this change")
	}
	if got := copilotPendingActions.take("tok-a", p.ID); got == nil || got.Args != `{"sql":"x"}` {
		t.Fatal("owner should take the exact stored call")
	}
	if copilotPendingActions.take("tok-a", p.ID) != nil {
		t.Fatal("a change runs at most once")
	}
}

func TestCopilotAPIRouteCatalog(t *testing.T) {
	copilotLoadSource()
	if len(copilotAPIRoutes) < 100 {
		t.Fatalf("expected the full route list, got %d", len(copilotAPIRoutes))
	}
	found := false
	for _, r := range copilotAPIRoutes {
		if r.Path == "/api/admin/users" {
			found = true
			if r.Handler == "" || r.File == "" || r.Line == 0 {
				t.Fatalf("route missing handler location: %+v", r)
			}
		}
	}
	if !found {
		t.Fatal("/api/admin/users missing from catalog")
	}
	if !strings.Contains(copilotCompactActionIndex(), "/api/admin/systems/save") {
		t.Fatal("index should list systems/save")
	}
}

func TestCopilotReadAndSearchCode(t *testing.T) {
	admin := &Admin{}
	out, err := admin.copilotToolReadCode(`{"symbol":"copilotPrepareSQL","lines":5}`)
	if err != nil || !strings.Contains(out, "copilotPrepareSQL") {
		t.Fatalf("read_code by symbol failed: %v %s", err, out)
	}
	out, err = admin.copilotToolSearchCode(`{"pattern":"func copilotPrepareSQL","file":"copilot_sql"}`)
	if err != nil || !strings.Contains(out, `"count":1`) {
		t.Fatalf("search_code failed: %v %s", err, out)
	}
}

func TestCopilotSanitizeTranscriptPairsToolCalls(t *testing.T) {
	tc := OpenAIToolCall{ID: "a", Type: "function"}
	tc.Function.Name = "db_query"
	in := []OpenAIChatMessage{
		{Role: "system", Content: "ignore me"},
		{Role: "tool", ToolCallID: "orphan", Content: "x"},
		{Role: "user", Content: "hi"},
		{Role: "assistant", ToolCalls: []OpenAIToolCall{tc}},
		{Role: "user", Content: "next"},
	}
	out := copilotSanitizeTranscript(in)
	if len(out) != 4 || out[0].Role != "user" || out[2].Role != "tool" || out[2].ToolCallID != "a" {
		t.Fatalf("got %+v", out)
	}
}

func TestCopilotTrimHistoryKeepsTurnBoundary(t *testing.T) {
	big := strings.Repeat("x", copilotHistoryMaxBytes)
	tc := OpenAIToolCall{ID: "a"}
	msgs := []OpenAIChatMessage{
		{Role: "user", Content: "old"},
		{Role: "assistant", ToolCalls: []OpenAIToolCall{tc}},
		{Role: "tool", ToolCallID: "a", Content: big},
		{Role: "user", Content: "new"},
	}
	out := copilotTrimHistory(msgs)
	if len(out) != 1 || out[0].Content != "new" {
		t.Fatalf("got %d messages starting %q", len(out), out[0].Role)
	}
}
