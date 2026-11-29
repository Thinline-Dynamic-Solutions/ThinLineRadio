// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"
)

const (
	copilotMaxToolRounds      = 40
	copilotMaxHistoryMessages = 24 // legacy text-only history (non-stream endpoint)

	// Tool results from earlier turns are trimmed to this size when the
	// conversation is handed back to the browser, and the whole history is
	// capped so long chats stay affordable.
	copilotHistoryToolResultBytes = 3000
	copilotHistoryMaxBytes        = 250_000
)

type copilotStreamEvent struct {
	Type         string              `json:"type"` // status | tool_start | tool_end | confirm | message | done | error
	Message      string              `json:"message,omitempty"`
	Tool         string              `json:"tool,omitempty"`
	Summary      string              `json:"summary,omitempty"`
	Role         string              `json:"role,omitempty"`
	Content      string              `json:"content,omitempty"`
	Tools        []string            `json:"toolsUsed,omitempty"`
	Error        string              `json:"error,omitempty"`
	NeedsConfirm bool                `json:"needsConfirm,omitempty"`
	Pending      []*copilotPending   `json:"pending,omitempty"`
	Transcript   []OpenAIChatMessage `json:"transcript,omitempty"`
}

type copilotEmitFunc func(copilotStreamEvent)

type copilotRunRequest struct {
	// Transcript is the conversation so far, as returned by the previous turn.
	Transcript  []OpenAIChatMessage
	UserMessage string
	Approve     []string
	Reject      []string
	AutoApprove bool
	AuthToken   string
	Emit        copilotEmitFunc
}

type copilotRunResult struct {
	Content    string
	ToolsUsed  []string
	Pending    []*copilotPending
	Transcript []OpenAIChatMessage
}

func (admin *Admin) runCopilotChat(req copilotRunRequest) (*copilotRunResult, error) {
	var emitMu sync.Mutex
	emit := func(ev copilotStreamEvent) {
		if req.Emit == nil {
			return
		}
		emitMu.Lock()
		defer emitMu.Unlock()
		req.Emit(ev)
	}
	res := &copilotRunResult{ToolsUsed: []string{}}
	history := copilotSanitizeTranscript(req.Transcript)

	if len(req.Approve) > 0 || len(req.Reject) > 0 {
		history = append(history, admin.copilotApplyDecisions(req, emit, res)...)
	}
	if text := strings.TrimSpace(req.UserMessage); text != "" {
		history = append(history, OpenAIChatMessage{Role: "user", Content: text})
	}
	if len(history) == 0 {
		return nil, fmt.Errorf("at least one user message required")
	}

	shell := admin.Controller.Config != nil && admin.Controller.Config.AssistantShell
	system := admin.copilotSystemPrompt(shell)
	tools := copilotToolDefinitions(shell)
	model := admin.Controller.Options.OpenAIIntegration.resolvedAssistantModel()

	call := func(withTools []openAIToolDef) (*OpenAIChatMessage, error) {
		msgs := make([]OpenAIChatMessage, 0, len(history)+1)
		msgs = append(msgs, OpenAIChatMessage{Role: "system", Content: system})
		msgs = append(msgs, history...)
		return admin.Controller.openAIChatCompletionModel(model, msgs, withTools)
	}

	for round := 0; ; round++ {
		if round >= copilotMaxToolRounds {
			history = append(history, OpenAIChatMessage{Role: "user", Content: "(Tool budget for this message is used up. Summarize what you did, what you found, and exactly what is left so the admin can say continue.)"})
			reply, err := call(nil)
			if err != nil {
				return nil, err
			}
			history = append(history, OpenAIChatMessage{Role: "assistant", Content: reply.Content})
			res.Content = strings.TrimSpace(reply.Content)
			break
		}

		if round == 0 {
			emit(copilotStreamEvent{Type: "status", Message: "Thinking…"})
		} else {
			emit(copilotStreamEvent{Type: "status", Message: "Working…"})
		}
		reply, err := call(tools)
		if err != nil {
			return nil, err
		}
		if len(reply.ToolCalls) == 0 {
			res.Content = strings.TrimSpace(reply.Content)
			history = append(history, OpenAIChatMessage{Role: "assistant", Content: res.Content})
			break
		}
		if strings.TrimSpace(reply.Content) != "" {
			emit(copilotStreamEvent{Type: "status", Message: strings.TrimSpace(reply.Content)})
		}
		history = append(history, *reply)
		history = append(history, admin.copilotRunToolCalls(req, reply.ToolCalls, emit, res)...)
	}

	if len(res.Pending) > 0 {
		emit(copilotStreamEvent{Type: "confirm", NeedsConfirm: true, Pending: res.Pending})
	}
	res.Transcript = copilotCompactTranscript(history)
	emit(copilotStreamEvent{Type: "message", Role: "assistant", Content: res.Content})
	emit(copilotStreamEvent{Type: "done", Content: res.Content, Tools: res.ToolsUsed, Pending: res.Pending, Transcript: res.Transcript})
	return res, nil
}

