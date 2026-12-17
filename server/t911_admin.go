// Copyright (C) 2025 Thinline Dynamic Solutions
//
// The ThinLine 911 admin page: the server's ThinLine 911 API key, every tone
// set on every talkgroup in one list where it can be forwarded, given its
// ThinLine 911 location, and synced, and the scanner links sent to agencies.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

const t911DefaultToneAlertURL = "https://thinline911.com/api/tone-alert"

// t911ToneAlertURL is where ThinLine 911 takes tone alerts. TLR_T911_URL
// points a test server at a local ThinLine 911.
func t911ToneAlertURL() string {
	if v := strings.TrimSpace(os.Getenv("TLR_T911_URL")); v != "" {
		return v
	}
	return t911DefaultToneAlertURL
}

// t911ConnectionJSON is the connection as the admin page shows it.
func t911ConnectionJSON(c T911Connection) map[string]any {
	targets := toneDownstreamTargets(t911ToneAlertURL())
	sent := c.Scanner
	if sent == nil {
		sent = []T911ScannerSend{}
	}
	return map[string]any{
		"url": targets[0], "backups": targets[1:], "apiKey": c.APIKey,
		"lastSyncAt": c.LastSyncAt, "lastSyncCount": c.LastSyncCount, "scanner": sent,
		"requestStatus": c.RequestStatus, "requestName": c.RequestName,
	}
}

var t911BroadcastConfig = func(admin *Admin) { admin.BroadcastConfig() }

type T911Connection struct {
	// URL is where forwarding pointed before the address was fixed; it only
	// marks that migrateT911Connection has run.
	URL           string            `json:"url"`
	APIKey        string            `json:"apiKey"`
	LastSyncAt    int64             `json:"lastSyncAt,omitempty"`
	LastSyncCount int               `json:"lastSyncCount,omitempty"`
	Scanner       []T911ScannerSend `json:"scanner,omitempty"`
	// RequestToken stays on the server. The admin page only sees the status.
	RequestToken  string `json:"requestToken,omitempty"`
	RequestStatus string `json:"requestStatus,omitempty"`
	RequestName   string `json:"requestName,omitempty"`
}

func (options *Options) T911Conn() T911Connection {
	options.mutex.Lock()
	defer options.mutex.Unlock()
	return options.T911
}

func (options *Options) saveT911Conn(db *Database, c T911Connection) error {
	return options.WriteKey(db, "t911Connection", c, func() { options.T911 = c })
}

func sameToneAlertURL(a, b string) bool {
	norm := func(u string) string { return strings.ToLower(strings.TrimRight(strings.TrimSpace(u), "/")) }
	return norm(a) != "" && norm(a) == norm(b)
}

// migrateT911Connection fills the connection, once, from the per-channel or
// per-tone-set forwarding that was set up before the ThinLine 911 page.
func (controller *Controller) migrateT911Connection() {
	if controller.Options.T911Conn().URL != "" {
		return
	}
	var found T911Connection
	for _, sys := range controller.Systems.List {
		for _, tg := range sys.Talkgroups.List {
			if tg != nil && tg.ToneDownstreamEnabled && strings.TrimSpace(tg.ToneDownstreamURL) != "" {
				found = T911Connection{URL: strings.TrimSpace(tg.ToneDownstreamURL), APIKey: tg.ToneDownstreamAPIKey}
				break
			}
		}
		if found.URL != "" {
			break
		}
	}
	if found.URL == "" {
	search:
		for _, sys := range controller.Systems.List {
			for _, tg := range sys.Talkgroups.List {
				if tg == nil {
					continue
				}
				for _, ts := range tg.ToneSets {
					if ts.DownstreamEnabled && strings.TrimSpace(ts.DownstreamURL) != "" {
						found = T911Connection{URL: strings.TrimSpace(ts.DownstreamURL), APIKey: ts.DownstreamAPIKey}
						break search
					}
				}
			}
		}
	}
	if found.URL == "" {
		return
	}
	if err := controller.Options.saveT911Conn(controller.Database, found); err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("thinline911: save connection: %v", err))
		return
	}
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("thinline911: connection set to %s from existing tone forwarding", found.URL))
}

