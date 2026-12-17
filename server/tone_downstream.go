// Copyright (C) 2025 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT EVEN THE IMPLIED WARRANTY OF MERCHANTABILITY or FITNESS
// FOR A PARTICULAR PURPOSE.  See the GNU General Public License for
// more details.
//
// You should have received a copy of the GNU General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// toneDownstreamAttempts / toneDownstreamBackoff bound how hard we retry a
	// failed tone alert. The delay is linear (2s, 4s, ... 14s), about a minute
	// in all, so a receiver restarting for an update or recovering from a
	// database failover still gets the page.
	toneDownstreamAttempts = 8
	toneDownstreamBackoff  = 2 * time.Second
)

// toneDownstreamBackups are ThinLine 911's direct server addresses. They skip
// Cloudflare, so alerts addressed to thinline911.com still get through when
// Cloudflare is down.
var toneDownstreamBackups = []string{"api1.thinline911.net", "api2.thinline911.net", "api3.thinline911.net"}

// toneDownstreamTargets is destination followed by the same path on each
// backup address when destination is ThinLine 911's public site.
func toneDownstreamTargets(destination string) []string {
	targets := []string{destination}
	u, err := url.Parse(destination)
	if err != nil {
		return targets
	}
	if h := strings.ToLower(u.Hostname()); h != "thinline911.com" && h != "www.thinline911.com" {
		return targets
	}
	for _, host := range toneDownstreamBackups {
		b := *u
		b.Scheme, b.Host = "https", host
		targets = append(targets, b.String())
	}
	return targets
}

// ToneAlertMetadata is the JSON payload sent in the "metadata" form field
// alongside the audio file when forwarding a tone alert downstream.
type ToneAlertMetadata struct {
	CallId         uint64 `json:"callId"`
	System         uint   `json:"system"`
	SystemLabel    string `json:"systemLabel"`
	Talkgroup      uint   `json:"talkgroup"`
	TalkgroupLabel string `json:"talkgroupLabel"`
	Timestamp      int64  `json:"timestamp"` // Unix milliseconds
	ToneSetId      string `json:"toneSetId"`
	ToneSetLabel   string `json:"toneSetLabel"`
	Transcript     string `json:"transcript"`
}