// copilotRunToolCalls runs one round of tool calls. Changes are held for
// approval unless the admin turned on auto-approve (dangerous ones always
// wait). Reads run in parallel; a round with any change runs in order.
func (admin *Admin) copilotRunToolCalls(req copilotRunRequest, calls []OpenAIToolCall, emit copilotEmitFunc, res *copilotRunResult) []OpenAIChatMessage {
	type job struct {
		tc     OpenAIToolCall
		class  copilotClass
		result string
	}
	jobs := make([]*job, len(calls))
	anyWrite := false
	for i, tc := range calls {
		c := copilotClassifyTool(tc.Function.Name, tc.Function.Arguments)
		jobs[i] = &job{tc: tc, class: c}
		res.ToolsUsed = append(res.ToolsUsed, tc.Function.Name)
		if c.Write {
			anyWrite = true
		}
	}

	run := func(j *job) {
		name := j.tc.Function.Name
		if j.class.Write && (!req.AutoApprove || j.class.Dangerous) {
			p := copilotPendingActions.add(req.AuthToken, name, j.tc.Function.Arguments, j.class)
			res.Pending = append(res.Pending, p)
			b, _ := json.Marshal(map[string]any{
				"queued":    true,
				"pendingId": p.ID,
				"status":    "Queued for the admin's approval; it has NOT run yet. Do not call it again. Finish any other reads, then tell the admin in plain words what will change and that they can approve it below.",
			})
			j.result = string(b)
			emit(copilotStreamEvent{Type: "tool_end", Tool: name, Message: j.class.Title, Summary: "waiting for approval", NeedsConfirm: true})
			return
		}
		label := copilotDescribeCall(name, j.tc.Function.Arguments)
		emit(copilotStreamEvent{Type: "tool_start", Tool: name, Message: label})
		j.result = admin.copilotExecute(name, copilotWithConfirmed(j.tc.Function.Arguments, j.class.Write), req.AuthToken)
		emit(copilotStreamEvent{Type: "tool_end", Tool: name, Message: label, Summary: copilotToolResultSummary(name, j.result)})
	}

	if anyWrite {
		for _, j := range jobs {
			run(j)
		}
	} else {
		var eg errgroup.Group
		for _, j := range jobs {
			j := j
			eg.Go(func() error {
				run(j)
				return nil
			})
		}
		_ = eg.Wait()
	}

	out := make([]OpenAIChatMessage, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, OpenAIChatMessage{Role: "tool", ToolCallID: j.tc.ID, Content: j.result})
	}
	return out
}

