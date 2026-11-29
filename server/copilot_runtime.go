// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"fmt"
	"regexp"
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
	Model      string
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
	models := admin.Controller.copilotAssistantModels()

	call := func(withTools []openAIToolDef) (*OpenAIChatMessage, error) {
		msgs := make([]OpenAIChatMessage, 0, len(history)+1)
		msgs = append(msgs, OpenAIChatMessage{Role: "system", Content: system})
		msgs = append(msgs, history...)
		reply, used, err := admin.Controller.copilotCompletion(models, msgs, withTools)
		if err == nil {
			res.Model = used
		}
		if err == nil && used != "" && used != models[0] {
			// Keep the rest of this turn on the model that worked.
			models = []string{used}
		}
		return reply, err
	}

	guard := newCopilotLoopGuard()
	for round := 0; ; round++ {
		stuck := guard.stuck()
		if round >= copilotMaxToolRounds || stuck {
			note := "(Tool budget for this message is used up. Summarize what you did, what you found, and exactly what is left so the admin can say continue.)"
			if stuck {
				note = "(You keep getting the same error, so stop calling tools. Tell the admin plainly what you were trying, the exact error, what you think causes it, and what you'd try next.)"
			}
			history = append(history, OpenAIChatMessage{Role: "user", Content: note})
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
		history = append(history, admin.copilotRunToolCalls(req, reply.ToolCalls, emit, res, guard)...)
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
func (admin *Admin) copilotRunToolCalls(req copilotRunRequest, calls []OpenAIToolCall, emit copilotEmitFunc, res *copilotRunResult, guard *copilotLoopGuard) []OpenAIChatMessage {
	type job struct {
		tc     OpenAIToolCall
		class  copilotClass
		result string
		key    string
		dupOf  *job
	}
	jobs := make([]*job, len(calls))
	anyWrite := false
	firstByKey := map[string]*job{}
	for i, tc := range calls {
		c := copilotClassifyTool(tc.Function.Name, tc.Function.Arguments)
		j := &job{tc: tc, class: c, key: copilotCallKey(tc.Function.Name, tc.Function.Arguments)}
		if first, ok := firstByKey[j.key]; ok {
			j.dupOf = first
		} else {
			firstByKey[j.key] = j
			res.ToolsUsed = append(res.ToolsUsed, tc.Function.Name)
		}
		jobs[i] = j
		if c.Write {
			anyWrite = true
		}
	}

	run := func(j *job) {
		if j.dupOf != nil {
			return
		}
		name := j.tc.Function.Name
		if prior, ok := guard.priorFailure(j.key); ok {
			b, _ := json.Marshal(map[string]any{
				"ok":       false,
				"repeated": true,
				"error":    prior,
				"note":     "You already made this exact call in this conversation turn and it failed with this error. Running it again will fail the same way. Change the call, check the schema or code, or explain the problem to the admin.",
			})
			j.result = string(b)
			return
		}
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
		if j.dupOf != nil {
			j.result = `{"duplicate":true,"note":"Same call as another one in this step; see its result."}`
		} else if errText := copilotResultError(j.result); errText != "" {
			if n := guard.recordFailure(j.key, errText); n >= 2 {
				j.result = copilotAppendNote(j.result, fmt.Sprintf("This same error has now happened %d times. Stop retrying variations of the same idea: read the error, check column types with db_schema or the handler with read_code, and change approach.", n))
			}
		}
		out = append(out, OpenAIChatMessage{Role: "tool", ToolCallID: j.tc.ID, Content: j.result})
	}
	return out
}

// copilotLoopGuard notices when the model keeps making calls that fail the
// same way, so one wrong assumption can't burn the whole tool budget.
type copilotLoopGuard struct {
	mu         sync.Mutex
	failedKeys map[string]string
	errCounts  map[string]int
}

const copilotStuckErrorRepeats = 6

func newCopilotLoopGuard() *copilotLoopGuard {
	return &copilotLoopGuard{failedKeys: map[string]string{}, errCounts: map[string]int{}}
}

func (g *copilotLoopGuard) priorFailure(key string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.failedKeys[key]
	return e, ok
}

// recordFailure stores a failed call and returns how many times this error
// has been seen in the current turn.
func (g *copilotLoopGuard) recordFailure(key, errText string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failedKeys[key] = errText
	sig := copilotErrorSignature(errText)
	g.errCounts[sig]++
	return g.errCounts[sig]
}

func (g *copilotLoopGuard) stuck() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, n := range g.errCounts {
		if n >= copilotStuckErrorRepeats {
			return true
		}
	}
	return false
}

func copilotCallKey(name, args string) string {
	var v any
	if json.Unmarshal([]byte(args), &v) == nil {
		if b, err := json.Marshal(v); err == nil {
			args = string(b)
		}
	}
	return name + "\x00" + strings.Join(strings.Fields(args), " ")
}

// copilotErrorSignature drops quoted values and numbers so the same mistake
// made with different literals still counts as the same error.
var copilotErrSigNoise = regexp.MustCompile(`"[^"]*"|'[^']*'|\d+`)

func copilotErrorSignature(errText string) string {
	s := copilotErrSigNoise.ReplaceAllString(strings.ToLower(errText), "_")
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

// copilotResultError returns the error text of a failed tool result, or "".
func copilotResultError(result string) string {
	var m map[string]any
	if json.Unmarshal([]byte(result), &m) != nil {
		return ""
	}
	if m["queued"] == true || m["needsConfirm"] == true {
		return ""
	}
	if e, ok := m["error"].(string); ok && strings.TrimSpace(e) != "" {
		return e
	}
	return ""
}

func copilotAppendNote(result, note string) string {
	var m map[string]any
	if json.Unmarshal([]byte(result), &m) != nil {
		return result
	}
	m["guidance"] = note
	b, err := json.Marshal(m)
	if err != nil {
		return result
	}
	return string(b)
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