// sendToneAlertDownstream forwards a tone alert to an external ThinLine 911 server.
// It sends a multipart/form-data POST containing the audio file and a JSON metadata blob.
// The API key is sent in the X-API-Key request header.
//
// destination — the full URL of the receiving endpoint (e.g. https://example.com/api/tone-alert)
// apiKey      — secret sent in X-API-Key header for authentication
// call        — the triggering call (supplies audio, system/talkgroup info, transcript)
// toneSet     — the matched tone set
func sendToneAlertDownstream(controller *Controller, destination string, apiKey string, call *Call, toneSet *ToneSet) error {
	if destination == "" {
		return fmt.Errorf("tone_downstream: destination URL is empty")
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	// ── audio file ──────────────────────────────────────────────────────────
	if len(call.Audio) > 0 {
		filename := call.AudioFilename
		if filename == "" {
			filename = "audio.m4a"
		}
		w, err := mw.CreateFormFile("audio", filename)
		if err != nil {
			return fmt.Errorf("tone_downstream: create audio field: %w", err)
		}
		if _, err = w.Write(call.Audio); err != nil {
			return fmt.Errorf("tone_downstream: write audio: %w", err)
		}

		// audio name / type helpers for receivers that prefer separate fields
		if w2, err := mw.CreateFormField("audioName"); err == nil {
			_, _ = w2.Write([]byte(filename))
		}
		if w2, err := mw.CreateFormField("audioType"); err == nil {
			mime := call.AudioMime
			if mime == "" {
				mime = "audio/mp4"
			}
			_, _ = w2.Write([]byte(mime))
		}
	}

	// ── JSON metadata ────────────────────────────────────────────────────────
	systemRef := uint(0)
	systemLabel := ""
	if call.System != nil {
		systemRef = call.System.SystemRef
		systemLabel = call.System.Label
	}

	talkgroupRef := uint(0)
	talkgroupLabel := ""
	if call.Talkgroup != nil {
		talkgroupRef = call.Talkgroup.TalkgroupRef
		talkgroupLabel = call.Talkgroup.Label
	}

	meta := ToneAlertMetadata{
		CallId:         call.Id,
		System:         systemRef,
		SystemLabel:    systemLabel,
		Talkgroup:      talkgroupRef,
		TalkgroupLabel: talkgroupLabel,
		Timestamp:      call.Timestamp.UnixMilli(),
		ToneSetId:      toneSet.Id,
		ToneSetLabel:   toneSet.Label,
		Transcript:     call.Transcript,
	}

	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("tone_downstream: marshal metadata: %w", err)
	}

	if w, err := mw.CreateFormField("metadata"); err == nil {
		if _, err = w.Write(metaBytes); err != nil {
			return fmt.Errorf("tone_downstream: write metadata: %w", err)
		}
	} else {
		return fmt.Errorf("tone_downstream: create metadata field: %w", err)
	}

	if err := mw.Close(); err != nil {
		return fmt.Errorf("tone_downstream: close multipart writer: %w", err)
	}

	// ── HTTP POST ────────────────────────────────────────────────────────────
	// A tone alert is a page: there is no second chance to deliver it, so a
	// network blip or a 5xx from the receiver is retried rather than dropped.
	// 4xx responses are not retried — those are our fault and will not improve.
	// Each attempt tries the destination, then its backup addresses.
	body := buf.Bytes()
	contentType := mw.FormDataContentType()
	client := &http.Client{Timeout: 15 * time.Second}
	targets := toneDownstreamTargets(destination)

	var lastErr error
	for attempt := 1; attempt <= toneDownstreamAttempts; attempt++ {
		if attempt > 1 {
			time.Sleep(toneDownstreamBackoff * time.Duration(attempt-1))
		}

		for i, target := range targets {
			req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(body))
			if err != nil {
				return fmt.Errorf("tone_downstream: build request: %w", err)
			}
			req.Header.Set("Content-Type", contentType)
			if apiKey != "" {
				req.Header.Set("X-API-Key", apiKey)
			}

			resp, err := client.Do(req)
			if err != nil {
				lastErr = fmt.Errorf("tone_downstream: POST to %s: %w", target, err)
				continue
			}
			status := resp.StatusCode
			resp.Body.Close()

			if status >= 200 && status < 300 {
				if (attempt > 1 || i > 0) && controller != nil {
					controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf(
						"tone_downstream: %s succeeded on attempt %d/%d", target, attempt, toneDownstreamAttempts))
				}
				return nil
			}

			lastErr = fmt.Errorf("tone_downstream: server %s returned status %s", target, resp.Status)
			if status < 500 && status != http.StatusTooManyRequests {
				return lastErr
			}
		}
	}

	return fmt.Errorf("%w (gave up after %d attempts)", lastErr, toneDownstreamAttempts)
}