// copilotApplyDecisions runs the changes the admin approved and records
// rejections, as tool calls the model can see in the conversation.
func (admin *Admin) copilotApplyDecisions(req copilotRunRequest, emit copilotEmitFunc, res *copilotRunResult) []OpenAIChatMessage {
	type decision struct {
		id      string
		approve bool
	}
	decisions := []decision{}
	for _, id := range req.Approve {
		decisions = append(decisions, decision{id, true})
	}
	for _, id := range req.Reject {
		decisions = append(decisions, decision{id, false})
	}

	call := OpenAIChatMessage{Role: "assistant"}
	results := []OpenAIChatMessage{}
	for _, d := range decisions {
		p := copilotPendingActions.take(req.AuthToken, d.id)
		if p == nil {
			continue
		}
		tc := OpenAIToolCall{ID: "approved_" + p.ID, Type: "function"}
		tc.Function.Name = p.Tool
		tc.Function.Arguments = p.Args
		call.ToolCalls = append(call.ToolCalls, tc)

		var result string
		if d.approve {
			label := "Applying: " + p.Title
			emit(copilotStreamEvent{Type: "tool_start", Tool: p.Tool, Message: label})
			result = admin.copilotExecute(p.Tool, copilotWithConfirmed(p.Args, true), req.AuthToken)
			result = `{"approvedByAdmin":true,"result":` + copilotJSONOrString(result) + `}`
			emit(copilotStreamEvent{Type: "tool_end", Tool: p.Tool, Message: label, Summary: copilotToolResultSummary(p.Tool, result)})
			res.ToolsUsed = append(res.ToolsUsed, p.Tool)
		} else {
			result = `{"rejectedByAdmin":true,"applied":false}`
			emit(copilotStreamEvent{Type: "tool_end", Tool: p.Tool, Message: p.Title, Summary: "rejected"})
		}
		results = append(results, OpenAIChatMessage{Role: "tool", ToolCallID: tc.ID, Content: result})
	}
	if len(call.ToolCalls) == 0 {
		return []OpenAIChatMessage{{Role: "user", Content: "(The approval request had expired or was already handled. Check the current state before doing anything else.)"}}
	}
	out := append([]OpenAIChatMessage{call}, results...)
	if strings.TrimSpace(req.UserMessage) == "" {
		note := "(I reviewed the queued changes: the results are above. Continue the task; if everything is done, confirm briefly what changed.)"
		out = append(out, OpenAIChatMessage{Role: "user", Content: note})
	}
	return out
}

func (admin *Admin) copilotExecute(name, args, token string) string {
	result, err := admin.executeCopilotToolCtx(name, args, token)
	if err != nil {
		b, _ := json.Marshal(map[string]any{"error": err.Error()})
		result = string(b)
	}
	return copilotSanitizeToolResult(result)
}

func copilotJSONOrString(s string) string {
	if json.Valid([]byte(s)) {
		return s
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// copilotDescribeCall is the one-line progress label for a tool call.
func copilotDescribeCall(name, argsJSON string) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(argsJSON), &m)
	str := func(k string) string {
		v, _ := m[k].(string)
		return v
	}
	label := name
	switch name {
	case "call_api", "run_admin_action":
		label = strings.TrimSpace(strings.ToUpper(str("method")) + " " + str("path"))
	case "db_query":
		label = "SQL: " + str("sql")
	case "search_code":
		label = "Searching code: " + str("pattern")
	case "read_code":
		label = "Reading " + firstNonEmpty(str("symbol"), str("file"))
	case "find_api":
		label = "Finding API: " + str("query")
	case "db_schema":
		label = "Schema " + str("table")
	case "get_admin_config":
		label = "Config " + str("section") + " " + str("query")
	case "search_logs":
		label = "Logs " + str("search")
	case "server_command":
		label = "$ " + str("command")
	case "apply_admin_change":
		label = str("action")
	}
	if len(label) > 160 {
		label = label[:160] + "…"
	}
	return strings.TrimSpace(label)
}

// copilotSanitizeTranscript keeps a well-formed conversation from the
// browser: only user/assistant/tool turns, every tool call answered, every
// tool result attached to a call, trimmed to the history budget.
func copilotSanitizeTranscript(in []OpenAIChatMessage) []OpenAIChatMessage {
	out := make([]OpenAIChatMessage, 0, len(in))
	for i := 0; i < len(in); i++ {
		m := in[i]
		switch m.Role {
		case "user":
			if strings.TrimSpace(m.Content) != "" {
				out = append(out, OpenAIChatMessage{Role: "user", Content: m.Content})
			}
		case "assistant":
			if len(m.ToolCalls) == 0 {
				if strings.TrimSpace(m.Content) != "" {
					out = append(out, OpenAIChatMessage{Role: "assistant", Content: m.Content})
				}
				continue
			}
			answered := map[string]string{}
			j := i + 1
			for ; j < len(in) && in[j].Role == "tool"; j++ {
				answered[in[j].ToolCallID] = in[j].Content
			}
			out = append(out, OpenAIChatMessage{Role: "assistant", Content: m.Content, ToolCalls: m.ToolCalls})
			for _, tc := range m.ToolCalls {
				content, ok := answered[tc.ID]
				if !ok || content == "" {
					content = `{"error":"no result recorded"}`
				}
				out = append(out, OpenAIChatMessage{Role: "tool", ToolCallID: tc.ID, Content: content})
			}
			i = j - 1
		}
	}
	return copilotTrimHistory(out)
}

