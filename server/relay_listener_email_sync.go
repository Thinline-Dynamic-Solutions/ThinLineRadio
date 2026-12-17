// Copyright (C) 2025 Thinline Dynamic Solutions
//
// Listener directory on the relay: full replace on startup + periodic heal,
// and add/remove/profile deltas when users change.

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const relayListenerEmailPeriodicInterval = 6 * time.Hour

// RelayListenerRecord is one listener account pushed to the relay directory.
type RelayListenerRecord struct {
	Email              string `json:"email"`
	FirstName          string `json:"first_name"`
	LastName           string `json:"last_name"`
	SubscriptionStatus string `json:"subscription_status"`
}

func (controller *Controller) maybeBootstrapRelayListenerEmails() {
	if controller.Options.RelayServerAPIKey == "" {
		log.Printf("relay listener emails: skipping sync (relayServerAPIKey not configured)")
		return
	}
	// Always full-replace on startup so historical accounts and drifted deltas heal
	// after upgrade (the one-shot flag alone left many scanners incomplete).
	ok := controller.postRelayListenerEmailFullReplace()
	if !ok {
		for attempt := 1; attempt <= 5; attempt++ {
			time.Sleep(time.Duration(attempt) * 30 * time.Second)
			if controller.postRelayListenerEmailFullReplace() {
				ok = true
				break
			}
		}
	}
	if ok {
		if !controller.Options.RelayListenerEmailsInitialSyncDone {
			controller.Options.RelayListenerEmailsInitialSyncDone = true
			if err := controller.Options.Write(controller.Database); err != nil {
				log.Printf("relay listener emails: save initial-sync flag: %v", err)
			} else {
				controller.SyncConfigToFile()
			}
		}
		log.Printf("relay listener emails: startup full sync completed")
	} else {
		log.Printf("relay listener emails: startup full sync failed — periodic sync will keep trying")
	}
	go controller.relayListenerEmailPeriodicSyncLoop()
}

func (controller *Controller) relayListenerEmailPeriodicSyncLoop() {
	ticker := time.NewTicker(relayListenerEmailPeriodicInterval)
	defer ticker.Stop()
	for range ticker.C {
		if controller.Options.RelayServerAPIKey == "" {
			continue
		}
		if controller.postRelayListenerEmailFullReplace() {
			log.Printf("relay listener emails: periodic full sync completed")
		}
	}
}

func (controller *Controller) postRelayListenerEmailFullReplace() bool {
	listeners := controller.collectListenerRecordsForRelay()
	emails := make([]string, 0, len(listeners))
	for _, l := range listeners {
		emails = append(emails, l.Email)
	}
	log.Printf("relay listener emails: POST /api/scanner-listener-emails (%d listener(s))", len(listeners))
	payload, err := json.Marshal(map[string]any{
		"emails":    emails,    // legacy relays
		"listeners": listeners, // name + plan aware relays
	})
	if err != nil {
		log.Printf("relay listener emails: marshal: %v", err)
		return false
	}
	u := getRelayServerURL() + "/api/scanner-listener-emails"
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		log.Printf("relay listener emails: request: %v", err)
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(controller.Options.RelayServerAPIKey))
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("relay listener emails: post full list: %v", err)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		log.Printf("relay listener emails: relay returned %d: %s", resp.StatusCode, string(body))
		return false
	}
	return true
}

func (controller *Controller) postRelayListenerEmailDelta(upsert []RelayListenerRecord, remove []string) {
	if controller.Options.RelayServerAPIKey == "" {
		return
	}
	upsert = dedupeRelayListenerRecords(upsert)
	remove = dedupeNormEmails(remove)
	if len(upsert) == 0 && len(remove) == 0 {
		return
	}
	payload, err := json.Marshal(map[string]any{"add": upsert, "remove": remove})
	if err != nil {
		log.Printf("relay listener emails delta: marshal: %v", err)
		return
	}
	u := getRelayServerURL() + "/api/scanner-listener-emails/delta"
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		log.Printf("relay listener emails delta: request: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(controller.Options.RelayServerAPIKey))
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("relay listener emails delta: post: %v", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		log.Printf("relay listener emails delta: relay returned %d: %s", resp.StatusCode, string(body))
	}
}

func (controller *Controller) relayListenerFromUser(user *User) RelayListenerRecord {
	if user == nil {
		return RelayListenerRecord{}
	}
	return RelayListenerRecord{
		Email:              NormalizeEmail(user.Email),
		FirstName:          strings.TrimSpace(user.FirstName),
		LastName:           strings.TrimSpace(user.LastName),
		SubscriptionStatus: strings.TrimSpace(user.SubscriptionStatus),
	}
}

func (controller *Controller) relayListenerUserUpserted(user *User) {
	rec := controller.relayListenerFromUser(user)
	if rec.Email == "" || ValidateEmail(rec.Email) != nil {
		return
	}
	controller.postRelayListenerEmailDelta([]RelayListenerRecord{rec}, nil)
}

func (controller *Controller) relayListenerUserRemoved(email string) {
	controller.postRelayListenerEmailDelta(nil, []string{email})
}

func (controller *Controller) relayListenerUserEmailChanged(oldEmail string, user *User) {
	var remove []string
	if old := NormalizeEmail(oldEmail); old != "" {
		remove = append(remove, old)
	}
	rec := controller.relayListenerFromUser(user)
	var upsert []RelayListenerRecord
	if rec.Email != "" && ValidateEmail(rec.Email) == nil {
		upsert = append(upsert, rec)
	}
	controller.postRelayListenerEmailDelta(upsert, remove)
}

func dedupeNormEmails(in []string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, e := range in {
		n := strings.TrimSpace(strings.ToLower(e))
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

func dedupeRelayListenerRecords(in []RelayListenerRecord) []RelayListenerRecord {
	seen := make(map[string]struct{})
	var out []RelayListenerRecord
	for _, r := range in {
		n := strings.TrimSpace(strings.ToLower(r.Email))
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		r.Email = n
		r.FirstName = strings.TrimSpace(r.FirstName)
		r.LastName = strings.TrimSpace(r.LastName)
		r.SubscriptionStatus = strings.TrimSpace(r.SubscriptionStatus)
		out = append(out, r)
	}
	return out
}

func (controller *Controller) collectListenerRecordsForRelay() []RelayListenerRecord {
	seen := make(map[string]struct{})
	var out []RelayListenerRecord
	for _, u := range controller.Users.GetAllUsers() {
		rec := controller.relayListenerFromUser(u)
		if rec.Email == "" {
			continue
		}
		if err := ValidateEmail(rec.Email); err != nil {
			continue
		}
		if _, ok := seen[rec.Email]; ok {
			continue
		}
		seen[rec.Email] = struct{}{}
		out = append(out, rec)
	}
	return out
}