// syncToneSetsToDownstreams collects every tone set that has a downstream URL
// configured (per-tone-set or per-talkgroup channel) and pushes the full list
// to each unique ThinLine 911 server via POST /api/sync-tone-sets.
// Called once on startup after all system/talkgroup data is loaded.
func syncToneSetsToDownstreams(controller *Controller) {
	// Map: baseURL → { apiKey, []t911SyncToneSet }. Tone sets without a
	// ThinLine 911 location are left out.
	type toneSetEntry = t911SyncToneSet
	type destInfo struct {
		apiKey   string
		toneSets []toneSetEntry
	}
	dests := map[string]*destInfo{}

	for _, sys := range controller.Systems.List {
		for _, tg := range sys.Talkgroups.List {
			// Per-tone-set downstreams
			for _, ts := range tg.ToneSets {
				if ts.DownstreamEnabled && ts.DownstreamURL != "" && ts.T911Location.complete() {
					base := strings.TrimSuffix(ts.DownstreamURL, "/api/tone-alert")
					base = strings.TrimRight(base, "/")
					if _, ok := dests[base]; !ok {
						dests[base] = &destInfo{apiKey: ts.DownstreamAPIKey}
					}
					dests[base].toneSets = append(dests[base].toneSets, toneSetEntry{
						ID:       ts.Id,
						Label:    ts.Label,
						Location: ts.T911Location,
					})
				}
			}
			// Per-channel (talkgroup-level) downstream
			if tg.ToneDownstreamEnabled && tg.ToneDownstreamURL != "" {
				base := strings.TrimSuffix(tg.ToneDownstreamURL, "/api/tone-alert")
				base = strings.TrimRight(base, "/")
				if _, ok := dests[base]; !ok {
					dests[base] = &destInfo{apiKey: tg.ToneDownstreamAPIKey}
				}
				for _, ts := range tg.ToneSets {
					if !ts.T911Location.complete() {
						continue
					}
					dests[base].toneSets = append(dests[base].toneSets, toneSetEntry{
						ID:       ts.Id,
						Label:    ts.Label,
						Location: ts.T911Location,
					})
				}
			}
		}
	}

	for base, info := range dests {
		endpoint := base + "/api/sync-tone-sets"
		payload, err := json.Marshal(map[string]any{"toneSets": info.toneSets})
		if err != nil {
			controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("sync-tone-sets: marshal: %v", err))
			continue
		}
		client := &http.Client{Timeout: 10 * time.Second}
		for _, target := range toneDownstreamTargets(endpoint) {
			req, err := http.NewRequest(http.MethodPost, target, bytes.NewReader(payload))
			if err != nil {
				controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("sync-tone-sets: build request to %s: %v", target, err))
				break
			}
			req.Header.Set("Content-Type", "application/json")
			if info.apiKey != "" {
				req.Header.Set("X-API-Key", info.apiKey)
			}
			resp, err := client.Do(req)
			if err != nil {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("sync-tone-sets: POST to %s: %v", target, err))
				continue
			}
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("sync-tone-sets: pushed %d tone sets to %s", len(info.toneSets), target))
				break
			}
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("sync-tone-sets: %s returned %s", target, resp.Status))
			if resp.StatusCode < 500 {
				break
			}
		}
	}
}

// dispatchToneDownstreams checks per-tone-set and per-channel downstream config
// and fires any enabled downstream in a goroutine per destination.
// Destinations are deduplicated by URL so the same server never receives
// the same alert twice even if both per-tone-set and per-channel are configured
// to point at the same URL.
func dispatchToneDownstreams(controller *Controller, call *Call, toneSet *ToneSet) {
	type dest struct {
		url    string
		apiKey string
		source string // for logging
	}

	seen := map[string]bool{}
	var dests []dest

	// 0. ThinLine 911, once this server has its API key. Older per-tone-set or
	// channel settings pointing at the same URL are skipped below so its key wins.
	if conn := controller.Options.T911Conn(); toneSet.DownstreamEnabled && conn.APIKey != "" {
		u := t911ToneAlertURL()
		seen[u] = true
		dests = append(dests, dest{url: u, apiKey: conn.APIKey, source: "thinline911"})
	}
	isSeen := func(u string) bool {
		for s := range seen {
			if sameToneAlertURL(s, u) {
				return true
			}
		}
		return false
	}

	// 1. Per-tone-set downstream
	if toneSet.DownstreamEnabled && toneSet.DownstreamURL != "" {
		if !isSeen(toneSet.DownstreamURL) {
			seen[toneSet.DownstreamURL] = true
			dests = append(dests, dest{
				url:    toneSet.DownstreamURL,
				apiKey: toneSet.DownstreamAPIKey,
				source: "tone-set",
			})
		}
	}

	// 2. Per-channel downstream — only if this tone set has forwarding enabled
	if call.Talkgroup != nil && call.Talkgroup.ToneDownstreamEnabled &&
		call.Talkgroup.ToneDownstreamURL != "" && toneSet.DownstreamEnabled {
		if !isSeen(call.Talkgroup.ToneDownstreamURL) {
			seen[call.Talkgroup.ToneDownstreamURL] = true
			dests = append(dests, dest{
				url:    call.Talkgroup.ToneDownstreamURL,
				apiKey: call.Talkgroup.ToneDownstreamAPIKey,
				source: "channel",
			})
		}
	}

	for _, d := range dests {
		d := d // capture for goroutine
		go func() {
			logPrefix := fmt.Sprintf("tone_downstream[%s]: call=%d toneSet=%q", d.source, call.Id, toneSet.Label)
			if err := sendToneAlertDownstream(controller, d.url, d.apiKey, call, toneSet); err != nil {
				controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("%s → %s ERROR: %v", logPrefix, d.url, err))
			} else {
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("%s → %s OK", logPrefix, d.url))
			}
		}()
	}
}
