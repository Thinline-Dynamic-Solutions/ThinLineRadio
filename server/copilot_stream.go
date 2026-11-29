// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// CopilotChatStreamHandler handles POST /api/admin/copilot/chat/stream (NDJSON events).
func (admin *Admin) CopilotChatStreamHandler(w http.ResponseWriter, r *http.Request) {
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

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Hour))

	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_ = rc.Flush()

	var mu sync.Mutex
	writeLine := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		_, _ = w.Write(append(b, '\n'))
		_ = rc.Flush()
	}
	writeEvent := func(ev copilotStreamEvent) { writeLine(ev) }

	// Proxies drop silent streams while the model thinks or a long change runs.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				writeLine(map[string]string{"type": "ping"})
			}
		}
	}()

	run.Emit = writeEvent
	if _, err := admin.runCopilotChat(run); err != nil {
		admin.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("copilot stream: %s", err.Error()))
		writeEvent(copilotStreamEvent{Type: "error", Error: err.Error()})
	}
}
