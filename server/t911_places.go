// Copyright (C) 2025 Thinline Dynamic Solutions
//
// ThinLine 911 files every tone set under a state, county and optional city
// from its own place list. TLR keeps that place on each tone set, loads the
// list from the ThinLine 911 server so the names match, and won't sync a tone
// set to ThinLine 911 until it has a state and county.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

type T911Place struct {
	State  string `json:"state"`
	County string `json:"county"`
	City   string `json:"city,omitempty"`
}

func (p *T911Place) complete() bool {
	return p != nil && strings.TrimSpace(p.State) != "" && strings.TrimSpace(p.County) != ""
}

type t911SyncToneSet struct {
	ID       string     `json:"id"`
	Label    string     `json:"label"`
	Location *T911Place `json:"location,omitempty"`
}

// t911Base turns a tone-alert URL into the ThinLine 911 server's base URL.
func t911Base(destination string) string {
	base := strings.TrimSuffix(strings.TrimSpace(destination), "/api/tone-alert")
	return strings.TrimRight(base, "/")
}

// t911SavedPlace is the saved location of the tone set with this id, if any.
func (controller *Controller) t911SavedPlace(id string) *T911Place {
	if id == "" {
		return nil
	}
	for _, sys := range controller.Systems.List {
		for _, tg := range sys.Talkgroups.List {
			if tg == nil {
				continue
			}
			for i := range tg.ToneSets {
				if tg.ToneSets[i].Id == id {
					return tg.ToneSets[i].T911Location
				}
			}
		}
	}
	return nil
}

// prepareT911Sync drops unnamed tone sets, fills a missing location from the
// saved tone set, and returns the names of any still without one.
func (controller *Controller) prepareT911Sync(sets []t911SyncToneSet) ([]t911SyncToneSet, []string) {
	out := make([]t911SyncToneSet, 0, len(sets))
	var missing []string
	for _, ts := range sets {
		ts.Label = strings.TrimSpace(ts.Label)
		if ts.Label == "" {
			continue
		}
		if !ts.Location.complete() {
			ts.Location = controller.t911SavedPlace(ts.ID)
		}
		if !ts.Location.complete() {
			missing = append(missing, ts.Label)
			continue
		}
		out = append(out, ts)
	}
	return out, missing
}

func t911MissingPlaceError(missing []string) string {
	return "Pick a ThinLine 911 location (state and county) for: " + strings.Join(missing, ", ")
}

// t911Call sends a request to the ThinLine 911 server at base. When base is
// thinline911.com it falls back to the backup addresses if the main one can't
// be reached or answers with a server error.
func t911Call(base, method, path, apiKey string, body []byte) (int, []byte, error) {
	return t911CallHeader(base, method, path, apiKey, "", body)
}

// t911CallHeader is t911Call, plus the request token a waiting key request uses.
func t911CallHeader(base, method, path, apiKey, requestToken string, body []byte) (int, []byte, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	var lastErr error
	for _, target := range toneDownstreamTargets(strings.TrimRight(base, "/") + path) {
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, target, rd)
		if err != nil {
			return 0, nil, err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if apiKey != "" {
			req.Header.Set("X-API-Key", apiKey)
		}
		if requestToken != "" {
			req.Header.Set("X-Request-Token", requestToken)
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("%s returned %s", req.URL.Host, resp.Status)
			continue
		}
		return resp.StatusCode, data, nil
	}
	return 0, nil, lastErr
}

// postT911ToneSetSync sends the tone set list to ThinLine 911's /api/sync-tone-sets.
func postT911ToneSetSync(destination, apiKey string, sets []t911SyncToneSet) (int, []byte, error) {
	payload, err := json.Marshal(map[string]any{"toneSets": sets})
	if err != nil {
		return 0, nil, err
	}
	return t911Call(t911Base(destination), http.MethodPost, "/api/sync-tone-sets", apiKey, payload)
}

var t911PlacesCache = struct {
	sync.Mutex
	byBase map[string]t911PlacesEntry
}{byBase: map[string]t911PlacesEntry{}}

type t911PlacesEntry struct {
	body []byte
	at   time.Time
}

// T911PlacesHandler returns the ThinLine 911 server's place list
// (GET /api/admin/t911-places).
func (admin *Admin) T911PlacesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !admin.ValidateToken(admin.GetAuthorization(r)) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	base := t911Base(t911ToneAlertURL())

	t911PlacesCache.Lock()
	cached, ok := t911PlacesCache.byBase[base]
	t911PlacesCache.Unlock()
	if !ok || time.Since(cached.at) > 12*time.Hour {
		body, err := fetchT911Places(base)
		if err != nil {
			if !ok {
				http.Error(w, fmt.Sprintf(`{"error":%q}`, "Could not load ThinLine 911 locations: "+err.Error()), http.StatusBadGateway)
				return
			}
		} else {
			cached = t911PlacesEntry{body: body, at: time.Now()}
			t911PlacesCache.Lock()
			t911PlacesCache.byBase[base] = cached
			t911PlacesCache.Unlock()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(cached.body)
}

func fetchT911Places(base string) ([]byte, error) {
	status, body, err := t911Call(base, http.MethodGet, "/geo/us-places.json", "", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("server returned %d", status)
	}
	var check []struct {
		Code     string   `json:"c"`
		Counties []string `json:"co"`
	}
	if json.Unmarshal(body, &check) != nil || len(check) == 0 {
		return nil, fmt.Errorf("unexpected place list")
	}
	return body, nil
}