// copilotTrimHistory drops the oldest turns (at user-message boundaries, so
// tool calls stay paired) until the history fits the byte budget.
func copilotTrimHistory(msgs []OpenAIChatMessage) []OpenAIChatMessage {
	size := 0
	for _, m := range msgs {
		size += copilotMessageSize(m)
	}
	start := 0
	for size > copilotHistoryMaxBytes && start < len(msgs) {
		size -= copilotMessageSize(msgs[start])
		start++
		for start < len(msgs) && msgs[start].Role != "user" {
			size -= copilotMessageSize(msgs[start])
			start++
		}
	}
	return msgs[start:]
}

func copilotMessageSize(m OpenAIChatMessage) int {
	n := len(m.Content)
	for _, tc := range m.ToolCalls {
		n += len(tc.Function.Arguments) + len(tc.Function.Name)
	}
	return n
}

// copilotCompactTranscript shortens tool results for storage in the browser;
// the model already acted on the full results this turn.
func copilotCompactTranscript(msgs []OpenAIChatMessage) []OpenAIChatMessage {
	out := make([]OpenAIChatMessage, len(msgs))
	for i, m := range msgs {
		if m.Role == "tool" && len(m.Content) > copilotHistoryToolResultBytes {
			m.Content = m.Content[:copilotHistoryToolResultBytes] + "…[trimmed; re-run the tool if you need the full result]"
		}
		out[i] = m
	}
	return copilotTrimHistory(out)
}

func copilotTruncateHistory(msgs []OpenAIChatMessage) []OpenAIChatMessage {
	filtered := make([]OpenAIChatMessage, 0, len(msgs))
	for _, m := range msgs {
		role := strings.TrimSpace(m.Role)
		if role != "user" && role != "assistant" {
			continue
		}
		content := strings.TrimSpace(m.Content)
		if content == "" {
			continue
		}
		filtered = append(filtered, OpenAIChatMessage{Role: role, Content: content})
	}
	if len(filtered) <= copilotMaxHistoryMessages {
		return filtered
	}
	return filtered[len(filtered)-copilotMaxHistoryMessages:]
}

func copilotToolResultSummary(name, result string) string {
	var m map[string]any
	if err := json.Unmarshal([]byte(result), &m); err != nil {
		if len(result) > 120 {
			return result[:120] + "…"
		}
		return result
	}
	if inner, ok := m["result"].(map[string]any); ok && m["approvedByAdmin"] == true {
		m = inner
	}
	parts := []string{}
	if v, ok := m["error"]; ok && v != nil && v != "" {
		s := fmt.Sprint(v)
		if len(s) > 140 {
			s = s[:140] + "…"
		}
		parts = append(parts, "error: "+s)
	}
	if v, ok := m["status"].(float64); ok {
		parts = append(parts, fmt.Sprintf("HTTP %d", int(v)))
	}
	if v, ok := m["applied"]; ok && v == true {
		parts = append(parts, "applied")
	}
	if v, ok := m["rowsAffected"]; ok {
		parts = append(parts, fmt.Sprintf("%v rows changed", v))
	}
	if v, ok := m["count"]; ok {
		parts = append(parts, fmt.Sprintf("%v results", v))
	}
	if v, ok := m["exitCode"]; ok {
		parts = append(parts, fmt.Sprintf("exit %v", v))
	}
	if v, ok := m["truncated"]; ok && v == true {
		parts = append(parts, "truncated")
	}
	if v, ok := m["denied"]; ok && v == true {
		parts = append(parts, "denied")
	}
	if len(parts) == 0 {
		return "done"
	}
	return strings.Join(parts, ", ")
}