type t911ToneSetRow struct {
	SystemId       uint64     `json:"systemId"`
	SystemLabel    string     `json:"systemLabel"`
	TalkgroupId    uint64     `json:"talkgroupId"`
	TalkgroupRef   uint       `json:"talkgroupRef"`
	TalkgroupLabel string     `json:"talkgroupLabel"`
	ToneSetId      string     `json:"toneSetId"`
	Label          string     `json:"label"`
	Forward        bool       `json:"forward"`
	Location       *T911Place `json:"location,omitempty"`
}

func (controller *Controller) t911ToneSetRows() []t911ToneSetRow {
	rows := []t911ToneSetRow{}
	for _, sys := range controller.Systems.List {
		for _, tg := range sys.Talkgroups.List {
			if tg == nil {
				continue
			}
			for _, ts := range tg.ToneSets {
				if strings.TrimSpace(ts.Id) == "" {
					continue
				}
				rows = append(rows, t911ToneSetRow{
					SystemId: sys.Id, SystemLabel: sys.Label,
					TalkgroupId: tg.Id, TalkgroupRef: tg.TalkgroupRef, TalkgroupLabel: tg.Label,
					ToneSetId: ts.Id, Label: ts.Label, Forward: ts.DownstreamEnabled, Location: ts.T911Location,
				})
			}
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.SystemLabel != b.SystemLabel {
			return strings.ToLower(a.SystemLabel) < strings.ToLower(b.SystemLabel)
		}
		if a.TalkgroupLabel != b.TalkgroupLabel {
			return strings.ToLower(a.TalkgroupLabel) < strings.ToLower(b.TalkgroupLabel)
		}
		return strings.ToLower(a.Label) < strings.ToLower(b.Label)
	})
	return rows
}

type t911ToneSetChange struct {
	TalkgroupId uint64     `json:"talkgroupId"`
	ToneSetId   string     `json:"toneSetId"`
	Forward     bool       `json:"forward"`
	Location    *T911Place `json:"location"`
}

// applyT911ToneSetChanges sets forwarding and location on the listed tone
// sets and saves each changed talkgroup's tone sets.
func (controller *Controller) applyT911ToneSetChanges(changes []t911ToneSetChange) (int, error) {
	byTalkgroup := map[uint64][]t911ToneSetChange{}
	for _, c := range changes {
		if c.TalkgroupId > 0 && strings.TrimSpace(c.ToneSetId) != "" {
			byTalkgroup[c.TalkgroupId] = append(byTalkgroup[c.TalkgroupId], c)
		}
	}
	applied := 0
	for _, sys := range controller.Systems.List {
		for _, tg := range sys.Talkgroups.List {
			if tg == nil || len(byTalkgroup[tg.Id]) == 0 {
				continue
			}
			list := byTalkgroup[tg.Id]
			changed := false
			for _, c := range list {
				for i := range tg.ToneSets {
					if tg.ToneSets[i].Id != c.ToneSetId {
						continue
					}
					tg.ToneSets[i].DownstreamEnabled = c.Forward
					if c.Location.complete() {
						loc := T911Place{State: strings.TrimSpace(c.Location.State), County: strings.TrimSpace(c.Location.County), City: strings.TrimSpace(c.Location.City)}
						tg.ToneSets[i].T911Location = &loc
					} else {
						tg.ToneSets[i].T911Location = nil
					}
					changed = true
					applied++
					break
				}
			}
			if !changed {
				continue
			}
			toneSetsJson, err := SerializeToneSets(tg.ToneSets)
			if err != nil {
				return applied, err
			}
			if _, err := controller.Database.Sql.Exec(`UPDATE "talkgroups" SET "toneSets" = $1 WHERE "talkgroupId" = $2`, toneSetsJson, tg.Id); err != nil {
				return applied, err
			}
		}
	}
	return applied, nil
}

