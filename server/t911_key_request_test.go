// Copyright (C) 2026 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestT911KeyRequestSavesApprovedKey(t *testing.T) {
	admin, tok := t911AdminTestController(t)
	controller := admin.Controller
	controller.Options.BaseUrl = "https://radio.example"
	controller.Options.T911 = T911Connection{}

	var mu sync.Mutex
	approved := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/tlr/key-request":
			_ = json.NewEncoder(w).Encode(map[string]string{"token": strings.Repeat("ab", 32), "name": "radio.example", "status": "pending"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/tlr/key-request":
			if r.Header.Get("X-Request-Token") != strings.Repeat("ab", 32) {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if !approved {
				_ = json.NewEncoder(w).Encode(map[string]string{"status": "pending"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "approved", "apiKey": "tlr_saved"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("TLR_T911_URL", srv.URL+"/api/tone-alert")

	if err := controller.requestT911Key(); err != nil {
		t.Fatal(err)
	}
	conn := controller.Options.T911Conn()
	if conn.RequestStatus != "pending" || conn.APIKey != "" || conn.RequestToken == "" {
		t.Fatalf("after request: status %q key set %v", conn.RequestStatus, conn.APIKey != "")
	}
	shown := t911ConnectionJSON(conn)
	if _, ok := shown["requestToken"]; ok {
		t.Fatal("admin connection included the request token")
	}

	if err := controller.checkT911KeyRequest(); err != nil {
		t.Fatal(err)
	}
	if controller.Options.T911Conn().APIKey != "" {
		t.Fatal("key saved before approval")
	}

	mu.Lock()
	approved = true
	mu.Unlock()
	if err := controller.checkT911KeyRequest(); err != nil {
		t.Fatal(err)
	}
	conn = controller.Options.T911Conn()
	if conn.APIKey != "tlr_saved" || conn.RequestStatus != "" || conn.RequestToken != "" {
		t.Fatalf("after approval: status %q key saved %v", conn.RequestStatus, conn.APIKey == "tlr_saved")
	}

	r := httptest.NewRequest(http.MethodGet, "/api/admin/t911", nil)
	r.Header.Set("Authorization", tok)
	w := httptest.NewRecorder()
	admin.T911AdminHandler(w, r)
	if strings.Contains(w.Body.String(), "requestToken") {
		t.Fatal("admin page response included the request token")
	}
}
