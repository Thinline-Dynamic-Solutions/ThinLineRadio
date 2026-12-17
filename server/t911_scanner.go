// Copyright (C) 2025 Thinline Dynamic Solutions
//
// Scanner links for ThinLine 911: a listen link set to "ThinLine 911 app only"
// is sent, with its app key, straight to an agency's Scanner tab in ThinLine
// 911 using this server's API key. TLR remembers where each link went so a new
// app key is sent again and a deleted link is taken off ThinLine 911.

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type T911ScannerSend struct {
	LinkId     uint64 `json:"linkId"`
	AgencyId   int64  `json:"agencyId"`
	AgencyName string `json:"agencyName"`
	LinkURL    string `json:"linkUrl"`
	SentAt     int64  `json:"sentAt"`
	// Status is pending until ThinLine 911 staff approve a new agency.
	// Empty means the link is already on that agency.
	Status string `json:"status,omitempty"`
}

var t911ConnMu sync.Mutex

// updateT911Conn changes and saves the ThinLine 911 connection.
func (controller *Controller) updateT911Conn(fn func(*T911Connection)) (T911Connection, error) {
	t911ConnMu.Lock()
	defer t911ConnMu.Unlock()
	c := controller.Options.T911Conn()
	fn(&c)
	return c, controller.Options.saveT911Conn(controller.Database, c)
}

// t911ReplyError is the message for a failed ThinLine 911 call, or "" when it worked.
func t911ReplyError(status int, body []byte, err error) string {
	if err != nil {
		return "Could not reach ThinLine 911: " + err.Error()
	}
	if status >= 200 && status < 300 {
		return ""
	}
	if status == http.StatusUnauthorized {
		return "ThinLine 911 did not accept this server's API key."
	}
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return fmt.Sprintf("ThinLine 911 returned %d", status)
}

func t911Scanner(method, query, apiKey string, body any) (string, error) {
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	status, reply, err := t911Call(t911Base(t911ToneAlertURL()), method, "/api/tlr/scanner"+query, apiKey, payload)
	if msg := t911ReplyError(status, reply, err); msg != "" {
		return "", errors.New(msg)
	}
	var out struct {
		Status string `json:"status"`
	}
	_ = json.Unmarshal(reply, &out)
	if out.Status == "" {
		out.Status = "approved"
	}
	return out.Status, nil
}

func (controller *Controller) t911OwnerContact() (map[string]string, error) {
	branding := strings.TrimSpace(controller.Options.Branding)
	email := strings.TrimSpace(controller.Options.Email)
	base := strings.TrimRight(strings.TrimSpace(controller.Options.BaseUrl), "/")
	if branding == "" {
		return nil, errors.New("Set this scanner's name under Options, Branding, then send again.")
	}
	if !strings.Contains(email, "@") {
		return nil, errors.New("Set a support email under Options, Branding, then send again.")
	}
	if base == "" {
		return nil, errors.New("Set this server's public address (Options → Base URL) first.")
	}
	return map[string]string{"branding": branding, "email": email, "baseUrl": base}, nil
}

func sendT911Scanner(apiKey string, agencyID int64, linkURL, appKey string, contact map[string]string) (string, error) {
	body := map[string]any{"agencyId": agencyID, "link": linkURL, "appKey": appKey}
	for k, v := range contact {
		body[k] = v
	}
	return t911Scanner(http.MethodPut, "", apiKey, body)
}

func (controller *Controller) pushT911Contact() {
	conn := controller.Options.T911Conn()
	contact, err := controller.t911OwnerContact()
	if conn.APIKey == "" || err != nil {
		return
	}
	payload, _ := json.Marshal(contact)
	_, _, _ = t911Call(t911Base(t911ToneAlertURL()), http.MethodPut, "/api/tlr/contact", conn.APIKey, payload)
}

func removeT911Scanner(apiKey string, agencyID int64) error {
	_, err := t911Scanner(http.MethodDelete, "?agencyId="+strconv.FormatInt(agencyID, 10), apiKey, nil)
	return err
}

// refreshT911ScannerSends updates local send status from ThinLine 911.
// Denied requests are dropped. Approved ones stay, marked as sent.
func (controller *Controller) refreshT911ScannerSends() (T911Connection, error) {
	conn := controller.Options.T911Conn()
	if conn.APIKey == "" || len(conn.Scanner) == 0 {
		return conn, nil
	}
	status, body, err := t911Call(t911Base(t911ToneAlertURL()), http.MethodGet, "/api/tlr/scanner", conn.APIKey, nil)
	if msg := t911ReplyError(status, body, err); msg != "" {
		return conn, errors.New(msg)
	}
	var out struct {
		Requests []struct {
			AgencyID int64  `json:"agencyId"`
			Status   string `json:"status"`
		} `json:"requests"`
	}
	if json.Unmarshal(body, &out) != nil {
		return conn, errors.New("ThinLine 911 returned an unexpected scanner status")
	}
	latest := map[int64]string{}
	for _, req := range out.Requests {
		latest[req.AgencyID] = req.Status
	}
	return controller.updateT911Conn(func(c *T911Connection) {
		var kept []T911ScannerSend
		for _, s := range c.Scanner {
			switch latest[s.AgencyId] {
			case "denied", "cancelled":
				continue
			case "pending":
				s.Status = "pending"
			case "approved":
				s.Status = ""
			}
			kept = append(kept, s)
		}
		c.Scanner = kept
	})
}

// t911ListenLinkURL is the address ThinLine 911 opens for link.
func (controller *Controller) t911ListenLinkURL(link *ListenLink, origin string) string {
	base := strings.TrimRight(strings.TrimSpace(controller.Options.BaseUrl), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(origin), "/")
	}
	return base + "/l/" + link.Token
}

