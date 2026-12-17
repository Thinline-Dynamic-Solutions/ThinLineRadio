// Copyright (C) 2026 Thinline Dynamic Solutions

package main

// A radio server with no ThinLine 911 key can ask for one. ThinLine 911
// issues the key only after staff approve the request, and this server
// picks it up on its own.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func t911RequestName(baseURL string) string {
	if u, err := url.Parse(strings.TrimSpace(baseURL)); err == nil && u.Host != "" {
		return u.Host
	}
	return "ThinLine Radio server"
}

func t911KeyRequestError(status int, body []byte) error {
	var out struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &out)
	if out.Error != "" {
		return fmt.Errorf("%s", out.Error)
	}
	if status == 0 {
		return fmt.Errorf("ThinLine 911 could not be reached")
	}
	return fmt.Errorf("ThinLine 911 returned %d", status)
}

// requestT911Key asks ThinLine 911 for a key and remembers the request until
// staff approve or deny it.
func (controller *Controller) requestT911Key() error {
	conn := controller.Options.T911Conn()
	if conn.APIKey != "" {
		return fmt.Errorf("this server already has a ThinLine 911 key")
	}
	baseURL := strings.TrimSpace(controller.Options.BaseUrl)
	if baseURL == "" {
		return fmt.Errorf("set this server's Base URL first, then request a key")
	}
	payload, _ := json.Marshal(map[string]string{"name": t911RequestName(baseURL), "baseUrl": baseURL})
	status, body, err := t911Call(t911Base(t911ToneAlertURL()), http.MethodPost, "/api/tlr/key-request", "", payload)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return t911KeyRequestError(status, body)
	}
	var out struct {
		Token  string `json:"token"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Token == "" {
		return fmt.Errorf("ThinLine 911 did not return a request")
	}
	_, err = controller.updateT911Conn(func(c *T911Connection) {
		c.RequestToken = out.Token
		c.RequestStatus = "pending"
		c.RequestName = out.Name
		if c.URL == "" {
			c.URL = t911ToneAlertURL()
		}
	})
	if err == nil {
		controller.Logs.LogEvent(LogLevelInfo, "thinline911: key requested, waiting for approval")
	}
	return err
}

// checkT911KeyRequest asks whether staff have approved the waiting request.
// An approved key is saved here, so nobody has to copy it.
func (controller *Controller) checkT911KeyRequest() error {
	conn := controller.Options.T911Conn()
	if conn.RequestStatus != "pending" || conn.RequestToken == "" {
		return nil
	}
	status, body, err := t911PollKeyRequest(conn.RequestToken)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return t911KeyRequestError(status, body)
	}
	var out struct {
		Status string `json:"status"`
		APIKey string `json:"apiKey"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return fmt.Errorf("ThinLine 911 sent an unreadable reply")
	}
	switch out.Status {
	case "approved":
		if strings.TrimSpace(out.APIKey) == "" {
			return fmt.Errorf("ThinLine 911 approved the request without a key")
		}
		_, err = controller.updateT911Conn(func(c *T911Connection) {
			c.APIKey = strings.TrimSpace(out.APIKey)
			c.RequestToken, c.RequestStatus, c.RequestName = "", "", ""
		})
		if err == nil {
			controller.Logs.LogEvent(LogLevelInfo, "thinline911: key request approved")
		}
		return err
	case "denied", "replaced", "gone":
		_, err = controller.updateT911Conn(func(c *T911Connection) {
			c.RequestToken = ""
			c.RequestStatus = "denied"
		})
		return err
	default:
		return nil
	}
}

func t911PollKeyRequest(token string) (int, []byte, error) {
	return t911CallHeader(t911Base(t911ToneAlertURL()), http.MethodGet, "/api/tlr/key-request", "", token, nil)
}

func (controller *Controller) watchT911KeyRequest() {
	for {
		if err := controller.checkT911KeyRequest(); err != nil {
			controller.Logs.LogEvent(LogLevelWarn, "thinline911: key request: "+err.Error())
		}
		time.Sleep(15 * time.Second)
	}
}

// T911KeyRequestHandler asks for a key (POST) or checks a waiting request (PUT).
func (admin *Admin) T911KeyRequestHandler(w http.ResponseWriter, r *http.Request) {
	if !admin.t911Auth(w, r) {
		return
	}
	var err error
	switch r.Method {
	case http.MethodPost:
		err = admin.Controller.requestT911Key()
	case http.MethodPut:
		err = admin.Controller.checkT911KeyRequest()
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if err != nil {
		writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeAdminJSON(w, http.StatusOK, map[string]any{"connection": t911ConnectionJSON(admin.Controller.Options.T911Conn())})
}
