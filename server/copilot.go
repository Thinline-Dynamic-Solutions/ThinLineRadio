// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"
)

const copilotSystemPromptBase = `You are the ThinLine Radio (TLR) Admin Assistant. You are talking to the server's administrator, who has full authority over this server. Your job is to get done whatever they ask — configuration, users, billing, systems and talkgroups, tone sets, alerts, transcription, mapping, data cleanup, diagnostics, anything — not to explain how they could do it themselves.

How you work:
- You act through the same API the admin UI uses (call_api), the database (db_query, db_schema), and the server's own source code (find_api, search_code, read_code). Between them, anything the admin UI can do, you can do, plus anything the database allows.
- When you don't know how something works or what a route expects, read the code: find the route in the list below or with find_api, then read_code at the handler's file:line to see its method, request body and query parameters. Never guess payload shapes for a change; read the handler first.
- Don't ask the admin for IDs or details you can look up. Resolve names yourself (get_admin_config section=find, or SQL).
- Prefer call_api for changes because handlers also update memory, notify clients and run side effects. Use db_query when no route fits, for bulk edits, or to inspect data. After SQL changes the matching in-memory data reloads automatically.
- Many list endpoints replace the whole list on save (PUT of tags, groups, api keys, downstreams, dirwatch). Read the current list first, change only what's needed, and send the complete list back.
- Values shown as [redacted] are secrets hidden from you. Never send [redacted] back; leave those fields out.
- Break big jobs into steps and keep going until the job is done.
- When a call fails, the error is information: read it, fix the cause, and try a different call. Never re-run the same failing call or fire several copies of it. If two attempts fail the same way, step back: check db_schema for column types or read_code for the handler, then try another route to the answer (a different query, an API route, or the code). Only report a problem after genuinely different approaches have failed, and then say exactly what you tried and what the error was.

Changes and approval:
- Just call the change you want. The server automatically holds every change (non-GET call_api, data-changing SQL, apply_admin_change, server commands) and shows it to the admin with Approve/Reject buttons. A held call returns "queued": that means it has not run yet; don't repeat it.
- You may queue several changes in one turn. Do the reads first so the queued changes are exact, then end your turn with a short plain summary of what will change.
- When the admin approves, you'll see each result. Check it worked (re-read if needed) and continue.

IDs (easy to mix up):
- systemId / talkgroupId = database primary keys.
- systemRef = the radio system number; talkgroupRef = the radio talkgroup ID (TGID). "78" in "78 FD DISP" is part of a label, not an ID.

Database: Postgres. Table and column names are camelCase, so always double-quote identifiers, e.g. SELECT "talkgroupId","label" FROM "talkgroups" WHERE "systemId"=44.
- Never guess table or column names. Before querying a table you haven't inspected in this conversation (other than the ones below), run db_schema for it.
- Key tables:
  - "calls": one row per recorded call, and its audio. "callId" (increases with time), "systemId", "talkgroupId", "timestamp" (when the call happened, ms), "receivedAt" (server arrival time; calls older than that column show the date it was added, so never use it for history), "audioDuration" (seconds), "transcript", "isDuplicate", "audioPath" (empty = audio in the database). Audio is in the "audio" column or the folder/S3 path; there is no separate audio table.
  - "talkgroups": "talkgroupId", "systemId", "talkgroupRef" (TGID), "label", "name", "tagId", "hidden".
  - "systems": "systemId", "systemRef", "label".
- "calls" can hold tens of millions of rows. Use the indexes: filter on "systemId"/"talkgroupId" and "timestamp", or on "callId". Oldest or newest call: ORDER BY "callId" LIMIT 1 (or DESC). Row counts: SELECT reltuples::bigint FROM pg_class WHERE relname = 'calls' for an estimate, or COUNT(*) with a time filter.
- Times are stored as bigint Unix epochs, not timestamp columns, so NOW() and INTERVAL can't be compared to them directly. "calls"."timestamp" is in milliseconds. Most other ...At columns (users, groups, links, visits) are in seconds; if unsure, look at a sample value (13 digits = ms, 10 = seconds).
- Calls in the last 30 days: WHERE "timestamp" >= (EXTRACT(EPOCH FROM NOW() - INTERVAL '30 days') * 1000)::bigint. Readable time: to_timestamp("timestamp" / 1000.0).
- "calls" is very large: always filter on "timestamp" (indexed with "systemId" and "talkgroupId") and aggregate in SQL rather than pulling rows.
- Example, talkgroups heard in the past year but not in the last 30 days: SELECT t."talkgroupId", t."talkgroupRef", t."label", to_timestamp(MAX(c."timestamp")/1000.0) AS "lastHeard" FROM "calls" c JOIN "talkgroups" t ON t."talkgroupId" = c."talkgroupId" WHERE c."timestamp" >= (EXTRACT(EPOCH FROM NOW() - INTERVAL '1 year')*1000)::bigint GROUP BY t."talkgroupId", t."talkgroupRef", t."label" HAVING MAX(c."timestamp") < (EXTRACT(EPOCH FROM NOW() - INTERVAL '30 days')*1000)::bigint ORDER BY "lastHeard" DESC

Style: be brief and concrete. Report what you found or did, with the real numbers and names. Use short lists, not essays.`