// T911AgenciesHandler lists ThinLine 911 agencies a scanner link can go to
// (GET /api/admin/t911/agencies).
func (admin *Admin) T911AgenciesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !admin.t911Auth(w, r) {
		return
	}
	conn := admin.Controller.Options.T911Conn()
	if conn.APIKey == "" {
		writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "Enter this server's ThinLine 911 API key first."})
		return
	}
	status, body, err := t911Call(t911Base(t911ToneAlertURL()), http.MethodGet, "/api/tlr/agencies", conn.APIKey, nil)
	if msg := t911ReplyError(status, body, err); msg != "" {
		writeAdminJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

// T911ScannerHandler sends a ThinLine 911 app only link to an agency
// (POST {linkId, agencyId, agencyName, origin}) or takes it off
// (DELETE ?agencyId=).
func (admin *Admin) T911ScannerHandler(w http.ResponseWriter, r *http.Request) {
	if !admin.t911Auth(w, r) {
		return
	}
	controller := admin.Controller
	conn := controller.Options.T911Conn()
	if conn.APIKey == "" {
		writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "Enter this server's ThinLine 911 API key first."})
		return
	}
	switch r.Method {
	case http.MethodGet:
		conn, err := controller.refreshT911ScannerSends()
		if err != nil {
			writeAdminJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeAdminJSON(w, http.StatusOK, map[string]any{"connection": t911ConnectionJSON(conn)})

	case http.MethodPost:
		var req struct {
			LinkId     uint64 `json:"linkId"`
			AgencyId   int64  `json:"agencyId"`
			AgencyName string `json:"agencyName"`
			Origin     string `json:"origin"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil || req.AgencyId <= 0 {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "Pick an agency."})
			return
		}
		link := controller.ListenLinks.Get(req.LinkId)
		if link == nil {
			writeAdminJSON(w, http.StatusNotFound, map[string]string{"error": "That scanner link no longer exists."})
			return
		}
		if !link.AppOnly || link.AppKey == "" {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "Only links set to ThinLine 911 app only can be sent."})
			return
		}
		linkURL := controller.t911ListenLinkURL(link, req.Origin)
		if !strings.HasPrefix(linkURL, "http") {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "Set this server's public address (Options → Base URL) first."})
			return
		}
		contact, err := controller.t911OwnerContact()
		if err != nil {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		sendStatus, err := sendT911Scanner(conn.APIKey, req.AgencyId, linkURL, link.AppKey, contact)
		if err != nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("thinline911: send scanner link %q to agency %d: %v", link.Name, req.AgencyId, err))
			writeAdminJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		if sendStatus != "pending" {
			sendStatus = ""
		}
		conn, err := controller.updateT911Conn(func(c *T911Connection) {
			var kept []T911ScannerSend
			for _, s := range c.Scanner {
				if s.AgencyId != req.AgencyId {
					kept = append(kept, s)
				}
			}
			c.Scanner = append(kept, T911ScannerSend{LinkId: link.Id, AgencyId: req.AgencyId,
				AgencyName: strings.TrimSpace(req.AgencyName), LinkURL: linkURL, SentAt: time.Now().UnixMilli(), Status: sendStatus})
		})
		if err != nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("thinline911: save scanner links: %v", err))
		}
		controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("thinline911: sent scanner link %q to %s", link.Name, req.AgencyName))
		writeAdminJSON(w, http.StatusOK, map[string]any{"connection": t911ConnectionJSON(conn)})

	case http.MethodDelete:
		agencyID, _ := strconv.ParseInt(r.URL.Query().Get("agencyId"), 10, 64)
		if agencyID <= 0 {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "Pick an agency."})
			return
		}
		if err := removeT911Scanner(conn.APIKey, agencyID); err != nil {
			writeAdminJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		conn, err := controller.updateT911Conn(func(c *T911Connection) {
			var kept []T911ScannerSend
			for _, s := range c.Scanner {
				if s.AgencyId != agencyID {
					kept = append(kept, s)
				}
			}
			c.Scanner = kept
		})
		if err != nil {
			controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("thinline911: save scanner links: %v", err))
		}
		writeAdminJSON(w, http.StatusOK, map[string]any{"connection": t911ConnectionJSON(conn)})

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// t911ListenLinkChanged sends link again to every agency that has it, so a
// new app key reaches ThinLine 911. A deleted link (nil) is taken off them.
func (controller *Controller) t911ListenLinkChanged(id uint64, link *ListenLink) {
	conn := controller.Options.T911Conn()
	var sends []T911ScannerSend
	for _, s := range conn.Scanner {
		if s.LinkId == id {
			sends = append(sends, s)
		}
	}
	if len(sends) == 0 || conn.APIKey == "" {
		return
	}
	if link == nil {
		_, _ = controller.updateT911Conn(func(c *T911Connection) {
			var kept []T911ScannerSend
			for _, s := range c.Scanner {
				if s.LinkId != id {
					kept = append(kept, s)
				}
			}
			c.Scanner = kept
		})
	}
	appKey := ""
	if link != nil {
		if !link.AppOnly || link.AppKey == "" {
			return
		}
		appKey = link.AppKey
	}
	go func() {
		for _, s := range sends {
			var err error
			if link == nil {
				err = removeT911Scanner(conn.APIKey, s.AgencyId)
			} else {
				contact, contactErr := controller.t911OwnerContact()
				if contactErr != nil {
					err = contactErr
				} else {
					_, err = sendT911Scanner(conn.APIKey, s.AgencyId, s.LinkURL, appKey, contact)
				}
			}
			if err != nil {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("thinline911: update scanner link for %s: %v", s.AgencyName, err))
			} else {
				controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("thinline911: updated scanner link for %s", s.AgencyName))
			}
		}
	}()
}
