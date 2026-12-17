package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestT911ScannerLinks(t *testing.T) {
	admin, tok := t911AdminTestController(t)
	controller := admin.Controller

	type sent struct {
		Method, Key, Query string
		Body               map[string]any
	}
	var mu sync.Mutex
	var calls []sent
	t911 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/tlr/scanner" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		c := sent{Method: r.Method, Key: r.Header.Get("X-API-Key"), Query: r.URL.RawQuery}
		_ = json.NewDecoder(r.Body).Decode(&c.Body)
		mu.Lock()
		calls = append(calls, c)
		mu.Unlock()
		w.Write([]byte(`{"ok":true}`))
	}))
	defer t911.Close()
	t.Setenv("TLR_T911_URL", t911.URL+"/api/tone-alert")
	controller.Options.T911 = T911Connection{URL: "x", APIKey: "srv-key"}
	controller.Options.BaseUrl = "https://radio.example/"
	controller.Options.Branding = "Test Scanner"
	controller.Options.Email = "owner@example.com"

	controller.ListenLinks = NewListenLinks()
	app := &ListenLink{Id: 5, Token: "tok5", Name: "Trumbull Fire", Enabled: true, AppOnly: true, AppKey: strings.Repeat("a", 64)}
	public := &ListenLink{Id: 6, Token: "tok6", Name: "Public", Enabled: true}
	for _, l := range []*ListenLink{app, public} {
		controller.ListenLinks.byId[l.Id] = l
		controller.ListenLinks.byToken[l.Token] = l
	}

	do := func(method, query, body string) (int, string) {
		r := httptest.NewRequest(method, "/api/admin/t911/scanner"+query, strings.NewReader(body))
		r.Header.Set("Authorization", tok)
		w := httptest.NewRecorder()
		admin.T911ScannerHandler(w, r)
		return w.Code, w.Body.String()
	}

	if code, _ := do(http.MethodPost, "", `{"linkId":6,"agencyId":12,"agencyName":"Bazetta FD"}`); code != http.StatusBadRequest {
		t.Fatalf("a public link was sent: %d", code)
	}
	if code, body := do(http.MethodPost, "", `{"linkId":5,"agencyId":12,"agencyName":"Bazetta FD"}`); code != http.StatusOK {
		t.Fatalf("send: %d %s", code, body)
	}
	if len(calls) != 1 || calls[0].Method != http.MethodPut || calls[0].Key != "srv-key" ||
		calls[0].Body["link"] != "https://radio.example/l/tok5" || calls[0].Body["appKey"] != app.AppKey || calls[0].Body["agencyId"] != float64(12) ||
		calls[0].Body["branding"] != "Test Scanner" || calls[0].Body["email"] != "owner@example.com" || calls[0].Body["baseUrl"] != "https://radio.example" {
		t.Fatalf("sent %+v", calls)
	}
	if s := controller.Options.T911Conn().Scanner; len(s) != 1 || s[0].LinkId != 5 || s[0].AgencyName != "Bazetta FD" {
		t.Fatalf("not remembered: %+v", s)
	}

	// A new app key is sent again on its own.
	changed := *app
	changed.AppKey = strings.Repeat("b", 64)
	controller.t911ListenLinkChanged(5, &changed)
	waitCalls := func(n int) {
		for i := 0; i < 50; i++ {
			mu.Lock()
			l := len(calls)
			mu.Unlock()
			if l >= n {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("expected %d calls, got %+v", n, calls)
	}
	waitCalls(2)
	if calls[1].Method != http.MethodPut || calls[1].Body["appKey"] != changed.AppKey || calls[1].Body["link"] != "https://radio.example/l/tok5" {
		t.Fatalf("resend %+v", calls[1])
	}

	// Deleting the link takes it off the agency.
	controller.t911ListenLinkChanged(5, nil)
	waitCalls(3)
	if calls[2].Method != http.MethodDelete || calls[2].Query != "agencyId=12" {
		t.Fatalf("remove %+v", calls[2])
	}
	if s := controller.Options.T911Conn().Scanner; len(s) != 0 {
		t.Fatalf("still remembered: %+v", s)
	}
}
