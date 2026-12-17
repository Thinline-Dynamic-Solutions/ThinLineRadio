package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

func TestDispatchToneDownstreamsUsesConnection(t *testing.T) {
	var mu sync.Mutex
	keys := []string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		keys = append(keys, r.Header.Get("X-API-Key"))
		mu.Unlock()
	}))
	defer srv.Close()

	t.Setenv("TLR_T911_URL", srv.URL+"/api/tone-alert")
	controller := &Controller{Options: &Options{}, Logs: NewLogs()}
	controller.Options.T911 = T911Connection{APIKey: "new-key"}
	call := &Call{Talkgroup: &Talkgroup{ToneDownstreamEnabled: true, ToneDownstreamURL: srv.URL + "/api/tone-alert/", ToneDownstreamAPIKey: "old-key"}}

	// Forwarded: one send with the connection's key, not a second with the old channel key.
	dispatchToneDownstreams(controller, call, &ToneSet{Id: "a", Label: "A", DownstreamEnabled: true, DownstreamURL: srv.URL + "/api/tone-alert", DownstreamAPIKey: "older-key"})
	// Not forwarded: nothing sent.
	dispatchToneDownstreams(controller, call, &ToneSet{Id: "b", Label: "B"})

	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(keys) != 1 || keys[0] != "new-key" {
		t.Fatalf("sent with keys %v", keys)
	}
}

