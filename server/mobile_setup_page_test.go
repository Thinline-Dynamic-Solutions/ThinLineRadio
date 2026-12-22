package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMobileSetupLanding(t *testing.T) {
	controller := &Controller{Options: NewOptions(), Users: NewUsers()}
	controller.Options.Branding = `Ohio <RSN>`
	controller.Options.BaseUrl = "https://radio.example.com"
	user := &User{Id: 1, Email: "listener@example.com", MobileSetupTokenHash: hashMobileSetupToken("good")}
	controller.Users.users[1] = user
	api := NewApi(controller)

	get := func(method, token string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		api.MobileSetupLandingHandler(w, httptest.NewRequest(method, "/api/mobile-setup-landing?token="+token, nil))
		return w
	}

	w := get(http.MethodGet, "good")
	body := w.Body.String()
	for _, want := range []string{
		`href="thinlineradio://scanner-setup?token=good&amp;baseUrl=https%3A%2F%2Fradio.example.com"`,
		`data-android="intent://scanner-setup?token=good&amp;baseUrl=https%3A%2F%2Fradio.example.com#Intent;scheme=thinlineradio;S.browser_fallback_url=https%3A%2F%2Fplay.google.com`,
		defaultIOSAppStoreURL,
		"Ohio &lt;RSN&gt;",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	if w.Code != http.StatusOK || strings.Contains(body, "ZgotmplZ") || strings.Contains(body, "<RSN>") {
		t.Errorf("bad page: status %d", w.Code)
	}
	if user.MobileSetupTokenHash == "" {
		t.Error("viewing the page must not use up the link")
	}

	used := get(http.MethodGet, "old").Body.String()
	if !strings.Contains(used, "already been used") || strings.Contains(used, "thinlineradio://") {
		t.Error("a used link should say so and not offer to open the app")
	}
	if code := get(http.MethodHead, "good").Code; code != http.StatusOK {
		t.Errorf("HEAD = %d", code)
	}
	if code := get(http.MethodGet, "").Code; code != http.StatusBadRequest {
		t.Errorf("missing token = %d", code)
	}
	hostile := get(http.MethodGet, `%22%3E%3Cscript%3Ealert(1)%3C/script%3E`).Body.String()
	if strings.Contains(hostile, "<script>alert") {
		t.Error("token is not escaped")
	}
}