func (admin *Admin) t911Auth(w http.ResponseWriter, r *http.Request) bool {
	if !admin.ValidateToken(admin.GetAuthorization(r)) {
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

// T911AdminHandler reads (GET) or saves (PUT) the ThinLine 911 page.
func (admin *Admin) T911AdminHandler(w http.ResponseWriter, r *http.Request) {
	if !admin.t911Auth(w, r) {
		return
	}
	controller := admin.Controller
	switch r.Method {
	case http.MethodGet:
		go controller.pushT911Contact()
		writeAdminJSON(w, http.StatusOK, map[string]any{
			"connection": t911ConnectionJSON(controller.Options.T911Conn()),
			"toneSets":   controller.t911ToneSetRows(),
		})

	case http.MethodPut:
		var req struct {
			APIKey   *string             `json:"apiKey"`
			ToneSets []t911ToneSetChange `json:"toneSets"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
			return
		}
		if req.APIKey != nil {
			if _, err := controller.updateT911Conn(func(c *T911Connection) {
				c.APIKey = strings.TrimSpace(*req.APIKey)
				if c.URL == "" {
					c.URL = t911ToneAlertURL()
				}
				if c.APIKey != "" {
					c.RequestToken, c.RequestStatus, c.RequestName = "", "", ""
				}
			}); err != nil {
				writeAdminJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		applied, err := controller.applyT911ToneSetChanges(req.ToneSets)
		if err != nil {
			writeAdminJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if applied > 0 {
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("thinline911: saved %d tone set(s)", applied))
			t911BroadcastConfig(admin)
		}
		writeAdminJSON(w, http.StatusOK, map[string]any{
			"applied":    applied,
			"connection": t911ConnectionJSON(controller.Options.T911Conn()),
			"toneSets":   controller.t911ToneSetRows(),
		})

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// T911SyncHandler sends forwarded tone sets (or the listed ones) to ThinLine 911.
func (admin *Admin) T911SyncHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !admin.t911Auth(w, r) {
		return
	}
	var req struct {
		ToneSetIds []string `json:"toneSetIds"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	controller := admin.Controller
	conn := controller.Options.T911Conn()
	if conn.APIKey == "" {
		writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "Enter this server's ThinLine 911 API key first."})
		return
	}
	want := map[string]bool{}
	for _, id := range req.ToneSetIds {
		want[id] = true
	}
	var sets []t911SyncToneSet
	for _, row := range controller.t911ToneSetRows() {
		if (len(want) > 0 && want[row.ToneSetId]) || (len(want) == 0 && row.Forward) {
			sets = append(sets, t911SyncToneSet{ID: row.ToneSetId, Label: row.Label, Location: row.Location})
		}
	}
	if len(sets) == 0 {
		writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "No tone sets to sync. Turn on forwarding for at least one."})
		return
	}
	sets, missing := controller.prepareT911Sync(sets)
	if len(missing) > 0 {
		writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": t911MissingPlaceError(missing)})
		return
	}
	status, body, err := postT911ToneSetSync(t911ToneAlertURL(), conn.APIKey, sets)
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("sync-tone-sets: %v", err))
		writeAdminJSON(w, http.StatusBadGateway, map[string]string{"error": "Could not reach ThinLine 911: " + err.Error()})
		return
	}
	if status < 200 || status >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("ThinLine 911 returned %d", status)
		}
		if status == http.StatusUnauthorized {
			e.Error = "ThinLine 911 did not accept the API key."
		}
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("sync-tone-sets: ThinLine 911 returned %d", status))
		writeAdminJSON(w, http.StatusBadGateway, map[string]string{"error": e.Error})
		return
	}
	conn, err = controller.updateT911Conn(func(c *T911Connection) {
		c.LastSyncAt, c.LastSyncCount = time.Now().UnixMilli(), len(sets)
	})
	if err != nil {
		controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("thinline911: save last sync: %v", err))
	}
	controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("sync-tone-sets: pushed %d tone sets to ThinLine 911", len(sets)))
	writeAdminJSON(w, http.StatusOK, map[string]any{"synced": len(sets), "connection": t911ConnectionJSON(conn)})
}
