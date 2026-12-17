package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v4"
)

func TestPrepareT911SyncNeedsLocation(t *testing.T) {
	tgs := NewTalkgroups()
	tgs.List = []*Talkgroup{{ToneSets: []ToneSet{
		{Id: "saved", Label: "Bazetta Duty", T911Location: &T911Place{State: "OH", County: "Trumbull County"}},
		{Id: "none", Label: "Bristol"},
		{Id: "state-only", Label: "Fowler", T911Location: &T911Place{State: "OH"}},
	}}}
	systems := NewSystems()
	systems.List = []*System{{Talkgroups: tgs}}
	c := &Controller{Systems: systems}

	sets, missing := c.prepareT911Sync([]t911SyncToneSet{
		{ID: "saved", Label: "Bazetta Duty"},
		{ID: "none", Label: "Bristol"},
		{ID: "state-only", Label: "Fowler"},
		{ID: "form", Label: "Mecca", Location: &T911Place{State: "OH", County: "Trumbull County", City: "Mecca Township"}},
		{ID: "blank", Label: "  "},
	})
	if strings.Join(missing, ",") != "Bristol,Fowler" {
		t.Fatalf("missing = %v", missing)
	}
	if len(sets) != 2 || sets[0].Location.County != "Trumbull County" || sets[1].Location.City != "Mecca Township" {
		t.Fatalf("sets = %+v", sets)
	}
}

func TestSyncToneSetsHandlerRefusesMissingLocation(t *testing.T) {
	var got []t911SyncToneSet
	t911 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ToneSets []t911SyncToneSet `json:"toneSets"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = body.ToneSets
		w.Write([]byte(`{"status":"synced"}`))
	}))
	defer t911.Close()

	tgs := NewTalkgroups()
	systems := NewSystems()
	systems.List = []*System{{Talkgroups: tgs}}
	controller := &Controller{Systems: systems, Options: &Options{secret: "test-secret"}, Logs: NewLogs()}
	tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{ID: "itest"}).SignedString([]byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	admin := &Admin{Controller: controller, Tokens: []string{tok}}
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/admin/sync-tone-sets", strings.NewReader(body))
		r.Header.Set("Authorization", tok)
		w := httptest.NewRecorder()
		admin.SyncToneSetsHandler(w, r)
		return w
	}

	w := post(`{"url":"` + t911.URL + `/api/tone-alert","toneSets":[{"id":"a","label":"Bristol"}]}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Bristol") || got != nil {
		t.Fatalf("missing location: %d %s (sent %v)", w.Code, w.Body.String(), got)
	}

	w = post(`{"url":"` + t911.URL + `/api/tone-alert","toneSets":[{"id":"a","label":"Bristol","location":{"state":"OH","county":"Trumbull County"}}]}`)
	if w.Code != http.StatusOK || len(got) != 1 || got[0].Location == nil || got[0].Location.County != "Trumbull County" {
		t.Fatalf("with location: %d %s (sent %+v)", w.Code, w.Body.String(), got)
	}
}
