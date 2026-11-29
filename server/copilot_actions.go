// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// copilotPending is a change the assistant asked to make, held until the
// admin approves or rejects exactly what was shown to them.
type copilotPending struct {
	ID        string `json:"id"`
	Tool      string `json:"tool"`
	Args      string `json:"-"`
	Title     string `json:"title"`
	Detail    string `json:"detail,omitempty"`
	Dangerous bool   `json:"dangerous,omitempty"`
	token     string
	created   time.Time
}

type copilotPendingStore struct {
	mu    sync.Mutex
	items map[string]*copilotPending
}

var copilotPendingActions = &copilotPendingStore{items: map[string]*copilotPending{}}

const copilotPendingTTL = 2 * time.Hour

func (s *copilotPendingStore) add(token, tool, args string, c copilotClass) *copilotPending {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	p := &copilotPending{
		ID:        hex.EncodeToString(b),
		Tool:      tool,
		Args:      args,
		Title:     c.Title,
		Detail:    c.Detail,
		Dangerous: c.Dangerous,
		token:     token,
		created:   time.Now(),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, item := range s.items {
		if time.Since(item.created) > copilotPendingTTL {
			delete(s.items, id)
		}
	}
	s.items[p.ID] = p
	return p
}

// take removes and returns a pending change owned by this admin session.
func (s *copilotPendingStore) take(token, id string) *copilotPending {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.items[id]
	if p == nil || p.token != token || time.Since(p.created) > copilotPendingTTL {
		return nil
	}
	delete(s.items, id)
	return p
}

// copilotClass describes what a tool call would do.
type copilotClass struct {
	Write     bool
	Dangerous bool
	Title     string
	Detail    string
}

var copilotDangerousAdminActions = map[string]bool{
	"purge_data": true, "delete_system": true, "delete_user": true, "change_admin_password": true,
	"delete_billing_group": true, "save_apikeys": true, "reset_user_password": true, "transfer_user": true,
}

func copilotPrettyDetail(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	b, _ := json.MarshalIndent(copilotRedactSecrets(v), "", "  ")
	s := string(b)
	if len(s) > 6000 {
		s = s[:6000] + "\n…[truncated]"
	}
	return s
}

// copilotClassifyTool decides whether a call changes the server and how to
// describe it to the admin.
func copilotClassifyTool(name, argsJSON string) copilotClass {
	switch name {
	case "call_api", "run_admin_action":
		var a copilotCallAPIArgs
		_ = json.Unmarshal([]byte(argsJSON), &a)
		route, err := copilotResolveAPIRoute(a.ActionID, a.Method, a.Path)
		if err != nil {
			return copilotClass{}
		}
		path := route.Path
		if a.Path != "" {
			path = a.Path
		}
		c := copilotClass{Write: route.Write, Title: route.Method + " " + path, Detail: copilotPrettyDetail(a.Body)}
		lp := strings.ToLower(path)
		c.Dangerous = route.Method == http.MethodDelete || strings.Contains(lp, "purge") || strings.Contains(lp, "delete") ||
			strings.Contains(lp, "update/apply") || strings.Contains(lp, "password") || strings.Contains(lp, "/apikeys") ||
			strings.Contains(lp, "central-management/leave") || strings.Contains(lp, "/clear")
		return c
	case "apply_admin_change":
		var a struct {
			Action  string          `json:"action"`
			Payload json.RawMessage `json:"payload"`
		}
		_ = json.Unmarshal([]byte(argsJSON), &a)
		if !copilotAdminWriteActions[a.Action] {
			return copilotClass{}
		}
		return copilotClass{Write: true, Dangerous: copilotDangerousAdminActions[a.Action], Title: a.Action, Detail: copilotPrettyDetail(a.Payload)}
	case "db_query":
		var a copilotSQLArgs
		_ = json.Unmarshal([]byte(argsJSON), &a)
		cleaned, err := copilotPrepareSQL(a.SQL)
		if err != nil || copilotSQLKind(cleaned) == "select" {
			return copilotClass{}
		}
		return copilotClass{Write: true, Dangerous: copilotSQLDangerous(cleaned), Title: "SQL", Detail: cleaned}
	case "server_command":
		var a struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal([]byte(argsJSON), &a)
		return copilotClass{Write: true, Dangerous: true, Title: "Run on server", Detail: a.Command}
	}
	return copilotClass{}
}

// copilotWithConfirmed sets confirmed on a tool's arguments: true for an
// approved change, false otherwise so a read can never write.
func copilotWithConfirmed(argsJSON string, confirmed bool) string {
	var m map[string]any
	if json.Unmarshal([]byte(argsJSON), &m) != nil || m == nil {
		m = map[string]any{}
	}
	m["confirmed"] = confirmed
	b, _ := json.Marshal(m)
	return string(b)
}

// Paths the assistant never calls: sign-in flows, listener-facing account
// endpoints, inbound webhooks, file uploads, and itself.
var copilotAPIPathDeny = []string{
	"/api/admin/login",
	"/api/admin/logout",
	"/api/admin/sso",
	"/api/admin/copilot/",
	"/api/admin/email-logo",
	"/api/admin/favicon",
	"/api/admin/call-audio/",
	"/api/webhook/",
	"/api/stripe/webhook",
	"/api/cm-auth/",
	"/api/user/",
	"/api/account",
	"/api/group-admin/login",
	"/api/call-upload",
	"/api/trunk-recorder-call-upload",
	"/api/delay-queue/audio",
}

func copilotAPIPathDenied(path string) bool {
	for _, deny := range copilotAPIPathDeny {
		if strings.HasPrefix(path, deny) {
			return true
		}
	}
	return false
}

type copilotCallAPIArgs struct {
	ActionID  string          `json:"actionId"`
	Method    string          `json:"method"`
	Path      string          `json:"path"`
	Query     map[string]any  `json:"query"`
	Body      json.RawMessage `json:"body"`
	Confirmed bool            `json:"confirmed"`
}

func copilotResolveAPIRoute(actionID, method, path string) (*copilotAdminRoute, error) {
	actionID = strings.TrimSpace(actionID)
	method = strings.ToUpper(strings.TrimSpace(method))
	path = strings.TrimSpace(path)
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	if path != "" {
		if !strings.HasPrefix(path, "/api/") || strings.Contains(path, "..") {
			return nil, fmt.Errorf("path must be an /api/ route")
		}
		if copilotAPIPathDenied(path) {
			return nil, fmt.Errorf("%s is not available to the assistant", path)
		}
	}
	if actionID != "" && actionID != "custom" {
		for _, r := range copilotAdminRouteRegistry() {
			if r.ID == actionID {
				route := r
				if method != "" {
					route.Method = method
					route.Write = method != http.MethodGet && method != http.MethodHead
				}
				return &route, nil
			}
		}
		if path == "" {
			return nil, fmt.Errorf("unknown actionId %q; use find_api and pass method+path", actionID)
		}
	}
	if path == "" {
		return nil, fmt.Errorf("provide method and path (find_api lists every route)")
	}
	if method == "" {
		method = http.MethodGet
	}
	return &copilotAdminRoute{ID: "custom", Method: method, Path: path, Write: method != http.MethodGet && method != http.MethodHead}, nil
}

func (admin *Admin) copilotToolCallAPI(authToken string, argsJSON string) (string, error) {
	var args copilotCallAPIArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", err
	}
	if strings.TrimSpace(args.ActionID) == "list" {
		return admin.copilotToolFindAPI(`{"limit":300}`)
	}
	route, err := copilotResolveAPIRoute(args.ActionID, args.Method, args.Path)
	if err != nil {
		b, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
		return string(b), nil
	}
	if route.Write && !args.Confirmed {
		b, _ := json.Marshal(map[string]any{"ok": false, "applied": false, "needsConfirm": true, "error": "this change needs the admin's approval"})
		return string(b), nil
	}
	if route.Write && bytes.Contains(args.Body, []byte(`[redacted]`)) {
		b, _ := json.Marshal(map[string]any{
			"ok":    false,
			"error": "the body contains [redacted] placeholders from an earlier read; sending them would overwrite real secrets. Leave those fields out (or send only the fields you are changing) and try again.",
		})
		return string(b), nil
	}

	target := route.Path
	if args.Path != "" {
		target = args.Path
	}
	if len(args.Query) > 0 {
		q := url.Values{}
		keys := make([]string, 0, len(args.Query))
		for k := range args.Query {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			switch v := args.Query[k].(type) {
			case []any:
				for _, item := range v {
					q.Add(k, fmt.Sprint(item))
				}
			default:
				q.Set(k, fmt.Sprint(v))
			}
		}
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + q.Encode()
	}

	var bodyReader io.Reader
	if len(args.Body) > 0 && string(args.Body) != "null" {
		bodyReader = bytes.NewReader(args.Body)
	}
	req := httptest.NewRequest(route.Method, target, bodyReader)
	req.RemoteAddr = "127.0.0.1:1"
	if authToken != "" {
		req.Header.Set("Authorization", authToken)
	}
	if bodyReader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	http.DefaultServeMux.ServeHTTP(rr, req)

	if route.Write {
		admin.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("admin audit: %s via assistant %s %s -> %d", admin.copilotActor(authToken), route.Method, target, rr.Code))
	}

	respBody, _ := io.ReadAll(rr.Body)
	contentType := rr.Header().Get("Content-Type")
	var parsed any
	switch {
	case strings.HasPrefix(contentType, "audio/") || strings.HasPrefix(contentType, "image/") || strings.Contains(contentType, "octet-stream"):
		parsed = map[string]any{"binary": true, "contentType": contentType, "bytes": len(respBody)}
	case strings.Contains(contentType, "json") || (len(respBody) > 0 && (respBody[0] == '{' || respBody[0] == '[')):
		if json.Unmarshal(respBody, &parsed) != nil {
			parsed = string(respBody)
		}
		parsed = copilotRedactSecrets(parsed)
	default:
		s := string(respBody)
		if len(s) > 8000 {
			s = s[:8000] + "…[truncated]"
		}
		parsed = s
	}
	out := map[string]any{
		"ok":       rr.Code >= 200 && rr.Code < 300,
		"status":   rr.Code,
		"method":   route.Method,
		"path":     target,
		"applied":  route.Write && rr.Code >= 200 && rr.Code < 300,
		"response": parsed,
	}
	if rr.Code == http.StatusMethodNotAllowed {
		out["hint"] = "Wrong HTTP method; read the handler with read_code to see which methods it accepts."
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

func (admin *Admin) copilotActor(token string) string {
	if admin.sessions != nil {
		if a := admin.sessions.actor(token); a != "" {
			return a
		}
	}
	return "admin"
}

func (admin *Admin) copilotToolServerCommand(argsJSON string) (string, error) {
	var args struct {
		Command        string `json:"command"`
		TimeoutSeconds int    `json:"timeoutSeconds"`
		Confirmed      bool   `json:"confirmed"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", err
	}
	if !admin.Controller.Config.AssistantShell {
		b, _ := json.Marshal(map[string]any{
			"ok":    false,
			"error": "server commands are turned off. The server owner can enable them by adding `assistant_shell = true` to thinline-radio.ini and restarting TLR.",
		})
		return string(b), nil
	}
	if strings.TrimSpace(args.Command) == "" {
		return "", fmt.Errorf("command is required")
	}
	if !args.Confirmed {
		b, _ := json.Marshal(map[string]any{"ok": false, "needsConfirm": true, "error": "server commands need the admin's approval"})
		return string(b), nil
	}
	timeout := time.Duration(args.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	if timeout > 15*time.Minute {
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", args.Command)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", args.Command)
	}
	cmd.Dir = admin.Controller.Config.BaseDir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	start := time.Now()
	runErr := cmd.Run()
	exitCode := 0
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	admin.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("admin audit: assistant ran server command (exit %d): %.200s", exitCode, args.Command))
	output := out.String()
	const maxOut = 30_000
	if len(output) > maxOut {
		output = output[:maxOut/2] + "\n…[output truncated]…\n" + output[len(output)-maxOut/2:]
	}
	res := map[string]any{
		"ok":         runErr == nil,
		"exitCode":   exitCode,
		"output":     output,
		"durationMs": time.Since(start).Milliseconds(),
		"cwd":        cmd.Dir,
	}
	if ctx.Err() == context.DeadlineExceeded {
		res["error"] = "command timed out"
	} else if runErr != nil {
		res["error"] = runErr.Error()
	}
	b, _ := json.Marshal(res)
	return string(b), nil
}

func (admin *Admin) copilotToolReloadData(argsJSON string) (string, error) {
	var args struct {
		Tables []string `json:"tables"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)
	if len(args.Tables) == 0 {
		args.Tables = []string{"*"}
	}
	reloaded := admin.copilotReloadTables(args.Tables)
	b, _ := json.Marshal(map[string]any{"ok": true, "reloaded": reloaded})
	return string(b), nil
}