// Set TLR_TEST_PG_DSN to a scratch database; the test creates its own tables.
func t911AdminTestController(t *testing.T) (*Admin, string) {
	t.Helper()
	dsn := os.Getenv("TLR_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("TLR_TEST_PG_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, q := range []string{
		`DROP TABLE IF EXISTS "options"`, `DROP TABLE IF EXISTS "talkgroups"`,
		`CREATE TABLE "options" ("key" text PRIMARY KEY, "value" text NOT NULL)`,
		`CREATE TABLE "talkgroups" ("talkgroupId" bigint PRIMARY KEY, "toneSets" text NOT NULL DEFAULT '')`,
		`INSERT INTO "talkgroups" VALUES (1, ''), (2, '')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	tgs := NewTalkgroups()
	tgs.List = []*Talkgroup{
		{Id: 1, Label: "78 FD DISP", ToneDownstreamEnabled: true, ToneDownstreamURL: "https://t911.example/api/tone-alert", ToneDownstreamAPIKey: "chan-key",
			ToneSets: []ToneSet{{Id: "baz", Label: "Bazetta Duty", DownstreamEnabled: true}, {Id: "bri", Label: "Bristol"}}},
		{Id: 2, Label: "YFD DISP", ToneSets: []ToneSet{{Id: "yfd", Label: "Youngstown"}}},
	}
	systems := NewSystems()
	systems.List = []*System{{Id: 7, Label: "OH Trumbull", Talkgroups: tgs}}
	controller := &Controller{Systems: systems, Options: &Options{secret: "s"}, Logs: NewLogs(),
		Database: &Database{Sql: db, Config: &Config{DbType: DbTypePostgresql}}}
	admin := &Admin{Controller: controller, Broadcast: make(chan *[]byte, 10)}
	controller.Admin = admin
	tok, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{ID: "t"}).SignedString([]byte("s"))
	admin.Tokens = []string{tok}
	prev := t911BroadcastConfig
	t911BroadcastConfig = func(*Admin) {}
	t.Cleanup(func() { t911BroadcastConfig = prev })
	return admin, tok
}

func TestT911AdminPage(t *testing.T) {
	admin, tok := t911AdminTestController(t)
	controller := admin.Controller

	controller.migrateT911Connection()
	if c := controller.Options.T911Conn(); c.URL != "https://t911.example/api/tone-alert" || c.APIKey != "chan-key" {
		t.Fatalf("migrated connection = %+v", c)
	}

	do := func(method, body string) (int, map[string]any) {
		r := httptest.NewRequest(method, "/api/admin/t911", strings.NewReader(body))
		r.Header.Set("Authorization", tok)
		w := httptest.NewRecorder()
		admin.T911AdminHandler(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	code, out := do(http.MethodGet, "")
	if code != http.StatusOK || len(out["toneSets"].([]any)) != 3 {
		t.Fatalf("get: %d %v", code, out)
	}
	if c := out["connection"].(map[string]any); c["url"] != t911DefaultToneAlertURL || len(c["backups"].([]any)) != 3 ||
		c["backups"].([]any)[0] != "https://api1.thinline911.net/api/tone-alert" {
		t.Fatalf("connection should be the fixed address and its backups: %v", c)
	}

	code, out = do(http.MethodPut, `{"apiKey":"new-key","toneSets":[
		{"talkgroupId":1,"toneSetId":"bri","forward":true,"location":{"state":"OH","county":"Trumbull County","city":"Bristol Township"}},
		{"talkgroupId":1,"toneSetId":"baz","forward":false,"location":null}]}`)
	if code != http.StatusOK || out["applied"].(float64) != 2 {
		t.Fatalf("put: %d %v", code, out)
	}
	tg := controller.Systems.List[0].Talkgroups.List[0]
	if !tg.ToneSets[1].DownstreamEnabled || tg.ToneSets[1].T911Location.City != "Bristol Township" || tg.ToneSets[0].DownstreamEnabled {
		t.Fatalf("in memory: %+v", tg.ToneSets)
	}
	var saved string
	_ = controller.Database.Sql.QueryRow(`SELECT "toneSets" FROM "talkgroups" WHERE "talkgroupId" = 1`).Scan(&saved)
	if !strings.Contains(saved, `"t911Location"`) || !strings.Contains(saved, "Bristol Township") {
		t.Fatalf("saved tone sets: %s", saved)
	}
	var conn string
	_ = controller.Database.Sql.QueryRow(`SELECT "value" FROM "options" WHERE "key" = 't911Connection'`).Scan(&conn)
	if !strings.Contains(conn, "new-key") || !strings.Contains(conn, "t911.example") {
		t.Fatalf("saved connection: %s", conn)
	}

	do(http.MethodPut, `{"url":"https://elsewhere.example/api/tone-alert"}`)
	if _, out = do(http.MethodGet, ""); out["connection"].(map[string]any)["url"] != t911DefaultToneAlertURL {
		t.Fatal("the ThinLine 911 address must not be changeable")
	}
}

func TestT911SyncUsesForwardedToneSets(t *testing.T) {
	admin, tok := t911AdminTestController(t)
	var got []t911SyncToneSet
	var key string
	t911 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ToneSets []t911SyncToneSet `json:"toneSets"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		got, key = body.ToneSets, r.Header.Get("X-API-Key")
		w.Write([]byte(`{"status":"synced"}`))
	}))
	defer t911.Close()
	t.Setenv("TLR_T911_URL", t911.URL+"/api/tone-alert")
	admin.Controller.Options.T911 = T911Connection{APIKey: "k"}

	sync := func() (int, string) {
		r := httptest.NewRequest(http.MethodPost, "/api/admin/t911/sync", strings.NewReader(`{}`))
		r.Header.Set("Authorization", tok)
		w := httptest.NewRecorder()
		admin.T911SyncHandler(w, r)
		return w.Code, w.Body.String()
	}

	// Bazetta is forwarded but has no location yet.
	if code, body := sync(); code != http.StatusBadRequest || !strings.Contains(body, "Bazetta Duty") || got != nil {
		t.Fatalf("missing location: %d %s", code, body)
	}
	admin.Controller.Systems.List[0].Talkgroups.List[0].ToneSets[0].T911Location = &T911Place{State: "OH", County: "Trumbull County"}
	if code, body := sync(); code != http.StatusOK || len(got) != 1 || got[0].Label != "Bazetta Duty" || key != "k" {
		t.Fatalf("sync: %d %s %+v", code, body, got)
	}
	if c := admin.Controller.Options.T911Conn(); c.LastSyncCount != 1 || c.LastSyncAt == 0 {
		t.Fatalf("last sync not saved: %+v", c)
	}
}