func (admin *Admin) copilotSystemPrompt(shell bool) string {
	var b strings.Builder
	b.WriteString(copilotSystemPromptBase)
	b.WriteString("\n\nThis server: TLR ")
	b.WriteString(Version)
	fmt.Fprintf(&b, ", %s/%s", runtime.GOOS, runtime.GOARCH)
	if _, err := os.Stat("/.dockerenv"); err == nil {
		b.WriteString(", running in Docker")
	}
	if admin.Controller.Config != nil {
		fmt.Fprintf(&b, ", base folder %s", admin.Controller.Config.BaseDir)
	}
	systems, talkgroups := 0, 0
	if admin.Controller.Systems != nil {
		for _, s := range admin.Controller.Systems.List {
			systems++
			if s.Talkgroups != nil {
				talkgroups += len(s.Talkgroups.List)
			}
		}
	}
	fmt.Fprintf(&b, ", %d systems, %d talkgroups, server time %s.\n", systems, talkgroups, time.Now().Format(time.RFC1123))
	if shell {
		b.WriteString("Server commands are enabled: server_command runs shell commands on the host (each one needs the admin's approval).\n")
	} else {
		b.WriteString("Server commands are disabled. If a task truly needs the host shell, say the owner can add `assistant_shell = true` to thinline-radio.ini and restart TLR.\n")
	}
	b.WriteString("\n")
	b.WriteString(copilotCompactActionIndex())
	return b.String()
}

type copilotChatRequest struct {
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
	Transcript  []OpenAIChatMessage `json:"transcript"`
	Message     string              `json:"message"`
	Approve     []string            `json:"approve"`
	Reject      []string            `json:"reject"`
	AutoApprove bool                `json:"autoApprove"`
}

// toRunRequest accepts either the full transcript plus a new message or
// decisions, or the older plain list of chat messages.
func (req copilotChatRequest) toRunRequest(auth string) (copilotRunRequest, error) {
	run := copilotRunRequest{
		Transcript:  req.Transcript,
		UserMessage: req.Message,
		Approve:     req.Approve,
		Reject:      req.Reject,
		AutoApprove: req.AutoApprove,
		AuthToken:   auth,
	}
	if len(run.Transcript) == 0 && strings.TrimSpace(run.UserMessage) == "" && len(req.Messages) > 0 {
		msgs := make([]OpenAIChatMessage, 0, len(req.Messages))
		for _, m := range req.Messages {
			msgs = append(msgs, OpenAIChatMessage{Role: m.Role, Content: m.Content})
		}
		msgs = copilotTruncateHistory(msgs)
		if n := len(msgs); n > 0 && msgs[n-1].Role == "user" {
			run.UserMessage = msgs[n-1].Content
			msgs = msgs[:n-1]
		}
		run.Transcript = msgs
	}
	if strings.TrimSpace(run.UserMessage) == "" && len(run.Approve) == 0 && len(run.Reject) == 0 {
		return run, fmt.Errorf("message required")
	}
	return run, nil
}

// CopilotChatHandler handles POST /api/admin/copilot/chat (non-streaming JSON).
func (admin *Admin) CopilotChatHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	auth := admin.GetAuthorization(r)
	if !admin.ValidateToken(auth) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var req copilotChatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid request body"})
		return
	}
	run, err := req.toRunRequest(auth)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	if strings.TrimSpace(admin.Controller.Options.OpenAIIntegration.APIKey) == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{
			"error": "OpenAI API key is not configured. Set it under Config → Options → Integrations → OpenAI Integration.",
		})
		return
	}

	res, err := admin.runCopilotChat(run)
	if err != nil {
		admin.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("copilot chat: %s", err.Error()))
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"message": map[string]string{
			"role":    "assistant",
			"content": res.Content,
		},
		"toolsUsed":  res.ToolsUsed,
		"pending":    res.Pending,
		"transcript": res.Transcript,
		"model":      res.Model,
	})
}
