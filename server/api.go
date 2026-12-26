// Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
// Modified by Thinline Dynamic Solutions
//lint:file-ignore SA5009 Template strings contain literal percent signs used in CSS.
//lint:file-ignore SA5009 Template strings contain literal percent signs used in CSS/HTML.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>

package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/stripe/stripe-go/v76"
	billingportalsession "github.com/stripe/stripe-go/v76/billingportal/session"
	checkoutsession "github.com/stripe/stripe-go/v76/checkout/session"
	"github.com/stripe/stripe-go/v76/customer"
	"github.com/stripe/stripe-go/v76/subscription"
	subscriptionitem "github.com/stripe/stripe-go/v76/subscriptionitem"
	"github.com/stripe/stripe-go/v76/webhook"
)

// Temporary storage for signup verification codes
type signupVerificationCache struct {
	mu     sync.RWMutex
	codes  map[string]string // email -> code
	expiry map[string]int64  // email -> unix timestamp
}

var signupVerifications = &signupVerificationCache{
	codes:  make(map[string]string),
	expiry: make(map[string]int64),
}

func (c *signupVerificationCache) Set(email, code string, expiryTime int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.codes[email] = code
	c.expiry[email] = expiryTime
}

func (c *signupVerificationCache) Get(email string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	code, exists := c.codes[email]
	if !exists {
		return "", false
	}

	// Check if expired
	if expiry, ok := c.expiry[email]; ok && time.Now().Unix() > expiry {
		return "", false
	}

	return code, true
}

func (c *signupVerificationCache) Delete(email string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.codes, email)
	delete(c.expiry, email)
}

type Api struct {
	Controller *Controller
}

func NewApi(controller *Controller) *Api {
	return &Api{Controller: controller}
}

// TimeHandler returns the server's current UTC time as a nanosecond Unix timestamp.
// It is intentionally minimal — no DB access, no auth — so it stays accurate under load.
// Used by the tlr-time-sync client to synchronise SDR-Trunk machine clocks with the server.
func (api *Api) TimeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"unix_ns":%d}`, time.Now().UnixNano())
}

// ReadyHandler reports whether the server finished loading configuration.
// No auth, no DB — used by the web client before opening a websocket after restart.
func (api *Api) ReadyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "close")

	ready := api.Controller != nil && api.Controller.IsStartupReady()
	if r.Method == http.MethodHead {
		if ready {
			w.WriteHeader(http.StatusOK)
		} else {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}

	if ready {
		w.WriteHeader(http.StatusOK)
		var link *ListenLink
		if token := r.URL.Query().Get("link"); token != "" {
			link = api.Controller.ListenLinks.Lookup(token, r.URL.Query().Get("pass"))
		}
		freeListening := api.Controller.anonymousAllowed(link)
		upgradeAvailable := freeListening && api.Controller.UserGroups != nil &&
			api.Controller.UserGroups.HasPublicPaidRegistrationTier()
		body := map[string]any{
			"ready":            true,
			"freeListening":    freeListening,
			"upgradeAvailable": upgradeAvailable,
		}
		if link != nil {
			body["listenLink"] = map[string]any{"name": link.Name}
		} else if r.URL.Query().Get("link") != "" {
			body["listenLinkInvalid"] = true
		}
		_ = json.NewEncoder(w).Encode(body)
		return
	}
	w.Header().Set("Retry-After", "1")
	w.WriteHeader(http.StatusServiceUnavailable)
	fmt.Fprint(w, `{"ready":false}`)
}

// isMobileAppRequest checks if the request is from a mobile app by examining the User-Agent header
func (api *Api) isMobileAppRequest(r *http.Request) bool {
	userAgent := r.Header.Get("User-Agent")
	if userAgent == "" {
		return false
	}

	// Check for common mobile app identifiers
	// Flutter/Dart HTTP client typically includes "Dart" in User-Agent
	// Also check for common mobile app patterns
	mobilePatterns := []string{
		"Dart/",     // Flutter/Dart HTTP client
		"Flutter",   // Flutter apps
		"ThinLine",  // Your app name
		"Thinline",  // Your app name (case variant)
		"ohiorsn",   // Your app identifier
		"Android",   // Android apps (though browsers also have this)
		"CFNetwork", // iOS networking library
	}

	userAgentLower := strings.ToLower(userAgent)
	for _, pattern := range mobilePatterns {
		if strings.Contains(userAgentLower, strings.ToLower(pattern)) {
			return true
		}
	}

	return false
}

// verifyTurnstile verifies a Cloudflare Turnstile token using the scanner server's configured keys.
// Mobile apps are exempt from Turnstile verification.
// expectedAction, when non-empty, must match the action returned by siteverify (issue #259).
func (api *Api) verifyTurnstile(token, clientIP string, r *http.Request, expectedAction string) (bool, error) {
	if !api.Controller.Options.TurnstileEnabled {
		return true, nil // Turnstile is disabled, so always succeed
	}

	// Exempt mobile apps from Turnstile verification
	if api.isMobileAppRequest(r) {
		return true, nil // Mobile apps are exempt
	}

	if strings.TrimSpace(token) == "" {
		return false, nil
	}

	if api.Controller.Options.TurnstileSecretKey == "" {
		return false, fmt.Errorf("Turnstile secret key not configured on scanner server")
	}

	data := url.Values{}
	data.Set("secret", api.Controller.Options.TurnstileSecretKey)
	data.Set("response", token)
	if clientIP != "" {
		data.Set("remoteip", clientIP)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.PostForm("https://challenges.cloudflare.com/turnstile/v0/siteverify", data)
	if err != nil {
		return false, fmt.Errorf("failed to verify Turnstile token: %w", err)
	}
	defer resp.Body.Close()

	var result struct {
		Success  bool     `json:"success"`
		Errors   []string `json:"error-codes"`
		Action   string   `json:"action"`
		Hostname string   `json:"hostname"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return false, fmt.Errorf("failed to decode Turnstile response: %w", err)
	}

	if !result.Success {
		log.Printf("Turnstile verification failed: %v", result.Errors)
		return false, nil
	}

	if expectedAction != "" && result.Action != "" && result.Action != expectedAction {
		log.Printf("Turnstile action mismatch: got %q want %q", result.Action, expectedAction)
		return false, nil
	}

	if result.Hostname != "" {
		_, host := getSchemeAndHost(r)
		expectedHost := host
		if h, _, err := net.SplitHostPort(host); err == nil {
			expectedHost = h
		}
		if !strings.EqualFold(result.Hostname, expectedHost) {
			log.Printf("Turnstile hostname mismatch: got %q want %q", result.Hostname, expectedHost)
			return false, nil
		}
	}

	return true, nil
}

// getSchemeAndHost returns the scheme (http/https) and host from the request,
// taking into account reverse proxy headers (X-Forwarded-Proto, X-Forwarded-Host)
func getSchemeAndHost(r *http.Request) (scheme string, host string) {
	// Check X-Forwarded-Host header (for reverse proxies)
	if forwardedHost := r.Header.Get("X-Forwarded-Host"); forwardedHost != "" {
		host = forwardedHost
	} else {
		host = r.Host
	}

	// Check X-Forwarded-Proto header first (for reverse proxies)
	if forwardedProto := r.Header.Get("X-Forwarded-Proto"); forwardedProto != "" {
		scheme = forwardedProto
	} else if r.TLS != nil {
		// If TLS connection, use https
		scheme = "https"
	} else {
		// Default to http (for localhost development)
		scheme = "http"
	}

	return scheme, host
}

func (api *Api) CallUploadHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var (
			call = NewCall()
			key  string
		)

		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			api.exitWithError(w, http.StatusBadRequest, "Invalid content-type")
			return
		}

		if !strings.HasPrefix(mediaType, "multipart/") {
			api.exitWithError(w, http.StatusBadRequest, "Not a multipart content")
			return
		}

		mr := multipart.NewReader(r.Body, params["boundary"])

		var rawParts strings.Builder
		rawParts.WriteString(fmt.Sprintf("api: [UPLOAD RAW] %s from=%s ua=%q |", r.URL.Path, r.RemoteAddr, r.UserAgent()))

		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			} else if err != nil {
				api.exitWithError(w, http.StatusExpectationFailed, fmt.Sprintf("multipart: %s\n", err.Error()))
				return
			}

			b, err := io.ReadAll(p)
			if err != nil {
				api.exitWithError(w, http.StatusExpectationFailed, fmt.Sprintf("ioread: %s\n", err.Error()))
				return
			}

			if p.FileName() != "" {
				rawParts.WriteString(fmt.Sprintf(" %s=%q(%d bytes)", p.FormName(), p.FileName(), len(b)))
			} else {
				rawParts.WriteString(fmt.Sprintf(" %s=%q", p.FormName(), string(b)))
			}

			switch p.FormName() {
			case "key":
				key = string(b)
			default:
				ParseMultipartContent(call, p, b)
			}
		}
		log.Print(rawParts.String())

		// Log the full parsed call metadata as a single line
		log.Printf("api: [UPLOAD PARSED] sys=%d tg=%d ts=%q freq=%d site=%q audio=%q(%d bytes) mime=%q | sysRef=%d sysLabel=%q | tgRef=%d tgLabel=%q tgName=%q tgTag=%q tgGroups=%v | siteRef=%q siteId=%d siteLabel=%q | units=%v unitRefs=%v unitLabels=%v patches=%v | txId=%q reqId=%q sigJobId=%q",
			call.SystemId, call.TalkgroupId, call.Timestamp.String(), call.Frequency, call.SiteRef, call.AudioFilename, len(call.Audio), call.AudioMime,
			call.Meta.SystemRef, call.Meta.SystemLabel,
			call.Meta.TalkgroupRef, call.Meta.TalkgroupLabel, call.Meta.TalkgroupName, call.Meta.TalkgroupTag, call.Meta.TalkgroupGroups,
			call.Meta.SiteRef, call.Meta.SiteId, call.Meta.SiteLabel,
			call.Units, call.Meta.UnitRefs, call.Meta.UnitLabels, call.Patches,
			call.TransmissionId, call.RequestId, call.SignalJobId)

		// Check if this is a test connection (SDRTrunk sends key, system, test fields)
		if len(call.Audio) == 0 && call.SystemId > 0 && call.TalkgroupId == 0 && call.Timestamp.IsZero() {
			// This is likely a test connection from SDRTrunk
			// SDRTrunk expects this to fail with "Incomplete call data: no talkgroup" to consider it successful
			// Log test connection details for debugging (no need for full error context since this is expected)
			log.Printf("api: [UPLOAD PARSED] -> Test connection detected (no audio/talkgroup/timestamp)")
			api.exitWithError(w, http.StatusExpectationFailed, "Incomplete call data: no talkgroup")
			return
		}

		if ok, err := call.IsValid(); ok {
			log.Printf("api: [UPLOAD PARSED] -> Valid, passing to HandleCall")
			api.HandleCall(key, call, w)
		} else {
			log.Printf("api: [UPLOAD PARSED] -> INVALID: %s", err.Error())
			// Also log to event system
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("api: Incomplete call data: %s | SystemId=%d TalkgroupId=%d AudioLen=%d Timestamp=%v SiteRef=%q Frequency=%d",
				err.Error(), call.SystemId, call.TalkgroupId, len(call.Audio), call.Timestamp, call.SiteRef, call.Frequency))
			api.exitWithError(w, http.StatusExpectationFailed, fmt.Sprintf("Incomplete call data: %s\n", err.Error()))
		}

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		w.Write([]byte("Unsupported method\n"))
	}
}

func (api *Api) HandleCall(key string, call *Call, w http.ResponseWriter) {
	defer func() {
		if r := recover(); r != nil {
			// Enhanced panic logging with call details
			var systemInfo, talkgroupInfo, metaInfo string
			if call != nil {
				systemInfo = fmt.Sprintf("System: %v (SystemId: %d, Meta.SystemRef: %d)", call.System, call.SystemId, call.Meta.SystemRef)
				talkgroupInfo = fmt.Sprintf("Talkgroup: %v (TalkgroupId: %d, Meta.TalkgroupRef: %d)", call.Talkgroup, call.TalkgroupId, call.Meta.TalkgroupRef)
				metaInfo = fmt.Sprintf("SiteRef: %s, Meta.SiteRef: %s", call.SiteRef, call.Meta.SiteRef)
			} else {
				systemInfo = "call is nil"
			}
			api.Controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("PANIC in HandleCall: %v | %s | %s | %s", r, systemInfo, talkgroupInfo, metaInfo))
			w.WriteHeader(http.StatusInternalServerError)
			w.Write([]byte("Internal server error\n"))
		}
	}()

	// Populate System and Talkgroup objects for v6-style calls (SystemId/TalkgroupId populated but objects are nil)
	// This must happen BEFORE HasAccess check
	if call != nil && call.System == nil && call.SystemId > 0 {
		if system, ok := api.Controller.Systems.GetSystemByRef(call.SystemId); ok {
			call.System = system
		} else if system, ok := api.Controller.Systems.GetSystemById(uint64(call.SystemId)); ok {
			call.System = system
		}
	}

	if call != nil && call.Talkgroup == nil && call.TalkgroupId > 0 && call.System != nil {
		if talkgroup, ok := call.System.Talkgroups.GetTalkgroupByRef(call.TalkgroupId); ok {
			call.Talkgroup = talkgroup
		}
	}

	// An upload to a main system is checked and matched as the subsystem it routes to.
	var mainSystem, subsystem *System
	if call != nil && call.System != nil && call.System.IsMain {
		talkgroupRef := call.TalkgroupId
		if talkgroupRef == 0 {
			talkgroupRef = call.Meta.TalkgroupRef
		}
		if sub, ok := api.Controller.Systems.RouteFromMain(call.System, talkgroupRef, call.Patches); ok {
			mainSystem, subsystem = call.System, sub
		}
	}

	var systemRef, talkgroupRef interface{} = "nil", "nil"
	if call != nil {
		if call.System != nil {
			systemRef = call.System.SystemRef
		}
		if call.Talkgroup != nil {
			talkgroupRef = call.Talkgroup.TalkgroupRef
		}
	}
	msg := []byte(fmt.Sprintf("Invalid API key for system %v talkgroup %v.\n", systemRef, talkgroupRef))

	if apikey, ok := api.Controller.Apikeys.GetApikey(key); ok {
		if apikey.IsSite() {
			allowed, fallback := api.Controller.core().allowSiteUpload(apikey.Id, call.CoreRecordingId)
			if !allowed {
				w.WriteHeader(http.StatusUnauthorized)
				w.Write([]byte("This is a Site Control & Thinline Core key. It only uploads Thinline Core calls the server asks for; use an upload key for other streams.\n"))
				return
			}
			call.CoreFallback = fallback
		}
		allowed := apikey.HasAccess(call)
		if subsystem != nil {
			// A key for the main system or for the subsystem may upload it.
			routeCallToSystem(call, subsystem)
			if !allowed {
				allowed = apikey.HasAccess(call)
			}
			if !allowed {
				routeCallToSystem(call, mainSystem)
			}
		}
		if allowed {
			// Store API key ID in call metadata for preferred API key logic
			apikeyId := apikey.Id
			call.ApiKeyId = &apikeyId

			// Ensure site information is properly resolved before ingestion
			if call != nil && call.SiteRef == "" && call.Meta.SiteRef != "" {
				// Try to resolve by siteRef first
				if call.System != nil && call.System.Sites != nil {
					if site, ok := call.System.Sites.GetSiteByRef(call.Meta.SiteRef); ok {
						call.SiteRef = site.SiteRef
						call.Meta.SiteId = site.Id
						call.Meta.SiteLabel = site.Label
					}
				}
			}

			if !apikey.IsSite() && call.CoreRecordingId == "" && api.Controller.core().offerOrdinary(call) {
				w.Write([]byte("Call imported successfully.\n"))
				return
			}

			// Use a non-blocking send to avoid deadlocks
			select {
			case api.Controller.Ingest <- call:
				if err := api.Controller.Apikeys.RecordLastCall(api.Controller.Database, apikey.Id, time.Now().UnixMilli()); err != nil {
					api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to record API key last call time for key %d: %v", apikey.Id, err))
				}
			default:
				w.WriteHeader(http.StatusServiceUnavailable)
				w.Write([]byte("Server busy, please try again\n"))
				return
			}

		} else {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write(msg)
			return
		}

	} else {
		w.WriteHeader(http.StatusUnauthorized)
		w.Write(msg)
		return
	}

	w.Write([]byte("Call imported successfully.\n"))
}

func (api *Api) TrunkRecorderCallUploadHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var (
			call = NewCall()
			key  string
		)

		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			api.exitWithError(w, http.StatusBadRequest, "Invalid content-type")
			return
		}

		if !strings.HasPrefix(mediaType, "multipart/") {
			api.exitWithError(w, http.StatusBadRequest, "Not a multipart content")
			return
		}

		mr := multipart.NewReader(r.Body, params["boundary"])

		var trRawParts strings.Builder
		trRawParts.WriteString(fmt.Sprintf("api: [TR-UPLOAD RAW] %s from=%s ua=%q |", r.URL.Path, r.RemoteAddr, r.UserAgent()))

		parts := map[*multipart.Part][]byte{}

		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			} else if err != nil {
				api.exitWithError(w, http.StatusExpectationFailed, fmt.Sprintf("multipart: %s", err.Error()))
				return
			}

			b, err := io.ReadAll(p)
			if err != nil {
				api.exitWithError(w, http.StatusExpectationFailed, fmt.Sprintf("ioread: %s", err.Error()))
				return
			}

			if p.FileName() != "" {
				trRawParts.WriteString(fmt.Sprintf(" %s=%q(%d bytes)", p.FormName(), p.FileName(), len(b)))
			} else {
				trRawParts.WriteString(fmt.Sprintf(" %s=%q", p.FormName(), string(b)))
			}

			switch p.FormName() {
			case "key":
				key = string(b)
			case "meta":
				if err := ParseTrunkRecorderMeta(call, b); err != nil {
					api.exitWithError(w, http.StatusExpectationFailed, "Invalid call data")
					return
				}
			default:
				parts[p] = b
			}
		}

		log.Print(trRawParts.String())

		for p, b := range parts {
			ParseMultipartContent(call, p, b)
		}

		// Log the full parsed call metadata as a single line
		log.Printf("api: [TR-UPLOAD PARSED] sys=%d tg=%d ts=%q freq=%d site=%q audio=%q(%d bytes) mime=%q | sysRef=%d sysLabel=%q | tgRef=%d tgLabel=%q tgName=%q tgTag=%q tgGroups=%v | siteRef=%q siteId=%d siteLabel=%q | units=%v unitRefs=%v unitLabels=%v patches=%v | txId=%q reqId=%q sigJobId=%q",
			call.SystemId, call.TalkgroupId, call.Timestamp.String(), call.Frequency, call.SiteRef, call.AudioFilename, len(call.Audio), call.AudioMime,
			call.Meta.SystemRef, call.Meta.SystemLabel,
			call.Meta.TalkgroupRef, call.Meta.TalkgroupLabel, call.Meta.TalkgroupName, call.Meta.TalkgroupTag, call.Meta.TalkgroupGroups,
			call.Meta.SiteRef, call.Meta.SiteId, call.Meta.SiteLabel,
			call.Units, call.Meta.UnitRefs, call.Meta.UnitLabels, call.Patches,
			call.TransmissionId, call.RequestId, call.SignalJobId)

		if ok, err := call.IsValid(); ok {
			log.Printf("api: [TR-UPLOAD PARSED] -> Valid, passing to HandleCall")
			api.HandleCall(key, call, w)

		} else {
			log.Printf("api: [TR-UPLOAD PARSED] -> INVALID: %s", err.Error())
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("api: Trunk-Recorder incomplete call data: %s | SystemId=%d TalkgroupId=%d AudioLen=%d Timestamp=%v SiteRef=%q Frequency=%d",
				err.Error(), call.SystemId, call.TalkgroupId, len(call.Audio), call.Timestamp, call.SiteRef, call.Frequency))
			api.exitWithError(w, http.StatusExpectationFailed, fmt.Sprintf("Incomplete call data: %s\n", err.Error()))
		}

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		w.Write([]byte("Unsupported method\n"))
	}
}

func (api *Api) exitWithError(w http.ResponseWriter, status int, message string) {
	api.Controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("api: %s", message))

	w.WriteHeader(status)
	w.Write([]byte(fmt.Sprintf("%s\n", message)))
}

// exitWithJSONError is exitWithError for endpoints whose clients (the mobile
// app) parse every error body as {"error": "..."}.
func (api *Api) exitWithJSONError(w http.ResponseWriter, status int, message string) {
	api.Controller.Logs.LogEvent(LogLevelError, fmt.Sprintf("api: %s", message))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

// exitWithErrorContext logs an error with additional context (IP, endpoint, user agent, etc.) and writes the error response
func (api *Api) exitWithErrorContext(w http.ResponseWriter, r *http.Request, status int, message string) {
	// Extract client IP (handle proxy headers)
	clientIP := r.RemoteAddr
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		// X-Forwarded-For can contain multiple IPs, take the first one
		ips := strings.Split(forwarded, ",")
		if len(ips) > 0 {
			clientIP = strings.TrimSpace(ips[0])
		}
	} else if realIP := r.Header.Get("X-Real-IP"); realIP != "" {
		clientIP = realIP
	}

	// Build detailed error message with context
	userAgent := r.Header.Get("User-Agent")
	if userAgent == "" {
		userAgent = "none"
	}

	contextMsg := fmt.Sprintf("api: %s | IP=%s | Endpoint=%s %s | UserAgent=%s",
		message,
		clientIP,
		r.Method,
		r.URL.Path,
		userAgent,
	)

	// Log with full context
	api.Controller.Logs.LogEvent(LogLevelError, contextMsg)

	// Write response (just the message, not the context details)
	w.WriteHeader(status)
	w.Write([]byte(fmt.Sprintf("%s\n", message)))
}

// Helper function to generate support button HTML
func getSupportButton(supportEmail string) string {
	if supportEmail != "" {
		return `<a href="mailto:` + supportEmail + `" class="button secondary">Contact Support</a>`
	}
	return `<p class="no-support">The owner of this server has not provided email support.</p>`
}

// User registration handler
func (api *Api) UserRegisterHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	if !api.Controller.Options.UserRegistrationEnabled {
		api.exitWithError(w, http.StatusForbidden, "User registration is disabled")
		return
	}

	var request struct {
		Email            string `json:"email"`
		Password         string `json:"password"`
		FirstName        string `json:"firstName"`
		LastName         string `json:"lastName"`
		ZipCode          string `json:"zipCode"`
		RegistrationCode string `json:"registrationCode"` // Deprecated: use accessCode
		InvitationCode   string `json:"invitationCode"`   // Deprecated: use accessCode
		AccessCode       string `json:"accessCode"`       // Unified field for both invitation and registration codes
		TurnstileToken   string `json:"turnstile_token"`
		VerificationCode string `json:"verificationCode"` // Email verification code (if emailVerificationRequired)
		// Multi-tier public signup: the public groups the user chose to join.
		GroupIds       []uint64 `json:"groupIds"`
		PrimaryGroupId uint64   `json:"primaryGroupId"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Normalize email first
	if request.Email != "" {
		request.Email = NormalizeEmail(request.Email)
	}

	// If email verification is required, validate the verification code.
	// Do NOT delete the code yet — CAPTCHA or later validation failures must not
	// consume a valid OTP (issue #259). Delete only after account creation succeeds.
	emailOTPValidated := false
	if api.Controller.Options.EmailVerificationRequired && request.AccessCode == "" {
		if request.VerificationCode == "" {
			api.exitWithError(w, http.StatusBadRequest, "Email verification code is required")
			return
		}

		// Get stored code
		storedCode, exists := signupVerifications.Get(request.Email)
		if !exists {
			api.exitWithError(w, http.StatusBadRequest, "Invalid or expired verification code. Please request a new code.")
			return
		}

		// Validate code
		if storedCode != request.VerificationCode {
			api.exitWithError(w, http.StatusBadRequest, "Incorrect verification code")
			return
		}
		emailOTPValidated = true
	}

	// Backward compatibility: if accessCode is provided, it takes precedence
	// Otherwise, use the old separate fields
	if request.AccessCode != "" {
		// Try to determine if it's an invitation code or registration code
		// First check if it's an invitation code (they take precedence)
		var invitationExists bool
		err := api.Controller.Database.Sql.QueryRow(
			`SELECT EXISTS(SELECT 1 FROM "userInvitations" WHERE "code" = $1)`,
			request.AccessCode,
		).Scan(&invitationExists)

		if err == nil && invitationExists {
			request.InvitationCode = request.AccessCode
		} else {
			// Otherwise, treat it as a registration code
			request.RegistrationCode = request.AccessCode
		}
	}

	// Validate input
	if request.Email == "" || request.Password == "" || request.FirstName == "" || request.LastName == "" || request.ZipCode == "" {
		api.exitWithError(w, http.StatusBadRequest, "All fields are required")
		return
	}

	// Turnstile verification (mobile apps and invitation-based registrations are exempt)
	// Invitation codes are already validated via email, so CAPTCHA is redundant
	if api.Controller.Options.TurnstileEnabled && request.InvitationCode == "" {
		clientIP := GetRemoteAddr(r)
		valid, err := api.verifyTurnstile(request.TurnstileToken, clientIP, r, "user_registration")
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("CAPTCHA verification error: %v", err))
			return
		}
		if !valid {
			api.exitWithError(w, http.StatusForbidden, "CAPTCHA verification failed. Please try again.")
			return
		}
	}

	// Validate email format (if not already validated)
	if err := ValidateEmail(request.Email); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Validate password strength
	if err := ValidatePassword(request.Password); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Check if user already exists (case-insensitive)
	if existingUser := api.Controller.Users.GetUserByEmail(request.Email); existingUser != nil {
		api.exitWithError(w, http.StatusConflict, "User already exists")
		return
	}

	// Determine which group to assign user to
	var targetGroup *UserGroup
	var regCode *RegistrationCode
	var invitationId int64
	// Multi-tier public signup: the full set of chosen public groups (empty for
	// single-group invitation / code flows).
	var chosenGroupIds []uint64
	isMultiGroupSignup := false

	// Check if invitation code is provided (takes precedence over registration code)
	if request.InvitationCode != "" {
		// Validate invitation code
		var invitation struct {
			Id          int64
			Email       string
			UserGroupId uint64
			Status      string
			ExpiresAt   int64
			UsedAt      sql.NullInt64
		}

		err := api.Controller.Database.Sql.QueryRow(
			`SELECT "userInvitationId", "email", "userGroupId", "status", "expiresAt", "usedAt" 
			 FROM "userInvitations" WHERE "code" = $1`,
			request.InvitationCode,
		).Scan(&invitation.Id, &invitation.Email, &invitation.UserGroupId, &invitation.Status, &invitation.ExpiresAt, &invitation.UsedAt)

		if err == sql.ErrNoRows {
			api.exitWithError(w, http.StatusBadRequest, "Invalid invitation code")
			return
		}
		if err != nil {
			log.Printf("Error validating invitation: %v", err)
			api.exitWithError(w, http.StatusInternalServerError, "Failed to validate invitation")
			return
		}

		// Check if invitation is already used
		if invitation.UsedAt.Valid && invitation.UsedAt.Int64 > 0 {
			log.Printf("Registration - Invitation already used - code: %s, email: %s, status: %s, usedAt: %d, UsedAt.Valid: %v", request.InvitationCode, invitation.Email, invitation.Status, invitation.UsedAt.Int64, invitation.UsedAt.Valid)
			api.exitWithError(w, http.StatusBadRequest, "Invitation has already been used")
			return
		}

		// Check if invitation is expired
		if invitation.ExpiresAt > 0 && time.Now().Unix() > invitation.ExpiresAt {
			api.exitWithError(w, http.StatusBadRequest, "Invitation has expired")
			return
		}

		// Check if invitation status is valid
		if invitation.Status != "pending" {
			log.Printf("Registration - Invitation status invalid - code: %s, email: %s, status: %s (expected: pending)", request.InvitationCode, invitation.Email, invitation.Status)
			api.exitWithError(w, http.StatusBadRequest, "Invitation is not valid")
			return
		}

		// Verify email matches (if invitation has email)
		if invitation.Email != "" && invitation.Email != request.Email {
			api.exitWithError(w, http.StatusBadRequest, "Email does not match invitation")
			return
		}

		// Get group from invitation
		targetGroup = api.Controller.UserGroups.Get(invitation.UserGroupId)
		if targetGroup == nil {
			api.exitWithError(w, http.StatusBadRequest, "Invalid invitation - group not found")
			return
		}

		invitationId = invitation.Id
	} else if api.Controller.Options.PublicRegistrationEnabled && len(request.GroupIds) > 0 {
		// Multi-tier public signup: user chose a set of public groups. Each must
		// be public and self-billable ("all_users" billing or free). Bundle
		// tiers (members and their All Access tier) are offered on the signup
		// page through their bundle, so they count as public here.
		bundleEnv := api.newBundleEnv()
		seen := map[uint64]bool{}
		for _, gid := range request.GroupIds {
			if gid == 0 || seen[gid] {
				continue
			}
			g := api.Controller.UserGroups.Get(gid)
			if g == nil || (!g.IsPublicRegistration && !bundleEnv.signupSelectable(g)) {
				api.exitWithError(w, http.StatusBadRequest, "One or more selected tiers are not available for public registration")
				return
			}
			if !g.IsSelfBillable() {
				api.exitWithError(w, http.StatusBadRequest, fmt.Sprintf("Tier %q cannot be self-selected", g.Name))
				return
			}
			seen[gid] = true
			chosenGroupIds = append(chosenGroupIds, gid)
		}
		if len(chosenGroupIds) == 0 {
			api.exitWithError(w, http.StatusBadRequest, "Select at least one tier")
			return
		}
		if err := bundleEnv.signupBundleError(chosenGroupIds); err != nil {
			api.exitWithError(w, http.StatusBadRequest, err.Error())
			return
		}
		// Primary = requested primary if chosen, else the first chosen public
		// tier (a free tier the listener keeps if a bundle is dropped later),
		// else the first chosen tier.
		primaryId := chosenGroupIds[0]
		for _, gid := range chosenGroupIds {
			if g := api.Controller.UserGroups.Get(gid); g != nil && g.IsPublicRegistration {
				primaryId = gid
				break
			}
		}
		if request.PrimaryGroupId != 0 && seen[request.PrimaryGroupId] {
			primaryId = request.PrimaryGroupId
		}
		targetGroup = api.Controller.UserGroups.Get(primaryId)
		isMultiGroupSignup = true
	} else if api.Controller.Options.PublicRegistrationEnabled {
		// Check if public registration is enabled and has a public group
		publicGroup := api.Controller.UserGroups.GetPublicRegistrationGroup()
		if publicGroup != nil {
			// Public registration is enabled and group exists
			// Check if code is required based on mode
			if api.Controller.Options.PublicRegistrationMode == "codes" ||
				(api.Controller.Options.PublicRegistrationMode == "both" && request.RegistrationCode != "") {
				// Code is required or provided
				if request.RegistrationCode == "" {
					api.exitWithError(w, http.StatusBadRequest, "Registration code is required")
					return
				}
				// Validate code
				var err error
				regCode, err = api.Controller.RegistrationCodes.Validate(request.RegistrationCode)
				if err != nil {
					api.exitWithError(w, http.StatusBadRequest, err.Error())
					return
				}
				targetGroup = api.Controller.UserGroups.Get(regCode.UserGroupId)
				if targetGroup == nil {
					api.exitWithError(w, http.StatusBadRequest, "Invalid registration code")
					return
				}
			} else {
				// No code required. When more than one public tier exists, the
				// client must send an explicit groupIds selection (handled by the
				// earlier multi-tier branch) rather than silently defaulting to
				// one group — otherwise the tier shown and the tier assigned can
				// differ once several groups are public.
				if len(api.Controller.UserGroups.GetPublicRegistrationGroups()) > 1 {
					api.exitWithError(w, http.StatusBadRequest, "Please select which tier(s) to join")
					return
				}
				targetGroup = publicGroup
			}
		} else {
			// Public registration enabled but no public group - code is required
			if request.RegistrationCode == "" {
				api.exitWithError(w, http.StatusBadRequest, "Registration code is required")
				return
			}
			// Validate code
			var err error
			regCode, err = api.Controller.RegistrationCodes.Validate(request.RegistrationCode)
			if err != nil {
				api.exitWithError(w, http.StatusBadRequest, err.Error())
				return
			}
			targetGroup = api.Controller.UserGroups.Get(regCode.UserGroupId)
			if targetGroup == nil {
				api.exitWithError(w, http.StatusBadRequest, "Invalid registration code")
				return
			}
		}
	} else {
		// Public registration disabled - code is required
		if request.RegistrationCode == "" {
			api.exitWithError(w, http.StatusBadRequest, "Registration code is required")
			return
		}
		// Validate code
		var err error
		regCode, err = api.Controller.RegistrationCodes.Validate(request.RegistrationCode)
		if err != nil {
			api.exitWithError(w, http.StatusBadRequest, err.Error())
			return
		}
		targetGroup = api.Controller.UserGroups.Get(regCode.UserGroupId)
		if targetGroup == nil {
			api.exitWithError(w, http.StatusBadRequest, "Invalid registration code")
			return
		}
	}

	// The membership set: all chosen tiers for a multi-tier signup, else the
	// single target group.
	if !isMultiGroupSignup {
		chosenGroupIds = []uint64{targetGroup.Id}
	}

	// Check max users limit for each chosen group.
	// This check is enforced regardless of registration code maxUses setting.
	for _, gid := range chosenGroupIds {
		g := api.Controller.UserGroups.Get(gid)
		if g == nil || g.MaxUsers == 0 {
			continue
		}
		if api.Controller.UserGroups.GetUserCount(gid, api.Controller.Users) >= g.MaxUsers {
			api.exitWithError(w, http.StatusForbidden, fmt.Sprintf("Tier %q has reached its maximum user limit of %d", g.Name, g.MaxUsers))
			return
		}
	}

	// Any paid, self-billable tier among the chosen set requires completing checkout.
	anyPaidSelfBillable := false
	for _, gid := range chosenGroupIds {
		if g := api.Controller.UserGroups.Get(gid); g != nil && g.BillingEnabled && g.IsSelfBillable() {
			anyPaidSelfBillable = true
			break
		}
	}

	// Create new user
	user := &User{
		Email:           request.Email,
		FirstName:       request.FirstName,
		LastName:        request.LastName,
		ZipCode:         request.ZipCode,
		UserGroupId:     targetGroup.Id,
		ConnectionLimit: targetGroup.ConnectionLimit, // Inherit group's connection limit
		CreatedAt:       fmt.Sprintf("%d", time.Now().Unix()),
	}
	// Record full membership (primary is folded in). Single-group flows would be
	// canonicalized to [primary] anyway, but set it explicitly for clarity.
	user.SetGroupIds(chosenGroupIds)

	if err := user.HashPassword(request.Password); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}

	if err := user.GenerateVerificationToken(); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate verification token")
		return
	}

	// Create Stripe customer if Stripe is enabled AND billing applies (the primary
	// group is billing-enabled, or any chosen tier in a multi-tier signup is paid).
	if api.Controller.Options.StripePaywallEnabled && api.Controller.Options.StripeSecretKey != "" && (targetGroup.BillingEnabled || anyPaidSelfBillable) {
		stripe.Key = api.Controller.Options.StripeSecretKey

		// Check if group uses shared customer ID for admins
		if targetGroup.BillingMode == "group_admin" && user.IsGroupAdmin {
			// Use shared customer ID for group admins
			sharedCustomerId, err := api.getOrCreateGroupSharedCustomerId(targetGroup)
			if err != nil {
				log.Printf("Failed to get/create shared customer ID for group %d: %v", targetGroup.Id, err)
				// Continue with user creation even if Stripe customer creation fails
			} else {
				user.StripeCustomerId = sharedCustomerId
				log.Printf("Assigned shared customer ID %s to new group admin %s", sharedCustomerId, request.Email)
			}
		} else {
			// Individual customer ID for non-admin users or when billing mode is "all_users"
			params := &stripe.CustomerParams{
				Email: stripe.String(request.Email),
				Name:  stripe.String(request.FirstName + " " + request.LastName),
			}

			customer, err := customer.New(params)
			if err != nil {
				log.Printf("Failed to create Stripe customer: %v", err)
				// Continue with user creation even if Stripe customer creation fails
			} else {
				user.StripeCustomerId = customer.ID
				log.Printf("Created Stripe customer %s for user %s", customer.ID, request.Email)
			}
		}
	}

	// Save new user directly to database
	if err := api.Controller.Users.SaveNewUser(user, api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to save user")
		return
	}

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	// Multi-tier signup: if any chosen tier is paid, the user must complete the
	// combined checkout before gaining access; all-free selections stay active.
	if isMultiGroupSignup {
		if anyPaidSelfBillable {
			user.SubscriptionStatus = "incomplete"
			user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // expired until checkout completes
			api.Controller.Users.Update(user)
			api.Controller.Users.Write(api.Controller.Database)
			api.Controller.SyncConfigToFile()
			log.Printf("Multi-tier signup %s: expired PIN pending combined checkout", user.Email)
		}
	}

	// Handle billing setup for new users in billing-enabled groups (single-group flows)
	if !isMultiGroupSignup && targetGroup.BillingEnabled {
		if targetGroup.BillingMode == "group_admin" && !user.IsGroupAdmin {
			// For non-admin users in admin-managed billing groups, sync subscription status from admin
			syncedFromAdmin := false
			allUsers := api.Controller.Users.GetAllUsers()
			for _, admin := range allUsers {
				if admin.UserGroupId == targetGroup.Id && admin.IsGroupAdmin && admin.SubscriptionStatus == "active" {
					// Sync from this admin
					user.SubscriptionStatus = admin.SubscriptionStatus
					user.PinExpiresAt = admin.PinExpiresAt
					api.Controller.Users.Update(user)
					api.Controller.Users.Write(api.Controller.Database)
					// Sync config to file if enabled
					api.Controller.SyncConfigToFile()
					log.Printf("Synced subscription status from admin %s to new user %s", admin.Email, user.Email)
					syncedFromAdmin = true
					break
				}
			}

			// If no active admin found, expire PIN immediately - user needs admin to subscribe
			if !syncedFromAdmin {
				user.SubscriptionStatus = "incomplete"
				user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // Set to 1 day ago to ensure it's expired
				api.Controller.Users.Update(user)
				api.Controller.Users.Write(api.Controller.Database)
				// Sync config to file if enabled
				api.Controller.SyncConfigToFile()
				log.Printf("No active admin found - set PIN to expire (1 day ago) for new user %s in admin-managed billing group", user.Email)
			}
		} else if targetGroup.BillingMode == "all_users" || (targetGroup.BillingMode == "group_admin" && user.IsGroupAdmin) {
			// For all_users mode OR group admins in admin-managed mode, they need to subscribe
			// Expire PIN immediately - no access until they subscribe
			user.SubscriptionStatus = "incomplete"
			user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // Set to 1 day ago to ensure it's expired
			api.Controller.Users.Update(user)
			api.Controller.Users.Write(api.Controller.Database)
			// Sync config to file if enabled
			api.Controller.SyncConfigToFile()
			log.Printf("Set PIN to expire (1 day ago) for new user %s in billing-enabled group (mode: %s, isAdmin: %v) - must subscribe to gain access", user.Email, targetGroup.BillingMode, user.IsGroupAdmin)
		}
	}

	// Mark registration code as used if one was provided
	if regCode != nil {
		if err := api.Controller.RegistrationCodes.Use(request.RegistrationCode, api.Controller.Database); err != nil {
			log.Printf("Warning: Failed to mark registration code as used: %v", err)
		}
	}

	// Mark invitation as used if one was provided
	if invitationId > 0 {
		usedAt := time.Now().Unix()
		_, err := api.Controller.Database.Sql.Exec(
			`UPDATE "userInvitations" SET "usedAt" = $1, "status" = 'used' WHERE "userInvitationId" = $2`,
			usedAt, invitationId,
		)
		if err != nil {
			log.Printf("Warning: Failed to mark invitation as used: %v", err)
		} else {
			log.Printf("Marked invitation as used - invitationId: %d, usedAt: %d", invitationId, usedAt)
		}
	}

	verifiedBySignupCode := api.Controller.Options.EmailVerificationRequired && request.AccessCode == ""

	// Consume the signup OTP only after the account exists (issue #259).
	if emailOTPValidated {
		signupVerifications.Delete(request.Email)
	}

	// If user registered via an access/invitation code, mark them as already verified
	if request.AccessCode != "" {
		user.Verified = true
		api.Controller.Users.Update(user)
		api.Controller.Users.Write(api.Controller.Database)
		api.Controller.SyncConfigToFile()
		log.Printf("Auto-verified user %s - registered via access/invitation code", user.Email)
	} else if verifiedBySignupCode {
		// Email ownership was already proven with the signup verification code
		user.Verified = true
		user.VerificationToken = ""
		api.Controller.Users.Update(user)
		api.Controller.Users.Write(api.Controller.Database)
		api.Controller.SyncConfigToFile()
		log.Printf("Auto-verified user %s - email confirmed with signup verification code", user.Email)
	} else if api.Controller.Options.EmailServiceEnabled {
		// Only send link verification email when not using invitation/access code or signup code flow
		if err := api.Controller.EmailService.SendVerificationEmail(user); err != nil {
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("Failed to send verification email: %v", err))
		}
	}

	registerMsg := "User registered successfully. Please check your email for verification."
	if user.Verified {
		registerMsg = "User registered successfully."
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":           registerMsg,
		"verified":          user.Verified,
		"verificationToken": user.VerificationToken,
		"pin":               user.Pin,
	})
}

// RequestSignupVerificationHandler sends a verification code to a new user's email during signup
func (api *Api) RequestSignupVerificationHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	if !api.Controller.Options.UserRegistrationEnabled {
		api.exitWithError(w, http.StatusForbidden, "User registration is disabled")
		return
	}

	// Only send verification codes if email verification is required
	if !api.Controller.Options.EmailVerificationRequired {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message":              "Email verification not required",
			"verificationRequired": false,
		})
		return
	}

	var request struct {
		Email string `json:"email"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate email
	if request.Email == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email is required")
		return
	}

	if err := ValidateEmail(request.Email); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Normalize email
	request.Email = NormalizeEmail(request.Email)

	// Check if user already exists
	if existingUser := api.Controller.Users.GetUserByEmail(request.Email); existingUser != nil {
		api.exitWithError(w, http.StatusConflict, "User already exists")
		return
	}

	// Generate verification code (6 digits)
	n, err := rand.Int(rand.Reader, big.NewInt(900000))
	if err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate code")
		return
	}
	verificationCode := fmt.Sprintf("%06d", n.Int64()+100000)

	// Store code in cache with 15 minute expiration
	expiryTime := time.Now().Add(15 * time.Minute).Unix()
	signupVerifications.Set(request.Email, verificationCode, expiryTime)

	// Send verification email
	if api.Controller.Options.EmailServiceEnabled {
		if err := api.Controller.EmailService.SendSignupVerificationEmail(request.Email, verificationCode); err != nil {
			log.Printf("Failed to send signup verification email: %v", err)
			api.exitWithError(w, http.StatusInternalServerError, "Failed to send verification email")
			return
		}
	} else {
		api.exitWithError(w, http.StatusServiceUnavailable, "Email service is not configured")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":              "Verification code sent to your email",
		"verificationRequired": true,
	})
}

// User login handler
func (api *Api) UserLoginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Email          string `json:"email"`
		Password       string `json:"password"`
		TurnstileToken string `json:"turnstile_token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate input
	if request.Email == "" || request.Password == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email and password are required")
		return
	}

	// Validate email format
	if err := ValidateEmail(request.Email); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Normalize email to lowercase for case-insensitive login
	request.Email = NormalizeEmail(request.Email)

	// Get client IP for login attempt tracking
	clientIP := GetRemoteAddr(r)

	// Turnstile verification (mobile apps are exempt)
	if api.Controller.Options.TurnstileEnabled {
		valid, err := api.verifyTurnstile(request.TurnstileToken, clientIP, r, "user_login")
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("CAPTCHA verification error: %v", err))
			return
		}
		if !valid {
			api.exitWithError(w, http.StatusForbidden, "CAPTCHA verification failed. Please try again.")
			return
		}
	}

	// Find user
	user := api.Controller.Users.GetUserByEmail(request.Email)
	if user == nil {
		// Record failed attempt
		api.Controller.LoginAttemptTracker.RecordFailedAttempt(clientIP)
		api.Controller.noteListenerLogin(r, nil, "unknown-email", request.Email)
		api.exitWithErrorContext(w, r, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	// Verify password
	if !user.VerifyPassword(request.Password) {
		// Record failed attempt
		api.Controller.LoginAttemptTracker.RecordFailedAttempt(clientIP)
		api.Controller.noteListenerLogin(r, user, "bad-password", "")
		api.exitWithErrorContext(w, r, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	if user.IsSuspended() {
		api.Controller.noteListenerLogin(r, user, "suspended", "")
		api.exitWithError(w, http.StatusForbidden, "Your account has been suspended. Contact support for assistance.")
		return
	}

	// Login successful - reset failed attempts
	api.Controller.LoginAttemptTracker.RecordSuccess(clientIP)

	// Check if email verification is required
	if api.Controller.Options.EmailVerificationRequired && !user.Verified {
		api.Controller.noteListenerLogin(r, user, "unverified", "")
		api.exitWithError(w, http.StatusForbidden, "Email verification required. Please check your email and verify your account before logging in.")
		return
	}

	// Note: We don't check subscription status here - users should be able to log in
	// and see the checkout screen if they need to subscribe. Subscription checks happen
	// when they try to access the service content (calls, etc.)

	// Update last login timestamp
	if err := api.Controller.Users.RecordLastLogin(user, api.Controller.Database); err != nil {
		log.Printf("failed to record last login for user %s: %v", user.Email, err)
	}
	api.Controller.noteListenerLogin(r, user, "password", "")

	// Check if user needs subscription
	needsSubscription := false
	if api.Controller.Options.StripePaywallEnabled {
		// Check if user's group requires billing
		userGroup := api.Controller.UserGroups.Get(user.UserGroupId)
		if userGroup != nil && userGroup.BillingEnabled {
			// Check subscription status based on billing mode
			if userGroup.BillingMode == "group_admin" && user.IsGroupAdmin {
				// For group admin mode, check if any admin has active subscription
				// For now, check this user's subscription status
				// TODO: Could check if any admin in group has active subscription
				needsSubscription = user.SubscriptionStatus != "active"
			} else {
				// For all_users mode, each user needs their own subscription
				needsSubscription = user.SubscriptionStatus != "active"
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Login successful",
		"user": map[string]interface{}{
			"id":                     user.Id,
			"email":                  user.Email,
			"pin":                    user.Pin,
			"subscriptionStatus":     user.SubscriptionStatus,
			"needsSubscription":      needsSubscription,
			"needsPasswordReset":     user.ForcePasswordReset,
			"systemAdmin":            user.SystemAdmin,
			"adminAccess":            api.Controller.AdminRoles.HoldsAdminPower(user),
			"publicApiEnabled":       user.PublicApiEnabled,
			"publicApiCapabilities":  user.PublicApiCaps(),
		},
	})
}

// RequestPasswordResetHandler handles password reset requests
func (api *Api) RequestPasswordResetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Email string `json:"email"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate input
	if request.Email == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email is required")
		return
	}

	// Validate email format
	if err := ValidateEmail(request.Email); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Find user
	user := api.Controller.Users.GetUserByEmail(request.Email)
	if user == nil {
		// Don't reveal if user exists or not for security
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "If an account with that email exists, a password reset code has been sent.",
		})
		return
	}

	// Generate reset code
	resetCode, err := user.GenerateResetCode()
	if err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate reset code")
		return
	}

	// Update user with reset code
	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	// Send reset code via email
	if api.Controller.Options.EmailServiceEnabled {
		if err := api.Controller.EmailService.SendPasswordResetEmail(user, resetCode); err != nil {
			log.Printf("Failed to send password reset email: %v", err)
			// Don't fail the request, but log the error
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "If an account with that email exists, a password reset code has been sent.",
	})
}

// ResetPasswordHandler handles password reset with verification code
func (api *Api) ResetPasswordHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Email       string `json:"email"`
		Code        string `json:"code"`
		NewPassword string `json:"newPassword"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate input
	if request.Email == "" || request.Code == "" || request.NewPassword == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email, code, and new password are required")
		return
	}

	// Validate password strength
	if err := ValidatePassword(request.NewPassword); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Find user
	user := api.Controller.Users.GetUserByEmail(request.Email)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid email or code")
		return
	}

	// Verify reset code
	if !user.VerifyResetCode(request.Code) {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid or expired code")
		return
	}

	// Set new password
	user.SetPassword(request.NewPassword)
	user.ForcePasswordReset = false

	// Clear reset code
	user.ResetCode = ""
	user.ResetCodeExpires = 0

	// Update user
	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Password reset successful",
	})
}

// UserForcePasswordResetHandler handles forced password changes after login.
func (api *Api) UserForcePasswordResetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Email           string `json:"email"`
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	request.Email = NormalizeEmail(request.Email)
	if request.Email == "" || request.CurrentPassword == "" || request.NewPassword == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email, current password, and new password are required")
		return
	}

	user := api.Controller.Users.GetUserByEmail(request.Email)
	if user == nil || !user.VerifyPassword(request.CurrentPassword) {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	if user.IsSuspended() {
		api.exitWithError(w, http.StatusForbidden, "Your account has been suspended. Contact support for assistance.")
		return
	}

	if err := ValidatePassword(request.NewPassword); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	user.SetPassword(request.NewPassword)
	user.ForcePasswordReset = false
	if err := api.Controller.Users.Update(user); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update user")
		return
	}
	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to save user")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Password updated successfully",
	})
}

// postVerifyRequiresPlanSelection reports whether a verified user must pick a plan and
// complete Stripe checkout before using the service (matches account billing rules).
func (api *Api) postVerifyRequiresPlanSelection(user *User) (requires bool, pricingOptions []PricingOption) {
	if user == nil || user.UserGroupId == 0 {
		return false, nil
	}
	if !api.Controller.Options.StripePaywallEnabled || api.Controller.Options.StripeSecretKey == "" || api.Controller.Options.StripePublishableKey == "" {
		return false, nil
	}
	group := api.Controller.UserGroups.Get(user.UserGroupId)
	if group == nil || !group.BillingEnabled {
		return false, nil
	}
	pricingOptions = group.GetVisiblePricingOptions()
	if len(pricingOptions) == 0 {
		return false, nil
	}
	var billingRequired bool
	if group.BillingMode == "group_admin" {
		billingRequired = user.IsGroupAdmin
	} else {
		billingRequired = true
	}
	if !billingRequired {
		return false, nil
	}
	if user.SubscriptionStatus == "active" || user.SubscriptionStatus == "trialing" {
		return false, nil
	}
	return true, pricingOptions
}

// PostVerifyPlanContextHandler returns whether the verified user must complete plan selection,
// plus public Stripe/pricing data for the post-verify checkout page (no auth).
func (api *Api) PostVerifyPlanContextHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	email := NormalizeEmail(strings.TrimSpace(r.URL.Query().Get("email")))
	if email == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email is required")
		return
	}
	if err := ValidateEmail(email); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	user := api.Controller.Users.GetUserByEmail(email)
	if user == nil || !user.Verified {
		api.exitWithError(w, http.StatusNotFound, "Account not found or email not verified")
		return
	}
	requires, options := api.postVerifyRequiresPlanSelection(user)
	branding := api.Controller.Options.Branding
	if branding == "" {
		branding = "ThinLine Radio"
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"requiresPlanSelection": requires,
		"pricingOptions":        options,
		"stripePublishableKey":  api.Controller.Options.StripePublishableKey,
		"branding":              branding,
		"email":                 user.Email,
		"iosAppStoreUrl":        api.Controller.Options.EffectiveIOSAppStoreURL(),
		"androidPlayStoreUrl":   api.Controller.Options.EffectiveAndroidPlayStoreURL(),
	})
}

// User verification handler
func (api *Api) UserVerifyHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	token := r.URL.Query().Get("token")

	// For POST requests, also check the request body for the token
	if r.Method == http.MethodPost && token == "" {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
			if bodyToken, exists := body["token"]; exists {
				token = bodyToken
			}
		}
	}

	// For GET requests, redirect to the main app with the token
	if r.Method == http.MethodGet {
		// Set headers to prevent caching and ensure clean redirect
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")

		if token == "" {
			// Redirect to home page if no token
			scheme, host := getSchemeAndHost(r)
			baseURL := fmt.Sprintf("%s://%s", scheme, host)
			redirectURL := baseURL + "/"
			http.Redirect(w, r, redirectURL, http.StatusTemporaryRedirect)
			return
		}
		// Redirect to main app with token as query parameter
		// Use absolute URL to ensure proper base path context
		// Check reverse proxy headers for correct scheme/host
		scheme, host := getSchemeAndHost(r)
		baseURL := fmt.Sprintf("%s://%s", scheme, host)
		redirectURL := baseURL + "/?verify=" + token
		// Use StatusTemporaryRedirect (307) to preserve method and ensure clean redirect
		http.Redirect(w, r, redirectURL, http.StatusTemporaryRedirect)
		return
	}

	// For POST requests, handle verification logic
	if token == "" {
		// Return a nice HTML error page for missing tokens
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusBadRequest)
		html := `
<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>Invalid Link - ThinLine Radio</title>
    <style>
        body {
            font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
            background: linear-gradient(135deg, #ffa726 0%, #ff7043 100%);
            margin: 0;
            padding: 0;
            min-height: 100vh;
            display: flex;
            align-items: center;
            justify-content: center;
        }
        .container {
            background: white;
            border-radius: 12px;
            padding: 40px;
            box-shadow: 0 20px 40px rgba(0,0,0,0.1);
            text-align: center;
            max-width: 500px;
            width: 90%;
        }
        .warning-icon {
            font-size: 64px;
            color: #ff9800;
            margin-bottom: 20px;
        }
        h1 {
            color: #333;
            margin-bottom: 16px;
            font-size: 28px;
            font-weight: 600;
        }
        p {
            color: #666;
            font-size: 16px;
            line-height: 1.6;
            margin-bottom: 30px;
        }
        .button {
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            color: white;
            padding: 12px 24px;
            border: none;
            border-radius: 6px;
            font-size: 16px;
            font-weight: 500;
            text-decoration: none;
            display: inline-block;
            transition: transform 0.2s;
        }
        .button:hover {
            transform: translateY(-2px);
        }
        .footer {
            margin-top: 30px;
            padding-top: 20px;
            border-top: 1px solid #eee;
            color: #999;
            font-size: 14px;
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="warning-icon">⚠️</div>
        <h1>Invalid Verification Link</h1>
        <p>This verification link is missing required information. Please check your email for the complete verification link.</p>
        <a href="/" class="button">Go to ThinLine Radio</a>
        <div class="footer">
            <p>📻 ThinLine Radio - Radio Scanner Application</p>
        </div>
    </div>
</body>
</html>`
		w.Write([]byte(html))
		return
	}

	// Find user by verification token
	var user *User
	for _, u := range api.Controller.Users.users {
		if u.VerificationToken == token {
			user = u
			break
		}
	}

	if user == nil {
		// Return a nice HTML error page for invalid tokens
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)

		// Get branding from options
		branding := "ThinLine Radio"
		if api.Controller.Options.Branding != "" {
			branding = api.Controller.Options.Branding
		}

		// Get support button HTML
		supportButton := getSupportButton(api.Controller.Options.Email)

		html := fmt.Sprintf(`
<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>Verification Failed - %s</title>
    <style>
        body {
            font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
            background: #f5f5f5;
            margin: 0;
            padding: 0;
            min-height: 100vh;
            display: flex;
            align-items: center;
            justify-content: center;
        }
        .container {
            background: white;
            border-radius: 8px;
            padding: 40px;
            box-shadow: 0 2px 8px rgba(0,0,0,0.1);
            text-align: center;
            max-width: 500px;
            width: 90%%;
            border: 1px solid #e0e0e0;
        }
        .error-icon {
            font-size: 64px;
            color: #f44336;
            margin-bottom: 20px;
        }
        h1 {
            color: #333;
            margin-bottom: 16px;
            font-size: 28px;
            font-weight: 400;
        }
        p {
            color: #666;
            font-size: 16px;
            line-height: 1.6;
            margin-bottom: 30px;
        }
        .button {
            background: #424242;
            color: white;
            padding: 12px 24px;
            border: none;
            border-radius: 4px;
            font-size: 16px;
            font-weight: 500;
            text-decoration: none;
            display: inline-block;
            transition: background-color 0.2s;
            margin: 0 8px;
        }
        .button:hover {
            background: #616161;
        }
        .button.secondary {
            background: #666;
        }
        .button.secondary:hover {
            background: #757575;
        }
        .footer {
            margin-top: 30px;
            padding-top: 20px;
            border-top: 1px solid #e0e0e0;
            color: #666;
            font-size: 14px;
        }
        .help-text {
            background: #f8f9fa;
            border: 1px solid #e0e0e0;
            border-radius: 4px;
            padding: 16px;
            margin: 20px 0;
            font-size: 14px;
            color: #666;
        }
        .no-support {
            color: #999;
            font-size: 14px;
            font-style: italic;
            margin: 16px 0;
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="error-icon">❌</div>
        <h1>Verification Failed</h1>
        <p>The verification link you clicked is invalid or has expired. This could happen if:</p>
        <div class="help-text">
            • The link has already been used<br>
            • The link has expired (links expire after 24 hours)<br>
            • The link was copied incorrectly
        </div>
        <p>Don't worry! You can request a new verification email.</p>
        <a href="/" class="button">Go to %s</a>
        %s
        <div class="footer">
            <p>📻 %s - Radio Scanner Application</p>
        </div>
    </div>
</body>
</html>`, branding, branding, supportButton, branding)
		w.Write([]byte(html))
		return
	}

	// Check if this is an email change verification (user has pending email in settings)
	var settings map[string]interface{}
	if user.Settings != "" {
		if err := json.Unmarshal([]byte(user.Settings), &settings); err == nil {
			if pendingEmail, ok := settings["pendingEmailChange"].(string); ok && pendingEmail != "" {
				// This is an email change verification - complete the email change
				oldEmail := user.Email
				user.Email = pendingEmail

				// Remove pending email from settings
				delete(settings, "pendingEmailChange")
				settingsJson, err := json.Marshal(settings)
				if err == nil {
					user.Settings = string(settingsJson)
				}

				// Update Stripe customer email if they have a Stripe customer ID
				if user.StripeCustomerId != "" && api.Controller.Options.StripeSecretKey != "" {
					stripe.Key = api.Controller.Options.StripeSecretKey
					_, err := customer.Update(user.StripeCustomerId, &stripe.CustomerParams{
						Email: stripe.String(pendingEmail),
					})
					if err != nil {
						log.Printf("Failed to update Stripe customer email: %v", err)
					} else {
						log.Printf("Updated Stripe customer email from %s to %s", oldEmail, pendingEmail)
					}
				}

				log.Printf("Email change completed: %s -> %s", oldEmail, pendingEmail)
			}
		}
	}

	// Verify user
	user.Verified = true
	user.VerificationToken = ""
	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	requiresPlan, pricingOptions := api.postVerifyRequiresPlanSelection(user)
	resp := map[string]interface{}{
		"message":               "Email verified successfully",
		"verified":              true,
		"email":                 user.Email,
		"requiresPlanSelection": requiresPlan,
		"stripePublishableKey":  api.Controller.Options.StripePublishableKey,
		"pricingOptions":        pricingOptions,
		"iosAppStoreUrl":        api.Controller.Options.EffectiveIOSAppStoreURL(),
		"androidPlayStoreUrl":   api.Controller.Options.EffectiveAndroidPlayStoreURL(),
	}
	if !requiresPlan {
		resp["pricingOptions"] = []PricingOption{}
	}

	if !requiresPlan {
		api.sendMobileWelcomeEmailOnce(user)
	}

	// Return JSON response for API calls
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(resp)
}

// Resend verification email handler
func (api *Api) UserResendVerificationHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Email string `json:"email"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Email == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email is required")
		return
	}

	// Find user
	user := api.Controller.Users.GetUserByEmail(request.Email)
	if user == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	if user.Verified {
		api.exitWithError(w, http.StatusBadRequest, "Account already verified")
		return
	}

	// Generate new verification token
	if err := user.GenerateVerificationToken(); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate verification token")
		return
	}

	// Update user
	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	// Send verification email
	if api.Controller.Options.EmailServiceEnabled {
		if err := api.Controller.EmailService.SendVerificationEmail(user); err != nil {
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("Failed to send verification email: %v", err))
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"message": "Verification email sent",
	})
}

// Stripe webhook handler
func (api *Api) StripeWebhookHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Read the request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Failed to read request body")
		return
	}

	// Get the Stripe signature from headers
	stripeSignature := r.Header.Get("Stripe-Signature")
	if stripeSignature == "" {
		api.exitWithError(w, http.StatusBadRequest, "Missing Stripe signature")
		return
	}

	// Verify the webhook signature
	webhookSecret := api.Controller.Options.StripeWebhookSecret
	if webhookSecret == "" {
		api.exitWithError(w, http.StatusInternalServerError, "Webhook secret not configured")
		return
	}

	// Verify the webhook signature (ignore API version mismatch)
	stripeEvent, err := webhook.ConstructEventWithOptions(body, stripeSignature, webhookSecret, webhook.ConstructEventOptions{
		IgnoreAPIVersionMismatch: true,
	})
	if err != nil {
		log.Printf("Webhook signature verification failed: %v", err)
		api.exitWithError(w, http.StatusBadRequest, "Invalid signature")
		return
	}

	log.Printf("Stripe webhook received: %s", stripeEvent.Type)
	log.Printf("Webhook event ID: %s", stripeEvent.ID)

	// Handle different event types
	switch stripeEvent.Type {
	case "checkout.session.completed":
		log.Printf("Processing checkout.session.completed event")
		api.handleCheckoutSessionCompleted(stripeEvent)
	case "customer.subscription.created", "customer.subscription.updated":
		log.Printf("Processing subscription event: %s", stripeEvent.Type)
		// Parse the subscription to get the actual status from Stripe
		var subData stripe.Subscription
		if err := json.Unmarshal(stripeEvent.Data.Raw, &subData); err == nil {
			api.handleSubscriptionEvent(stripeEvent.Data.Raw, string(subData.Status))
		} else {
			log.Printf("Error parsing subscription event: %v", err)
		}
	case "customer.subscription.deleted":
		log.Printf("Processing subscription deleted event")
		api.handleSubscriptionEvent(stripeEvent.Data.Raw, "canceled")
	case "invoice.payment_succeeded":
		log.Printf("Processing invoice payment succeeded event")
		api.handleInvoicePaymentSucceeded(stripeEvent.Data.Raw)
	case "invoice.payment_failed":
		log.Printf("Processing invoice payment failed event")
		api.handleInvoicePaymentFailed(stripeEvent.Data.Raw)
	default:
		log.Printf("Unhandled Stripe event type: %s", stripeEvent.Type)
	}

	// Return success response
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status": "success",
	})
}

// calculatePinExpiration calculates the PIN expiration date based on subscription period end,
// adding a 2-day buffer if the subscription is active (has had at least one successful payment),
// and optionally adding grace period for failed payments.
// Returns 0 if no expiration should be set.
func (api *Api) calculatePinExpiration(sub *stripe.Subscription, isFailedPayment bool) uint64 {
	if sub == nil {
		return 0
	}

	// Get CurrentPeriodEnd - check top level first, then items array
	var periodEnd int64 = sub.CurrentPeriodEnd
	if periodEnd == 0 && len(sub.Items.Data) > 0 {
		// CurrentPeriodEnd might be in the subscription items
		// Note: SubscriptionItem doesn't have CurrentPeriodEnd field in Go SDK,
		// but we can try to get it from the raw JSON if needed
		// For now, we'll rely on fetching from Stripe if top-level is missing
		log.Printf("CurrentPeriodEnd not at top level, checking if we need to fetch from Stripe")
	}

	if periodEnd == 0 {
		return 0
	}

	// Check if subscription is active/trialing (meaning they've had at least one successful payment)
	// This includes both first payment and renewals
	hasSuccessfulPayment := sub.Status == "active" || sub.Status == "trialing"

	// If subscription is not active (no successful payment yet), don't add buffer or grace period
	if !hasSuccessfulPayment {
		return uint64(sub.CurrentPeriodEnd)
	}

	// Add 2-day buffer (hard-coded) - applies to all active subscriptions
	expiration := sub.CurrentPeriodEnd + (2 * 24 * 60 * 60) // 2 days in seconds

	// Add grace period if payment failed (only for users who have had successful payment)
	if isFailedPayment {
		gracePeriodDays := api.Controller.Options.StripeGracePeriodDays
		if gracePeriodDays > 0 {
			expiration += int64(gracePeriodDays) * 24 * 60 * 60 // Convert days to seconds
		}
	}

	return uint64(expiration)
}

// Handle subscription events (created, updated, deleted)
func (api *Api) handleSubscriptionEvent(rawData []byte, status string) {
	var subData stripe.Subscription
	err := json.Unmarshal(rawData, &subData)
	if err != nil {
		log.Printf("Error parsing subscription event: %v", err)
		return
	}

	log.Printf("Processing subscription event for customer: %s", subData.Customer.ID)
	log.Printf("Subscription ID: %s, Status: %s", subData.ID, subData.Status)
	log.Printf("Customer email: '%s'", subData.Customer.Email)
	log.Printf("Customer name: '%s'", subData.Customer.Name)

	user := api.findUserForStripeCustomer(subData.Customer.ID, subData.ID)
	if user == nil {
		log.Printf("Cannot process subscription event - user not found for customer ID: %s (subscription %s)", subData.Customer.ID, subData.ID)
		return
	}

	log.Printf("Found user: %s (ID: %d)", user.Email, user.Id)

	if skip, why := ignoreSubscriptionEvent(user, subData.ID, status); skip {
		log.Printf("Ignoring %s event for subscription %s of user %s: %s", status, subData.ID, user.Email, why)
		return
	}

	// Update user subscription status
	user.StripeSubscriptionId = subData.ID
	user.SubscriptionStatus = status

	// Always update PIN expiration based on subscription period end
	var periodEnd int64 = subData.CurrentPeriodEnd
	var sub *stripe.Subscription = &subData

	// If CurrentPeriodEnd is not at top level, try to get it from items array
	if periodEnd == 0 && len(subData.Items.Data) > 0 {
		// The Go SDK doesn't expose CurrentPeriodEnd in SubscriptionItem,
		// but we can try to extract it from the raw JSON if available
		// For now, we'll fetch from Stripe which will have the complete data
		log.Printf("CurrentPeriodEnd not at top level, will fetch from Stripe if needed")
	}

	if periodEnd == 0 {
		// CurrentPeriodEnd might not be in webhook data, fetch it from Stripe
		log.Printf("CurrentPeriodEnd not in webhook data, fetching subscription %s from Stripe", subData.ID)
		stripe.Key = api.Controller.Options.StripeSecretKey
		if stripe.Key != "" {
			fetchedSub, err := subscription.Get(subData.ID, nil)
			if err == nil && fetchedSub.CurrentPeriodEnd > 0 {
				sub = fetchedSub
				periodEnd = fetchedSub.CurrentPeriodEnd
				log.Printf("Fetched CurrentPeriodEnd from Stripe: %d", periodEnd)
			} else if err != nil {
				log.Printf("Failed to fetch subscription %s: %v", subData.ID, err)
			} else {
				log.Printf("Warning: Subscription %s has no CurrentPeriodEnd set", subData.ID)
			}
		}
	}

	// Update PIN expiration based on subscription status
	if status == "active" || status == "trialing" {
		// For active subscriptions, always apply the 2-day buffer
		// Even if scheduled to cancel at period end, the subscription is still active until then
		user.PinExpiresAt = api.calculatePinExpiration(sub, false)
		if user.PinExpiresAt > 0 {
			if sub.CancelAtPeriodEnd {
				log.Printf("Set PIN expiration to %d (with 2-day buffer) for active subscription scheduled to cancel at period end", user.PinExpiresAt)
			} else {
				log.Printf("Set PIN expiration to %d (Unix timestamp) for status: %s", user.PinExpiresAt, status)
			}
		} else {
			log.Printf("Warning: Subscription status is %s but no period end date found", status)
		}
	} else if status == "canceled" {
		// For canceled subscriptions, check if it was canceled immediately or at period end
		// If canceled immediately (ended_at is set), expire immediately
		// If canceled at period end (ended_at is null), set to CurrentPeriodEnd
		if sub.EndedAt > 0 {
			// Canceled immediately - expire right now
			user.PinExpiresAt = uint64(time.Now().Unix())
			log.Printf("Set PIN expiration to current time (immediate expiration) for immediately canceled subscription")
		} else if periodEnd > 0 {
			// Canceled at period end - set to period end with NO buffer and NO grace period
			user.PinExpiresAt = uint64(periodEnd)
			log.Printf("Set PIN expiration to CurrentPeriodEnd %d (no buffer, no grace period) for canceled-at-period-end subscription", user.PinExpiresAt)
		} else {
			user.PinExpiresAt = 0
			log.Printf("Cleared PIN expiration - canceled subscription has no period end date")
		}
	} else if status == "unpaid" {
		// For unpaid status, check if they've had successful payments before
		// If yes, give them buffer + grace period. If no, expire immediately.
		hasHadSuccessfulPayment := sub.CurrentPeriodStart > 0 && sub.Created > 0 && sub.CurrentPeriodStart != sub.Created

		if hasHadSuccessfulPayment {
			// They've had successful payments before (renewal failed) - give buffer + grace period
			user.PinExpiresAt = api.calculatePinExpiration(sub, true) // true = isFailedPayment
			if user.PinExpiresAt > 0 {
				log.Printf("Set PIN expiration to %d (with buffer + grace period) for unpaid subscription (had successful payments before)", user.PinExpiresAt)
			}
		} else {
			// No successful payments before - expire immediately (set to current time)
			user.PinExpiresAt = uint64(time.Now().Unix())
			log.Printf("Set PIN expiration to current time (immediate expiration) for unpaid subscription (no successful payments before)")
		}
	} else if status == "incomplete_expired" {
		// Incomplete expired means initial payment never completed - expire immediately
		user.PinExpiresAt = uint64(time.Now().Unix())
		log.Printf("Set PIN expiration to current time (immediate expiration) for incomplete_expired subscription")
	} else {
		// For other statuses (past_due, incomplete, etc.), still set expiration if we have it
		user.PinExpiresAt = api.calculatePinExpiration(sub, false)
		if user.PinExpiresAt > 0 {
			log.Printf("Set PIN expiration to %d (Unix timestamp) for status: %s", user.PinExpiresAt, status)
		}
	}

	// Reconcile paid ("all_users" billing) memberships with the subscription so
	// Billing-Portal add/remove syncs back into userGroupIds. On cancellation,
	// drop those paid memberships (free/group_admin memberships are preserved).
	if status == "canceled" || status == "incomplete_expired" {
		for _, gid := range user.GroupIds() {
			if g := api.Controller.UserGroups.Get(gid); g != nil && g.BillingEnabled && g.BillingMode == "all_users" {
				user.RemoveGroup(gid)
			}
		}
		// Return the user to any fallback tiers now that nothing paid is left.
		api.applyFallbackGroups(user)
	} else {
		recSub := sub
		if recSub.Items == nil || len(recSub.Items.Data) == 0 {
			stripe.Key = api.Controller.Options.StripeSecretKey
			if stripe.Key != "" {
				if fetched, err := subscription.Get(subData.ID, nil); err == nil {
					recSub = fetched
				}
			}
		}
		api.reconcilePaidMembershipsFromSubscription(user, recSub)
	}

	// Save changes to database
	api.Controller.Users.Update(user)
	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		log.Printf("Failed to update user subscription status: %v", err)
		return
	}

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	// If this is an admin in an admin-managed billing group, sync subscription status to all group users
	// This should happen for ALL webhook events (active, canceled, past_due, unpaid, etc.)
	if user.IsGroupAdmin {
		api.syncGroupAdminSubscriptionToAllUsers(user)
	}

	log.Printf("Updated user %s subscription status to: %s", user.Email, status)
}

// Handle successful invoice payment
func (api *Api) handleInvoicePaymentSucceeded(rawData []byte) {
	var invoice stripe.Invoice
	err := json.Unmarshal(rawData, &invoice)
	if err != nil {
		log.Printf("Error parsing invoice event: %v", err)
		return
	}

	log.Printf("Processing invoice payment succeeded for customer: %s", invoice.Customer.ID)

	invoiceSubscriptionID := invoiceSubscriptionID(rawData, &invoice)
	if invoiceSubscriptionID != "" {
		invoice.Subscription = &stripe.Subscription{ID: invoiceSubscriptionID}
	}
	user := api.findUserForStripeCustomer(invoice.Customer.ID, invoiceSubscriptionID)
	if user == nil {
		log.Printf("Cannot process invoice payment event - user not found for customer ID: %s (subscription %s)", invoice.Customer.ID, invoiceSubscriptionID)
		return
	}

	log.Printf("Found user: %s (ID: %d)", user.Email, user.Id)

	if ignoreInvoiceEvent(user, invoiceSubscriptionID) {
		log.Printf("Ignoring paid invoice %s for subscription %s: user %s's current subscription %s is still %s", invoice.ID, invoiceSubscriptionID, user.Email, user.StripeSubscriptionId, user.SubscriptionStatus)
		return
	}

	// Without a subscription to read, a paid invoice is taken as a paid
	// renewal. With one, the status comes from the subscription below.
	if invoiceSubscriptionID == "" && !isPlanChangeInvoice(&invoice) {
		user.SubscriptionStatus = "active"
	}

	// Always update PIN expiration - fetch subscription to get period end date
	if invoice.Subscription != nil && invoice.Subscription.ID != "" {
		// Set Stripe API key
		stripe.Key = api.Controller.Options.StripeSecretKey
		if stripe.Key != "" {
			sub, err := subscription.Get(invoice.Subscription.ID, nil)
			if err == nil {
				// The status comes from the subscription: a trial's $0 invoice
				// keeps "trialing", a paid plan change leaves a past_due
				// renewal past_due, and paying an invoice of a subscription
				// that already ended restores nothing.
				status, ok := statusAfterPaidInvoice(sub)
				if !ok {
					log.Printf("Invoice %s was paid but subscription %s is %s: access for user %s is unchanged", invoice.ID, sub.ID, status, user.Email)
					return
				}
				user.SubscriptionStatus = status
				user.PinExpiresAt = api.calculatePinExpiration(sub, false)
				if user.PinExpiresAt > 0 {
					log.Printf("Set PIN expiration to %d (Unix timestamp) from successful invoice payment", user.PinExpiresAt)
				} else {
					log.Printf("Warning: Subscription %s has no CurrentPeriodEnd set", invoice.Subscription.ID)
				}
			} else {
				log.Printf("Failed to fetch subscription %s: %v", invoice.Subscription.ID, err)
			}
		}
	}

	// Save changes to database
	api.Controller.Users.Update(user)
	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		log.Printf("Failed to update user subscription status: %v", err)
		return
	}

	// If this is an admin in an admin-managed billing group, sync subscription status to all group users
	if user.IsGroupAdmin {
		api.syncGroupAdminSubscriptionToAllUsers(user)
	}

	log.Printf("Updated user %s subscription status to active after successful payment", user.Email)
}

// Handle failed invoice payment
func (api *Api) handleInvoicePaymentFailed(rawData []byte) {
	var invoice stripe.Invoice
	err := json.Unmarshal(rawData, &invoice)
	if err != nil {
		log.Printf("Error parsing invoice event: %v", err)
		return
	}

	log.Printf("=== DEBUG: Processing invoice payment failed ===")
	log.Printf("DEBUG: Invoice ID: %s", invoice.ID)
	log.Printf("DEBUG: Customer ID: %s", invoice.Customer.ID)
	log.Printf("DEBUG: Customer Email: %s", invoice.Customer.Email)
	if id := invoiceSubscriptionID(rawData, &invoice); id != "" {
		invoice.Subscription = &stripe.Subscription{ID: id}
		log.Printf("DEBUG: Subscription ID: %s", id)
	} else {
		log.Printf("DEBUG: No subscription in invoice")
	}
	log.Printf("DEBUG: Invoice Amount: %d", invoice.AmountDue)
	log.Printf("DEBUG: Invoice Status: %s", invoice.Status)

	// A failed plan-change charge (an upgrade billed mid-cycle) is rejected
	// without changing the plan, so the subscription is still in good standing.
	// Marking the user past_due here would put everything they already paid
	// for into the grace period over an upgrade that never happened.
	if isPlanChangeInvoice(&invoice) {
		log.Printf("Ignoring failed plan-change invoice %s: the change was not applied and the subscription is unaffected", invoice.ID)
		return
	}

	// The first payment of a new subscription failed: Checkout shows the
	// error and nothing was granted yet, so the account is left as it is. The
	// subscription itself stays incomplete and expires after a day.
	if invoice.BillingReason == stripe.InvoiceBillingReasonSubscriptionCreate {
		log.Printf("Ignoring failed first payment on invoice %s: the new subscription never started, so the account is unchanged", invoice.ID)
		return
	}

	invoiceSubscriptionID := ""
	if invoice.Subscription != nil {
		invoiceSubscriptionID = invoice.Subscription.ID
	}
	user := api.findUserForStripeCustomer(invoice.Customer.ID, invoiceSubscriptionID)
	if user == nil {
		log.Printf("DEBUG: Cannot process invoice payment event - user not found for customer ID: %s (subscription %s)", invoice.Customer.ID, invoiceSubscriptionID)
		return
	}

	log.Printf("DEBUG: Found user: %s (ID: %d)", user.Email, user.Id)
	if ignoreInvoiceEvent(user, invoiceSubscriptionID) {
		log.Printf("Ignoring failed invoice %s for subscription %s: user %s's current subscription %s is still %s", invoice.ID, invoiceSubscriptionID, user.Email, user.StripeSubscriptionId, user.SubscriptionStatus)
		return
	}
	log.Printf("DEBUG: User current subscription status: %s", user.SubscriptionStatus)
	log.Printf("DEBUG: User current PIN expiration: %d", user.PinExpiresAt)
	log.Printf("DEBUG: User Stripe customer ID: %s", user.StripeCustomerId)
	log.Printf("DEBUG: User Stripe subscription ID: %s", user.StripeSubscriptionId)

	// Read the subscription before touching the user: this may have been the
	// last retry, in which case Stripe has already canceled the subscription.
	var failedSub *stripe.Subscription
	var failedSubErr error
	if invoiceSubscriptionID != "" && api.Controller.Options.StripeSecretKey != "" {
		stripe.Key = api.Controller.Options.StripeSecretKey
		failedSub, failedSubErr = subscription.Get(invoiceSubscriptionID, nil)
		if failedSubErr != nil {
			failedSub = nil
		}
	}
	if failedInvoiceOfEndedSubscription(user, invoiceSubscriptionID, failedSub) {
		log.Printf("Ignoring failed invoice %s: subscription %s of user %s has already ended, and its cancellation event sets the status", invoice.ID, invoiceSubscriptionID, user.Email)
		return
	}

	// Update subscription status to past_due
	user.SubscriptionStatus = "past_due"
	log.Printf("DEBUG: Updated user subscription status to: past_due")

	// Still update PIN expiration if subscription exists (subscription might still be active but past_due)
	// This is a failed payment, so we'll add grace period if user has had successful payment or trial
	if invoice.Subscription != nil && invoice.Subscription.ID != "" {
		// Set Stripe API key
		stripe.Key = api.Controller.Options.StripeSecretKey
		if stripe.Key != "" {
			sub, err := failedSub, failedSubErr
			if err == nil {
				log.Printf("=== DEBUG: Fetched subscription from Stripe ===")
				log.Printf("DEBUG: Subscription ID: %s", sub.ID)
				log.Printf("DEBUG: Subscription Status: %s", sub.Status)
				log.Printf("DEBUG: Subscription Created: %d", sub.Created)
				log.Printf("DEBUG: Subscription TrialEnd: %d", sub.TrialEnd)
				log.Printf("DEBUG: Subscription CurrentPeriodStart: %d", sub.CurrentPeriodStart)
				log.Printf("DEBUG: Subscription CurrentPeriodEnd: %d", sub.CurrentPeriodEnd)
				log.Printf("DEBUG: Subscription CancelAtPeriodEnd: %v", sub.CancelAtPeriodEnd)
				log.Printf("DEBUG: Subscription EndedAt: %d", sub.EndedAt)

				// Check if user had actual successful payments (not just trial)
				// Grace period is only for users who have actually paid before
				// If they only had a trial and payment fails after trial, no grace period
				hadSuccessfulPayment := false
				log.Printf("DEBUG: Checking if user had successful payment...")

				// Note: When payment fails, status is typically "past_due" or "incomplete_expired", not "active"
				// But check anyway in case of timing edge cases
				if sub.Status == "active" {
					// Status is active means they've had successful payment (shouldn't happen on payment failure, but check anyway)
					hadSuccessfulPayment = true
					log.Printf("DEBUG: ✓ Subscription %s is active - user had successful payment", sub.ID)
				} else if sub.TrialEnd > 0 && sub.CurrentPeriodStart > 0 {
					log.Printf("DEBUG: Subscription has trial (TrialEnd: %d) and CurrentPeriodStart: %d", sub.TrialEnd, sub.CurrentPeriodStart)
					// If they had a trial, check if they've had successful payments after trial ended
					// When trial ends and payment succeeds, CurrentPeriodStart is set to start of paid period
					// When payment fails after trial, CurrentPeriodStart might be close to TrialEnd
					// If CurrentPeriodStart is significantly after TrialEnd (more than billing period length),
					// they've completed at least one full paid billing period
					// Note: This is conservative - requires at least 1 day difference to account for edge cases
					// where CurrentPeriodStart might be set slightly after TrialEnd even on payment failure
					daysSinceTrialEnd := float64(sub.CurrentPeriodStart-sub.TrialEnd) / 86400.0
					log.Printf("DEBUG: Days since trial end: %.2f (CurrentPeriodStart: %d, TrialEnd: %d)", daysSinceTrialEnd, sub.CurrentPeriodStart, sub.TrialEnd)
					if daysSinceTrialEnd > 1.0 {
						// They've been in paid period for more than 1 day - had successful payment
						// This indicates they completed at least one billing period after trial
						hadSuccessfulPayment = true
						log.Printf("DEBUG: ✓ Subscription %s has completed paid periods (%.2f days after trial) - user had successful payment", sub.ID, daysSinceTrialEnd)
					} else {
						// CurrentPeriodStart is close to or before TrialEnd - no successful payment yet
						// This includes trial users whose first payment failed immediately after trial
						log.Printf("DEBUG: ✗ Subscription %s had trial (ended: %d) but no successful payment (%.2f days after trial) - no grace period", sub.ID, sub.TrialEnd, daysSinceTrialEnd)
					}
				} else if sub.CurrentPeriodStart > 0 && sub.Created > 0 && sub.CurrentPeriodStart > sub.Created {
					log.Printf("DEBUG: Subscription has no trial, checking period start vs creation")
					log.Printf("DEBUG: CurrentPeriodStart: %d, Created: %d", sub.CurrentPeriodStart, sub.Created)
					// No trial period, but they've completed at least one billing period (had successful payment)
					// Check if period start is significantly after creation (more than 1 day)
					daysSinceCreation := float64(sub.CurrentPeriodStart-sub.Created) / 86400.0
					log.Printf("DEBUG: Days since creation: %.2f", daysSinceCreation)
					if daysSinceCreation > 1.0 {
						hadSuccessfulPayment = true
						log.Printf("DEBUG: ✓ Subscription %s has completed billing periods (%.2f days after creation) - user had successful payment", sub.ID, daysSinceCreation)
					} else {
						log.Printf("DEBUG: ✗ Subscription %s period start is close to creation (%.2f days) - likely no successful payment yet - no grace period", sub.ID, daysSinceCreation)
					}
				} else {
					log.Printf("DEBUG: ✗ Subscription %s has no indicators of successful payment - no grace period", sub.ID)
					log.Printf("DEBUG:   Status: %s, TrialEnd: %d, CurrentPeriodStart: %d, Created: %d", sub.Status, sub.TrialEnd, sub.CurrentPeriodStart, sub.Created)
				}

				log.Printf("DEBUG: Final decision - hadSuccessfulPayment: %v", hadSuccessfulPayment)

				if hadSuccessfulPayment {
					// User had successful payment(s) - give them grace period
					log.Printf("DEBUG: User had successful payment - granting grace period")
					// Note: calculatePinExpiration checks if status is active/trialing, but after payment fails
					// status becomes past_due, so we need to manually calculate with grace period
					if sub.CurrentPeriodEnd > 0 {
						// Add 2-day buffer (same as calculatePinExpiration)
						expiration := int64(sub.CurrentPeriodEnd) + (2 * 24 * 60 * 60) // 2 days in seconds
						log.Printf("DEBUG: CurrentPeriodEnd: %d, adding 2-day buffer: %d", sub.CurrentPeriodEnd, expiration)

						// Add grace period for failed payment
						gracePeriodDays := api.Controller.Options.StripeGracePeriodDays
						log.Printf("DEBUG: Configured grace period days: %d", gracePeriodDays)
						if gracePeriodDays > 0 {
							expiration += int64(gracePeriodDays) * 24 * 60 * 60 // Convert days to seconds
							log.Printf("DEBUG: Added grace period: %d days, final expiration: %d", gracePeriodDays, expiration)
						}

						user.PinExpiresAt = uint64(expiration)
						log.Printf("DEBUG: ✓ Set PIN expiration to %d (Unix timestamp: %s) - includes 2-day buffer + %d-day grace period", user.PinExpiresAt, time.Unix(int64(user.PinExpiresAt), 0).Format(time.RFC3339), gracePeriodDays)
					} else {
						log.Printf("DEBUG: No CurrentPeriodEnd available, using grace period from now")
						// No CurrentPeriodEnd - use grace period from now
						gracePeriodDays := api.Controller.Options.StripeGracePeriodDays
						log.Printf("DEBUG: Configured grace period days: %d", gracePeriodDays)
						if gracePeriodDays > 0 {
							user.PinExpiresAt = uint64(time.Now().Unix() + int64(gracePeriodDays)*24*60*60)
							log.Printf("DEBUG: ✓ Set PIN expiration to %d (current time + %d-day grace period: %s)", user.PinExpiresAt, gracePeriodDays, time.Unix(int64(user.PinExpiresAt), 0).Format(time.RFC3339))
						} else {
							user.PinExpiresAt = uint64(time.Now().Unix())
							log.Printf("DEBUG: ✗ Set PIN expiration to current time (no grace period configured)")
						}
					}
				} else {
					// No successful payment - expire immediately (includes trial users who fail first payment)
					log.Printf("DEBUG: User had no successful payment - expiring immediately")
					user.PinExpiresAt = uint64(time.Now().Unix())
					log.Printf("DEBUG: ✗ Set PIN expiration to current time (immediate expiration) - Unix: %d, Time: %s", user.PinExpiresAt, time.Unix(int64(user.PinExpiresAt), 0).Format(time.RFC3339))
				}
			} else {
				log.Printf("Failed to fetch subscription %s: %v", invoice.Subscription.ID, err)
				// If we can't fetch subscription, expire immediately to be safe
				user.PinExpiresAt = uint64(time.Now().Unix())
				log.Printf("Cannot verify subscription status - setting PIN expiration to current time (immediate expiration)")
			}
		} else {
			// No Stripe API key - expire immediately to be safe
			user.PinExpiresAt = uint64(time.Now().Unix())
			log.Printf("Stripe API key not configured - setting PIN expiration to current time (immediate expiration)")
		}
	} else {
		// No subscription - expire immediately
		user.PinExpiresAt = uint64(time.Now().Unix())
		log.Printf("No subscription in invoice - setting PIN expiration to current time (immediate expiration)")
	}

	// Save changes to database
	api.Controller.Users.Update(user)
	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		log.Printf("Failed to update user subscription status: %v", err)
		return
	}

	// If this is an admin in an admin-managed billing group, sync subscription status to all group users
	if user.IsGroupAdmin {
		api.syncGroupAdminSubscriptionToAllUsers(user)
	}

	log.Printf("=== DEBUG: Final outcome for user %s ===", user.Email)
	log.Printf("DEBUG: Subscription Status: %s", user.SubscriptionStatus)
	log.Printf("DEBUG: PIN Expiration: %d (Unix) = %s", user.PinExpiresAt, time.Unix(int64(user.PinExpiresAt), 0).Format(time.RFC3339))
	log.Printf("DEBUG: Stripe Customer ID: %s", user.StripeCustomerId)
	log.Printf("DEBUG: Stripe Subscription ID: %s", user.StripeSubscriptionId)
	log.Printf("=== DEBUG: End invoice payment failed processing ===")
	log.Printf("Updated user %s subscription status to past_due after failed payment", user.Email)
}

func checkoutSessionCustomerID(session *stripe.CheckoutSession) string {
	if session == nil || session.Customer == nil {
		return ""
	}
	return session.Customer.ID
}

func checkoutSessionSubscriptionID(session *stripe.CheckoutSession) string {
	if session == nil || session.Subscription == nil {
		return ""
	}
	return session.Subscription.ID
}

// resolveUserFromCheckoutSession finds the local user when CustomerEmail is empty (e.g. checkout with an existing Stripe customer).
func (api *Api) resolveUserFromCheckoutSession(session *stripe.CheckoutSession) *User {
	if session == nil {
		return nil
	}
	if ref := strings.TrimSpace(session.ClientReferenceID); ref != "" {
		if id, err := strconv.ParseUint(ref, 10, 64); err == nil {
			if u := api.Controller.Users.GetUserById(id); u != nil {
				return u
			}
		}
	}
	email := strings.TrimSpace(session.CustomerEmail)
	if email != "" {
		if u := api.Controller.Users.GetUserByEmail(NormalizeEmail(email)); u != nil {
			return u
		}
	}
	if session.CustomerDetails != nil {
		if em := strings.TrimSpace(session.CustomerDetails.Email); em != "" {
			if u := api.Controller.Users.GetUserByEmail(NormalizeEmail(em)); u != nil {
				return u
			}
		}
	}
	customerID := checkoutSessionCustomerID(session)
	if customerID != "" {
		if u := api.Controller.Users.GetUserByStripeCustomerId(customerID); u != nil {
			return u
		}
	}
	if session.Metadata != nil {
		if uidStr := strings.TrimSpace(session.Metadata["rdio_user_id"]); uidStr != "" {
			if id, err := strconv.ParseUint(uidStr, 10, 64); err == nil {
				if u := api.Controller.Users.GetUserById(id); u != nil {
					return u
				}
			}
		}
		if em := strings.TrimSpace(session.Metadata["rdio_user_email"]); em != "" {
			if u := api.Controller.Users.GetUserByEmail(NormalizeEmail(em)); u != nil {
				return u
			}
		}
	}
	if customerID != "" && api.Controller.Options.StripeSecretKey != "" {
		stripe.Key = api.Controller.Options.StripeSecretKey
		c, err := customer.Get(customerID, nil)
		if err != nil {
			log.Printf("resolveUserFromCheckoutSession: Stripe customer.Get %s: %v", customerID, err)
			return nil
		}
		if em := strings.TrimSpace(c.Email); em != "" {
			return api.Controller.Users.GetUserByEmail(NormalizeEmail(em))
		}
	}
	return nil
}

// Handle checkout session completed
// groupForPriceId returns the billing-enabled group whose pricing options
// include the given Stripe price. Price IDs are required to be unique per group.
func (api *Api) groupForPriceId(priceId string) *UserGroup {
	if priceId == "" {
		return nil
	}
	for _, g := range api.Controller.UserGroups.GetAll() {
		if g == nil || !g.BillingEnabled {
			continue
		}
		for _, opt := range g.GetPricingOptions() {
			if opt.PriceId == priceId {
				return g
			}
		}
	}
	return nil
}

// reconcilePaidMembershipsFromSubscription rewrites the user's paid
// ("all_users" billing) memberships to exactly match the line items on their
// combined subscription, preserving free and group_admin memberships. Call
// after any subscription change (checkout, add/remove, webhook).
func (api *Api) reconcilePaidMembershipsFromSubscription(user *User, sub *stripe.Subscription) {
	if user == nil || sub == nil {
		return
	}
	paid := map[uint64]bool{}
	if sub.Items != nil {
		for _, item := range sub.Items.Data {
			if item == nil || item.Price == nil {
				continue
			}
			if g := api.groupForPriceId(item.Price.ID); g != nil && g.BillingMode == "all_users" {
				paid[g.Id] = true
			}
		}
	}
	// Keep every membership that is NOT an all_users-billing group (free +
	// group_admin), then re-add exactly the groups still on the subscription.
	next := []uint64{}
	for _, gid := range user.GroupIds() {
		g := api.Controller.UserGroups.Get(gid)
		if g != nil && g.BillingEnabled && g.BillingMode == "all_users" {
			continue
		}
		next = append(next, gid)
	}
	for gid := range paid {
		next = append(next, gid)
	}
	user.SetGroupIds(next)
	// Swap fallback tiers (e.g. the free tier) out while paid tiers are held,
	// and back in once none are left.
	api.applyFallbackGroups(user)
	api.recordBundleIssues(user, sub)
}

func (api *Api) handleCheckoutSessionCompleted(event stripe.Event) {
	var session stripe.CheckoutSession
	err := json.Unmarshal(event.Data.Raw, &session)
	if err != nil {
		log.Printf("Error parsing checkout session: %v", err)
		return
	}
	// The Stripe account is shared with other products (ThinLine 911 text
	// credits, app top-ups) whose one-time checkouts carry the buyer's email;
	// matching those to a scanner user would expire their PIN.
	if session.Mode != stripe.CheckoutSessionModeSubscription {
		log.Printf("Ignoring %s-mode checkout session %s (not a scanner subscription)", session.Mode, session.ID)
		return
	}

	log.Printf("=== DEBUG: Checkout session completed ===")
	log.Printf("DEBUG: Email: %s", session.CustomerEmail)
	log.Printf("DEBUG: Session ID: %s", session.ID)
	customerID := checkoutSessionCustomerID(&session)
	subscriptionID := checkoutSessionSubscriptionID(&session)
	log.Printf("DEBUG: Customer ID: %s", customerID)
	log.Printf("DEBUG: Subscription ID: %s", subscriptionID)
	log.Printf("DEBUG: ClientReferenceID: %s", session.ClientReferenceID)
	log.Printf("DEBUG: Payment Status: %s", session.PaymentStatus)
	log.Printf("DEBUG: Session Status: %s", session.Status)
	log.Printf("DEBUG: Session Mode: %s", session.Mode)

	user := api.resolveUserFromCheckoutSession(&session)
	if user == nil {
		log.Printf("DEBUG: ✗ User not found for checkout session (email=%q customer=%q ref=%q)", session.CustomerEmail, customerID, session.ClientReferenceID)
		return
	}

	log.Printf("DEBUG: Found user: %s (ID: %d)", user.Email, user.Id)
	log.Printf("DEBUG: User current subscription status: %s", user.SubscriptionStatus)
	log.Printf("DEBUG: User current PIN expiration: %d", user.PinExpiresAt)
	log.Printf("DEBUG: User Stripe customer ID: %s", user.StripeCustomerId)
	log.Printf("DEBUG: User Stripe subscription ID: %s", user.StripeSubscriptionId)

	// Verify payment and subscription status before activating account
	// checkout.session.completed can fire even when payment fails
	// We need to check both payment_status and subscription status
	var sub *stripe.Subscription

	// Check payment status: "paid" or "no_payment_required" are valid
	// "unpaid" is acceptable only if subscription has a trial period (will be verified below)
	log.Printf("DEBUG: Checking payment status: %s", session.PaymentStatus)
	if session.PaymentStatus != "paid" && session.PaymentStatus != "no_payment_required" && session.PaymentStatus != "unpaid" {
		log.Printf("DEBUG: ✗ Payment not successful (PaymentStatus: %s). User account will NOT be activated.", session.PaymentStatus)
		// Update Stripe customer ID if available, but do not activate account
		if customerID != "" {
			user.StripeCustomerId = customerID
		}
		user.SubscriptionStatus = "incomplete"
		// Expire PIN immediately if payment failed
		user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // Set to 1 day ago to ensure it's expired
		api.Controller.Users.Update(user)
		if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
			log.Printf("Failed to update user after failed payment: %v", err)
		} else {
			log.Printf("Updated user %s: payment failed, account not activated", user.Email)
		}
		return
	}

	// Verify subscription status - this is the critical check
	if subscriptionID != "" {
		// Set Stripe API key
		stripe.Key = api.Controller.Options.StripeSecretKey
		if stripe.Key != "" {
			fetchedSub, err := subscription.Get(subscriptionID, nil)
			if err != nil {
				log.Printf("DEBUG: ✗ Failed to fetch subscription %s: %v", subscriptionID, err)
				log.Printf("DEBUG: Cannot verify subscription status. User account will NOT be activated.")
				// Update Stripe customer ID if available, but do not activate account
				if customerID != "" {
					user.StripeCustomerId = customerID
				}
				user.SubscriptionStatus = "incomplete"
				user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // Set to 1 day ago to ensure it's expired
				api.Controller.Users.Update(user)
				if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
					log.Printf("Failed to update user: %v", err)
				}
				return
			}
			sub = fetchedSub
			log.Printf("=== DEBUG: Fetched subscription from Stripe ===")
			log.Printf("DEBUG: Subscription ID: %s", sub.ID)
			log.Printf("DEBUG: Subscription Status: %s", sub.Status)
			log.Printf("DEBUG: Subscription Created: %d", sub.Created)
			log.Printf("DEBUG: Subscription TrialEnd: %d", sub.TrialEnd)
			log.Printf("DEBUG: Subscription CurrentPeriodStart: %d", sub.CurrentPeriodStart)
			log.Printf("DEBUG: Subscription CurrentPeriodEnd: %d", sub.CurrentPeriodEnd)
			log.Printf("DEBUG: Subscription CancelAtPeriodEnd: %v", sub.CancelAtPeriodEnd)

			// Only activate if subscription is active or trialing (not incomplete, incomplete_expired, past_due, etc.)
			log.Printf("DEBUG: Checking subscription status for activation...")
			if sub.Status != "active" && sub.Status != "trialing" {
				log.Printf("DEBUG: ✗ Subscription %s status is %s (not active or trialing). Payment status: %s. User account will NOT be activated.", sub.ID, sub.Status, session.PaymentStatus)
				// Update Stripe customer ID and subscription ID, but do not activate account
				user.StripeCustomerId = customerID
				user.StripeSubscriptionId = subscriptionID
				user.SubscriptionStatus = string(sub.Status)
				user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // Set to 1 day ago to ensure it's expired
				api.Controller.Users.Update(user)
				if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
					log.Printf("Failed to update user: %v", err)
				} else {
					log.Printf("Updated user %s: subscription status %s, account not activated", user.Email, sub.Status)
				}
				return
			}

			// If payment status is "unpaid" but subscription is trialing, that's valid (trial period)
			if session.PaymentStatus == "unpaid" && sub.Status == "trialing" {
				log.Printf("DEBUG: ✓ Subscription %s is in trial period (trialing status). Account will be activated.", sub.ID)
			}
			log.Printf("DEBUG: ✓ Subscription status check passed - account will be activated")
		} else {
			log.Printf("Stripe API key not configured. Cannot verify subscription status. User account will not be activated.")
			if customerID != "" {
				user.StripeCustomerId = customerID
			}
			user.SubscriptionStatus = "incomplete"
			user.PinExpiresAt = uint64(time.Now().Unix() - 86400)
			api.Controller.Users.Update(user)
			if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
				log.Printf("Failed to update user: %v", err)
			}
			return
		}
	} else {
		// No subscription ID means this shouldn't happen for subscription checkouts
		log.Printf("No subscription ID in checkout session %s. User account will not be activated.", session.ID)
		if customerID != "" {
			user.StripeCustomerId = customerID
		}
		user.SubscriptionStatus = "incomplete"
		user.PinExpiresAt = uint64(time.Now().Unix() - 86400)
		api.Controller.Users.Update(user)
		if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
			log.Printf("Failed to update user: %v", err)
		}
		return
	}

	// If the user has a different prior subscription, cancel it ONLY when it is
	// not still active/trialing — a valid combined subscription must not be nuked
	// on a return checkout. (Adding tiers to an active sub goes through the
	// self-service add endpoint, not a fresh checkout.)
	// Reaching a fresh Checkout means a replace (first-time subscribe, lapsed
	// re-subscribe, or Change Plan) — self-service tier ADDs never come through
	// Checkout for a user with an active subscription (they use the add endpoint
	// / subscription items). So always cancel any different prior subscription to
	// avoid orphaning it and double-billing.
	oldSubscriptionId := user.StripeSubscriptionId
	if oldSubscriptionId != "" && oldSubscriptionId != subscriptionID {
		stripe.Key = api.Controller.Options.StripeSecretKey
		if stripe.Key != "" {
			if _, err := subscription.Cancel(oldSubscriptionId, nil); err != nil {
				log.Printf("Warning: Failed to cancel old subscription %s for user %s: %v", oldSubscriptionId, user.Email, err)
			} else {
				log.Printf("Canceled prior subscription %s for user %s before activating new %s", oldSubscriptionId, user.Email, subscriptionID)
			}
		}
	}

	// Payment was successful and subscription is active/trialing - activate account
	log.Printf("DEBUG: ✓ Payment and subscription verification passed - activating account")
	user.StripeCustomerId = customerID
	user.StripeSubscriptionId = subscriptionID
	user.SubscriptionStatus = "active"
	log.Printf("DEBUG: Updated user Stripe customer ID: %s", user.StripeCustomerId)
	log.Printf("DEBUG: Updated user Stripe subscription ID: %s", user.StripeSubscriptionId)
	log.Printf("DEBUG: Updated user subscription status: %s", user.SubscriptionStatus)

	// Update PIN expiration - fetch subscription to get period end date
	if sub != nil {
		user.PinExpiresAt = api.calculatePinExpiration(sub, false)
		if user.PinExpiresAt > 0 {
			log.Printf("DEBUG: ✓ Set PIN expiration to %d (Unix timestamp: %s) from checkout", user.PinExpiresAt, time.Unix(int64(user.PinExpiresAt), 0).Format(time.RFC3339))
		} else {
			log.Printf("DEBUG: ⚠ Warning: Subscription %s has no CurrentPeriodEnd set", subscriptionID)
		}
		// Sync paid memberships from the (possibly multi-item) subscription.
		api.reconcilePaidMembershipsFromSubscription(user, sub)
	} else {
		log.Printf("DEBUG: ⚠ No subscription object available for PIN expiration calculation")
	}

	log.Printf("DEBUG: Final user state - Customer: %s, Subscription: %s, Status: %s, PIN Expires: %d",
		user.StripeCustomerId, user.StripeSubscriptionId, user.SubscriptionStatus, user.PinExpiresAt)

	// Save to database
	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		log.Printf("Failed to update user after checkout completion: %v", err)
		return
	}

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	// One-time mobile app welcome email (skipped if already sent or email disabled)
	api.sendMobileWelcomeEmailOnce(user)

	// If this is an admin in an admin-managed billing group, sync subscription status to all group users
	if user.IsGroupAdmin {
		api.syncGroupAdminSubscriptionToAllUsers(user)
	}

	log.Printf("=== DEBUG: Final outcome for user %s ===", user.Email)
	log.Printf("DEBUG: Subscription Status: %s", user.SubscriptionStatus)
	log.Printf("DEBUG: PIN Expiration: %d (Unix) = %s", user.PinExpiresAt, time.Unix(int64(user.PinExpiresAt), 0).Format(time.RFC3339))
	log.Printf("DEBUG: Stripe Customer ID: %s", user.StripeCustomerId)
	log.Printf("DEBUG: Stripe Subscription ID: %s", user.StripeSubscriptionId)
	log.Printf("=== DEBUG: End checkout session completed processing ===")
	log.Printf("User %s subscription activated after checkout completion", user.Email)
}

// Create Stripe checkout session
func (api *Api) CreateCheckoutSessionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		PriceId string `json:"priceId"` // legacy single-tier form
		Items   []struct {
			GroupId uint64 `json:"groupId"`
			PriceId string `json:"priceId"`
		} `json:"items"` // multi-tier form: one entry per paid group
		Email      string `json:"email"`
		SuccessUrl string `json:"successUrl"`
		CancelUrl  string `json:"cancelUrl"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate input
	if request.Email == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email is required")
		return
	}

	// Set Stripe API key
	stripe.Key = api.Controller.Options.StripeSecretKey

	// Find user by email to get their Stripe customer ID and group
	user := api.Controller.Users.GetUserByEmail(request.Email)
	if user == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	// Normalize the legacy single priceId into one item on the user's primary group.
	type checkoutReqItem struct {
		groupId uint64
		priceId string
	}
	reqItems := []checkoutReqItem{}
	for _, it := range request.Items {
		reqItems = append(reqItems, checkoutReqItem{groupId: it.GroupId, priceId: it.PriceId})
	}
	if len(reqItems) == 0 && request.PriceId != "" {
		reqItems = append(reqItems, checkoutReqItem{groupId: user.UserGroupId, priceId: request.PriceId})
	}
	if len(reqItems) == 0 {
		api.exitWithError(w, http.StatusBadRequest, "Nothing to checkout")
		return
	}

	// Validate every item: group must be a self-billable, billing-enabled group
	// whose pricing options include the price. Reject duplicate prices (they map
	// ambiguously back to groups). Determine tax (automatic wins) and trial (max).
	lineItems := []*stripe.CheckoutSessionLineItemParams{}
	anyAutomaticTax := false
	maxTrialDays := 0
	seenPrice := map[string]bool{}
	groupIds := []string{}
	type resolvedLine struct {
		group   *UserGroup
		priceId string
		taxMode string
	}
	resolved := []resolvedLine{}
	for _, it := range reqItems {
		group := api.Controller.UserGroups.Get(it.groupId)
		if group == nil || !group.BillingEnabled || !group.IsSelfBillable() {
			api.exitWithError(w, http.StatusBadRequest, "Invalid or non-self-billable tier in checkout")
			return
		}
		trialDays := -1
		for _, o := range group.GetVisiblePricingOptions() {
			if o.PriceId == it.priceId {
				trialDays = o.TrialDays
				break
			}
		}
		if trialDays < 0 {
			api.exitWithError(w, http.StatusBadRequest, fmt.Sprintf("Invalid price ID for tier %q", group.Name))
			return
		}
		if seenPrice[it.priceId] {
			api.exitWithError(w, http.StatusBadRequest, "Duplicate price in checkout")
			return
		}
		seenPrice[it.priceId] = true

		taxMode := group.TaxMode
		if taxMode == "" {
			if group.CollectSalesTax {
				taxMode = "automatic"
			} else {
				taxMode = "none"
			}
		}
		if taxMode == "automatic" {
			anyAutomaticTax = true
		}
		if trialDays > maxTrialDays {
			maxTrialDays = trialDays
		}
		resolved = append(resolved, resolvedLine{group: group, priceId: it.priceId, taxMode: taxMode})
		groupIds = append(groupIds, fmt.Sprintf("%d", group.Id))
	}

	// Bundles: one scaled line per bundle with selected member tiers, with
	// member prices moved onto the checkout's billing period.
	picks := make([]checkoutPick, len(resolved))
	for i, rl := range resolved {
		picks[i] = checkoutPick{GroupId: rl.group.Id, PriceId: rl.priceId}
	}
	adjustedPicks, bundleLines, err := api.newBundleEnv().planBundleCheckout(picks)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}
	for i := range resolved {
		resolved[i].priceId = adjustedPicks[i].PriceId
	}
	for _, bl := range bundleLines {
		if bl.Bundle.TaxMode == "automatic" {
			anyAutomaticTax = true
		}
		if bl.Bundle.TrialDays > maxTrialDays {
			maxTrialDays = bl.Bundle.TrialDays
		}
	}

	// Bundle lines go first: Stripe Checkout headlines the first line item, and
	// for a bundle that should be the plan ("Custom Coverage"), not a $0 member.
	for _, bl := range bundleLines {
		li := &stripe.CheckoutSessionLineItemParams{
			Price:    stripe.String(bl.PriceId),
			Quantity: stripe.Int64(bl.Quantity),
		}
		if !anyAutomaticTax && bl.Bundle.TaxMode == "fixed" && bl.Bundle.StripeTaxRateId != "" {
			li.TaxRates = stripe.StringSlice([]string{bl.Bundle.StripeTaxRateId})
		}
		lineItems = append(lineItems, li)
	}
	for _, rl := range resolved {
		li := &stripe.CheckoutSessionLineItemParams{
			Price:    stripe.String(rl.priceId),
			Quantity: stripe.Int64(1),
		}
		// Automatic tax wins: when any tier is automatic, do not attach per-line
		// fixed rates (Stripe cannot mix automatic and manual tax on one sub).
		if !anyAutomaticTax && rl.taxMode == "fixed" && rl.group.StripeTaxRateId != "" {
			li.TaxRates = stripe.StringSlice([]string{rl.group.StripeTaxRateId})
		}
		lineItems = append(lineItems, li)
	}

	// Never start a second subscription (or a second free trial) for someone
	// Stripe already bills: if TLR lost the link, restore it instead.
	customerIDs, err := api.stripeCustomerIDsForUser(user)
	if err != nil {
		log.Printf("Checkout for %s: failed to look up Stripe customers: %v", user.Email, err)
	}
	hadSubscription := false
	reuseCustomerID := ""
	for _, cid := range customerIDs {
		live, hadAny, err := api.stripeCustomerSubscriptions(cid)
		if err != nil {
			log.Printf("Checkout for %s: failed to list subscriptions for customer %s: %v", user.Email, cid, err)
			continue
		}
		if reuseCustomerID == "" {
			reuseCustomerID = cid
		}
		hadSubscription = hadSubscription || hadAny
		if live == nil {
			continue
		}
		if live.ID == user.StripeSubscriptionId {
			// The linked subscription can't be changed until its unpaid
			// invoice is settled, and a checkout here would start a second
			// subscription for the same listener.
			if subscriptionNeedsPayment(live) {
				log.Printf("Checkout for %s: refusing a new subscription while %s is %s", user.Email, live.ID, live.Status)
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]interface{}{
					"error": paymentProblemMessage,
				})
				return
			}
			continue
		}

		log.Printf("Checkout for %s: re-linking existing Stripe subscription %s (%s) on customer %s instead of creating a new one", user.Email, live.ID, live.Status, cid)
		if err := api.relinkStripeSubscription(user, live); err != nil {
			log.Printf("Checkout for %s: failed to save re-linked subscription: %v", user.Email, err)
		}
		w.Header().Set("Content-Type", "application/json")
		if live.Status == stripe.SubscriptionStatusActive || live.Status == stripe.SubscriptionStatusTrialing {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"checkoutUrl": request.SuccessUrl,
			})
		} else {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error": paymentProblemMessage,
			})
		}
		return
	}
	if hadSubscription && maxTrialDays > 0 {
		log.Printf("Checkout for %s: skipping %d day trial, customer has subscribed before", user.Email, maxTrialDays)
		maxTrialDays = 0
	}

	log.Printf("Creating combined checkout for user %s: %d line item(s), groups=[%s]", request.Email, len(lineItems), strings.Join(groupIds, ","))

	// Create Stripe Checkout Session
	params := &stripe.CheckoutSessionParams{
		PaymentMethodTypes: stripe.StringSlice([]string{
			"card",
		}),
		LineItems:  lineItems,
		Mode:       stripe.String(string(stripe.CheckoutSessionModeSubscription)),
		SuccessURL: stripe.String(request.SuccessUrl),
		CancelURL:  stripe.String(request.CancelUrl),
		Locale:     stripe.String("en"),
		AutomaticTax: &stripe.CheckoutSessionAutomaticTaxParams{
			Enabled: stripe.Bool(anyAutomaticTax),
		},
	}
	// Promotion codes are created in the Stripe dashboard; Checkout validates
	// them (expiry, redemption limits, first-time-only, minimum amount) and the
	// discount carries onto the subscription.
	if api.Controller.Options.StripeAllowPromotionCodes {
		params.AllowPromotionCodes = stripe.Bool(true)
	}
	if api.Controller.Options.StripeCollectReferral {
		params.CustomFields = append(params.CustomFields, &stripe.CheckoutSessionCustomFieldParams{
			Key:      stripe.String("referred_by"),
			Optional: stripe.Bool(true),
			Type:     stripe.String("text"),
			Label: &stripe.CheckoutSessionCustomFieldLabelParams{
				Type:   stripe.String("custom"),
				Custom: stripe.String("Referred by (email)"),
			},
		})
	}
	params.ClientReferenceID = stripe.String(fmt.Sprintf("%d", user.Id))
	params.Metadata = map[string]string{
		"rdio_user_id":    fmt.Sprintf("%d", user.Id),
		"rdio_user_email": user.Email,
		"rdio_group_ids":  strings.Join(groupIds, ","),
	}

	// Automatic tax requires a billing address from the customer
	if anyAutomaticTax {
		params.CustomerUpdate = &stripe.CheckoutSessionCustomerUpdateParams{
			Address: stripe.String("auto"),
		}
	}

	// The subscription carries the user ID so its webhooks can find the user
	// even if the customer link is lost.
	params.SubscriptionData = &stripe.CheckoutSessionSubscriptionDataParams{
		Metadata: map[string]string{
			"rdio_user_id": fmt.Sprintf("%d", user.Id),
		},
	}
	// Trial is subscription-level: use the longest trial among selected tiers.
	if maxTrialDays > 0 {
		params.SubscriptionData.TrialPeriodDays = stripe.Int64(int64(maxTrialDays))
		log.Printf("Adding %d day trial period (max across tiers)", maxTrialDays)
	}

	// Use existing Stripe customer ID if available, otherwise use email
	if user.StripeCustomerId != "" {
		params.Customer = stripe.String(user.StripeCustomerId)
		log.Printf("Using existing Stripe customer ID: %s for user: %s", user.StripeCustomerId, request.Email)
	} else if reuseCustomerID != "" {
		params.Customer = stripe.String(reuseCustomerID)
		log.Printf("Reusing Stripe customer %s found by email for user: %s", reuseCustomerID, request.Email)
	} else if cust, err := customer.New(&stripe.CustomerParams{
		Email: stripe.String(user.Email),
		Name:  stripe.String(strings.TrimSpace(user.FirstName + " " + user.LastName)),
	}); err == nil {
		// Listeners who signed up without a paid tier (e.g. a free tier) have
		// no Stripe customer yet. Create one, as signup does for paid tiers:
		// Checkout's customer_update (needed to save the billing address for
		// automatic tax) is only accepted together with a customer.
		user.StripeCustomerId = cust.ID
		api.Controller.Users.Update(user)
		if err := api.Controller.Users.WriteSubscriptionState(user, api.Controller.Database); err != nil {
			log.Printf("Checkout for %s: failed to save new Stripe customer %s: %v", user.Email, cust.ID, err)
		}
		params.Customer = stripe.String(cust.ID)
		log.Printf("Created Stripe customer %s for checkout by %s", cust.ID, user.Email)
	} else {
		log.Printf("Checkout for %s: failed to create Stripe customer, using email instead: %v", user.Email, err)
		params.CustomerEmail = stripe.String(request.Email)
		if params.CustomerUpdate != nil {
			// customer_update needs a customer; collect the address for tax instead.
			params.CustomerUpdate = nil
			params.BillingAddressCollection = stripe.String(string(stripe.CheckoutSessionBillingAddressCollectionRequired))
		}
	}

	checkoutSession, err := checkoutsession.New(params)
	if err != nil {
		log.Printf("Error creating Stripe checkout session: %v", err)

		// Check if this is a Stripe error about origin address or customer address for automatic tax
		errorMessage := "Failed to create checkout session. Please contact support."
		errStr := err.Error()

		// Check for specific error patterns in the error string
		if strings.Contains(errStr, "origin address") || (strings.Contains(errStr, "automatic tax") && strings.Contains(errStr, "origin")) {
			errorMessage = "Automatic tax requires a valid origin address to be configured in your Stripe dashboard. Please visit https://dashboard.stripe.com/test/settings/tax (test mode) or https://dashboard.stripe.com/settings/tax (live mode) to configure your business address."
		} else if strings.Contains(errStr, "customer_tax_location_invalid") || strings.Contains(errStr, "valid address on the Customer") {
			errorMessage = "Automatic tax requires a customer address. The billing address entered during checkout will be saved automatically."
		} else if _, ok := err.(*stripe.Error); ok {
			// For other Stripe errors, provide the error message
			if errStr != "" {
				errorMessage = fmt.Sprintf("Stripe error: %s", errStr)
			}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": errorMessage,
		})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"checkoutUrl": checkoutSession.URL,
	})
}

// SettingsGetHandler handles GET requests to get user settings (authenticated via PIN in WebSocket)
// This is called via HTTP, but we'll authenticate via the PIN that's stored after WebSocket login
func (api *Api) SettingsGetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	// Parse settings JSON or return empty object
	var settings map[string]interface{}
	if user.Settings != "" {
		if err := json.Unmarshal([]byte(user.Settings), &settings); err != nil {
			settings = make(map[string]interface{})
		}
	} else {
		settings = make(map[string]interface{})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(settings)
}

// SettingsSaveHandler handles POST requests to save user settings (authenticated via PIN in WebSocket)
// AlertsHandler handles GET /api/alerts - Get user's alerts
func (api *Api) AlertsHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		client := api.getClient(r)
		if client == nil || client.User == nil {
			api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !api.Controller.clientHasFeature(client, "alerts") {
			api.exitWithError(w, http.StatusForbidden, "alerts not available for your group")
			return
		}

		// Parse since parameter (timestamp in milliseconds)
		var sinceTimestamp int64 = 0
		if since := r.URL.Query().Get("since"); since != "" {
			if v, err := strconv.ParseInt(since, 10, 64); err == nil {
				sinceTimestamp = v
			}
		}
		// scope=all is every radio-transmission alert this account can hear.
		// Personal tone/keyword preferences are not applied. System health
		// alerts stay on /api/system-alerts.
		includeAllTransmissions := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("scope")), "all")

		// Get user's alert preferences from cache
		type userPref struct {
			systemId       uint64
			talkgroupId    uint64
			alertEnabled   bool
			toneAlerts     bool
			keywordAlerts  bool
			toneSetIds     []string
			keywords       []string
			keywordListIds []uint64
		}
		preferences := make(map[string]*userPref) // Key: "systemId-talkgroupId"

		// Load from cache instead of database
		cachedPrefs := api.Controller.PreferencesCache.GetUserPreferences(client.User.Id)
		for _, cachePref := range cachedPrefs {
			// Convert numeric cache key back to string format for API compatibility
			key := fmt.Sprintf("%d-%d", cachePref.SystemId, cachePref.TalkgroupId)
			preferences[key] = &userPref{
				systemId:       cachePref.SystemId,
				talkgroupId:    cachePref.TalkgroupId,
				alertEnabled:   cachePref.AlertEnabled,
				toneAlerts:     cachePref.ToneAlerts,
				keywordAlerts:  cachePref.KeywordAlerts,
				toneSetIds:     cachePref.ToneSetIds,
				keywords:       cachePref.Keywords,
				keywordListIds: cachePref.KeywordListIds,
			}
		}

		// Fetch all alerts (no pagination - client will display in scrollable view)
		// Use a reasonable maximum (10000) to avoid memory issues
		maxAlerts := uint(10000)

		// since is a visibility cursor: an alert created before it but held by a
		// delay until after it is still new to this user, so look back far
		// enough to find those and filter on when each became visible.
		whereClause := ""
		if sinceTimestamp > 0 {
			lookback := api.Controller.maxReleaseDelay(client.User).Milliseconds()
			whereClause = fmt.Sprintf(`WHERE a."createdAt" >= %d`, sinceTimestamp-lookback)
		}

		// Query all alerts (no userId filter) with system, talkgroup labels, call transcripts, and tone sequence
		query := fmt.Sprintf(`SELECT a."alertId", a."callId", a."systemId", a."talkgroupId", a."alertType", a."toneDetected", a."toneSetId", a."keywordsMatched", a."transcriptSnippet", a."createdAt", s."label" as "systemLabel", s."systemRef" as "systemRef", t."label" as "talkgroupLabel", t."name" as "talkgroupName", c."transcript" as "callTranscript", c."transcriptionStatus" as "callTranscriptionStatus", c."toneSequence" as "callToneSequence", c."timestamp" as "callTimestamp", c."alertSummary" as "callAlertSummary", c."incidentAddress", c."incidentLat", c."incidentLon", c."incidentNature", c."incidentGeocodeStatus" FROM "alerts" a LEFT JOIN "systems" s ON s."systemId" = a."systemId" LEFT JOIN "talkgroups" t ON t."talkgroupId" = a."talkgroupId" LEFT JOIN "calls" c ON c."callId" = a."callId" %s ORDER BY a."createdAt" DESC LIMIT %d`, whereClause, maxAlerts)
		rows, err := api.Controller.Database.Sql.Query(query)
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to query alerts: %v", err))
			return
		}
		defer rows.Close()

		// Collect all alerts first
		allAlerts := []map[string]any{}
		for rows.Next() {
			var (
				alertId                 uint64
				callId                  uint64
				systemId                uint64
				talkgroupId             uint64
				alertType               string
				toneDetected            bool
				toneSetId               string
				keywordsMatched         string
				transcriptSnippet       string
				createdAt               int64
				systemLabel             sql.NullString
				systemRef               sql.NullInt64
				talkgroupLabel          sql.NullString
				talkgroupName           sql.NullString
				callTranscript          sql.NullString
				callTranscriptionStatus sql.NullString
				callToneSequence        sql.NullString
				callTimestamp           sql.NullInt64
				callAlertSummary        sql.NullString
				incidentAddress         sql.NullString
				incidentLat             sql.NullFloat64
				incidentLon             sql.NullFloat64
				incidentNature          sql.NullString
				incidentGeocodeStatus   sql.NullString
			)

			if err := rows.Scan(&alertId, &callId, &systemId, &talkgroupId, &alertType, &toneDetected, &toneSetId, &keywordsMatched, &transcriptSnippet, &createdAt, &systemLabel, &systemRef, &talkgroupLabel, &talkgroupName, &callTranscript, &callTranscriptionStatus, &callToneSequence, &callTimestamp, &callAlertSummary, &incidentAddress, &incidentLat, &incidentLon, &incidentNature, &incidentGeocodeStatus); err != nil {
				continue
			}

			system, sysOk := api.Controller.Systems.GetSystemById(systemId)
			if !sysOk {
				continue
			}
			talkgroup, tgOk := system.Talkgroups.GetTalkgroupById(talkgroupId)
			if !tgOk {
				continue
			}

			minimalCall := &Call{
				Id:        callId,
				System:    system,
				Talkgroup: talkgroup,
			}
			if callTimestamp.Valid {
				minimalCall.Timestamp = time.UnixMilli(callTimestamp.Int64)
			}
			if !api.Controller.userHasAccess(client.User, minimalCall) {
				continue
			}
			release := api.Controller.callReleaseFor(client.User, minimalCall)
			if time.Now().Before(release) {
				continue
			}
			if sinceTimestamp > 0 && max(createdAt, release.UnixMilli()) < sinceTimestamp {
				continue
			}

			// Fallback snippet if alert was created before we had one
			snippet := transcriptSnippet
			if snippet == "" && callTranscript.Valid {
				snippet = strings.TrimSpace(callTranscript.String)
				if len(snippet) > 200 {
					snippet = snippet[:200] + "..."
				}
			}

			// Extract matched tone set name(s) from tone sequence JSON
			// If toneSetId is set, ONLY include that specific tone set (one alert per tone set)
			// Otherwise, extract all matched tone sets (for backward compatibility)
			matchedToneSetNames := []string{}
			matchedToneSetName := "" // The specific tone set for this alert, or first one for backward compatibility
			if callToneSequence.Valid && callToneSequence.String != "" && callToneSequence.String != "{}" {
				var toneSeq map[string]any
				if err := json.Unmarshal([]byte(callToneSequence.String), &toneSeq); err == nil {
					// Check for matchedToneSets array (plural - preferred)
					if matchedToneSets, ok := toneSeq["matchedToneSets"].([]any); ok && len(matchedToneSets) > 0 {
						if toneSetId != "" {
							// This alert is for a specific tone set - only find and return that one
							for _, ts := range matchedToneSets {
								if matchedToneSet, ok := ts.(map[string]any); ok {
									if id, ok := matchedToneSet["id"].(string); ok && id == toneSetId {
										if label, ok := matchedToneSet["label"].(string); ok && label != "" {
											matchedToneSetName = label
											matchedToneSetNames = []string{label} // Only this specific tone set
											break
										}
									}
								}
							}
						} else {
							// No specific toneSetId - extract all matched tone sets (backward compatibility)
							for _, ts := range matchedToneSets {
								if matchedToneSet, ok := ts.(map[string]any); ok {
									if label, ok := matchedToneSet["label"].(string); ok && label != "" {
										matchedToneSetNames = append(matchedToneSetNames, label)
									}
								}
							}
							if len(matchedToneSetNames) > 0 {
								matchedToneSetName = matchedToneSetNames[0]
							}
						}
					}
					// Fallback to singular matchedToneSet for backward compatibility
					if len(matchedToneSetNames) == 0 || matchedToneSetName == "" {
						if matchedToneSet, ok := toneSeq["matchedToneSet"].(map[string]any); ok {
							if label, ok := matchedToneSet["label"].(string); ok && label != "" {
								if toneSetId != "" {
									// Check if this is the right tone set
									if id, ok := matchedToneSet["id"].(string); ok && id == toneSetId {
										matchedToneSetName = label
										matchedToneSetNames = []string{label}
									}
								} else {
									matchedToneSetNames = append(matchedToneSetNames, label)
									matchedToneSetName = label
								}
							}
						}
					}
				}
			}

			alertMap := map[string]any{
				"alertId":           alertId,
				"callId":            callId,
				"systemId":          systemId,
				"talkgroupId":       talkgroupId,
				"alertType":         alertType,
				"toneDetected":      toneDetected,
				"keywordsMatched":   keywordsMatched,
				"transcriptSnippet": snippet,
				"createdAt":         createdAt,
			}
			if callTimestamp.Valid {
				alertMap["callTimestamp"] = callTimestamp.Int64
			}

			if systemLabel.Valid {
				alertMap["systemLabel"] = systemLabel.String
			}
			if talkgroupLabel.Valid {
				alertMap["talkgroupLabel"] = talkgroupLabel.String
			}
			if talkgroupName.Valid {
				alertMap["talkgroupName"] = talkgroupName.String
			}
			if callTranscript.Valid && callTranscript.String != "" {
				t := callTranscript.String
				if p := activeTranscriptParser.Load(); p != nil {
					corrected, annotations := p.AnnotateTranscript(t)
					t = corrected
					if len(annotations) > 0 {
						alertMap["transcriptAnnotations"] = annotations
					}
				}
				alertMap["transcript"] = t
			}
			if callTranscriptionStatus.Valid {
				alertMap["transcriptionStatus"] = callTranscriptionStatus.String
			}
			if callAlertSummary.Valid && callAlertSummary.String != "" {
				alertMap["alertSummary"] = callAlertSummary.String
			}
			if incidentAddress.Valid && incidentAddress.String != "" {
				alertMap["incidentAddress"] = incidentAddress.String
			}
			if incidentLat.Valid && incidentLon.Valid && incidentLat.Float64 != 0 {
				alertMap["incidentLat"] = incidentLat.Float64
				alertMap["incidentLon"] = incidentLon.Float64
			}
			if incidentNature.Valid && incidentNature.String != "" {
				alertMap["incidentNature"] = incidentNature.String
			}
			if incidentGeocodeStatus.Valid && incidentGeocodeStatus.String != "" {
				alertMap["incidentGeocodeStatus"] = incidentGeocodeStatus.String
			}
			if toneSetId != "" {
				alertMap["toneSetId"] = toneSetId
			}
			if matchedToneSetName != "" {
				alertMap["matchedToneSetName"] = matchedToneSetName // The specific tone set for this alert
			}
			if len(matchedToneSetNames) > 0 {
				alertMap["matchedToneSetNames"] = matchedToneSetNames // All matched tone sets (for backward compatibility)
			}

			// Filter by user/group access, then alert preferences (tone/keyword/transcript).
			// scope=all skips the preference match and keeps access plus delay.
			prefKey := fmt.Sprintf("%d-%d", systemId, talkgroupId)
			pref, hasPreference := preferences[prefKey]

			matchesPreference := includeAllTransmissions
			if !includeAllTransmissions {
				if !hasPreference {
					// User has no preference for this system/talkgroup, skip this alert
					continue
				}

				// Check if alerts are enabled for this preference
				if !pref.alertEnabled {
					// User has disabled alerts for this system/talkgroup, skip this alert
					continue
				}
			}

			if !includeAllTransmissions {
				if alertType == "tone" {
					// For tone alerts: user must have toneAlerts enabled
					if pref.toneAlerts {
						// If user has specific toneSetIds, check if this alert's toneSetId matches
						if len(pref.toneSetIds) > 0 {
							// User wants specific tone sets - check if this alert's toneSetId is in the list
							for _, userToneSetId := range pref.toneSetIds {
								if userToneSetId == toneSetId {
									matchesPreference = true
									break
								}
							}
						} else {
							// User wants all tone sets
							matchesPreference = true
						}
					}
				} else if alertType == "keyword" {
					// For keyword alerts: user must have keywordAlerts enabled
					if pref.keywordAlerts {
						// Parse alert's keywords
						var alertKeywords []string
						if keywordsMatched != "" && keywordsMatched != "[]" {
							json.Unmarshal([]byte(keywordsMatched), &alertKeywords)
						}

						// Check if any alert keyword matches user's keywords
						matchesKeywords := false
						for _, alertKw := range alertKeywords {
							for _, userKw := range pref.keywords {
								if strings.EqualFold(alertKw, userKw) {
									matchesKeywords = true
									break
								}
							}
							if matchesKeywords {
								break
							}
						}

						// If no direct keyword match, check keyword lists
						if !matchesKeywords && len(pref.keywordListIds) > 0 {
							// Load keyword lists from cache and check if alert keywords match
							for _, listId := range pref.keywordListIds {
								list := api.Controller.KeywordListsCache.GetList(listId)
								if list != nil {
									// Check if any alert keyword matches list keywords
									for _, alertKw := range alertKeywords {
										for _, listKw := range list.Keywords {
											if strings.EqualFold(alertKw, listKw) {
												matchesKeywords = true
												break
											}
										}
										if matchesKeywords {
											break
										}
									}
								}
								if matchesKeywords {
									break
								}
							}
						}

						matchesPreference = matchesKeywords
					}
				} else if alertType == "tone+keyword" {
					// For tone+keyword alerts: must match both tone and keyword preferences
					toneMatches := false
					keywordMatches := false

					// Check tone match
					if pref.toneAlerts {
						if len(pref.toneSetIds) > 0 {
							for _, userToneSetId := range pref.toneSetIds {
								if userToneSetId == toneSetId {
									toneMatches = true
									break
								}
							}
						} else {
							toneMatches = true
						}
					}

					// Check keyword match
					if pref.keywordAlerts {
						var alertKeywords []string
						if keywordsMatched != "" && keywordsMatched != "[]" {
							json.Unmarshal([]byte(keywordsMatched), &alertKeywords)
						}

						// Check direct keywords
						for _, alertKw := range alertKeywords {
							for _, userKw := range pref.keywords {
								if strings.EqualFold(alertKw, userKw) {
									keywordMatches = true
									break
								}
							}
							if keywordMatches {
								break
							}
						}

						// Check keyword lists using cache
						if !keywordMatches && len(pref.keywordListIds) > 0 {
							for _, listId := range pref.keywordListIds {
								// Get from cache instead of database
								list := api.Controller.KeywordListsCache.GetList(listId)
								if list != nil {
									for _, alertKw := range alertKeywords {
										for _, listKw := range list.Keywords {
											if strings.EqualFold(alertKw, listKw) {
												keywordMatches = true
												break
											}
										}
										if keywordMatches {
											break
										}
									}
								}
								if keywordMatches {
									break
								}
							}
						}
					}

					matchesPreference = toneMatches && keywordMatches
				} else if alertType == "transcript" {
					// Alerting-talkgroup transcript alerts: alertEnabled on this talkgroup
					// is enough (no tone/keyword prefs required).
					matchesPreference = true
				}
			}

			// Only add alert if it matches user's preferences.
			// scope=all already set matchesPreference and skipped this block.
			if !matchesPreference {
				continue
			}

			// Alert passed all filters, add it
			allAlerts = append(allAlerts, alertMap)
		}

		// Group alerts by tone set (for tone alerts) or channel (for keyword alerts)
		type alertGroup struct {
			key    string
			alerts []map[string]any
		}
		toneGroups := []alertGroup{}
		channelGroups := []alertGroup{}

		// Group tone alerts by tone set name
		toneGroupMap := make(map[string][]map[string]any)
		channelGroupMap := make(map[string][]map[string]any)
		for _, alert := range allAlerts {
			alertType, _ := alert["alertType"].(string)
			if alertType == "tone" || alertType == "tone+keyword" {
				// Get tone set name from alert
				toneSetKey := "Unknown Tone Set"
				if matchedToneSetName, ok := alert["matchedToneSetName"].(string); ok && matchedToneSetName != "" {
					toneSetKey = matchedToneSetName
				} else if matchedToneSetNamesRaw, ok := alert["matchedToneSetNames"]; ok {
					// Handle both []string and []interface{} (from JSON unmarshaling)
					if matchedToneSetNames, ok := matchedToneSetNamesRaw.([]string); ok && len(matchedToneSetNames) > 0 {
						toneSetKey = matchedToneSetNames[0]
					} else if matchedToneSetNamesAny, ok := matchedToneSetNamesRaw.([]any); ok && len(matchedToneSetNamesAny) > 0 {
						if first, ok := matchedToneSetNamesAny[0].(string); ok && first != "" {
							toneSetKey = first
						}
					}
				}
				toneGroupMap[toneSetKey] = append(toneGroupMap[toneSetKey], alert)
			} else if alertType == "keyword" || alertType == "transcript" {
				// Group keyword and alerting-talkgroup transcript alerts by channel
				systemLabel, _ := alert["systemLabel"].(string)
				if systemLabel == "" {
					systemId, _ := alert["systemId"].(uint64)
					systemLabel = fmt.Sprintf("System %d", systemId)
				}
				talkgroupLabel, _ := alert["talkgroupLabel"].(string)
				if talkgroupLabel == "" {
					talkgroupName, _ := alert["talkgroupName"].(string)
					if talkgroupName == "" {
						talkgroupId, _ := alert["talkgroupId"].(uint64)
						talkgroupLabel = fmt.Sprintf("Talkgroup %d", talkgroupId)
					} else {
						talkgroupLabel = talkgroupName
					}
				}
				channelKey := fmt.Sprintf("%s / %s", systemLabel, talkgroupLabel)
				channelGroupMap[channelKey] = append(channelGroupMap[channelKey], alert)
			}
		}

		// Convert tone group map to slice
		for key, alerts := range toneGroupMap {
			toneGroups = append(toneGroups, alertGroup{
				key:    key,
				alerts: alerts,
			})
		}

		// Convert channel group map to slice
		for key, alerts := range channelGroupMap {
			channelGroups = append(channelGroups, alertGroup{
				key:    key,
				alerts: alerts,
			})
		}

		// Sort groups by most recent alert (within each group, alerts are already sorted by createdAt DESC)
		sort.Slice(toneGroups, func(i, j int) bool {
			if len(toneGroups[i].alerts) == 0 || len(toneGroups[j].alerts) == 0 {
				return false
			}
			createdAtI, _ := toneGroups[i].alerts[0]["createdAt"].(int64)
			createdAtJ, _ := toneGroups[j].alerts[0]["createdAt"].(int64)
			return createdAtI > createdAtJ
		})
		sort.Slice(channelGroups, func(i, j int) bool {
			if len(channelGroups[i].alerts) == 0 || len(channelGroups[j].alerts) == 0 {
				return false
			}
			createdAtI, _ := channelGroups[i].alerts[0]["createdAt"].(int64)
			createdAtJ, _ := channelGroups[j].alerts[0]["createdAt"].(int64)
			return createdAtI > createdAtJ
		})

		// Combine tone and channel groups, interleaved by most recent alert
		allGroups := []alertGroup{}
		allGroups = append(allGroups, toneGroups...)
		allGroups = append(allGroups, channelGroups...)

		// Sort all groups by most recent alert
		sort.Slice(allGroups, func(i, j int) bool {
			if len(allGroups[i].alerts) == 0 || len(allGroups[j].alerts) == 0 {
				return false
			}
			createdAtI, _ := allGroups[i].alerts[0]["createdAt"].(int64)
			createdAtJ, _ := allGroups[j].alerts[0]["createdAt"].(int64)
			return createdAtI > createdAtJ
		})

		// Return all alerts (no pagination - client will display in scrollable view)
		alerts := []map[string]any{}
		for _, group := range allGroups {
			// Add all alerts from this group
			alerts = append(alerts, group.alerts...)
		}

		if b, err := json.Marshal(alerts); err == nil {
			w.Header().Set("Content-Type", "application/json")
			w.Write(b)
		} else {
			api.exitWithError(w, http.StatusInternalServerError, "failed to marshal alerts")
		}

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// transcriptReleasedForUser matches CAL / LCL playback: do not expose transcript text until the
// call would be playable for this account (per-call effective delay). Rows still in the global
// delayed queue are excluded in SQL (LEFT JOIN delayed … d."callId" IS NULL).
func (api *Api) transcriptReleasedForUser(user *User, call *Call) bool {
	if api.Controller == nil || user == nil || call == nil || call.Timestamp.IsZero() {
		return true
	}
	return !time.Now().Before(api.Controller.callReleaseFor(user, call))
}

// TranscriptsHandler handles GET /api/transcripts - list recent call transcripts for user
func (api *Api) TranscriptsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	client := api.getClient(r)
	if client == nil || client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !api.Controller.clientHasFeature(client, "transcripts") {
		api.exitWithError(w, http.StatusForbidden, "transcripts not available for your group")
		return
	}

	var (
		limit       uint = 50
		offset      uint = 0
		systemId    uint64
		talkgroupId uint64
		status      string
		dateFrom    int64
		dateTo      int64
		search      string
	)

	if l := r.URL.Query().Get("limit"); l != "" {
		if v, err := strconv.ParseUint(l, 10, 32); err == nil {
			limit = uint(v)
		}
	}
	if limit > 200 {
		limit = 200
	}
	if o := r.URL.Query().Get("offset"); o != "" {
		if v, err := strconv.ParseUint(o, 10, 32); err == nil {
			offset = uint(v)
		}
	}
	if s := r.URL.Query().Get("systemId"); s != "" {
		if v, err := strconv.ParseUint(s, 10, 64); err == nil {
			// Try to resolve systemRef to systemId (client sends systemRef as "systemId")
			var resolvedId uint64
			resolveQuery := fmt.Sprintf(`SELECT "systemId" FROM "systems" WHERE "systemRef" = %d`, v)
			if err := api.Controller.Database.Sql.QueryRow(resolveQuery).Scan(&resolvedId); err == nil {
				systemId = resolvedId
			} else {
				// Fallback: assume it's already a database systemId
				systemId = v
			}
		}
	}
	if tg := r.URL.Query().Get("talkgroupId"); tg != "" {
		if v, err := strconv.ParseUint(tg, 10, 64); err == nil {
			// Try to resolve talkgroupRef to talkgroupId (client sends talkgroupRef as "talkgroupId")
			if systemId > 0 {
				var resolvedId uint64
				resolveQuery := fmt.Sprintf(`SELECT "talkgroupId" FROM "talkgroups" WHERE "systemId" = %d AND "talkgroupRef" = %d`, systemId, v)
				if err := api.Controller.Database.Sql.QueryRow(resolveQuery).Scan(&resolvedId); err == nil {
					talkgroupId = resolvedId
				} else {
					// Fallback: assume it's already a database talkgroupId
					talkgroupId = v
				}
			} else {
				talkgroupId = v
			}
		}
	}
	status = strings.TrimSpace(r.URL.Query().Get("status"))

	// Date range filtering
	if df := r.URL.Query().Get("dateFrom"); df != "" {
		if v, err := strconv.ParseInt(df, 10, 64); err == nil {
			dateFrom = v
		}
	}
	if dt := r.URL.Query().Get("dateTo"); dt != "" {
		if v, err := strconv.ParseInt(dt, 10, 64); err == nil {
			dateTo = v
		}
	}

	// Search query (searches in transcript text)
	search = strings.TrimSpace(r.URL.Query().Get("search"))

	where := []string{
		`(c."transcript" IS NOT NULL AND c."transcript" <> '')`,
		`d."callId" IS NULL`,
	}
	if systemId > 0 {
		where = append(where, fmt.Sprintf(`c."systemId" = %d`, systemId))
	}
	if talkgroupId > 0 {
		where = append(where, fmt.Sprintf(`c."talkgroupId" = %d`, talkgroupId))
	}
	if status != "" {
		where = append(where, fmt.Sprintf(`c."transcriptionStatus" = '%s'`, escapeQuotes(status)))
	}
	if dateFrom > 0 {
		where = append(where, fmt.Sprintf(`c."timestamp" >= %d`, dateFrom))
	}
	if dateTo > 0 {
		where = append(where, fmt.Sprintf(`c."timestamp" <= %d`, dateTo))
	}
	if search != "" {
		// Use ILIKE for case-insensitive search in PostgreSQL
		where = append(where, fmt.Sprintf(`c."transcript" ILIKE '%%%s%%'`, escapeQuotes(search)))
	}
	whereClause := strings.Join(where, " AND ")

	const chunkSize uint = 250
	const maxChunks = 120
	var skipVisible uint = offset
	results := make([]map[string]any, 0, limit)
	var dbScanOffset uint64

	for chunk := 0; uint(len(results)) < limit && chunk < maxChunks; chunk++ {
		query := fmt.Sprintf(
			`SELECT c."callId", c."systemId", c."talkgroupId", c."transcriptionStatus", c."transcript", COALESCE(c."reviewedTranscript", ''), COALESCE(c."trainingReviewStatus", ''), c."timestamp", c."alertSummary", s."label" as "systemLabel", t."label" as "talkgroupLabel", t."name" as "talkgroupName" `+
				`FROM "calls" c `+
				`LEFT JOIN "delayed" AS d ON d."callId" = c."callId" `+
				`LEFT JOIN "systems" s ON s."systemId" = c."systemId" `+
				`LEFT JOIN "talkgroups" t ON t."talkgroupId" = c."talkgroupId" `+
				`WHERE %s ORDER BY c."callId" DESC LIMIT %d OFFSET %d`,
			whereClause, chunkSize, dbScanOffset,
		)

		rows, err := api.Controller.Database.Sql.Query(query)
		if err != nil {
			log.Printf("TranscriptsHandler: SQL query error: %v, query: %s", err, query)
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to query transcripts: %v", err))
			return
		}

		rowCount := 0
		for rows.Next() {
			rowCount++
			var (
				callId               uint64
				sysId                uint64
				tgId                 uint64
				transcriptionStatus  sql.NullString
				transcript           sql.NullString
				reviewedTranscript   sql.NullString
				trainingReviewStatus sql.NullString
				callTimestamp        sql.NullInt64
				alertSummary         sql.NullString
				systemLabel          sql.NullString
				talkgroupLabel       sql.NullString
				talkgroupName        sql.NullString
			)

			if err := rows.Scan(&callId, &sysId, &tgId, &transcriptionStatus, &transcript, &reviewedTranscript, &trainingReviewStatus, &callTimestamp, &alertSummary, &systemLabel, &talkgroupLabel, &talkgroupName); err != nil {
				continue
			}

			system, sysOk := api.Controller.Systems.GetSystemById(sysId)
			if !sysOk {
				continue
			}
			talkgroup, tgOk := system.Talkgroups.GetTalkgroupById(tgId)
			if !tgOk {
				continue
			}
			if !callTimestamp.Valid {
				continue
			}

			minimalCall := &Call{
				Id:        callId,
				Timestamp: time.UnixMilli(callTimestamp.Int64),
				System:    system,
				Talkgroup: talkgroup,
			}
			if !api.Controller.userHasAccess(client.User, minimalCall) {
				continue
			}
			if !api.transcriptReleasedForUser(client.User, minimalCall) {
				continue
			}

			if skipVisible > 0 {
				skipVisible--
				continue
			}

			entry := map[string]any{
				"callId":              callId,
				"systemId":            sysId,
				"talkgroupId":         tgId,
				"transcriptionStatus": transcriptionStatus.String,
			}
			if transcript.Valid && transcript.String != "" {
				t := transcript.String
				if p := activeTranscriptParser.Load(); p != nil {
					corrected, annotations := p.AnnotateTranscript(t)
					t = corrected
					if len(annotations) > 0 {
						entry["transcriptAnnotations"] = annotations
					}
				}
				entry["transcript"] = t
			}
			entry["timestamp"] = callTimestamp.Int64
			if alertSummary.Valid && alertSummary.String != "" {
				entry["alertSummary"] = alertSummary.String
			}
			if systemLabel.Valid {
				entry["systemLabel"] = systemLabel.String
			}
			if talkgroupLabel.Valid {
				entry["talkgroupLabel"] = talkgroupLabel.String
			}
			if talkgroupName.Valid {
				entry["talkgroupName"] = talkgroupName.String
			}
			if reviewedTranscript.Valid && reviewedTranscript.String != "" {
				entry["reviewedTranscript"] = reviewedTranscript.String
			}
			if trainingReviewStatus.Valid && trainingReviewStatus.String != "" {
				entry["trainingReviewStatus"] = trainingReviewStatus.String
			}
			results = append(results, entry)
			if uint(len(results)) >= limit {
				break
			}
		}

		if err := rows.Err(); err != nil {
			rows.Close()
			log.Printf("TranscriptsHandler: error iterating rows: %v", err)
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to process transcripts: %v", err))
			return
		}
		rows.Close()

		if uint(len(results)) >= limit {
			break
		}
		if rowCount == 0 {
			break
		}
		if rowCount < int(chunkSize) {
			break
		}
		dbScanOffset += uint64(chunkSize)
	}

	if b, err := json.Marshal(results); err == nil {
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	} else {
		log.Printf("TranscriptsHandler: failed to marshal results: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, "failed to marshal transcripts")
	}
}

// TranscriptsTrainingProgressHandler returns community-wide Whisper training progress from the transcript collector.
func (api *Api) TranscriptsTrainingProgressHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	client := api.getClient(r)
	if client == nil || client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	collectorURL := defaultTranscriptCollectorURL
	api.Controller.Options.mutex.Lock()
	if u := strings.TrimSpace(api.Controller.Options.TranscriptionConfig.CollectorURL); u != "" {
		collectorURL = u
	}
	api.Controller.Options.mutex.Unlock()

	progress, err := fetchCollectorGlobalProgress(collectorURL)
	if err != nil {
		log.Printf("TranscriptsTrainingProgressHandler: %v", err)
		api.exitWithError(w, http.StatusBadGateway, "could not load training progress")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(progress)
}

// AlertPreferencesHandler handles GET/PUT /api/alerts/preferences
func (api *Api) AlertPreferencesHandler(w http.ResponseWriter, r *http.Request) {
	client := api.getClient(r)
	if client == nil || client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	switch r.Method {
	case http.MethodGet:
		// Get preferences from cache
		cachedPrefs := api.Controller.PreferencesCache.GetUserPreferences(client.User.Id)

		preferences := []map[string]any{}
		for _, pref := range cachedPrefs {
			// Look up systemRef and talkgroupRef from in-memory Systems
			var systemRef, talkgroupRef uint
			system, sysOk := api.Controller.Systems.GetSystemById(pref.SystemId)
			if !sysOk {
				continue
			}
			systemRef = system.SystemRef
			talkgroup, tgOk := system.Talkgroups.GetTalkgroupById(pref.TalkgroupId)
			if !tgOk {
				continue
			}
			talkgroupRef = talkgroup.TalkgroupRef
			if !api.Controller.userHasAccess(client.User, &Call{
				System:    system,
				Talkgroup: talkgroup,
			}) {
				continue
			}

			prefMap := map[string]any{
				"userId":             pref.UserId,
				"systemId":           pref.SystemId,
				"talkgroupId":        pref.TalkgroupId,
				"alertEnabled":       pref.AlertEnabled,
				"toneAlerts":         pref.ToneAlerts,
				"keywordAlerts":      pref.KeywordAlerts,
				"keywords":           pref.Keywords,
				"keywordListIds":     pref.KeywordListIds,
				"toneSetIds":         pref.ToneSetIds,
				"notificationSound":  pref.NotificationSound,
				"toneSetSounds":      pref.ToneSetSounds,
				"pagerAlert":         pref.PagerAlert,
				"toneSetPagerAlerts": pref.ToneSetPagerAlerts,
			}

			// Include systemRef and talkgroupRef for frontend matching
			if systemRef > 0 {
				prefMap["systemRef"] = systemRef
			}
			if talkgroupRef > 0 {
				prefMap["talkgroupRef"] = talkgroupRef
			}

			preferences = append(preferences, prefMap)
		}

		if b, err := json.Marshal(preferences); err == nil {
			w.Header().Set("Content-Type", "application/json")
			w.Write(b)
		} else {
			api.exitWithError(w, http.StatusInternalServerError, "failed to marshal preferences")
		}

	case http.MethodPut:
		// Update alert preferences
		var preferences []map[string]any
		if err := json.NewDecoder(r.Body).Decode(&preferences); err != nil {
			api.exitWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
			return
		}

		tx, err := api.Controller.Database.Sql.Begin()
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "failed to begin transaction")
			return
		}
		defer tx.Rollback()

		for _, pref := range preferences {
			var (
				requestSystem      uint64
				requestTg          uint64
				systemId           uint64
				alertEnabled       bool
				toneAlerts         bool = true
				keywordAlerts      bool = true
				keywords           []string
				keywordListIds     []uint64
				toneSetIds         []string
				notificationSound  string
				toneSetSounds      map[string]string
				pagerAlert         bool
				toneSetPagerAlerts map[string]bool
			)

			// Accept either systemRef or systemId field names — prefer systemRef
			// since the resolution logic queries by systemRef column first,
			// and sending DB PKs as systemId causes wrong-system resolution
			// when another system's systemRef happens to equal the PK value
			if v, ok := pref["systemRef"].(float64); ok {
				requestSystem = uint64(v)
			}
			if v, ok := pref["systemId"].(float64); ok && requestSystem == 0 {
				requestSystem = uint64(v)
			}
			// Accept either talkgroupRef or talkgroupId — prefer talkgroupRef
			if v, ok := pref["talkgroupRef"].(float64); ok {
				requestTg = uint64(v)
			}
			if v, ok := pref["talkgroupId"].(float64); ok && requestTg == 0 {
				requestTg = uint64(v)
			}
			if v, ok := pref["alertEnabled"].(bool); ok {
				alertEnabled = v
			}
			if v, ok := pref["toneAlerts"].(bool); ok {
				toneAlerts = v
			}
			if v, ok := pref["keywordAlerts"].(bool); ok {
				keywordAlerts = v
			}
			if v, ok := pref["keywords"].([]any); ok {
				for _, kw := range v {
					if k, ok := kw.(string); ok {
						keywords = append(keywords, k)
					}
				}
			}
			if v, ok := pref["keywordListIds"].([]any); ok {
				for _, id := range v {
					switch idVal := id.(type) {
					case float64:
						keywordListIds = append(keywordListIds, uint64(idVal))
					case string:
						if parsed, err := strconv.ParseUint(idVal, 10, 64); err == nil {
							keywordListIds = append(keywordListIds, parsed)
						}
					}
				}
			}
			if v, ok := pref["toneSetIds"].([]any); ok {
				for _, value := range v {
					switch idVal := value.(type) {
					case string:
						toneSetIds = append(toneSetIds, idVal)
					case float64:
						toneSetIds = append(toneSetIds, fmt.Sprintf("%.0f", idVal))
					}
				}
			}
			_, hasNotificationSound := pref["notificationSound"]
			if v, ok := pref["notificationSound"].(string); ok {
				notificationSound = v
			}
			_, hasToneSetSounds := pref["toneSetSounds"]
			if v, ok := pref["toneSetSounds"].(map[string]any); ok {
				toneSetSounds = make(map[string]string)
				for k, val := range v {
					if s, ok := val.(string); ok {
						toneSetSounds[k] = s
					}
				}
			}
			_, hasPagerAlert := pref["pagerAlert"]
			if v, ok := pref["pagerAlert"].(bool); ok {
				pagerAlert = v
			}
			_, hasToneSetPagerAlerts := pref["toneSetPagerAlerts"]
			if v, ok := pref["toneSetPagerAlerts"].(map[string]any); ok {
				toneSetPagerAlerts = make(map[string]bool)
				for k, val := range v {
					if b, ok := val.(bool); ok {
						toneSetPagerAlerts[k] = b
					}
				}
			}

			// Resolve systemId: prefer systemRef, fallback to systemId
			systemId = 0
			// Try systemRef first to avoid collision (e.g., OH Geauga systemRef=28 vs OH Statewide MA systemId=28)
			resolveSystemQuery := fmt.Sprintf(`SELECT "systemId" FROM "systems" WHERE "systemRef" = %d`, requestSystem)
			if err := api.Controller.Database.Sql.QueryRow(resolveSystemQuery).Scan(&systemId); err != nil {
				// Fallback: try as systemId
				resolveSystemQuery = fmt.Sprintf(`SELECT "systemId" FROM "systems" WHERE "systemId" = %d`, requestSystem)
				if err := api.Controller.Database.Sql.QueryRow(resolveSystemQuery).Scan(&systemId); err != nil {
					api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("skipping preference: could not resolve systemId from value=%d", requestSystem))
					continue
				}
			}

			// Validate that talkgroup exists and get tone detection status (prefer talkgroupRef, fallback to talkgroupId)
			var dbTalkgroupId uint64 = 0
			var toneDetectionEnabled bool = false
			// Try talkgroupRef first
			verifyQuery := fmt.Sprintf(`SELECT "talkgroupId", "toneDetectionEnabled" FROM "talkgroups" WHERE "systemId" = %d AND "talkgroupRef" = %d`, systemId, requestTg)
			if err := api.Controller.Database.Sql.QueryRow(verifyQuery).Scan(&dbTalkgroupId, &toneDetectionEnabled); err != nil {
				// Fallback: try as talkgroupId
				verifyQuery = fmt.Sprintf(`SELECT "talkgroupId", "toneDetectionEnabled" FROM "talkgroups" WHERE "systemId" = %d AND "talkgroupId" = %d`, systemId, requestTg)
				if err := api.Controller.Database.Sql.QueryRow(verifyQuery).Scan(&dbTalkgroupId, &toneDetectionEnabled); err != nil {
					// Talkgroup doesn't exist, skip this preference
					api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("skipping preference for non-existent talkgroup: systemId=%d, providedTalkgroup=%d", systemId, requestTg))
					continue
				}
			}

			// If tone detection is not enabled for this talkgroup, disable tone alerts
			if !toneDetectionEnabled && toneAlerts {
				toneAlerts = false
			}

			keywordsJson, _ := json.Marshal(keywords)
			keywordListIdsJson, _ := json.Marshal(keywordListIds)
			toneSetIdsJson, _ := json.Marshal(toneSetIds)
			toneSetSoundsJson, _ := json.Marshal(toneSetSounds)
			toneSetPagerAlertsJson, _ := json.Marshal(toneSetPagerAlerts)

			// Ensure we never store "null" for arrays/objects
			if string(keywordsJson) == "null" {
				keywordsJson = []byte("[]")
			}
			if string(keywordListIdsJson) == "null" {
				keywordListIdsJson = []byte("[]")
			}
			if string(toneSetIdsJson) == "null" {
				toneSetIdsJson = []byte("[]")
			}
			if string(toneSetSoundsJson) == "null" {
				toneSetSoundsJson = []byte("{}")
			}
			if string(toneSetPagerAlertsJson) == "null" {
				toneSetPagerAlertsJson = []byte("{}")
			}

			// DEBUG: Log tone set preferences being saved
			if toneAlerts {
				meaning := "ALL TONE SETS"
				if len(toneSetIds) > 0 {
					meaning = fmt.Sprintf("SPECIFIC: %v", toneSetIds)
				}
				api.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("💾 [TONE SET DEBUG] Saving preference for user %d, system %d, talkgroup %d: %s (alertEnabled=%t)", client.User.Id, systemId, dbTalkgroupId, meaning, alertEnabled))
				api.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("💾 [TONE SET DEBUG] JSON being stored: %s", string(toneSetIdsJson)))
			} else if alertEnabled {
				api.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("💾 [TONE SET DEBUG] Saving preference for user %d, system %d, talkgroup %d: toneAlerts=false (only keyword alerts)", client.User.Id, systemId, dbTalkgroupId))
			}

			// Upsert preference using verified database talkgroupId
			// A preferences save that omits sound or pager fields must not wipe
			// values set elsewhere. An explicit empty string still means default.
			query := fmt.Sprintf(`INSERT INTO "userAlertPreferences" ("userId", "systemId", "talkgroupId", "alertEnabled", "toneAlerts", "keywordAlerts", "keywords", "keywordListIds", "toneSetIds", "notificationSound", "toneSetSounds", "pagerAlert", "toneSetPagerAlerts") VALUES (%d, %d, %d, %t, %t, %t, $1, $2, $3, $4, $5, %t, $6) ON CONFLICT ("userId", "systemId", "talkgroupId") DO UPDATE SET "alertEnabled" = %t, "toneAlerts" = %t, "keywordAlerts" = %t, "keywords" = $1, "keywordListIds" = $2, "toneSetIds" = $3, "notificationSound" = CASE WHEN $7 THEN $4 ELSE "userAlertPreferences"."notificationSound" END, "toneSetSounds" = CASE WHEN $8 THEN $5 ELSE "userAlertPreferences"."toneSetSounds" END, "pagerAlert" = CASE WHEN $9 THEN %t ELSE "userAlertPreferences"."pagerAlert" END, "toneSetPagerAlerts" = CASE WHEN $10 THEN $6 ELSE "userAlertPreferences"."toneSetPagerAlerts" END`, client.User.Id, systemId, dbTalkgroupId, alertEnabled, toneAlerts, keywordAlerts, pagerAlert, alertEnabled, toneAlerts, keywordAlerts, pagerAlert)

			if _, err := tx.Exec(query, string(keywordsJson), string(keywordListIdsJson), string(toneSetIdsJson), notificationSound, string(toneSetSoundsJson), string(toneSetPagerAlertsJson), hasNotificationSound, hasToneSetSounds, hasPagerAlert, hasToneSetPagerAlerts); err != nil {
				api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to update preference: %v", err))
				return
			}
		}

		if err := tx.Commit(); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "failed to commit transaction")
			return
		}

		// Reload preferences cache after save
		if err := api.Controller.PreferencesCache.Read(api.Controller.Database); err != nil {
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to reload preferences cache after save: %v", err))
			// Don't fail the request - cache will be stale but functional
		}

		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"success": true}`))

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// KeywordListsHandler handles GET/POST /api/keyword-lists
func (api *Api) KeywordListsHandler(w http.ResponseWriter, r *http.Request) {
	client := api.getClient(r)
	if client == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// Allow admin token authentication (client.IsAdmin) or user authentication (client.User != nil)
	if !client.IsAdmin && client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	switch r.Method {
	case http.MethodGet:
		// Get all keyword lists from cache
		cachedLists := api.Controller.KeywordListsCache.GetAllLists()

		lists := []map[string]any{}
		for _, list := range cachedLists {
			lists = append(lists, map[string]any{
				"id":          list.Id,
				"label":       list.Label,
				"description": list.Description,
				"keywords":    list.Keywords,
				"order":       list.Order,
				"createdAt":   list.CreatedAt,
			})
		}

		if b, err := json.Marshal(lists); err == nil {
			w.Header().Set("Content-Type", "application/json")
			w.Write(b)
		} else {
			api.exitWithError(w, http.StatusInternalServerError, "failed to marshal keyword lists")
		}

	case http.MethodPost:
		// Create keyword list (admin only)
		if !api.isAdmin(client) {
			api.exitWithError(w, http.StatusForbidden, "admin only")
			return
		}

		var list map[string]any
		if err := json.NewDecoder(r.Body).Decode(&list); err != nil {
			api.exitWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
			return
		}

		var (
			label       string
			description string
			keywords    []string
			order       uint
		)

		if v, ok := list["label"].(string); ok {
			label = v
		}
		if v, ok := list["description"].(string); ok {
			description = v
		}
		if v, ok := list["keywords"].([]any); ok {
			for _, kw := range v {
				if k, ok := kw.(string); ok {
					keywords = append(keywords, k)
				}
			}
		}
		if v, ok := list["order"].(float64); ok {
			order = uint(v)
		}

		keywordsJson, _ := json.Marshal(keywords)

		query := fmt.Sprintf(`INSERT INTO "keywordLists" ("label", "description", "keywords", "order", "createdAt") VALUES ('%s', '%s', '%s', %d, %d) RETURNING "keywordListId"`, escapeQuotes(label), escapeQuotes(description), escapeQuotes(string(keywordsJson)), order, time.Now().UnixMilli())

		var listId uint64
		if err := api.Controller.Database.Sql.QueryRow(query).Scan(&listId); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to create keyword list: %v", err))
			return
		}

		// Reload keyword lists cache after creation
		if err := api.Controller.KeywordListsCache.Read(api.Controller.Database); err != nil {
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to reload keyword lists cache after create: %v", err))
		}

		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(fmt.Sprintf(`{"id": %d, "success": true}`, listId)))

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// KeywordListHandler handles PUT/DELETE /api/keyword-lists/{id}
func (api *Api) KeywordListHandler(w http.ResponseWriter, r *http.Request) {
	client := api.getClient(r)
	if client == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// Allow admin token authentication (client.IsAdmin) or user authentication (client.User != nil)
	if !client.IsAdmin && client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	if !api.isAdmin(client) {
		api.exitWithError(w, http.StatusForbidden, "admin only")
		return
	}

	// Extract list ID from path
	path := strings.TrimPrefix(r.URL.Path, "/api/keyword-lists/")
	listId, err := strconv.ParseUint(path, 10, 64)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, "invalid keyword list id")
		return
	}

	switch r.Method {
	case http.MethodPut:
		var list map[string]any
		if err := json.NewDecoder(r.Body).Decode(&list); err != nil {
			api.exitWithError(w, http.StatusBadRequest, fmt.Sprintf("invalid request body: %v", err))
			return
		}

		var (
			label       string
			description string
			keywords    []string
			order       uint
		)

		if v, ok := list["label"].(string); ok {
			label = v
		}
		if v, ok := list["description"].(string); ok {
			description = v
		}
		if v, ok := list["keywords"].([]any); ok {
			for _, kw := range v {
				if k, ok := kw.(string); ok {
					keywords = append(keywords, k)
				}
			}
		}
		if v, ok := list["order"].(float64); ok {
			order = uint(v)
		}

		keywordsJson, _ := json.Marshal(keywords)

		query := fmt.Sprintf(`UPDATE "keywordLists" SET "label" = '%s', "description" = '%s', "keywords" = '%s', "order" = %d WHERE "keywordListId" = %d`, escapeQuotes(label), escapeQuotes(description), escapeQuotes(string(keywordsJson)), order, listId)

		if _, err := api.Controller.Database.Sql.Exec(query); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to update keyword list: %v", err))
			return
		}

		// Reload keyword lists cache after update
		if err := api.Controller.KeywordListsCache.Read(api.Controller.Database); err != nil {
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to reload keyword lists cache after update: %v", err))
		}

		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"success": true}`))

	case http.MethodDelete:
		// First, remove references to this keyword list from all user alert preferences
		prefsQuery := `SELECT "userAlertPreferenceId", "keywordListIds" FROM "userAlertPreferences" WHERE "keywordListIds" != '[]' AND "keywordListIds" != ''`
		prefsRows, err := api.Controller.Database.Sql.Query(prefsQuery)
		if err == nil {
			defer prefsRows.Close()

			for prefsRows.Next() {
				var prefId uint64
				var keywordListIdsJson string
				if err := prefsRows.Scan(&prefId, &keywordListIdsJson); err != nil {
					continue
				}

				var keywordListIds []uint64
				if err := json.Unmarshal([]byte(keywordListIdsJson), &keywordListIds); err != nil {
					continue
				}

				// Check if this preference references the keyword list being deleted
				hasReference := false
				newIds := make([]uint64, 0)
				for _, id := range keywordListIds {
					if id == listId {
						hasReference = true
						// Skip this ID (remove it from the list)
					} else {
						newIds = append(newIds, id)
					}
				}

				// Update the preference if it referenced the deleted keyword list
				if hasReference {
					newIdsJson, _ := json.Marshal(newIds)
					updateQuery := fmt.Sprintf(`UPDATE "userAlertPreferences" SET "keywordListIds" = '%s' WHERE "userAlertPreferenceId" = %d`, escapeQuotes(string(newIdsJson)), prefId)
					if _, err := api.Controller.Database.Sql.Exec(updateQuery); err != nil {
						log.Printf("Warning: failed to update user alert preference %d when deleting keyword list %d: %v", prefId, listId, err)
					}
				}
			}
		}

		// Now delete the keyword list
		query := fmt.Sprintf(`DELETE FROM "keywordLists" WHERE "keywordListId" = %d`, listId)
		if _, err := api.Controller.Database.Sql.Exec(query); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to delete keyword list: %v", err))
			return
		}

		// Reload both caches after deletion
		if err := api.Controller.KeywordListsCache.Read(api.Controller.Database); err != nil {
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to reload keyword lists cache after delete: %v", err))
		}
		if err := api.Controller.PreferencesCache.Read(api.Controller.Database); err != nil {
			api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("failed to reload preferences cache after keyword list delete: %v", err))
		}

		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"success": true}`))

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// getClient extracts client from request (helper for API handlers)
func (api *Api) getClient(r *http.Request) *Client {
	// Get PIN/token from query parameter or Authorization header
	token := r.URL.Query().Get("pin")
	if token == "" {
		authHeader := r.Header.Get("Authorization")
		if authHeader != "" {
			// Handle both "Bearer <token>" and direct token formats
			if strings.HasPrefix(authHeader, "Bearer ") {
				token = strings.TrimPrefix(authHeader, "Bearer ")
			} else {
				// Direct token (admin service format)
				token = authHeader
			}
		}
	}

	if token == "" {
		return nil
	}

	// First check if it's an admin token
	if api.Controller.Admin != nil && api.Controller.Admin.ValidateToken(token) {
		// Return a client marked as admin
		return &Client{
			User:    nil, // Admin token, not a user
			IsAdmin: true,
		}
	}

	// Then try to find user by PIN
	user := api.Controller.Users.GetUserByPin(token)
	if user != nil {
		// Create a client for this request
		return &Client{
			User:    user,
			IsAdmin: false,
		}
	}

	return nil
}

// isAdmin checks if client is admin
func (api *Api) isAdmin(client *Client) bool {
	if client == nil {
		return false
	}

	// Check if client was authenticated with admin token
	if client.IsAdmin {
		return true
	}

	// For now, regular users are not admins
	// This could be extended to check user roles in the future
	return false
}

func (api *Api) SettingsSaveHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	// Parse request body
	var settings map[string]interface{}
	if err := json.NewDecoder(r.Body).Decode(&settings); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Protect AccountExpiresAt - remove it from user-provided settings if present
	// This field is server-managed and cannot be modified by users
	delete(settings, "accountExpiresAt")

	// Convert settings to JSON string
	settingsJson, err := json.Marshal(settings)
	if err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to marshal settings")
		return
	}

	// Save settings to user
	user.Settings = string(settingsJson)
	if err := api.Controller.Users.Update(user); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update user")
		return
	}

	// Write to database
	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		log.Printf("ERROR: Failed to write user settings to database: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to save settings: %v", err))
		return
	}

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Settings saved successfully",
	})
}

// AccountGetHandler handles GET requests to get current user account information
func (api *Api) AccountGetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	// Parse timestamps - return nil for invalid/empty values instead of 0
	var createdAtTimestamp interface{}
	var lastLoginTimestamp interface{}

	if user.CreatedAt != "" && user.CreatedAt != "0" {
		if parsed, err := strconv.ParseInt(user.CreatedAt, 10, 64); err == nil && parsed > 0 {
			createdAtTimestamp = parsed
		} else {
			createdAtTimestamp = nil
		}
	} else {
		createdAtTimestamp = nil
	}

	if user.LastLogin != "" && user.LastLogin != "0" {
		if parsed, err := strconv.ParseInt(user.LastLogin, 10, 64); err == nil && parsed > 0 {
			lastLoginTimestamp = parsed
		} else {
			lastLoginTimestamp = nil
		}
	} else {
		lastLoginTimestamp = nil
	}

	// Get user group information and determine if billing is required
	var groupName string
	var billingRequired bool
	var currentPriceId string = ""
	var subscriptionStatusDisplay string = user.SubscriptionStatus
	if user.UserGroupId > 0 {
		group := api.Controller.UserGroups.Get(user.UserGroupId)
		if group != nil {
			groupName = group.Name

			// Determine if billing is required for this user
			if api.Controller.Options.StripePaywallEnabled && group.BillingEnabled {
				if group.BillingMode == "group_admin" {
					// For group_admin mode, only admins need billing
					billingRequired = user.IsGroupAdmin
					// If not an admin, always show that billing is managed by group admin
					// This applies regardless of subscription status (active, canceled, etc.)
					if !user.IsGroupAdmin {
						subscriptionStatusDisplay = "group_admin_managed"
					}
				} else {
					// For all_users mode, all users need billing
					billingRequired = true
				}
			} else {
				// Billing not enabled for this group
				billingRequired = false
				// Show that billing is not required
				if user.SubscriptionStatus == "canceled" || user.SubscriptionStatus == "not_billed" || user.SubscriptionStatus == "" {
					subscriptionStatusDisplay = "not_billed"
				}
			}
		}
	}

	// Get subscription line items from Stripe: the first price (legacy
	// currentPriceId) and the full set of billed price IDs (for per-group state).
	subPriceIds := map[string]bool{}
	var accountSubLines []subLine
	var subPeriodEnd int64
	var subTrialing, subCancelAtPeriodEnd bool
	if user.StripeSubscriptionId != "" && api.Controller.Options.StripeSecretKey != "" {
		stripe.Key = api.Controller.Options.StripeSecretKey
		sub, err := subscription.Get(user.StripeSubscriptionId, nil)
		if err == nil && sub.Items != nil {
			accountSubLines = subLinesFrom(sub)
			subPeriodEnd = subscriptionPeriodEnd(sub)
			subTrialing = sub.Status == stripe.SubscriptionStatusTrialing
			subCancelAtPeriodEnd = sub.CancelAtPeriodEnd
			for i, item := range sub.Items.Data {
				if item == nil || item.Price == nil {
					continue
				}
				if i == 0 {
					currentPriceId = item.Price.ID
				}
				subPriceIds[item.Price.ID] = true
			}
		} else if err != nil {
			log.Printf("Failed to fetch subscription %s to get price IDs: %v", user.StripeSubscriptionId, err)
		}
	}

	bundleEnv := api.newBundleEnv()
	bundleIdOf := func(groupId uint64) string {
		if b, _ := bundleEnv.bundleForGroup(groupId); b != nil {
			return b.Id
		}
		return ""
	}
	bundleRoleOf := func(groupId uint64) string {
		b, isCeiling := bundleEnv.bundleForGroup(groupId)
		switch {
		case b == nil:
			return ""
		case isCeiling:
			return "ceiling"
		}
		return "member"
	}
	tierOptions := func(g *UserGroup) []PricingOption {
		return api.bundleTierOptions(bundleEnv, g.Id, accountSubLines, g.GetVisiblePricingOptions())
	}
	coveredByCeiling := func(groupId uint64) bool {
		b, isCeiling := bundleEnv.bundleForGroup(groupId)
		return b != nil && !isCeiling && bundleEnv.stateOf(b, accountSubLines).ceiling != nil
	}

	// Per-group membership list (all tiers the user belongs to).
	memberships := []map[string]interface{}{}
	for _, gid := range user.GroupIds() {
		g := api.Controller.UserGroups.Get(gid)
		if g == nil {
			continue
		}
		// Which of this group's prices is on the subscription (if any).
		priceId := ""
		for _, o := range g.GetPricingOptions() {
			if subPriceIds[o.PriceId] {
				priceId = o.PriceId
				break
			}
		}
		memberships = append(memberships, map[string]interface{}{
			"groupId":        g.Id,
			"name":           g.Name,
			"billingEnabled": g.BillingEnabled,
			"selfBillable":   g.IsSelfBillable(),
			"paid":           priceId != "",
			"priceId":        priceId,
			"isPrimary":      g.Id == user.UserGroupId,
			"pricingOptions": tierOptions(g),
			"bundleId":       bundleIdOf(g.Id),
			"bundleRole":     bundleRoleOf(g.Id),
		})
	}

	// Public self-billable tiers the user has not joined yet (for the add picker).
	// Fallback tiers are left out while the user holds a paid tier: the paid
	// tier replaces them, and adding one would be refused anyway.
	hasPaidTier := userHasPaidMembership(user, api.Controller.UserGroups.Get)
	availableTiers := []map[string]interface{}{}
	for _, g := range api.Controller.UserGroups.GetPublicRegistrationGroups() {
		if g == nil || user.IsMemberOf(g.Id) || !g.IsSelfBillable() || coveredByCeiling(g.Id) {
			continue
		}
		if hasPaidTier && isFallbackGroup(g) {
			continue
		}
		availableTiers = append(availableTiers, map[string]interface{}{
			"groupId":        g.Id,
			"name":           g.Name,
			"description":    g.Description,
			"billingEnabled": g.BillingEnabled,
			"pricingOptions": tierOptions(g),
			"bundleId":       bundleIdOf(g.Id),
			"bundleRole":     bundleRoleOf(g.Id),
		})
	}

	// Get pricing options from user's group if billing is enabled
	var pricingOptions []PricingOption
	if user.UserGroupId > 0 {
		group := api.Controller.UserGroups.Get(user.UserGroupId)
		if group != nil && group.BillingEnabled {
			pricingOptions = group.GetVisiblePricingOptions()
		}
	}

	// Multi-tier: billing is also required when any self-billable paid membership
	// is unpaid (price not on the Stripe subscription). Primary-group-only
	// billingRequired left free-primary + unpaid paid-tier users unable to
	// Subscribe on mobile hub / native app.
	unpaidCheckoutItems := []map[string]interface{}{}
	for _, m := range memberships {
		billingEnabled, _ := m["billingEnabled"].(bool)
		selfBillable, _ := m["selfBillable"].(bool)
		paid, _ := m["paid"].(bool)
		if !billingEnabled || !selfBillable || paid {
			continue
		}
		opts, _ := m["pricingOptions"].([]PricingOption)
		if len(opts) == 0 {
			continue
		}
		billingRequired = true
		// Legacy pricingOptions: if primary has none, expose unpaid-tier plans
		// so older clients still show something to pick.
		if len(pricingOptions) == 0 {
			pricingOptions = opts
		}
		gid, _ := m["groupId"].(uint64)
		unpaidCheckoutItems = append(unpaidCheckoutItems, map[string]interface{}{
			"groupId":        gid,
			"name":           m["name"],
			"pricingOptions": opts,
		})
	}

	freePlanName := ""
	if free := api.Controller.UserGroups.GetFreePlanGroup(); free != nil {
		freePlanName = free.Name
	}

	// Shown in the "cancel everything" warning: where the user lands and which
	// regular (non-bundle) paid plans they could switch to instead.
	fallbackTierName := ""
	for _, gid := range fallbackGroupIds(api.Controller.UserGroups.GetAll()) {
		if g := api.Controller.UserGroups.Get(gid); g != nil {
			fallbackTierName = g.Name
			break
		}
	}
	conventionalPlans := []map[string]interface{}{}
	for _, g := range api.Controller.UserGroups.GetPublicRegistrationGroups() {
		if g == nil || !g.BillingEnabled || !g.IsSelfBillable() || user.IsMemberOf(g.Id) {
			continue
		}
		if b, _ := bundleEnv.bundleForGroup(g.Id); b != nil {
			continue
		}
		opts := g.GetVisiblePricingOptions()
		if len(opts) == 0 {
			continue
		}
		conventionalPlans = append(conventionalPlans, map[string]interface{}{
			"groupId":     g.Id,
			"name":        g.Name,
			"description": g.Description,
			"price":       opts[0].Amount,
		})
	}

	// Return user account info (excluding sensitive data)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"id":                        user.Id,
		"email":                     user.Email,
		"firstName":                 user.FirstName,
		"lastName":                  user.LastName,
		"zipCode":                   user.ZipCode,
		"verified":                  user.Verified,
		"systemAdmin":               user.SystemAdmin,
		"createdAt":                 createdAtTimestamp,
		"lastLogin":                 lastLoginTimestamp,
		"userGroupId":               user.UserGroupId,
		"userGroupName":             groupName,
		"isGroupAdmin":              user.IsGroupAdmin,
		"delayModerator":            api.Controller.DelayModeration.IsModerator(user),
		"adminPermissions":          api.Controller.AdminRoles.Permissions(user.Id),
		"stripeCustomerId":          user.StripeCustomerId,
		"stripeSubscriptionId":      user.StripeSubscriptionId,
		"subscriptionStatus":        user.SubscriptionStatus,
		"subscriptionStatusDisplay": subscriptionStatusDisplay,
		"currentPriceId":            currentPriceId,
		"pricingOptions":            pricingOptions,
		"hasBilling":                user.StripeCustomerId != "",
		"billingRequired":           billingRequired,
		"pinExpired":                user.PinExpired(),
		"pinExpiresAt":              user.PinExpiresAt,
		"freePlanName":              freePlanName,
		"memberships":               memberships,
		"availableTiers":            availableTiers,
		"unpaidCheckoutItems":       unpaidCheckoutItems,
		"bundles":                   api.bundleAccountInfo(user, accountSubLines),
		"subscriptionPeriodEnd":     subPeriodEnd,
		"subscriptionTrialing":      subTrialing,
		"cancelAtPeriodEnd":         subCancelAtPeriodEnd,
		"intervalSwitch":            api.intervalSwitchInfo(accountSubLines, subTrialing),
		"fallbackTierName":          fallbackTierName,
		"conventionalPlans":         conventionalPlans,
	})
}

// userFromRequestPin resolves the authenticated user from a ?pin= query param
// or a Bearer token.
func (api *Api) userFromRequestPin(r *http.Request) *User {
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}
	if pin == "" {
		return nil
	}
	return api.Controller.Users.GetUserByPin(pin)
}

// SubscriptionGroupAddHandler adds a paid, self-billable public tier to the
// user's combined subscription. With an active subscription the item is added
// server-side with proration (charging the saved card); otherwise a combined
// checkout URL is returned for the client to complete.
// keyedMutex serializes operations per key (here, per user id) so concurrent
// tier add/remove requests for the same user cannot interleave Stripe changes
// with membership writes.
type keyedMutex struct {
	mu sync.Mutex
	m  map[uint64]*sync.Mutex
}

func (k *keyedMutex) lock(id uint64) func() {
	k.mu.Lock()
	if k.m == nil {
		k.m = map[uint64]*sync.Mutex{}
	}
	mu, ok := k.m[id]
	if !ok {
		mu = &sync.Mutex{}
		k.m[id] = mu
	}
	k.mu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// tierMutations serializes self-service tier changes per user.
var tierMutations keyedMutex

// persistTierMembership saves a membership change and reports whether it was
// durably written. Tier add/remove must not report success when the canonical
// membership failed to persist (Stripe may already have been changed, so the
// caller needs to surface the mismatch rather than silently diverge). Uses a
// targeted single-row update rather than rewriting every user.
func (api *Api) persistTierMembership(user *User) error {
	if err := api.Controller.Users.Update(user); err != nil {
		return err
	}
	if err := api.Controller.Users.WriteSubscriptionState(user, api.Controller.Database); err != nil {
		return err
	}
	api.Controller.SyncConfigToFile()
	// Push refreshed scoped channels to any live sessions for this user.
	api.Controller.Clients.RefreshConfigForGroup(api.Controller, user.UserGroupId)
	return nil
}

func (api *Api) SubscriptionGroupAddHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	user := api.userFromRequestPin(r)
	if user == nil {
		api.exitWithJSONError(w, http.StatusUnauthorized, "PIN required")
		return
	}
	// Serialize tier mutations for this user so concurrent add/remove requests
	// cannot interleave Stripe changes with membership writes.
	unlock := tierMutations.lock(user.Id)
	defer unlock()

	var request struct {
		GroupId uint64 `json:"groupId"`
		PriceId string `json:"priceId"`
		// Preview returns what adding the tier would cost without adding it.
		Preview bool `json:"preview"`
		// ProrationDate echoes the reviewed preview so the charge matches it.
		ProrationDate int64 `json:"prorationDate"`
		// RestartCycle starts the new plan today instead of keeping the
		// renewal date.
		RestartCycle bool `json:"restartCycle"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	group := api.Controller.UserGroups.Get(request.GroupId)
	if group == nil || !group.IsPublicRegistration || !group.IsSelfBillable() {
		api.exitWithJSONError(w, http.StatusBadRequest, "Tier is not available for self-service subscription")
		return
	}

	// Free tier: membership-only, no Stripe.
	if !group.BillingEnabled {
		if user.IsMemberOf(request.GroupId) {
			api.exitWithJSONError(w, http.StatusBadRequest, "You already have this tier")
			return
		}
		if isFallbackGroup(group) && userHasPaidMembership(user, api.Controller.UserGroups.Get) {
			api.exitWithJSONError(w, http.StatusBadRequest, "Your paid plan already replaces this tier")
			return
		}
		if group.MaxUsers > 0 && api.Controller.UserGroups.GetUserCount(group.Id, api.Controller.Users) >= group.MaxUsers {
			api.exitWithJSONError(w, http.StatusForbidden, "This tier is full")
			return
		}
		if request.Preview {
			// Nothing to bill: a free tier is added as soon as it's confirmed.
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{"free": true})
			return
		}
		user.AddGroup(request.GroupId)
		if err := api.persistTierMembership(user); err != nil {
			api.exitWithJSONError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to save membership: %v", err))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"added": true, "groupIds": user.GroupIds()})
		return
	}

	if group.BillingMode != "all_users" {
		api.exitWithJSONError(w, http.StatusBadRequest, "Tier is not available for self-service subscription")
		return
	}
	validPrice := false
	for _, o := range group.GetVisiblePricingOptions() {
		if o.PriceId == request.PriceId {
			validPrice = true
			break
		}
	}
	if !validPrice {
		api.exitWithJSONError(w, http.StatusBadRequest, "Invalid price for tier")
		return
	}
	// Already a paid member? (Membership without a subscription item is stale and
	// allowed to proceed so it can be (re)billed.)
	if user.IsMemberOf(request.GroupId) && api.userPaysForGroup(user, group) {
		api.exitWithJSONError(w, http.StatusBadRequest, "You are already subscribed to this tier")
		return
	}
	// Block paid self-add when the user's customer is a group-shared customer.
	if primary := api.Controller.UserGroups.Get(user.UserGroupId); primary != nil && primary.BillingMode == "group_admin" {
		api.exitWithJSONError(w, http.StatusBadRequest, "Your billing is managed by a group admin; paid tiers cannot be self-added")
		return
	}

	// Paid tiers honor the group's user cap too (free tiers check above).
	if group.MaxUsers > 0 && !user.IsMemberOf(group.Id) &&
		api.Controller.UserGroups.GetUserCount(group.Id, api.Controller.Users) >= group.MaxUsers {
		api.exitWithJSONError(w, http.StatusForbidden, "This tier is full")
		return
	}

	stripe.Key = api.Controller.Options.StripeSecretKey
	if stripe.Key == "" {
		api.exitWithJSONError(w, http.StatusBadRequest, "Billing is not configured")
		return
	}

	// Branch A: active/trialing subscription → add a line item with proration.
	if user.StripeSubscriptionId != "" {
		sub, err := subscription.Get(user.StripeSubscriptionId, nil)
		if err == nil && subscriptionNeedsPayment(sub) {
			// Past due: pay the open invoice first. A checkout would start a
			// second subscription.
			api.exitWithJSONError(w, http.StatusConflict, paymentProblemMessage)
			return
		}
		if err == nil && subscriptionChangeable(sub) {
			env := api.newBundleEnv()
			if b, isCeiling := env.bundleForGroup(group.Id); b != nil {
				lines := subLinesFrom(sub)
				st := env.stateOf(b, lines)
				want := []uint64{}
				if !isCeiling {
					if st.ceiling != nil {
						api.exitWithJSONError(w, http.StatusBadRequest,
							fmt.Sprintf("You have %s, which already includes %s", env.groupName(b.CeilingGroupId), group.Name))
						return
					}
					want = append(sortedGroupIds(st.members), group.Id)
				}
				ch, err := env.planBundleChange(b, lines, want, isCeiling, fixedTaxRateForBundle(b, sub))
				if err != nil {
					api.exitWithJSONError(w, http.StatusBadRequest, err.Error())
					return
				}
				if request.Preview {
					previews, err := api.previewBothWays(sub, ch)
					if err != nil {
						msg, status := planChangeError("Could not preview the change", err)
						api.exitWithJSONError(w, status, msg)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					json.NewEncoder(w).Encode(previews)
					return
				}
				if request.RestartCycle && sub.Status == stripe.SubscriptionStatusTrialing {
					api.exitWithJSONError(w, http.StatusBadRequest, "Your billing date can't be restarted during a free trial")
					return
				}
				ch.ProrationDate = request.ProrationDate
				ch.RestartCycle = request.RestartCycle
				if _, err := api.applyBundleChange(user, sub, ch); err != nil {
					msg, status := planChangeError("Failed to update subscription", err)
					api.exitWithJSONError(w, status, msg)
					return
				}
				log.Printf("Added tier %q to user %s through bundle %q", group.Name, user.Email, b.Name)
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]interface{}{"added": true, "groupIds": user.GroupIds()})
				return
			}
			if request.Preview {
				previews, err := api.previewBothWays(sub, &bundleChange{Items: []*stripe.SubscriptionItemsParams{
					{Price: stripe.String(request.PriceId), Quantity: stripe.Int64(1)},
				}})
				if err != nil {
					msg, status := planChangeError("Could not preview the change", err)
					api.exitWithJSONError(w, status, msg)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(previews)
				return
			}
			if request.RestartCycle && sub.Status == stripe.SubscriptionStatusTrialing {
				api.exitWithJSONError(w, http.StatusBadRequest, "Your billing date can't be restarted during a free trial")
				return
			}
			proration, payment := changeBilling(sub)
			itemParams := &stripe.SubscriptionItemParams{
				Subscription:      stripe.String(sub.ID),
				Price:             stripe.String(request.PriceId),
				Quantity:          stripe.Int64(1),
				ProrationBehavior: stripe.String(proration),
				PaymentBehavior:   payment,
			}
			if pd := reviewedProrationDate(request.ProrationDate, sub); pd > 0 {
				itemParams.ProrationDate = stripe.Int64(pd)
			}
			var addErr error
			if request.RestartCycle {
				// Restarting the cycle is a subscription-level change, so the
				// tier is added through a subscription update instead.
				params := &stripe.SubscriptionParams{
					Items:                 []*stripe.SubscriptionItemsParams{{Price: stripe.String(request.PriceId), Quantity: stripe.Int64(1)}},
					BillingCycleAnchorNow: stripe.Bool(true),
				}
				applyChangeBilling(sub, params)
				resumeIfCanceling(sub, params)
				_, addErr = subscription.Update(sub.ID, params)
			} else {
				_, addErr = subscriptionitem.New(itemParams)
			}
			if err := addErr; err != nil {
				msg, status := planChangeError("Failed to add tier", err)
				api.exitWithJSONError(w, status, msg)
				return
			}
			// Adding a tier while a cancellation is scheduled keeps the subscription.
			if sub.CancelAtPeriodEnd {
				if _, err := subscription.Update(sub.ID, &stripe.SubscriptionParams{CancelAtPeriodEnd: stripe.Bool(false)}); err != nil {
					log.Printf("Failed to clear scheduled cancellation on %s: %v", sub.ID, err)
				}
			}
			// Re-read the subscription so membership is reconciled from the
			// post-change line items. Never reconcile from the pre-change object:
			// that would drop the tier we just added and leave Stripe billing a
			// tier the user cannot access.
			updated, e := subscription.Get(sub.ID, nil)
			if e != nil {
				api.exitWithJSONError(w, http.StatusInternalServerError,
					fmt.Sprintf("Tier was added to billing but could not be confirmed: %v", e))
				return
			}
			sub = updated
			api.reconcilePaidMembershipsFromSubscription(user, sub)
			user.PinExpiresAt = api.calculatePinExpiration(sub, false)
			if err := api.persistTierMembership(user); err != nil {
				api.exitWithJSONError(w, http.StatusInternalServerError,
					fmt.Sprintf("Tier was added to billing but saving your membership failed: %v", err))
				return
			}
			log.Printf("Added tier %q to user %s via subscription item (proration)", group.Name, user.Email)
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{"added": true, "groupIds": user.GroupIds()})
			return
		}
	}

	// Branch B: no active subscription → client must complete a combined checkout
	// (via /api/stripe/create-checkout-session with items).
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"added":         false,
		"needsCheckout": true,
		"groupId":       group.Id,
		"priceId":       request.PriceId,
		"email":         user.Email,
	})
}

// userPaysForGroup reports whether one of the group's prices is on the user's
// current subscription.
func (api *Api) userPaysForGroup(user *User, group *UserGroup) bool {
	if user == nil || group == nil || user.StripeSubscriptionId == "" || api.Controller.Options.StripeSecretKey == "" {
		return false
	}
	stripe.Key = api.Controller.Options.StripeSecretKey
	sub, err := subscription.Get(user.StripeSubscriptionId, nil)
	if err != nil || sub.Items == nil {
		return false
	}
	priceSet := map[string]bool{}
	for _, o := range group.GetPricingOptions() {
		priceSet[o.PriceId] = true
	}
	for _, item := range sub.Items.Data {
		if item != nil && item.Price != nil && priceSet[item.Price.ID] {
			return true
		}
	}
	return false
}

// SubscriptionGroupRemoveHandler removes a paid tier: it deletes the matching
// subscription item (proration) or cancels the whole subscription when it is the
// last item.
func (api *Api) SubscriptionGroupRemoveHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	user := api.userFromRequestPin(r)
	if user == nil {
		api.exitWithJSONError(w, http.StatusUnauthorized, "PIN required")
		return
	}
	unlock := tierMutations.lock(user.Id)
	defer unlock()

	var request struct {
		GroupId uint64 `json:"groupId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	group := api.Controller.UserGroups.Get(request.GroupId)
	if group == nil || !group.IsSelfBillable() {
		api.exitWithJSONError(w, http.StatusBadRequest, "Tier cannot be self-removed")
		return
	}
	if !user.IsMemberOf(request.GroupId) {
		api.exitWithJSONError(w, http.StatusBadRequest, "You are not a member of this tier")
		return
	}
	// The primary/home group cannot be self-removed if it is the user's only
	// tier, unless it is a paid tier and a fallback tier exists: dropping the
	// last paid tier cancels the subscription and returns the user to the
	// fallback tier, so they are never left without a group.
	if user.UserGroupId == request.GroupId && len(user.GroupIds()) <= 1 {
		if !group.BillingEnabled || len(fallbackGroupIds(api.Controller.UserGroups.GetAll())) == 0 {
			api.exitWithJSONError(w, http.StatusBadRequest, "You cannot leave your only tier")
			return
		}
	}

	// Free tier: membership-only removal, no Stripe.
	if !group.BillingEnabled {
		user.RemoveGroup(request.GroupId)
		if err := api.persistTierMembership(user); err != nil {
			api.exitWithJSONError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to save membership: %v", err))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"removed": true, "groupIds": user.GroupIds()})
		return
	}

	if group.BillingMode != "all_users" {
		api.exitWithJSONError(w, http.StatusBadRequest, "Tier cannot be self-removed")
		return
	}
	// dropUnbilled removes a membership nothing is paying for (admin-granted,
	// or left over after the subscription ended) and returns the user to any
	// fallback tier if that was their last paid one.
	dropUnbilled := func() {
		user.RemoveGroup(request.GroupId)
		api.applyFallbackGroups(user)
		if err := api.persistTierMembership(user); err != nil {
			api.exitWithJSONError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to save membership: %v", err))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"removed": true, "groupIds": user.GroupIds()})
	}
	if user.StripeSubscriptionId == "" || api.Controller.Options.StripeSecretKey == "" {
		// No active subscription — just drop the (unbilled) membership.
		dropUnbilled()
		return
	}

	stripe.Key = api.Controller.Options.StripeSecretKey
	sub, err := subscription.Get(user.StripeSubscriptionId, nil)
	if err != nil || sub.Items == nil {
		api.exitWithJSONError(w, http.StatusBadRequest, "Could not load subscription")
		return
	}
	if subscriptionEnded(sub) {
		// The stored subscription is over, so this tier isn't billed anywhere.
		dropUnbilled()
		return
	}
	// Find the subscription item whose price belongs to the group.
	priceSet := map[string]bool{}
	for _, o := range group.GetPricingOptions() {
		priceSet[o.PriceId] = true
	}
	var itemId string
	for _, item := range sub.Items.Data {
		if item != nil && item.Price != nil && priceSet[item.Price.ID] {
			itemId = item.ID
			break
		}
	}
	if itemId == "" {
		api.exitWithJSONError(w, http.StatusBadRequest, "This tier is not on your subscription")
		return
	}

	env := api.newBundleEnv()
	lines := subLinesFrom(sub)
	if b, isCeiling := env.bundleForGroup(group.Id); b != nil && !isCeiling {
		want := []uint64{}
		for _, gid := range sortedGroupIds(env.stateOf(b, lines).members) {
			if gid != group.Id {
				want = append(want, gid)
			}
		}
		ch, err := env.planBundleChange(b, lines, want, false, "")
		if err != nil {
			api.exitWithJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		canceled, err := api.applyBundleChange(user, sub, ch)
		if err != nil {
			msg, status := planChangeError("Failed to update subscription", err)
			api.exitWithJSONError(w, status, msg)
			return
		}
		log.Printf("Removed tier %q from user %s through bundle %q (canceled=%v)", group.Name, user.Email, b.Name, canceled)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"removed": true, "canceled": canceled, "groupIds": user.GroupIds()})
		return
	}

	if env.nonBundleLineCount(lines) <= 1 {
		// Last item → end the whole subscription: at period end for a paying
		// subscriber (tiers kept until then), immediately during a trial.
		if _, err := api.endSubscriptionForLastTier(user, sub); err != nil {
			api.exitWithJSONError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to cancel subscription: %v", err))
			return
		}
		if err := api.persistTierMembership(user); err != nil {
			api.exitWithJSONError(w, http.StatusInternalServerError,
				fmt.Sprintf("Subscription was canceled but saving your membership failed: %v", err))
			return
		}
		log.Printf("Removed last tier %q for user %s → subscription canceled", group.Name, user.Email)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"removed": true, "canceled": true, "groupIds": user.GroupIds()})
		return
	}

	// Not the last item → delete just this item with proration.
	// A removal only ever produces a credit, so it needs no payment behavior.
	proration, _ := changeBilling(sub)
	if _, err := subscriptionitem.Del(itemId, &stripe.SubscriptionItemParams{
		ProrationBehavior: stripe.String(proration),
	}); err != nil {
		msg, status := planChangeError("Failed to remove tier", err)
		api.exitWithJSONError(w, status, msg)
		return
	}
	// Re-read so membership reflects the post-deletion line items; reconciling
	// from the stale object would leave the removed tier in place locally.
	updated, e := subscription.Get(sub.ID, nil)
	if e != nil {
		api.exitWithJSONError(w, http.StatusInternalServerError,
			fmt.Sprintf("Tier was removed from billing but could not be confirmed: %v", e))
		return
	}
	sub = updated
	api.reconcilePaidMembershipsFromSubscription(user, sub)
	user.PinExpiresAt = api.calculatePinExpiration(sub, false)
	if err := api.persistTierMembership(user); err != nil {
		api.exitWithJSONError(w, http.StatusInternalServerError,
			fmt.Sprintf("Tier was removed from billing but saving your membership failed: %v", err))
		return
	}
	log.Printf("Removed tier %q from user %s via subscription item deletion", group.Name, user.Email)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"removed": true, "groupIds": user.GroupIds()})
}

// AccountRequestEmailChangeVerificationHandler handles POST requests to request email change verification code
func (api *Api) AccountRequestEmailChangeVerificationHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	// Generate email change verification code
	verificationCode, err := user.GenerateEmailChangeCode()
	if err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate verification code")
		return
	}

	// Update user with verification code
	if err := api.Controller.Users.Update(user); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update user")
		return
	}

	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to save user")
		return
	}

	// Send verification code email
	if api.Controller.Options.EmailServiceEnabled {
		if err := api.Controller.EmailService.SendEmailChangeVerificationEmail(user, verificationCode); err != nil {
			log.Printf("Failed to send email change verification email: %v", err)
			api.exitWithError(w, http.StatusInternalServerError, "Failed to send verification email")
			return
		}
	} else {
		api.exitWithError(w, http.StatusServiceUnavailable, "Email service is not enabled")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Verification code sent to your email",
	})
}

// AccountVerifyEmailChangeCodeHandler handles POST requests to verify email change code
func (api *Api) AccountVerifyEmailChangeCodeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	var request struct {
		Code string `json:"code"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate input
	if request.Code == "" {
		api.exitWithError(w, http.StatusBadRequest, "Verification code is required")
		return
	}

	// Verify code
	if !user.VerifyEmailChangeCode(request.Code) {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid or expired verification code")
		return
	}

	// Code is valid - clear it and mark as verified (we'll store this in a temporary field or session)
	// For now, we'll just return success and the client will proceed with email change
	// The code will be cleared when the email is actually changed

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":  "Verification code verified successfully",
		"verified": true,
	})
}

// AccountUpdateEmailHandler handles POST requests to update user email
// Requires: email change code verification first, then sends verification to new email
func (api *Api) AccountUpdateEmailHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	var request struct {
		NewEmail string `json:"newEmail"`
		Password string `json:"password"`
		Code     string `json:"code"` // Email change verification code
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate input
	if request.NewEmail == "" {
		api.exitWithError(w, http.StatusBadRequest, "New email is required")
		return
	}

	if request.Password == "" {
		api.exitWithError(w, http.StatusBadRequest, "Password is required to change email")
		return
	}

	if request.Code == "" {
		api.exitWithError(w, http.StatusBadRequest, "Verification code is required")
		return
	}

	// Verify password
	if !user.VerifyPassword(request.Password) {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid password")
		return
	}

	// Verify email change code
	if !user.VerifyEmailChangeCode(request.Code) {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid or expired verification code")
		return
	}

	// Check if email is already in use
	existingUser := api.Controller.Users.GetUserByEmail(request.NewEmail)
	if existingUser != nil && existingUser.Id != user.Id {
		api.exitWithError(w, http.StatusConflict, "Email already in use")
		return
	}

	// Store new email temporarily in Settings JSON
	var settings map[string]interface{}
	if user.Settings != "" {
		if err := json.Unmarshal([]byte(user.Settings), &settings); err != nil {
			settings = make(map[string]interface{})
		}
	} else {
		settings = make(map[string]interface{})
	}
	settings["pendingEmailChange"] = request.NewEmail // Store new email temporarily

	settingsJson, err := json.Marshal(settings)
	if err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to marshal settings")
		return
	}
	user.Settings = string(settingsJson)
	user.Verified = false       // Mark as unverified until new email is verified
	user.ClearEmailChangeCode() // Clear the email change code

	// Generate verification token for new email
	if err := user.GenerateVerificationToken(); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate verification token")
		return
	}

	// Update user in database (but don't change email yet)
	if err := api.Controller.Users.Update(user); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update user")
		return
	}

	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to save user")
		return
	}

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	// Send verification email to new address using the email change verification template
	if api.Controller.Options.EmailServiceEnabled {
		if err := api.Controller.EmailService.SendNewEmailVerificationEmail(request.NewEmail, user.VerificationToken); err != nil {
			log.Printf("Failed to send verification email to new address: %v", err)
			// Don't fail the request, but log the error
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":              "Email change initiated. Please check your new email for verification.",
		"newEmail":             request.NewEmail,
		"requiresVerification": true,
	})
}

// AccountVerifyNewEmailHandler handles POST requests to verify new email and complete the change
func (api *Api) AccountVerifyNewEmailHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Token string `json:"token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Token == "" {
		api.exitWithError(w, http.StatusBadRequest, "Verification token is required")
		return
	}

	// Find user by verification token
	allUsers := api.Controller.Users.GetAllUsers()
	var user *User
	for _, u := range allUsers {
		if u.VerificationToken == request.Token && !u.Verified {
			user = u
			break
		}
	}

	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid or expired verification token")
		return
	}

	// Get new email from VerificationToken (we stored it there temporarily)
	newEmail := user.VerificationToken
	if newEmail == "" || !strings.Contains(newEmail, "@") {
		// If VerificationToken doesn't contain new email, it means the flow is different
		api.exitWithError(w, http.StatusBadRequest, "Invalid verification state")
		return
	}

	// Update email
	user.Email = newEmail
	user.Verified = true
	user.VerificationToken = ""

	// Update Stripe customer email if they have a Stripe customer ID
	if user.StripeCustomerId != "" && api.Controller.Options.StripeSecretKey != "" {
		stripe.Key = api.Controller.Options.StripeSecretKey
		_, err := customer.Update(user.StripeCustomerId, &stripe.CustomerParams{
			Email: stripe.String(newEmail),
		})
		if err != nil {
			log.Printf("Failed to update Stripe customer email: %v", err)
			// Don't fail the request, but log the error
		} else {
			log.Printf("Updated Stripe customer email to %s", newEmail)
		}
	}

	// Update user in database
	if err := api.Controller.Users.Update(user); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update user")
		return
	}

	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to save user")
		return
	}

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Email verified and updated successfully",
		"email":   user.Email,
	})
}

// AccountRequestPasswordChangeVerificationHandler handles POST requests to request password change verification code
func (api *Api) AccountRequestPasswordChangeVerificationHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	// Generate password change verification code
	verificationCode, err := user.GeneratePasswordChangeCode()
	if err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate verification code")
		return
	}

	// Update user with verification code
	if err := api.Controller.Users.Update(user); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update user")
		return
	}

	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to save user")
		return
	}

	// Send verification code email
	if api.Controller.Options.EmailServiceEnabled {
		if err := api.Controller.EmailService.SendPasswordChangeVerificationEmail(user, verificationCode); err != nil {
			log.Printf("Failed to send password change verification email: %v", err)
			api.exitWithError(w, http.StatusInternalServerError, "Failed to send verification email")
			return
		}
	} else {
		api.exitWithError(w, http.StatusServiceUnavailable, "Email service is not enabled")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Verification code sent to your email",
	})
}

// AccountVerifyPasswordChangeCodeHandler handles POST requests to verify password change code
func (api *Api) AccountVerifyPasswordChangeCodeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	var request struct {
		Code string `json:"code"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate input
	if request.Code == "" {
		api.exitWithError(w, http.StatusBadRequest, "Verification code is required")
		return
	}

	// Verify code
	if !user.VerifyPasswordChangeCode(request.Code) {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid or expired verification code")
		return
	}

	// Code is valid - return success
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":  "Verification code verified successfully",
		"verified": true,
	})
}

// AccountUpdatePasswordHandler handles POST requests to update user password
// Requires: password change code verification first
func (api *Api) AccountUpdatePasswordHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	var request struct {
		NewPassword string `json:"newPassword"`
		Code        string `json:"code"` // Password change verification code
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate input
	if request.NewPassword == "" {
		api.exitWithError(w, http.StatusBadRequest, "New password is required")
		return
	}

	if request.Code == "" {
		api.exitWithError(w, http.StatusBadRequest, "Verification code is required")
		return
	}

	// Verify password change code
	if !user.VerifyPasswordChangeCode(request.Code) {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid or expired verification code")
		return
	}

	// Validate password strength
	if err := ValidatePassword(request.NewPassword); err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Set new password
	user.SetPassword(request.NewPassword)
	user.ClearPasswordChangeCode() // Clear the verification code
	user.ForcePasswordReset = false

	// Update user in database
	if err := api.Controller.Users.Update(user); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update user")
		return
	}

	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to save user")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Password updated successfully",
	})
}

// BillingPortalSessionHandler handles POST requests to create a Stripe billing portal session
func (api *Api) BillingPortalSessionHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Get PIN from query parameter or Authorization header
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		api.exitWithError(w, http.StatusUnauthorized, "PIN required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	// Check if user has a Stripe customer ID
	if user.StripeCustomerId == "" {
		api.exitWithError(w, http.StatusBadRequest, "No billing account found")
		return
	}

	// Set Stripe API key
	stripe.Key = api.Controller.Options.StripeSecretKey
	if stripe.Key == "" {
		api.exitWithError(w, http.StatusInternalServerError, "Stripe not configured")
		return
	}

	var request struct {
		ReturnURL string `json:"returnUrl"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		// Use default return URL if decode fails
		request.ReturnURL = r.Header.Get("Referer")
		if request.ReturnURL == "" {
			request.ReturnURL = "/"
		}
	}

	// If ReturnURL is still empty after decoding, use default
	if request.ReturnURL == "" {
		request.ReturnURL = r.Header.Get("Referer")
		if request.ReturnURL == "" {
			// Build a proper return URL from the request using the helper function
			// which handles reverse proxy headers
			scheme, host := getSchemeAndHost(r)
			if host != "" {
				request.ReturnURL = fmt.Sprintf("%s://%s/", scheme, host)
			} else {
				// Fallback to base URL from options if available
				baseURL := api.Controller.Options.BaseUrl
				if baseURL != "" {
					if !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
						baseURL = "https://" + baseURL
					}
					request.ReturnURL = baseURL + "/"
				} else {
					request.ReturnURL = "https://localhost/"
				}
			}
		}
	}

	// Create billing portal session
	params := &stripe.BillingPortalSessionParams{
		Customer:  stripe.String(user.StripeCustomerId),
		ReturnURL: stripe.String(request.ReturnURL),
	}
	if cfgID := strings.TrimSpace(api.Controller.Options.StripeBillingPortalConfigurationId); cfgID != "" {
		params.Configuration = stripe.String(cfgID)
	}

	portalSession, err := billingportalsession.New(params)
	if err != nil {
		log.Printf("Error creating billing portal session: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, "failed to create billing portal session")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"url": portalSession.URL,
	})
}

// Group Admin Login Handler
func (api *Api) GroupAdminLoginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Email          string `json:"email"`
		Password       string `json:"password"`
		TurnstileToken string `json:"turnstile_token"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Email == "" || request.Password == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email and password are required")
		return
	}

	// Normalize email to lowercase for case-insensitive login
	request.Email = NormalizeEmail(request.Email)

	// Get client IP for login attempt tracking
	clientIP := GetRemoteAddr(r)

	// Turnstile verification (mobile apps are exempt)
	if api.Controller.Options.TurnstileEnabled {
		valid, err := api.verifyTurnstile(request.TurnstileToken, clientIP, r, "group_admin_login")
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("CAPTCHA verification error: %v", err))
			return
		}
		if !valid {
			api.exitWithError(w, http.StatusForbidden, "CAPTCHA verification failed. Please try again.")
			return
		}
	}

	user := api.Controller.Users.GetUserByEmail(request.Email)
	if user == nil {
		api.Controller.LoginAttemptTracker.RecordFailedAttempt(clientIP)
		api.Controller.noteListenerLogin(r, nil, "unknown-email", request.Email)
		api.exitWithErrorContext(w, r, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	if !user.VerifyPassword(request.Password) {
		api.Controller.LoginAttemptTracker.RecordFailedAttempt(clientIP)
		api.Controller.noteListenerLogin(r, user, "bad-password", "")
		api.exitWithErrorContext(w, r, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	// Login successful - reset failed attempts
	api.Controller.LoginAttemptTracker.RecordSuccess(clientIP)

	// Check if email verification is required
	if api.Controller.Options.EmailVerificationRequired && !user.Verified {
		api.Controller.noteListenerLogin(r, user, "unverified", "")
		api.exitWithError(w, http.StatusForbidden, "Email verification required. Please check your email and verify your account before logging in.")
		return
	}

	if !user.IsGroupAdmin {
		api.Controller.noteListenerLogin(r, user, "not-group-admin", "")
		api.exitWithError(w, http.StatusForbidden, "User is not a group admin")
		return
	}

	group := api.Controller.UserGroups.Get(user.UserGroupId)
	if group == nil {
		api.exitWithError(w, http.StatusForbidden, "User group not found")
		return
	}

	if err := api.Controller.Users.RecordLastLogin(user, api.Controller.Database); err != nil {
		log.Printf("failed to record last login for group admin %s: %v", user.Email, err)
	}
	api.Controller.noteListenerLogin(r, user, "group-admin", "")

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Login successful",
		"user": map[string]interface{}{
			"id":    user.Id,
			"email": user.Email,
			"pin":   user.Pin,
		},
		"group": map[string]interface{}{
			"id":                    group.Id,
			"name":                  group.Name,
			"allowAddExistingUsers": group.AllowAddExistingUsers,
		},
	})
}

// Helper function to get authenticated group admin user
func (api *Api) getGroupAdminUser(r *http.Request) (*User, *UserGroup, error) {
	pin := r.URL.Query().Get("pin")
	if pin == "" {
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			pin = strings.TrimPrefix(authHeader, "Bearer ")
		}
	}

	if pin == "" {
		return nil, nil, fmt.Errorf("PIN required")
	}

	user := api.Controller.Users.GetUserByPin(pin)
	if user == nil {
		return nil, nil, fmt.Errorf("Invalid PIN")
	}

	if !user.IsGroupAdmin {
		return nil, nil, fmt.Errorf("User is not a group admin")
	}

	group := api.Controller.UserGroups.Get(user.UserGroupId)
	if group == nil {
		return nil, nil, fmt.Errorf("User group not found")
	}

	return user, group, nil
}

// Group Admin - Get Users in Group
func (api *Api) GroupAdminUsersHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	_, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	// Get all users in the group
	allUsers := api.Controller.Users.GetAllUsers()
	groupUsers := []map[string]interface{}{}
	currentUserCount := 0
	for _, u := range allUsers {
		if u.UserGroupId == group.Id {
			currentUserCount++
			groupUsers = append(groupUsers, map[string]interface{}{
				"id":           u.Id,
				"email":        u.Email,
				"firstName":    u.FirstName,
				"lastName":     u.LastName,
				"verified":     u.Verified,
				"isGroupAdmin": u.IsGroupAdmin,
			})
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"users": groupUsers,
		"group": map[string]interface{}{
			"id":                    group.Id,
			"name":                  group.Name,
			"maxUsers":              group.MaxUsers,
			"userCount":             currentUserCount,
			"allowAddExistingUsers": group.AllowAddExistingUsers,
		},
	})
}

// Group Admin - Remove User from Group
func (api *Api) GroupAdminRemoveUserHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	user, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	var request struct {
		UserId uint64 `json:"userId"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	targetUser := api.Controller.Users.GetUserById(request.UserId)
	if targetUser == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	if targetUser.UserGroupId != group.Id {
		api.exitWithError(w, http.StatusForbidden, "User is not in your group")
		return
	}

	// Don't allow removing yourself
	if targetUser.Id == user.Id {
		api.exitWithError(w, http.StatusBadRequest, "Cannot remove yourself")
		return
	}

	// Remove group admin status if user was a group admin (security: admin status should not persist when removed from group)
	if targetUser.IsGroupAdmin {
		targetUser.IsGroupAdmin = false
	}

	// Move user to public registration group or remove group assignment
	publicGroup := api.Controller.UserGroups.GetPublicRegistrationGroup()
	if publicGroup != nil {
		targetUser.SetGroupIds([]uint64{publicGroup.Id})
		// Clear user's individual delay settings - they will use the group's delay settings
		api.clearUserDelayValues(targetUser)
		// Sync user's connection limit with the group's connection limit
		api.syncUserConnectionLimit(targetUser)
	} else {
		targetUser.UserGroupId = 0
		// Clear user's individual delay settings when removing from group
		api.clearUserDelayValues(targetUser)
		// User has no group, keep their individual connection limit
	}

	api.Controller.Users.Update(targetUser)
	api.Controller.Users.Write(api.Controller.Database)

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "User removed from group",
	})
}

// Group Admin - Toggle Group Admin Status
func (api *Api) GroupAdminToggleAdminHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	currentAdmin, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	var request struct {
		UserId       uint64 `json:"userId"`
		IsGroupAdmin bool   `json:"isGroupAdmin"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	targetUser := api.Controller.Users.GetUserById(request.UserId)
	if targetUser == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	if targetUser.UserGroupId != group.Id {
		api.exitWithError(w, http.StatusForbidden, "User is not in your group")
		return
	}

	// Don't allow changing your own admin status
	if targetUser.Id == currentAdmin.Id {
		api.exitWithError(w, http.StatusBadRequest, "Cannot change your own admin status")
		return
	}

	// Update the user's group admin status
	targetUser.IsGroupAdmin = request.IsGroupAdmin
	api.Controller.Users.Update(targetUser)
	api.Controller.Users.Write(api.Controller.Database)

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	action := "removed from"
	if request.IsGroupAdmin {
		action = "promoted to"
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": fmt.Sprintf("User %s group admin", action),
	})
}

// Group Admin - Add User by Email
func (api *Api) GroupAdminAddUserHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	_, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	var request struct {
		Email     string `json:"email"`
		Password  string `json:"password"`
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		ZipCode   string `json:"zipCode"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Validate required fields
	if request.Email == "" || request.FirstName == "" || request.LastName == "" || request.ZipCode == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email, first name, last name, and ZIP code are required")
		return
	}

	// Check if group has reached max users limit
	if group.MaxUsers > 0 {
		allUsers := api.Controller.Users.GetAllUsers()
		currentUserCount := 0
		for _, u := range allUsers {
			if u.UserGroupId == group.Id {
				currentUserCount++
			}
		}
		if currentUserCount >= int(group.MaxUsers) {
			api.exitWithError(w, http.StatusForbidden, fmt.Sprintf("Group has reached maximum user limit of %d", group.MaxUsers))
			return
		}
	}

	// Find user by email
	user := api.Controller.Users.GetUserByEmail(request.Email)

	if user == nil {
		// User doesn't exist - create new user
		if request.Password == "" {
			api.exitWithError(w, http.StatusBadRequest, "Password is required for new users")
			return
		}

		// Validate password strength
		if err := ValidatePassword(request.Password); err != nil {
			api.exitWithError(w, http.StatusBadRequest, err.Error())
			return
		}

		// Create new user
		user = &User{
			Email:           request.Email,
			FirstName:       request.FirstName,
			LastName:        request.LastName,
			ZipCode:         request.ZipCode,
			UserGroupId:     group.Id,
			ConnectionLimit: group.ConnectionLimit, // Inherit group's connection limit
			Verified:        false,                 // Require email verification
			CreatedAt:       fmt.Sprintf("%d", time.Now().Unix()),
		}

		if err := user.HashPassword(request.Password); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to hash password")
			return
		}

		// Generate verification token
		if err := user.GenerateVerificationToken(); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to generate verification token")
			return
		}

		// Generate PIN for the user
		pin, err := api.Controller.Users.GenerateUniquePin(0)
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to generate PIN")
			return
		}
		user.Pin = pin

		// Save new user
		if err := api.Controller.Users.SaveNewUser(user, api.Controller.Database); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to create user")
			return
		}

		// Sync config to file if enabled
		api.Controller.SyncConfigToFile()

		// Handle billing setup for new users in billing-enabled groups
		if group.BillingEnabled {
			if group.BillingMode == "group_admin" && !user.IsGroupAdmin {
				// For non-admin users in admin-managed billing groups, sync subscription status from admin
				syncedFromAdmin := false
				allUsers := api.Controller.Users.GetAllUsers()
				for _, admin := range allUsers {
					if admin.UserGroupId == group.Id && admin.IsGroupAdmin && admin.SubscriptionStatus == "active" {
						// Sync from this admin
						user.SubscriptionStatus = admin.SubscriptionStatus
						user.PinExpiresAt = admin.PinExpiresAt
						api.Controller.Users.Update(user)
						api.Controller.Users.Write(api.Controller.Database)
						log.Printf("Synced subscription status from admin %s to new user %s", admin.Email, user.Email)
						syncedFromAdmin = true
						break
					}
				}

				// If no active admin found, expire PIN immediately - user needs admin to subscribe
				if !syncedFromAdmin {
					user.SubscriptionStatus = "incomplete"
					user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // Set to 1 day ago to ensure it's expired
					api.Controller.Users.Update(user)
					api.Controller.Users.Write(api.Controller.Database)
					log.Printf("No active admin found - set PIN to expire (1 day ago) for new user %s in admin-managed billing group", user.Email)
				}
			} else if group.BillingMode == "all_users" || (group.BillingMode == "group_admin" && user.IsGroupAdmin) {
				// For all_users mode OR group admins in admin-managed mode, they need to subscribe
				// Expire PIN immediately - no access until they subscribe
				user.SubscriptionStatus = "incomplete"
				user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // Set to 1 day ago to ensure it's expired
				api.Controller.Users.Update(user)
				api.Controller.Users.Write(api.Controller.Database)
				log.Printf("Set PIN to expire (1 day ago) for new user %s in billing-enabled group (mode: %s, isAdmin: %v) - must subscribe to gain access", user.Email, group.BillingMode, user.IsGroupAdmin)
			}
		}

		// Send verification email
		if api.Controller.Options.EmailServiceEnabled {
			if err := api.Controller.EmailService.SendVerificationEmail(user); err != nil {
				api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("Failed to send verification email: %v", err))
			}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "User created and added to group successfully. Verification email sent.",
			"user": map[string]interface{}{
				"id":    user.Id,
				"email": user.Email,
			},
		})
		return
	}

	// User exists - add to group
	// Check if user is already in this group
	if user.UserGroupId == group.Id {
		api.exitWithError(w, http.StatusConflict, "User is already in this group")
		return
	}

	// Check if user is in another group
	if user.UserGroupId > 0 {
		api.exitWithError(w, http.StatusConflict, "User is already in another group")
		return
	}

	// Update user info if provided
	if request.FirstName != "" {
		user.FirstName = request.FirstName
	}
	if request.LastName != "" {
		user.LastName = request.LastName
	}
	if request.ZipCode != "" {
		user.ZipCode = request.ZipCode
	}
	if request.Password != "" {
		// Validate password strength
		if err := ValidatePassword(request.Password); err != nil {
			api.exitWithError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := user.HashPassword(request.Password); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to hash password")
			return
		}
	}

	// Add user to group
	user.SetGroupIds([]uint64{group.Id})
	// Clear user's individual delay settings - they will use the group's delay settings
	api.clearUserDelayValues(user)
	// Sync user's connection limit with the group's connection limit
	api.syncUserConnectionLimit(user)
	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "User added to group successfully",
		"user": map[string]interface{}{
			"id":    user.Id,
			"email": user.Email,
		},
	})
}

// Group Admin - Add Existing User to Group (by email)
func (api *Api) GroupAdminAddExistingUserHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	_, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	// Check if group allows adding existing users
	if !group.AllowAddExistingUsers {
		api.exitWithError(w, http.StatusForbidden, "This group does not allow adding existing users")
		return
	}

	var request struct {
		Email string `json:"email"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Email == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email is required")
		return
	}

	// Validate email format
	if !strings.Contains(request.Email, "@") {
		api.exitWithError(w, http.StatusBadRequest, "Invalid email format")
		return
	}

	// Check if group has reached max users limit
	if group.MaxUsers > 0 {
		currentUserCount := api.Controller.UserGroups.GetUserCount(group.Id, api.Controller.Users)
		if currentUserCount >= group.MaxUsers {
			api.exitWithError(w, http.StatusForbidden, fmt.Sprintf("Group has reached maximum user limit of %d", group.MaxUsers))
			return
		}
	}

	// Find user by email
	user := api.Controller.Users.GetUserByEmail(request.Email)
	if user == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	// Check if user is already in this group
	if user.UserGroupId == group.Id {
		api.exitWithError(w, http.StatusConflict, "User is already in this group")
		return
	}

	// Get old group info for notifications
	oldGroupId := user.UserGroupId
	var oldGroup *UserGroup
	if oldGroupId > 0 {
		oldGroup = api.Controller.UserGroups.Get(oldGroupId)
	}

	// Remove group admin status if user was a group admin
	if user.IsGroupAdmin && oldGroupId > 0 {
		user.IsGroupAdmin = false
	}

	// Handle billing transitions
	err = api.handleUserGroupBillingTransition(user, oldGroup, group)
	if err != nil {
		log.Printf("Error handling billing transition: %v", err)
		// Continue anyway - billing errors shouldn't block the move
	}

	// Move user to new group
	user.SetGroupIds([]uint64{group.Id})
	// Clear user's individual delay settings - they will use the group's delay settings
	api.clearUserDelayValues(user)
	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	// If user was added to an admin-managed billing group, sync subscription status from admin
	if group.BillingEnabled && group.BillingMode == "group_admin" && !user.IsGroupAdmin {
		// Find an admin in the group to sync from
		syncedFromAdmin := false
		allUsers := api.Controller.Users.GetAllUsers()
		for _, admin := range allUsers {
			if admin.UserGroupId == group.Id && admin.IsGroupAdmin && admin.SubscriptionStatus == "active" {
				// Sync from this admin
				user.SubscriptionStatus = admin.SubscriptionStatus
				user.PinExpiresAt = admin.PinExpiresAt
				api.Controller.Users.Update(user)
				api.Controller.Users.Write(api.Controller.Database)
				log.Printf("Synced subscription status from admin %s to user %s after adding to group", admin.Email, user.Email)
				syncedFromAdmin = true
				break
			}
		}

		// If no active admin found, expire PIN immediately - user needs admin to subscribe
		if !syncedFromAdmin {
			user.SubscriptionStatus = "incomplete"
			user.PinExpiresAt = uint64(time.Now().Unix() - 86400) // Set to 1 day ago to ensure it's expired
			api.Controller.Users.Update(user)
			api.Controller.Users.Write(api.Controller.Database)
			log.Printf("No active admin found - set PIN to expire (1 day ago) for user %s added to admin-managed billing group", user.Email)
		}
	}

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	// Send email notifications
	go func() {
		// Email the user about the group change
		if api.Controller.Options.EmailServiceEnabled {
			api.Controller.EmailService.SendUserGroupChangeEmail(user, group, oldGroup)
		}

		// Email original group admin(s) if they exist
		if oldGroupId > 0 {
			api.sendGroupAdminNotification(oldGroupId, user, group)
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "User added to group successfully",
		"user": map[string]interface{}{
			"id":    user.Id,
			"email": user.Email,
		},
	})
}

// syncGroupAdminSubscriptionToAllUsers syncs the admin's subscription status and PIN expiration to all non-admin users in the group
// This is used for admin-managed billing groups where all users share the same subscription status
func (api *Api) syncGroupAdminSubscriptionToAllUsers(adminUser *User) {
	if adminUser == nil || adminUser.UserGroupId == 0 {
		log.Printf("syncGroupAdminSubscriptionToAllUsers: adminUser is nil or has no group ID")
		return
	}

	group := api.Controller.UserGroups.Get(adminUser.UserGroupId)
	if group == nil {
		log.Printf("syncGroupAdminSubscriptionToAllUsers: group %d not found", adminUser.UserGroupId)
		return
	}

	if !group.BillingEnabled || group.BillingMode != "group_admin" {
		log.Printf("syncGroupAdminSubscriptionToAllUsers: group %d is not admin-managed billing (billingEnabled=%v, billingMode=%s)",
			group.Id, group.BillingEnabled, group.BillingMode)
		return
	}

	if !adminUser.IsGroupAdmin {
		log.Printf("syncGroupAdminSubscriptionToAllUsers: user %s is not a group admin, skipping sync", adminUser.Email)
		return
	}

	log.Printf("syncGroupAdminSubscriptionToAllUsers: Starting sync for admin %s (status: %s, pinExpiresAt: %d) in group %d",
		adminUser.Email, adminUser.SubscriptionStatus, adminUser.PinExpiresAt, group.Id)

	// Get all users in the group
	allUsers := api.Controller.Users.GetAllUsers()
	updatedCount := 0

	for _, u := range allUsers {
		if u.UserGroupId == group.Id && !u.IsGroupAdmin && u.Id != adminUser.Id {
			oldStatus := u.SubscriptionStatus
			oldPinExpiresAt := u.PinExpiresAt
			// Sync subscription status and PIN expiration from admin to this user
			u.SubscriptionStatus = adminUser.SubscriptionStatus
			u.PinExpiresAt = adminUser.PinExpiresAt
			// Don't sync StripeSubscriptionId - only admins have that
			api.Controller.Users.Update(u)
			updatedCount++
			log.Printf("Synced subscription status from admin %s to user %s (ID: %d) - status: %s -> %s, pinExpiresAt: %d -> %d",
				adminUser.Email, u.Email, u.Id, oldStatus, u.SubscriptionStatus, oldPinExpiresAt, u.PinExpiresAt)
		}
	}

	if updatedCount > 0 {
		if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
			log.Printf("Failed to save synced subscription statuses: %v", err)
		} else {
			log.Printf("Successfully synced subscription status from admin %s to %d users in group %d (group: %s)",
				adminUser.Email, updatedCount, group.Id, group.Name)
			// Sync config to file if enabled
			api.Controller.SyncConfigToFile()
		}
	} else {
		log.Printf("syncGroupAdminSubscriptionToAllUsers: No users to sync in group %d", group.Id)
	}
}

// getOrCreateGroupSharedCustomerId gets or creates a shared Stripe customer ID for a group when billing mode is "group_admin"
// Returns the customer ID that all group admins should use
func (api *Api) getOrCreateGroupSharedCustomerId(group *UserGroup) (string, error) {
	if group == nil || !group.BillingEnabled || group.BillingMode != "group_admin" {
		return "", fmt.Errorf("group does not support shared customer ID")
	}

	// Get all group admins
	allUsers := api.Controller.Users.GetAllUsers()
	var groupAdmins []*User
	for _, u := range allUsers {
		if u.UserGroupId == group.Id && u.IsGroupAdmin && u.StripeCustomerId != "" {
			groupAdmins = append(groupAdmins, u)
		}
	}

	// If any admin already has a customer ID, use that one (they all should share it)
	if len(groupAdmins) > 0 {
		sharedCustomerId := groupAdmins[0].StripeCustomerId
		log.Printf("Using existing shared customer ID %s for group %d", sharedCustomerId, group.Id)
		return sharedCustomerId, nil
	}

	// No existing customer ID found, create a new one using the first admin's info
	// Find the first group admin to use their info for the customer
	var firstAdmin *User
	for _, u := range allUsers {
		if u.UserGroupId == group.Id && u.IsGroupAdmin {
			firstAdmin = u
			break
		}
	}

	if firstAdmin == nil {
		return "", fmt.Errorf("no group admin found to create shared customer ID")
	}

	stripe.Key = api.Controller.Options.StripeSecretKey
	params := &stripe.CustomerParams{
		Email: stripe.String(firstAdmin.Email),
		Name:  stripe.String(firstAdmin.FirstName + " " + firstAdmin.LastName),
		Metadata: map[string]string{
			"group_id":     fmt.Sprintf("%d", group.Id),
			"group_name":   group.Name,
			"billing_mode": "group_admin",
		},
	}

	customer, err := customer.New(params)
	if err != nil {
		return "", fmt.Errorf("failed to create shared Stripe customer for group %d: %w", group.Id, err)
	}

	// Assign this customer ID to the first admin (and all admins will use it)
	firstAdmin.StripeCustomerId = customer.ID
	api.Controller.Users.Update(firstAdmin)
	api.Controller.Users.Write(api.Controller.Database)

	log.Printf("Created shared Stripe customer %s for group %d (first admin: %s)", customer.ID, group.Id, firstAdmin.Email)
	return customer.ID, nil
}

// clearUserDelayValues clears a user's individual delay settings when transferring between groups
// This ensures users only use the new group's delay settings
func (api *Api) clearUserDelayValues(user *User) {
	user.Delay = 0
	user.SystemDelays = ""
	user.TalkgroupDelays = ""
	log.Printf("Cleared delay values for user %s after group transfer", user.Email)
}

// syncUserConnectionLimit syncs a user's connection limit with their group's connection limit
// This ensures the user's individual limit matches the group's limit
func (api *Api) syncUserConnectionLimit(user *User) {
	if user.UserGroupId > 0 {
		group := api.Controller.UserGroups.Get(user.UserGroupId)
		if group != nil {
			user.ConnectionLimit = group.ConnectionLimit
			log.Printf("Synced connection limit %d from group %s to user %s", group.ConnectionLimit, group.Name, user.Email)
		}
	} else {
		// User not in a group, keep their individual limit
		log.Printf("User %s not in a group, keeping individual connection limit %d", user.Email, user.ConnectionLimit)
	}
}

// handleUserGroupBillingTransition handles Stripe subscription changes when moving users between groups
func (api *Api) handleUserGroupBillingTransition(user *User, oldGroup *UserGroup, newGroup *UserGroup) error {
	// Only handle if Stripe is enabled
	if !api.Controller.Options.StripePaywallEnabled || api.Controller.Options.StripeSecretKey == "" {
		return nil
	}

	stripe.Key = api.Controller.Options.StripeSecretKey

	oldHasBilling := oldGroup != nil && oldGroup.BillingEnabled
	newHasBilling := newGroup != nil && newGroup.BillingEnabled

	log.Printf("Billing transition: user=%s, oldHasBilling=%v, newHasBilling=%v, oldBillingMode=%s, newBillingMode=%s, userCustomerId=%s",
		user.Email, oldHasBilling, newHasBilling,
		func() string {
			if oldGroup != nil {
				return oldGroup.BillingMode
			} else {
				return "none"
			}
		}(),
		func() string {
			if newGroup != nil {
				return newGroup.BillingMode
			} else {
				return "none"
			}
		}(),
		user.StripeCustomerId)

	// Case 1: Moving from billing group to non-billing group - cancel subscription
	if oldHasBilling && !newHasBilling {
		// Only cancel if this user has their own subscription (not group-level)
		if user.StripeSubscriptionId != "" && (oldGroup == nil || oldGroup.BillingMode != "group_admin" || !user.IsGroupAdmin) {
			_, err := subscription.Cancel(user.StripeSubscriptionId, nil)
			if err != nil {
				log.Printf("Failed to cancel Stripe subscription %s for user %s: %v", user.StripeSubscriptionId, user.Email, err)
				return fmt.Errorf("failed to cancel subscription: %w", err)
			}
			log.Printf("Canceled Stripe subscription %s for user %s", user.StripeSubscriptionId, user.Email)

			// Update user subscription status - set to "not_billed" to indicate billing is not required
			user.StripeSubscriptionId = ""
			user.SubscriptionStatus = "not_billed"
			user.PinExpiresAt = 0 // Set PIN to never expire for non-billing groups
			log.Printf("Set PIN expiration to unlimited (0) for user %s moved to non-billing group", user.Email)
			api.Controller.Users.Update(user)
			api.Controller.Users.Write(api.Controller.Database)
			api.Controller.SyncConfigToFile()
		} else {
			// User doesn't have their own subscription, just clear status
			user.SubscriptionStatus = "not_billed"
			user.PinExpiresAt = 0 // Set PIN to never expire for non-billing groups
			log.Printf("Set PIN expiration to unlimited (0) for user %s moved to non-billing group", user.Email)
			api.Controller.Users.Update(user)
			api.Controller.Users.Write(api.Controller.Database)
			api.Controller.SyncConfigToFile()
		}
		return nil
	}

	// Case 2: Moving from non-billing group to billing group - create/reattach customer
	if !oldHasBilling && newHasBilling {
		// Check if group uses shared customer ID for admins
		if newGroup.BillingMode == "group_admin" && user.IsGroupAdmin {
			// Use shared customer ID for group admins
			sharedCustomerId, err := api.getOrCreateGroupSharedCustomerId(newGroup)
			if err != nil {
				log.Printf("Failed to get/create shared customer ID for group %d: %v", newGroup.Id, err)
				return err
			}
			user.StripeCustomerId = sharedCustomerId
			log.Printf("Assigned shared customer ID %s to group admin %s", sharedCustomerId, user.Email)
		} else {
			// Individual customer ID for non-admin users or when billing mode is "all_users"
			if user.StripeCustomerId == "" {
				// Create new Stripe customer
				params := &stripe.CustomerParams{
					Email: stripe.String(user.Email),
					Name:  stripe.String(user.FirstName + " " + user.LastName),
				}

				customer, err := customer.New(params)
				if err != nil {
					log.Printf("Failed to create Stripe customer for user %s: %v", user.Email, err)
					return fmt.Errorf("failed to create Stripe customer: %w", err)
				}
				user.StripeCustomerId = customer.ID
				log.Printf("Created Stripe customer %s for user %s", customer.ID, user.Email)
			} else {
				// Reattach existing customer - update customer email/name if needed
				params := &stripe.CustomerParams{
					Email: stripe.String(user.Email),
					Name:  stripe.String(user.FirstName + " " + user.LastName),
				}
				_, err := customer.Update(user.StripeCustomerId, params)
				if err != nil {
					log.Printf("Failed to update Stripe customer %s for user %s: %v", user.StripeCustomerId, user.Email, err)
					// Continue anyway - customer exists
				}
				log.Printf("Reattached Stripe customer %s for user %s", user.StripeCustomerId, user.Email)
			}

			// For individual users (BillingMode == "all_users"), check if this is a user-initiated transfer
			if newGroup.BillingMode == "all_users" {
				// Check if this transfer is from a group_admin group (user-initiated via "transfer to personal subscription")
				// If so, expire PIN immediately - no grace period
				if oldGroup != nil && oldGroup.BillingMode == "group_admin" {
					// User-initiated transfer - expire immediately, no grace period
					user.PinExpiresAt = uint64(time.Now().Unix())
					user.SubscriptionStatus = "incomplete" // Set explicit status - they need to subscribe
					log.Printf("Set user %s PIN to expire immediately after user-initiated transfer to all_users billing, customer ID: %s", user.Email, user.StripeCustomerId)
				} else {
					// Admin-initiated transfer - give grace period
					gracePeriodDays := 15
					if api.Controller.Options.StripeGracePeriodDays > 0 {
						gracePeriodDays = int(api.Controller.Options.StripeGracePeriodDays)
					}
					user.PinExpiresAt = uint64(time.Now().Unix() + int64(gracePeriodDays*24*60*60))
					user.SubscriptionStatus = "incomplete" // Set explicit status - they need to subscribe
					log.Printf("Set user %s to grace period (%d days) after admin-initiated transfer to billing group (all_users mode), customer ID: %s", user.Email, gracePeriodDays, user.StripeCustomerId)
				}
				// Save user with updated customer ID and PIN expiration
				api.Controller.Users.Update(user)
				api.Controller.Users.Write(api.Controller.Database)
				api.Controller.SyncConfigToFile()
			}
		}

		// For group_admin mode, set status based on whether user is admin
		if newGroup.BillingMode == "group_admin" {
			if user.IsGroupAdmin {
				// Admin - they need to set up subscription
				user.SubscriptionStatus = ""
				user.StripeSubscriptionId = ""
			} else {
				// Non-admin - check if group already has an active subscription from an admin
				allUsers := api.Controller.Users.GetAllUsers()
				hasActiveAdmin := false
				for _, admin := range allUsers {
					if admin.UserGroupId == newGroup.Id && admin.IsGroupAdmin && admin.SubscriptionStatus == "active" {
						// Sync from this admin
						user.SubscriptionStatus = admin.SubscriptionStatus
						user.PinExpiresAt = admin.PinExpiresAt
						hasActiveAdmin = true
						log.Printf("Synced subscription status from admin %s to user %s after transfer to group", admin.Email, user.Email)
						break
					}
				}
				if !hasActiveAdmin {
					// No active admin subscription yet - billing is managed by group admin
					user.SubscriptionStatus = "group_admin_managed"
					user.StripeSubscriptionId = ""
				}
			}
		}

		api.Controller.Users.Update(user)
		api.Controller.Users.Write(api.Controller.Database)
		api.Controller.SyncConfigToFile()

		return nil
	}

	// Case 3: Moving from billing group to billing group - handle customer ID and subscription status
	if oldHasBilling && newHasBilling {
		log.Printf("Moving user %s between billing groups (old: %d mode=%s, new: %d mode=%s)",
			user.Email, oldGroup.Id, oldGroup.BillingMode, newGroup.Id, newGroup.BillingMode)

		// Handle subscription status based on new group's billing mode
		if newGroup.BillingMode == "all_users" {
			// Cancel old subscription if it exists and was individual
			if user.StripeSubscriptionId != "" && (oldGroup == nil || oldGroup.BillingMode != "group_admin" || !user.IsGroupAdmin) {
				_, err := subscription.Cancel(user.StripeSubscriptionId, nil)
				if err != nil {
					log.Printf("Warning: Failed to cancel old subscription %s for user %s: %v", user.StripeSubscriptionId, user.Email, err)
					// Continue anyway
				} else {
					log.Printf("Canceled old subscription %s for user %s", user.StripeSubscriptionId, user.Email)
				}
				user.StripeSubscriptionId = ""
			}

			// Ensure customer ID exists for all_users mode
			if user.StripeCustomerId == "" {
				params := &stripe.CustomerParams{
					Email: stripe.String(user.Email),
					Name:  stripe.String(user.FirstName + " " + user.LastName),
				}

				customer, err := customer.New(params)
				if err != nil {
					log.Printf("Failed to create Stripe customer for user %s: %v", user.Email, err)
					return fmt.Errorf("failed to create Stripe customer: %w", err)
				}
				user.StripeCustomerId = customer.ID
				log.Printf("Created Stripe customer %s for user %s (moving to all_users billing)", customer.ID, user.Email)
			}

			// For user-initiated transfers (from group_admin to all_users), expire PIN immediately
			// They need to subscribe right away - no grace period
			if oldGroup != nil && oldGroup.BillingMode == "group_admin" {
				// User-initiated transfer - expire immediately, no grace period
				user.PinExpiresAt = uint64(time.Now().Unix())
				user.SubscriptionStatus = "incomplete" // Set explicit status - they need to subscribe
				log.Printf("Set user %s PIN to expire immediately after user-initiated transfer to all_users billing, customer ID: %s", user.Email, user.StripeCustomerId)
			} else {
				// Admin-initiated transfer - give grace period
				gracePeriodDays := 15
				if api.Controller.Options.StripeGracePeriodDays > 0 {
					gracePeriodDays = int(api.Controller.Options.StripeGracePeriodDays)
				}
				user.PinExpiresAt = uint64(time.Now().Unix() + int64(gracePeriodDays*24*60*60))
				user.SubscriptionStatus = "incomplete" // Set explicit status - they need to subscribe
				log.Printf("Set user %s to grace period (%d days) after admin-initiated transfer between billing groups (all_users mode), customer ID: %s", user.Email, gracePeriodDays, user.StripeCustomerId)
			}
		} else if newGroup.BillingMode == "group_admin" {
			// Moving to group_admin mode
			if user.IsGroupAdmin {
				// Admin - get or create shared customer ID
				sharedCustomerId, err := api.getOrCreateGroupSharedCustomerId(newGroup)
				if err != nil {
					log.Printf("Failed to get/create shared customer ID for group %d: %v", newGroup.Id, err)
					return err
				}
				user.StripeCustomerId = sharedCustomerId
				user.SubscriptionStatus = ""
				user.StripeSubscriptionId = ""
				log.Printf("Assigned shared customer ID %s to group admin %s (moving to group_admin billing)", sharedCustomerId, user.Email)
			} else {
				// Non-admin - check if group already has an active subscription from an admin
				allUsers := api.Controller.Users.GetAllUsers()
				hasActiveAdmin := false
				for _, admin := range allUsers {
					if admin.UserGroupId == newGroup.Id && admin.IsGroupAdmin && admin.SubscriptionStatus == "active" {
						// Sync from this admin
						user.SubscriptionStatus = admin.SubscriptionStatus
						user.PinExpiresAt = admin.PinExpiresAt
						hasActiveAdmin = true
						log.Printf("Synced subscription status from admin %s to user %s after transfer to group_admin group", admin.Email, user.Email)
						break
					}
				}
				if !hasActiveAdmin {
					// No active admin subscription yet - billing is managed by group admin
					user.SubscriptionStatus = "group_admin_managed"
					user.StripeSubscriptionId = ""
				}
			}
		}

		// Save user after updating customer ID and subscription status
		api.Controller.Users.Update(user)
		api.Controller.Users.Write(api.Controller.Database)
		api.Controller.SyncConfigToFile()

		return nil
	}

	return nil
}

// sendGroupAdminNotification sends email to all group admins in a group
func (api *Api) sendGroupAdminNotification(groupId uint64, movedUser *User, newGroup *UserGroup) {
	if !api.Controller.Options.EmailServiceEnabled {
		return
	}

	// Get the old group (the group the user was moved from)
	oldGroup := api.Controller.UserGroups.Get(groupId)
	if oldGroup == nil {
		return
	}

	// Get all users in the group
	allUsers := api.Controller.Users.GetAllUsers()
	groupAdmins := []*User{}

	for _, u := range allUsers {
		if u.UserGroupId == groupId && u.IsGroupAdmin && u.Email != "" {
			groupAdmins = append(groupAdmins, u)
		}
	}

	// Send email to each group admin
	for _, admin := range groupAdmins {
		err := api.Controller.EmailService.SendUserMovedFromGroupEmail(admin, movedUser, oldGroup, newGroup)
		if err != nil {
			log.Printf("Failed to send email to group admin %s: %v", admin.Email, err)
		}
	}
}

// sendTransferRequestNotification sends email to group admins when a transfer request is created
func (api *Api) sendTransferRequestNotification(transferReq *TransferRequest, targetUser *User, fromGroup *UserGroup, toGroup *UserGroup) {
	if !api.Controller.Options.EmailServiceEnabled {
		return
	}

	// Get all group admins in the target group
	allUsers := api.Controller.Users.GetAllUsers()
	groupAdmins := []*User{}

	for _, u := range allUsers {
		if u.UserGroupId == toGroup.Id && u.IsGroupAdmin && u.Email != "" {
			groupAdmins = append(groupAdmins, u)
		}
	}

	// Generate approval token and store in database
	approvalToken, err := api.generateTransferApprovalToken(transferReq)
	if err != nil {
		log.Printf("Failed to generate approval token for transfer request %d: %v", transferReq.Id, err)
		// Continue without token - email will be sent but approval link won't work
		approvalToken = ""
	}

	// Send email to each group admin
	for _, admin := range groupAdmins {
		err := api.Controller.EmailService.SendTransferRequestEmail(admin, transferReq, targetUser, fromGroup, toGroup, approvalToken)
		if err != nil {
			log.Printf("Failed to send transfer request email to group admin %s: %v", admin.Email, err)
		}
	}
}

// generateTransferApprovalToken generates a secure token for transfer approval and stores it in the database
func (api *Api) generateTransferApprovalToken(transferReq *TransferRequest) (string, error) {
	// Generate a secure random token using crypto/rand
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("failed to generate random token: %w", err)
	}

	// Encode token as hexadecimal string
	token := fmt.Sprintf("%x", buf)

	// Set expiration to 7 days from now
	expiresAt := time.Now().Add(7 * 24 * time.Hour).Unix()

	// Store token in transfer request
	transferReq.ApprovalToken = token
	transferReq.ApprovalTokenExpiresAt = expiresAt
	transferReq.ApprovalTokenUsed = false

	// Update in database
	if err := api.Controller.TransferRequests.Update(transferReq, api.Controller.Database); err != nil {
		return "", fmt.Errorf("failed to store approval token: %w", err)
	}

	return token, nil
}

// Group Admin - Generate Registration Code
func (api *Api) GroupAdminGenerateCodeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	user, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	var request struct {
		Label     string `json:"label"`
		Code      string `json:"code"`      // Optional custom code; auto-generated if empty
		ExpiresAt int64  `json:"expiresAt"` // Unix timestamp, 0 for no expiration
		MaxUses   int    `json:"maxUses"`   // 0 for unlimited
		IsOneTime bool   `json:"isOneTime"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	regCode, err := api.Controller.RegistrationCodes.GenerateCode(group.Id, user.Id, request.Label, request.Code, request.ExpiresAt, request.MaxUses, request.IsOneTime)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := api.Controller.RegistrationCodes.Add(regCode, api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to save code")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code":    regCode.Code,
		"message": "Registration code generated",
	})
}

// Group Admin - Get Registration Codes
func (api *Api) GroupAdminCodesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	_, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	allCodes := api.Controller.RegistrationCodes.GetAll()
	groupCodes := []map[string]interface{}{}
	for _, code := range allCodes {
		if code.UserGroupId == group.Id {
			groupCodes = append(groupCodes, map[string]interface{}{
				"id":          code.Id,
				"code":        code.Code,
				"label":       code.Label,
				"expiresAt":   code.ExpiresAt,
				"maxUses":     code.MaxUses,
				"currentUses": code.CurrentUses,
				"isOneTime":   code.IsOneTime,
				"isActive":    code.IsActive,
				"createdAt":   code.CreatedAt,
			})
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"codes": groupCodes,
	})
}

// Group Admin - Delete Registration Code
func (api *Api) GroupAdminDeleteCodeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	_, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	// Extract code ID from URL path
	// Path format: /api/group-admin/codes/{codeId}
	path := strings.TrimPrefix(r.URL.Path, "/api/group-admin/codes/")
	if path == r.URL.Path {
		api.exitWithError(w, http.StatusBadRequest, "Invalid path format")
		return
	}

	codeID, err := strconv.ParseUint(path, 10, 64)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid code ID format")
		return
	}

	// Verify code exists and belongs to the group admin's group
	allCodes := api.Controller.RegistrationCodes.GetAll()
	var codeToDelete *RegistrationCode
	for _, code := range allCodes {
		if code.Id == codeID && code.UserGroupId == group.Id {
			codeToDelete = code
			break
		}
	}

	if codeToDelete == nil {
		api.exitWithError(w, http.StatusNotFound, "Registration code not found or access denied")
		return
	}

	// Delete the code
	if err := api.Controller.RegistrationCodes.Delete(codeID, api.Controller.Database); err != nil {
		log.Printf("Error deleting registration code: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to delete code: %v", err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Registration code deleted successfully",
	})
}

// System Admin - Get All Groups
func (api *Api) AdminGroupsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	groups := api.Controller.UserGroups.GetAll()
	groupList := []map[string]interface{}{}
	for _, group := range groups {
		groupList = append(groupList, map[string]interface{}{
			"id":                      group.Id,
			"name":                    group.Name,
			"description":             group.Description,
			"systemAccess":            group.SystemAccess,
			"delay":                   group.Delay,
			"systemDelays":            group.SystemDelays,
			"talkgroupDelays":         group.TalkgroupDelays,
			"connectionLimit":         group.ConnectionLimit,
			"maxUsers":                group.MaxUsers,
			"billingEnabled":          group.BillingEnabled,
			"stripePriceId":           group.StripePriceId,
			"pricingOptions":          group.GetPricingOptions(),
			"billingMode":             group.BillingMode,
			"collectSalesTax":         group.CollectSalesTax,
			"taxMode":                 group.TaxMode,
			"stripeTaxRateId":         group.StripeTaxRateId,
			"isPublicRegistration":    group.IsPublicRegistration,
			"allowAddExistingUsers":   group.AllowAddExistingUsers,
			"autoEnableNewTalkgroups": group.AutoEnableNewTalkgroups,
			"isFreeGroup":             group.IsFreeGroup,
			"adFreeExcluded":          group.AdFreeExcluded,
			"replacedByPaid":          group.ReplacedByPaid,
			"features":                group.GetFeatures(),
			"createdAt":               group.CreatedAt,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"groups": groupList,
	})
}

// System Admin - Create Group
func (api *Api) AdminCreateGroupHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	var request struct {
		Name                    string             `json:"name"`
		Description             string             `json:"description"`
		SystemAccess            string             `json:"systemAccess"`
		Delay                   int                `json:"delay"`
		SystemDelays            string             `json:"systemDelays"`
		TalkgroupDelays         string             `json:"talkgroupDelays"`
		ConnectionLimit         uint               `json:"connectionLimit"`
		MaxUsers                uint               `json:"maxUsers"`
		BillingEnabled          bool               `json:"billingEnabled"`
		StripePriceId           string             `json:"stripePriceId"`
		PricingOptions          []PricingOption    `json:"pricingOptions"`
		BillingMode             string             `json:"billingMode"`
		CollectSalesTax         bool               `json:"collectSalesTax"`
		TaxMode                 string             `json:"taxMode"`
		StripeTaxRateId         string             `json:"stripeTaxRateId"`
		IsPublicRegistration    bool               `json:"isPublicRegistration"`
		AllowAddExistingUsers   bool               `json:"allowAddExistingUsers"`
		AutoEnableNewTalkgroups bool               `json:"autoEnableNewTalkgroups"`
		IsFreeGroup             bool               `json:"isFreeGroup"`
		AdFreeExcluded          bool               `json:"adFreeExcluded"`
		ReplacedByPaid          bool               `json:"replacedByPaid"`
		Features                *UserGroupFeatures `json:"features"`
		// Group admin assignment
		AssignExistingUserAsAdmin bool   `json:"assignExistingUserAsAdmin"`
		GroupAdminUserId          uint64 `json:"groupAdminUserId"`
		CreateNewUserAsAdmin      bool   `json:"createNewUserAsAdmin"`
		NewGroupAdminEmail        string `json:"newGroupAdminEmail"`
		NewGroupAdminPassword     string `json:"newGroupAdminPassword"`
		NewGroupAdminFirstName    string `json:"newGroupAdminFirstName"`
		NewGroupAdminLastName     string `json:"newGroupAdminLastName"`
		NewGroupAdminZipCode      string `json:"newGroupAdminZipCode"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Name == "" {
		api.exitWithError(w, http.StatusBadRequest, "Group name is required")
		return
	}

	if request.IsFreeGroup {
		request.BillingEnabled = false
	}

	// Validate: If billing is enabled, at least one pricing option is required
	if request.BillingEnabled && len(request.PricingOptions) == 0 {
		api.exitWithError(w, http.StatusBadRequest, "At least one pricing option is required when billing is enabled")
		return
	}

	// Validate pricing options (max 3 offered, plus hidden legacy prices; all fields required)
	if msg := validatePricingOptionCounts(request.PricingOptions); msg != "" {
		api.exitWithError(w, http.StatusBadRequest, msg)
		return
	}
	for i, opt := range request.PricingOptions {
		if opt.PriceId == "" || opt.Label == "" || opt.Amount == "" {
			api.exitWithError(w, http.StatusBadRequest, fmt.Sprintf("Pricing option %d is missing required fields", i+1))
			return
		}
	}

	// Convert pricing options to JSON string
	pricingOptionsJSON := ""
	if len(request.PricingOptions) > 0 {
		if jsonBytes, err := json.Marshal(request.PricingOptions); err == nil {
			pricingOptionsJSON = string(jsonBytes)
		}
	}

	// Multiple public registration tiers are supported — no longer unset the
	// existing public group when flagging this one public.

	// Set default billing mode if not provided
	billingMode := request.BillingMode
	if billingMode == "" {
		billingMode = "all_users"
	}

	featuresJSON := ""
	if request.Features != nil {
		featuresJSON = request.Features.ToJSON()
	}

	group := &UserGroup{
		Name:                    request.Name,
		Description:             request.Description,
		SystemAccess:            request.SystemAccess,
		Delay:                   request.Delay,
		SystemDelays:            request.SystemDelays,
		TalkgroupDelays:         request.TalkgroupDelays,
		ConnectionLimit:         request.ConnectionLimit,
		MaxUsers:                request.MaxUsers,
		BillingEnabled:          request.BillingEnabled,
		StripePriceId:           request.StripePriceId,
		PricingOptions:          pricingOptionsJSON,
		BillingMode:             billingMode,
		CollectSalesTax:         request.CollectSalesTax,
		TaxMode:                 request.TaxMode,
		StripeTaxRateId:         request.StripeTaxRateId,
		IsPublicRegistration:    request.IsPublicRegistration,
		AllowAddExistingUsers:   request.AllowAddExistingUsers,
		AutoEnableNewTalkgroups: request.AutoEnableNewTalkgroups,
		IsFreeGroup:             request.IsFreeGroup,
		AdFreeExcluded:          request.AdFreeExcluded,
		ReplacedByPaid:          request.ReplacedByPaid,
		Features:                featuresJSON,
		CreatedAt:               time.Now().Unix(),
	}
	group.NormalizeSystemAccess(api.Controller.Systems)

	if err := api.Controller.UserGroups.Add(group, api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to create group")
		return
	}

	// Sync config to file if enabled (delayed to ensure database visibility across connections)
	go func() {
		time.Sleep(2 * time.Second)
		api.Controller.SyncConfigToFile()
	}()

	// Handle group admin assignment
	if request.AssignExistingUserAsAdmin && request.GroupAdminUserId > 0 {
		user := api.Controller.Users.GetUserById(request.GroupAdminUserId)
		if user == nil {
			api.exitWithError(w, http.StatusNotFound, "User not found")
			return
		}

		// Ensure user is in the group
		if user.UserGroupId != group.Id {
			user.SetGroupIds([]uint64{group.Id})
			// Clear user's individual delay settings - they will use the group's delay settings
			api.clearUserDelayValues(user)
		}

		user.IsGroupAdmin = true
		api.Controller.Users.Update(user)
		api.Controller.Users.Write(api.Controller.Database)
	} else if request.CreateNewUserAsAdmin {
		// Validate new user fields
		if request.NewGroupAdminEmail == "" || request.NewGroupAdminPassword == "" ||
			request.NewGroupAdminFirstName == "" || request.NewGroupAdminLastName == "" ||
			request.NewGroupAdminZipCode == "" {
			api.exitWithError(w, http.StatusBadRequest, "All user fields are required when creating a new group admin")
			return
		}

		// Validate password strength
		if err := ValidatePassword(request.NewGroupAdminPassword); err != nil {
			api.exitWithError(w, http.StatusBadRequest, err.Error())
			return
		}

		// Check if user already exists
		if existingUser := api.Controller.Users.GetUserByEmail(request.NewGroupAdminEmail); existingUser != nil {
			api.exitWithError(w, http.StatusConflict, "User with this email already exists")
			return
		}

		// Create new user
		user := &User{
			Email:           request.NewGroupAdminEmail,
			FirstName:       request.NewGroupAdminFirstName,
			LastName:        request.NewGroupAdminLastName,
			ZipCode:         request.NewGroupAdminZipCode,
			UserGroupId:     group.Id,
			ConnectionLimit: group.ConnectionLimit, // Inherit group's connection limit
			IsGroupAdmin:    true,
			Verified:        false, // Require email verification
			CreatedAt:       fmt.Sprintf("%d", time.Now().Unix()),
		}

		if err := user.HashPassword(request.NewGroupAdminPassword); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to hash password")
			return
		}

		// Generate verification token
		if err := user.GenerateVerificationToken(); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to generate verification token")
			return
		}

		// Generate PIN for the user
		pin, err := api.Controller.Users.GenerateUniquePin(0)
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to generate PIN")
			return
		}
		user.Pin = pin

		// Save new user
		if err := api.Controller.Users.SaveNewUser(user, api.Controller.Database); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to create group admin user")
			return
		}

		// Sync config to file if enabled
		api.Controller.SyncConfigToFile()

		// Send verification email
		if api.Controller.Options.EmailServiceEnabled {
			if err := api.Controller.EmailService.SendVerificationEmail(user); err != nil {
				api.Controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("Failed to send verification email to group admin: %v", err))
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Group created successfully",
		"group": map[string]interface{}{
			"id":   group.Id,
			"name": group.Name,
		},
	})
}

// System Admin - Delete Group
func (api *Api) AdminDeleteGroupHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	// Extract group ID from URL path
	pathParts := strings.Split(r.URL.Path, "/")
	if len(pathParts) < 4 {
		api.exitWithError(w, http.StatusBadRequest, "Invalid group ID")
		return
	}

	groupIDStr := pathParts[len(pathParts)-1]
	groupID, err := strconv.ParseUint(groupIDStr, 10, 64)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid group ID format")
		return
	}

	// Get group to check if exists
	group := api.Controller.UserGroups.Get(groupID)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	// Optional ?moveTo=<groupId>: members whose primary is this group move there.
	var moveTo *UserGroup
	if raw := strings.TrimSpace(r.URL.Query().Get("moveTo")); raw != "" {
		moveToID, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || moveToID == groupID {
			api.exitWithError(w, http.StatusBadRequest, "Invalid target group")
			return
		}
		if moveTo = api.Controller.UserGroups.Get(moveToID); moveTo == nil {
			api.exitWithError(w, http.StatusBadRequest, "Target group not found")
			return
		}
	}

	allUsers := api.Controller.Users.GetAllUsers()
	usersInGroup := []*User{}
	for _, user := range allUsers {
		if user.UserGroupId == groupID {
			usersInGroup = append(usersInGroup, user)
		}
	}

	// Move or unassign members in place so nothing else on the user (billing
	// link, PIN, systems) is touched.
	for _, user := range usersInGroup {
		user.IsGroupAdmin = false
		if moveTo != nil {
			user.RemoveGroup(groupID)
			user.SetPrimaryGroup(moveTo.Id)
		} else {
			user.UserGroupId = 0
		}
		api.Controller.Users.Update(user)
	}
	if moveTo != nil && len(usersInGroup) > 0 {
		log.Printf("Moved %d users from deleted group %d to group %d", len(usersInGroup), groupID, moveTo.Id)
	}

	// Write user updates to database
	if len(usersInGroup) > 0 {
		api.Controller.Users.Write(api.Controller.Database)
	}

	// Delete the group
	if err := api.Controller.UserGroups.Delete(groupID, api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to delete group")
		return
	}

	// Wait 1 second to ensure database transaction visibility across connection pool
	time.Sleep(1 * time.Second)

	// Reload groups from database to ensure in-memory state matches DB after deletion
	if err := api.Controller.UserGroups.Load(api.Controller.Database); err != nil {
		log.Printf("WARNING: Failed to reload groups after delete: %v", err)
	}
	api.Controller.pruneDeletedGroupMemberships()

	// Sync config to file if enabled (delayed)
	go func() {
		time.Sleep(1 * time.Second)
		api.Controller.SyncConfigToFile()
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Group deleted successfully",
	})
}

// System Admin - Update Group
func (api *Api) AdminUpdateGroupHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	var request struct {
		Id                      uint64             `json:"id"`
		Name                    string             `json:"name"`
		Description             string             `json:"description"`
		SystemAccess            string             `json:"systemAccess"`
		Delay                   int                `json:"delay"`
		SystemDelays            string             `json:"systemDelays"`
		TalkgroupDelays         string             `json:"talkgroupDelays"`
		ConnectionLimit         uint               `json:"connectionLimit"`
		MaxUsers                uint               `json:"maxUsers"`
		BillingEnabled          bool               `json:"billingEnabled"`
		StripePriceId           string             `json:"stripePriceId"`
		PricingOptions          []PricingOption    `json:"pricingOptions"`
		BillingMode             string             `json:"billingMode"`
		CollectSalesTax         bool               `json:"collectSalesTax"`
		TaxMode                 string             `json:"taxMode"`
		StripeTaxRateId         string             `json:"stripeTaxRateId"`
		IsPublicRegistration    bool               `json:"isPublicRegistration"`
		AllowAddExistingUsers   bool               `json:"allowAddExistingUsers"`
		AutoEnableNewTalkgroups bool               `json:"autoEnableNewTalkgroups"`
		IsFreeGroup             bool               `json:"isFreeGroup"`
		AdFreeExcluded          bool               `json:"adFreeExcluded"`
		ReplacedByPaid          bool               `json:"replacedByPaid"`
		Features                *UserGroupFeatures `json:"features"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	group := api.Controller.UserGroups.Get(request.Id)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	if request.IsFreeGroup {
		request.BillingEnabled = false
	}

	// Validate: If billing is enabled, at least one pricing option is required
	if request.BillingEnabled && len(request.PricingOptions) == 0 {
		api.exitWithError(w, http.StatusBadRequest, "At least one pricing option is required when billing is enabled")
		return
	}

	// Validate pricing options (max 3 offered, plus hidden legacy prices; all fields required)
	if msg := validatePricingOptionCounts(request.PricingOptions); msg != "" {
		api.exitWithError(w, http.StatusBadRequest, msg)
		return
	}
	for i, opt := range request.PricingOptions {
		if opt.PriceId == "" || opt.Label == "" || opt.Amount == "" {
			api.exitWithError(w, http.StatusBadRequest, fmt.Sprintf("Pricing option %d is missing required fields", i+1))
			return
		}
	}

	// Convert pricing options to JSON string
	pricingOptionsJSON := ""
	if len(request.PricingOptions) > 0 {
		if jsonBytes, err := json.Marshal(request.PricingOptions); err == nil {
			pricingOptionsJSON = string(jsonBytes)
		}
	}

	// Multiple public registration tiers are supported — no longer unset any
	// other public group when flagging this one public.

	oldBillingEnabled := group.BillingEnabled

	group.Name = request.Name
	group.Description = request.Description
	group.SystemAccess = request.SystemAccess
	group.Delay = request.Delay
	group.SystemDelays = request.SystemDelays
	group.TalkgroupDelays = request.TalkgroupDelays
	group.ConnectionLimit = request.ConnectionLimit
	group.MaxUsers = request.MaxUsers
	group.BillingEnabled = request.BillingEnabled
	group.StripePriceId = request.StripePriceId
	group.PricingOptions = pricingOptionsJSON
	if request.BillingMode != "" {
		group.BillingMode = request.BillingMode
	}
	group.CollectSalesTax = request.CollectSalesTax
	group.TaxMode = request.TaxMode
	group.StripeTaxRateId = request.StripeTaxRateId
	group.IsPublicRegistration = request.IsPublicRegistration
	group.AllowAddExistingUsers = request.AllowAddExistingUsers
	group.AutoEnableNewTalkgroups = request.AutoEnableNewTalkgroups
	group.IsFreeGroup = request.IsFreeGroup
	group.AdFreeExcluded = request.AdFreeExcluded
	group.ReplacedByPaid = request.ReplacedByPaid
	if request.Features != nil {
		group.Features = request.Features.ToJSON()
	}
	group.NormalizeSystemAccess(api.Controller.Systems)

	if err := api.Controller.UserGroups.Update(group, api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update group")
		return
	}

	// Reload groups from database to ensure consistency
	api.Controller.UserGroups.Load(api.Controller.Database)

	// Sync connection limit to all users in this group
	allUsers := api.Controller.Users.GetAllUsers()
	usersUpdated := 0
	for _, user := range allUsers {
		if user.UserGroupId == group.Id {
			if user.ConnectionLimit != group.ConnectionLimit {
				user.ConnectionLimit = group.ConnectionLimit
				api.Controller.Users.Update(user)
				usersUpdated++
			}
		}
	}
	if usersUpdated > 0 {
		api.Controller.Users.Write(api.Controller.Database)
		log.Printf("Synced connection limit %d from group %s to %d users", group.ConnectionLimit, group.Name, usersUpdated)
	}

	// Sync config to file if enabled (delayed to ensure database visibility)
	go func() {
		time.Sleep(1 * time.Second)
		api.Controller.SyncConfigToFile()
	}()

	// If billing was just enabled for group_admin mode, assign shared customer ID to all existing admins
	if !oldBillingEnabled && request.BillingEnabled && request.BillingMode == "group_admin" && api.Controller.Options.StripePaywallEnabled && api.Controller.Options.StripeSecretKey != "" {
		sharedCustomerId, err := api.getOrCreateGroupSharedCustomerId(group)
		if err != nil {
			log.Printf("Failed to get/create shared customer ID for group %d when enabling billing: %v", group.Id, err)
			// Continue anyway - billing errors shouldn't block group update
		} else {
			// Assign shared customer ID to all existing group admins
			allUsers := api.Controller.Users.GetAllUsers()
			for _, u := range allUsers {
				if u.UserGroupId == group.Id && u.IsGroupAdmin && u.StripeCustomerId == "" {
					u.StripeCustomerId = sharedCustomerId
					api.Controller.Users.Update(u)
					log.Printf("Assigned shared customer ID %s to existing group admin %s", sharedCustomerId, u.Email)
				}
			}
			api.Controller.Users.Write(api.Controller.Database)
		}
	}

	// Refresh configuration for all active clients belonging to users in this group
	// This ensures they get updated system access and delay settings immediately
	api.Controller.Clients.RefreshConfigForGroup(api.Controller, group.Id)
	// Free-group changes also affect anonymous listeners.
	if group.IsFreeGroup || api.Controller.allowAnonymousFreeListening() {
		api.Controller.EmitConfig()
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Group updated successfully",
	})
}

// System Admin - Assign Group Admin
func (api *Api) AdminAssignGroupAdminHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	var request struct {
		UserId  uint64 `json:"userId"`
		GroupId uint64 `json:"groupId"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	user := api.Controller.Users.GetUserById(request.UserId)
	if user == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	group := api.Controller.UserGroups.Get(request.GroupId)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	// Ensure user is in the group
	if user.UserGroupId != group.Id {
		user.SetGroupIds([]uint64{group.Id})
		// Clear user's individual delay settings - they will use the group's delay settings
		api.clearUserDelayValues(user)
	}

	user.IsGroupAdmin = true

	// If group has billing enabled with group_admin mode, assign shared customer ID
	if group.BillingEnabled && group.BillingMode == "group_admin" && api.Controller.Options.StripePaywallEnabled && api.Controller.Options.StripeSecretKey != "" {
		sharedCustomerId, err := api.getOrCreateGroupSharedCustomerId(group)
		if err != nil {
			log.Printf("Failed to get/create shared customer ID for group %d when assigning admin: %v", group.Id, err)
			// Continue anyway - billing errors shouldn't block admin assignment
		} else {
			user.StripeCustomerId = sharedCustomerId
			log.Printf("Assigned shared customer ID %s to new group admin %s", sharedCustomerId, user.Email)
		}
	}

	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Group admin assigned successfully",
	})
}

// System Admin - Remove Group Admin
func (api *Api) AdminRemoveGroupAdminHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	var request struct {
		UserId  uint64 `json:"userId"`
		GroupId uint64 `json:"groupId"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	user := api.Controller.Users.GetUserById(request.UserId)
	if user == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	group := api.Controller.UserGroups.Get(request.GroupId)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	// Verify user is in the group and is a group admin
	if user.UserGroupId != group.Id {
		api.exitWithError(w, http.StatusBadRequest, "User is not in this group")
		return
	}

	if !user.IsGroupAdmin {
		api.exitWithError(w, http.StatusBadRequest, "User is not a group admin")
		return
	}

	user.IsGroupAdmin = false
	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Group admin removed successfully",
	})
}

// System Admin - Get Group Admins for a Group
func (api *Api) AdminGroupAdminsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	groupIdStr := r.URL.Query().Get("groupId")
	if groupIdStr == "" {
		api.exitWithError(w, http.StatusBadRequest, "groupId is required")
		return
	}

	groupId, err := strconv.ParseUint(groupIdStr, 10, 64)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid groupId")
		return
	}

	group := api.Controller.UserGroups.Get(groupId)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	// Get all users in the group who are group admins
	allUsers := api.Controller.Users.GetAllUsers()
	groupAdmins := []map[string]interface{}{}
	for _, u := range allUsers {
		if u.UserGroupId == group.Id && u.IsGroupAdmin {
			groupAdmins = append(groupAdmins, map[string]interface{}{
				"id":        u.Id,
				"email":     u.Email,
				"firstName": u.FirstName,
				"lastName":  u.LastName,
			})
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"groupAdmins": groupAdmins,
		"groupId":     groupId,
		"groupName":   group.Name,
	})
}

// System Admin - Get Registration Codes for a Group
func (api *Api) AdminGroupCodesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	// Extract group ID from URL path
	// Path format: /api/admin/groups/{groupId}/codes
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/groups/")
	path = strings.TrimSuffix(path, "/codes")

	if path == "" || path == r.URL.Path {
		api.exitWithError(w, http.StatusBadRequest, "Invalid path format")
		return
	}

	groupID, err := strconv.ParseUint(path, 10, 64)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid group ID format")
		return
	}

	// Verify group exists
	group := api.Controller.UserGroups.Get(groupID)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	// Get all codes for this group
	allCodes := api.Controller.RegistrationCodes.GetAll()
	groupCodes := []map[string]interface{}{}
	for _, code := range allCodes {
		if code.UserGroupId == groupID {
			groupCodes = append(groupCodes, map[string]interface{}{
				"id":          code.Id,
				"code":        code.Code,
				"label":       code.Label,
				"expiresAt":   code.ExpiresAt,
				"maxUses":     code.MaxUses,
				"currentUses": code.CurrentUses,
				"isOneTime":   code.IsOneTime,
				"isActive":    code.IsActive,
				"createdAt":   code.CreatedAt,
			})
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"codes": groupCodes,
	})
}

// System Admin - Generate Registration Code for a Group
func (api *Api) AdminGroupGenerateCodeHandler(w http.ResponseWriter, r *http.Request) {
	log.Printf("AdminGroupGenerateCodeHandler called: method=%s, path=%s", r.Method, r.URL.Path)

	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil {
		log.Printf("AdminGroupGenerateCodeHandler: client is nil")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	if !api.isAdmin(client) {
		log.Printf("AdminGroupGenerateCodeHandler: client is not admin")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	log.Printf("AdminGroupGenerateCodeHandler: admin authenticated successfully")

	// Extract group ID from URL path
	// Path format: /api/admin/groups/{groupId}/codes/generate
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/groups/")
	if path == r.URL.Path {
		log.Printf("Error: Path does not start with /api/admin/groups/: %s", r.URL.Path)
		api.exitWithError(w, http.StatusBadRequest, "Invalid path format")
		return
	}

	path = strings.TrimSuffix(path, "/codes/generate")
	if path == "" || strings.Contains(path, "/") {
		log.Printf("Error: Invalid path after trimming: original=%s, trimmed=%s", r.URL.Path, path)
		api.exitWithError(w, http.StatusBadRequest, "Invalid path format")
		return
	}

	groupID, err := strconv.ParseUint(path, 10, 64)
	if err != nil {
		log.Printf("Error parsing group ID: path=%s, error=%v", path, err)
		api.exitWithError(w, http.StatusBadRequest, fmt.Sprintf("Invalid group ID format: %s", path))
		return
	}

	log.Printf("Parsed group ID: %d from path: %s", groupID, r.URL.Path)

	// Verify group exists
	group := api.Controller.UserGroups.Get(groupID)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	var request struct {
		Label     string `json:"label"`
		Code      string `json:"code"`      // Optional custom code; auto-generated if empty
		ExpiresAt int64  `json:"expiresAt"` // Unix timestamp, 0 for no expiration
		MaxUses   int    `json:"maxUses"`   // 0 for unlimited
		IsOneTime bool   `json:"isOneTime"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	// Use admin user ID as createdBy (0 if not available)
	createdBy := uint64(0)
	if client != nil && client.User != nil {
		createdBy = client.User.Id
	}

	regCode, err := api.Controller.RegistrationCodes.GenerateCode(groupID, createdBy, request.Label, request.Code, request.ExpiresAt, request.MaxUses, request.IsOneTime)
	if err != nil {
		log.Printf("Error generating registration code: %v", err)
		api.exitWithError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := api.Controller.RegistrationCodes.Add(regCode, api.Controller.Database); err != nil {
		log.Printf("Error adding registration code to database: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to save code: %v", err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code":    regCode.Code,
		"message": "Registration code generated",
	})
}

// System Admin - Delete Registration Code for a Group
func (api *Api) AdminGroupDeleteCodeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	// Extract code ID from URL path
	// Path format: /api/admin/groups/{groupId}/codes/{codeId}
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/groups/")
	if path == r.URL.Path {
		api.exitWithError(w, http.StatusBadRequest, "Invalid path format")
		return
	}

	// Path should be: {groupId}/codes/{codeId}
	pathParts := strings.Split(path, "/")
	if len(pathParts) != 3 || pathParts[1] != "codes" {
		api.exitWithError(w, http.StatusBadRequest, "Invalid path format")
		return
	}

	codeIDStr := pathParts[2] // Last part is the code ID
	codeID, err := strconv.ParseUint(codeIDStr, 10, 64)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid code ID format")
		return
	}

	// Verify code exists and belongs to a valid group
	allCodes := api.Controller.RegistrationCodes.GetAll()
	var codeToDelete *RegistrationCode
	for _, code := range allCodes {
		if code.Id == codeID {
			codeToDelete = code
			break
		}
	}

	if codeToDelete == nil {
		api.exitWithError(w, http.StatusNotFound, "Registration code not found")
		return
	}

	// Delete the code
	if err := api.Controller.RegistrationCodes.Delete(codeID, api.Controller.Database); err != nil {
		log.Printf("Error deleting registration code: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to delete code: %v", err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Registration code deleted successfully",
	})
}

// System Admin - Send User Invitation
func (api *Api) AdminInviteUserHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	var request struct {
		Email   string `json:"email"`
		GroupId uint64 `json:"groupId"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Email == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email is required")
		return
	}

	// Validate email format (basic check)
	if !strings.Contains(request.Email, "@") {
		api.exitWithError(w, http.StatusBadRequest, "Invalid email format")
		return
	}

	// Get the group
	group := api.Controller.UserGroups.Get(request.GroupId)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	// Check if user already exists
	existingUser := api.Controller.Users.GetUserByEmail(request.Email)
	if existingUser != nil {
		api.exitWithError(w, http.StatusConflict, "User with this email already exists")
		return
	}

	// Generate unique invitation code
	code, err := generateInvitationCode()
	if err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate invitation code")
		return
	}

	// Get admin user ID (nil for system admin)
	var adminUserId interface{}
	if client.User != nil {
		adminUserId = client.User.Id
	} else {
		adminUserId = nil // System admin - no user record
	}

	// Set expiration to 7 days from now
	expiresAt := time.Now().Add(7 * 24 * time.Hour).Unix()
	invitedAt := time.Now().Unix()

	// Insert invitation into database
	var invitationId int64
	err = api.Controller.Database.Sql.QueryRow(
		`INSERT INTO "userInvitations" ("email", "code", "userGroupId", "invitedBy", "invitedAt", "expiresAt", "status") 
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING "userInvitationId"`,
		request.Email, code, request.GroupId, adminUserId, invitedAt, expiresAt, "pending",
	).Scan(&invitationId)

	if err != nil {
		log.Printf("Error creating invitation: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, "Failed to create invitation")
		return
	}

	// Send invitation email if email service is enabled
	if api.Controller.Options.EmailServiceEnabled {
		baseUrl := api.Controller.Options.BaseUrl
		if baseUrl == "" {
			baseUrl = "https://localhost:8080"
		} else {
			if strings.HasPrefix(baseUrl, "http://") {
				baseUrl = strings.Replace(baseUrl, "http://", "https://", 1)
			} else if !strings.HasPrefix(baseUrl, "https://") {
				baseUrl = "https://" + baseUrl
			}
		}
		invitationLink := baseUrl + "/?invite=" + code

		// Get branding
		branding := api.Controller.Options.Branding
		if branding == "" {
			branding = "ThinLine Radio"
		}

		// Send invitation email
		if err := api.Controller.EmailService.SendInvitationEmail(request.Email, code, invitationLink, group.Name, branding); err != nil {
			log.Printf("Warning: Failed to send invitation email: %v", err)
			// Don't fail the request if email fails, just log it
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":      "Invitation sent successfully",
		"invitationId": invitationId,
		"code":         code,
	})
}

// Group Admin - Send User Invitation (to their group only)
func (api *Api) GroupAdminInviteUserHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check group admin authentication
	groupAdminUser, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	var request struct {
		Email string `json:"email"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Email == "" {
		api.exitWithError(w, http.StatusBadRequest, "Email is required")
		return
	}

	// Validate email format (basic check)
	if !strings.Contains(request.Email, "@") {
		api.exitWithError(w, http.StatusBadRequest, "Invalid email format")
		return
	}

	// Check if group has reached max users limit
	if group.MaxUsers > 0 {
		allUsers := api.Controller.Users.GetAllUsers()
		currentUserCount := 0
		for _, u := range allUsers {
			if u.UserGroupId == group.Id {
				currentUserCount++
			}
		}
		if currentUserCount >= int(group.MaxUsers) {
			api.exitWithError(w, http.StatusForbidden, fmt.Sprintf("Group has reached maximum user limit of %d", group.MaxUsers))
			return
		}
	}

	// Check if user already exists
	existingUser := api.Controller.Users.GetUserByEmail(request.Email)
	if existingUser != nil {
		api.exitWithError(w, http.StatusConflict, "User with this email already exists")
		return
	}

	// Generate unique invitation code
	code, err := generateInvitationCode()
	if err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to generate invitation code")
		return
	}

	// Set expiration to 7 days from now
	expiresAt := time.Now().Add(7 * 24 * time.Hour).Unix()
	invitedAt := time.Now().Unix()

	// Insert invitation into database (invited by group admin)
	var invitationId int64
	err = api.Controller.Database.Sql.QueryRow(
		`INSERT INTO "userInvitations" ("email", "code", "userGroupId", "invitedBy", "invitedAt", "expiresAt", "status") 
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING "userInvitationId"`,
		request.Email, code, group.Id, groupAdminUser.Id, invitedAt, expiresAt, "pending",
	).Scan(&invitationId)

	if err != nil {
		log.Printf("Error creating invitation: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, "Failed to create invitation")
		return
	}

	// Send invitation email if email service is enabled
	if api.Controller.Options.EmailServiceEnabled {
		baseUrl := api.Controller.Options.BaseUrl
		if baseUrl == "" {
			baseUrl = "https://localhost:8080"
		} else {
			if strings.HasPrefix(baseUrl, "http://") {
				baseUrl = strings.Replace(baseUrl, "http://", "https://", 1)
			} else if !strings.HasPrefix(baseUrl, "https://") {
				baseUrl = "https://" + baseUrl
			}
		}
		invitationLink := baseUrl + "/?invite=" + code

		// Get branding
		branding := api.Controller.Options.Branding
		if branding == "" {
			branding = "ThinLine Radio"
		}

		// Send invitation email
		if err := api.Controller.EmailService.SendInvitationEmail(request.Email, code, invitationLink, group.Name, branding); err != nil {
			log.Printf("Warning: Failed to send invitation email: %v", err)
			// Don't fail the request if email fails, just log it
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":      "Invitation sent successfully",
		"invitationId": invitationId,
		"code":         code,
	})
}

// Validate Invitation Code - Public endpoint
func (api *Api) ValidateInvitationHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		api.exitWithError(w, http.StatusBadRequest, "Invitation code is required")
		return
	}

	// Query invitation from database
	var invitation struct {
		Id          int64
		Email       string
		UserGroupId uint64
		Status      string
		ExpiresAt   int64
		UsedAt      sql.NullInt64
	}

	err := api.Controller.Database.Sql.QueryRow(
		`SELECT "userInvitationId", "email", "userGroupId", "status", "expiresAt", "usedAt" 
		 FROM "userInvitations" WHERE "code" = $1`,
		code,
	).Scan(&invitation.Id, &invitation.Email, &invitation.UserGroupId, &invitation.Status, &invitation.ExpiresAt, &invitation.UsedAt)

	if err == sql.ErrNoRows {
		api.exitWithError(w, http.StatusNotFound, "Invitation not found")
		return
	}
	if err != nil {
		log.Printf("Error validating invitation: %v", err)
		api.exitWithError(w, http.StatusInternalServerError, "Failed to validate invitation")
		return
	}

	// Check if invitation is already used
	if invitation.UsedAt.Valid && invitation.UsedAt.Int64 > 0 {
		log.Printf("Invitation validation failed - code: %s, email: %s, status: %s, usedAt: %d, UsedAt.Valid: %v", code, invitation.Email, invitation.Status, invitation.UsedAt.Int64, invitation.UsedAt.Valid)
		api.exitWithError(w, http.StatusBadRequest, "Invitation has already been used")
		return
	}

	// Check if invitation is expired
	if invitation.ExpiresAt > 0 && time.Now().Unix() > invitation.ExpiresAt {
		api.exitWithError(w, http.StatusBadRequest, "Invitation has expired")
		return
	}

	// Check if invitation status is valid
	if invitation.Status != "pending" {
		api.exitWithError(w, http.StatusBadRequest, "Invitation is not valid")
		return
	}

	// Get group information
	group := api.Controller.UserGroups.Get(invitation.UserGroupId)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	log.Printf("Invitation validated successfully - code: %s, email: %s, status: %s, groupName: %s", code, invitation.Email, invitation.Status, group.Name)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"valid":     true,
		"email":     invitation.Email,
		"groupId":   invitation.UserGroupId,
		"groupName": group.Name,
		"expiresAt": invitation.ExpiresAt,
	})
}

// Helper function to generate invitation code
func generateInvitationCode() (string, error) {
	const codeLength = 16
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

	buf := make([]byte, codeLength)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}

	code := make([]byte, codeLength)
	for i := 0; i < codeLength; i++ {
		code[i] = chars[int(buf[i])%len(chars)]
	}

	return string(code), nil
}

// System Admin - Transfer User to Another Group
func (api *Api) AdminTransferUserHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Check admin authentication
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Unauthorized",
		})
		return
	}

	var request struct {
		UserId    uint64 `json:"userId"`
		ToGroupId uint64 `json:"toGroupId"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	targetUser := api.Controller.Users.GetUserById(request.UserId)
	if targetUser == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	toGroup := api.Controller.UserGroups.Get(request.ToGroupId)
	if toGroup == nil {
		api.exitWithError(w, http.StatusNotFound, "Target group not found")
		return
	}

	// Check max users limit for the target group
	if toGroup.MaxUsers > 0 {
		currentUserCount := api.Controller.UserGroups.GetUserCount(toGroup.Id, api.Controller.Users)
		if currentUserCount >= toGroup.MaxUsers {
			api.exitWithError(w, http.StatusForbidden, fmt.Sprintf("Target group has reached maximum user limit of %d", toGroup.MaxUsers))
			return
		}
	}

	// Transfer user (system admin can transfer directly, no approval needed)
	// Remove group admin status if user was a group admin (security: admin status should not persist when moved to another group)
	if targetUser.IsGroupAdmin {
		targetUser.IsGroupAdmin = false
	}
	targetUser.SetGroupIds([]uint64{toGroup.Id})
	// Clear user's individual delay settings - they will use the group's delay settings
	api.clearUserDelayValues(targetUser)
	// Sync user's connection limit with the group's connection limit
	api.syncUserConnectionLimit(targetUser)
	api.Controller.Users.Update(targetUser)
	api.Controller.Users.Write(api.Controller.Database)

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "User transferred successfully",
	})
}

// Group Admin - Request User Transfer
func (api *Api) GroupAdminRequestTransferHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	user, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	var request struct {
		UserId    uint64 `json:"userId"`
		ToGroupId uint64 `json:"toGroupId"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	targetUser := api.Controller.Users.GetUserById(request.UserId)
	if targetUser == nil {
		api.exitWithError(w, http.StatusNotFound, "User not found")
		return
	}

	if targetUser.UserGroupId != group.Id {
		api.exitWithError(w, http.StatusForbidden, "User is not in your group")
		return
	}

	toGroup := api.Controller.UserGroups.Get(request.ToGroupId)
	if toGroup == nil {
		api.exitWithError(w, http.StatusNotFound, "Target group not found")
		return
	}

	// Check if it's a public registration group - auto-approve
	if toGroup.IsPublicRegistration {
		// Get the old group for billing transition and notifications
		oldGroup := api.Controller.UserGroups.Get(targetUser.UserGroupId)

		// Handle billing transitions (cancel/create subscriptions as needed)
		if err := api.handleUserGroupBillingTransition(targetUser, oldGroup, toGroup); err != nil {
			log.Printf("Warning: Failed to handle billing transition for user %s: %v", targetUser.Email, err)
			// Continue with transfer anyway
		}

		// Update user group
		oldGroupId := targetUser.UserGroupId
		targetUser.SetGroupIds([]uint64{toGroup.Id})
		// Remove group admin status if user was a group admin in the old group
		if targetUser.IsGroupAdmin && oldGroupId > 0 {
			targetUser.IsGroupAdmin = false
		}
		// Clear user's individual delay settings - they will use the group's delay settings
		api.clearUserDelayValues(targetUser)
		// Sync user's connection limit with the group's connection limit
		api.syncUserConnectionLimit(targetUser)
		api.Controller.Users.Update(targetUser)
		api.Controller.Users.Write(api.Controller.Database)

		// Sync config to file if enabled
		api.Controller.SyncConfigToFile()

		// Send email notifications asynchronously
		go func() {
			// Email the user about the group change
			if api.Controller.Options.EmailServiceEnabled {
				api.Controller.EmailService.SendUserGroupChangeEmail(targetUser, toGroup, oldGroup)
			}

			// Email original group admin(s) if they exist
			if oldGroupId > 0 {
				api.sendGroupAdminNotification(oldGroupId, targetUser, toGroup)
			}
		}()

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "User transferred to public registration group",
		})
		return
	}

	// Check if target group has any group admins - if not, auto-approve
	allUsers := api.Controller.Users.GetAllUsers()
	hasGroupAdmin := false
	for _, u := range allUsers {
		if u.UserGroupId == toGroup.Id && u.IsGroupAdmin {
			hasGroupAdmin = true
			break
		}
	}

	// If no group admin exists, auto-approve the transfer
	if !hasGroupAdmin {
		// Check max users limit for the target group
		if toGroup.MaxUsers > 0 {
			currentUserCount := api.Controller.UserGroups.GetUserCount(toGroup.Id, api.Controller.Users)
			if currentUserCount >= toGroup.MaxUsers {
				api.exitWithError(w, http.StatusForbidden, fmt.Sprintf("Target group has reached maximum user limit of %d", toGroup.MaxUsers))
				return
			}
		}

		// Get the old group for billing transition and notifications
		oldGroup := api.Controller.UserGroups.Get(targetUser.UserGroupId)

		// Handle billing transitions (cancel/create subscriptions as needed)
		if err := api.handleUserGroupBillingTransition(targetUser, oldGroup, toGroup); err != nil {
			log.Printf("Warning: Failed to handle billing transition for user %s: %v", targetUser.Email, err)
			// Continue with transfer anyway
		}

		// Update user group
		oldGroupId := targetUser.UserGroupId
		targetUser.SetGroupIds([]uint64{toGroup.Id})
		// Remove group admin status if user was a group admin in the old group
		if targetUser.IsGroupAdmin && oldGroupId > 0 {
			targetUser.IsGroupAdmin = false
		}
		// Clear user's individual delay settings - they will use the group's delay settings
		api.clearUserDelayValues(targetUser)
		// Sync user's connection limit with the group's connection limit
		api.syncUserConnectionLimit(targetUser)
		api.Controller.Users.Update(targetUser)
		api.Controller.Users.Write(api.Controller.Database)

		// Sync config to file if enabled
		api.Controller.SyncConfigToFile()

		// Send email notifications asynchronously
		go func() {
			// Email the user about the group change
			if api.Controller.Options.EmailServiceEnabled {
				api.Controller.EmailService.SendUserGroupChangeEmail(targetUser, toGroup, oldGroup)
			}

			// Email original group admin(s) if they exist
			if oldGroupId > 0 {
				api.sendGroupAdminNotification(oldGroupId, targetUser, toGroup)
			}
		}()

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "User transferred (auto-approved - no group admin in target group)",
		})
		return
	}

	// Create transfer request (requires approval from group admin)
	transferReq := &TransferRequest{
		UserId:      request.UserId,
		FromGroupId: group.Id,
		ToGroupId:   request.ToGroupId,
		RequestedBy: user.Id,
		Status:      "pending",
		RequestedAt: time.Now().Unix(),
	}

	if err := api.Controller.TransferRequests.Add(transferReq, api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to create transfer request")
		return
	}

	// Send email notifications to target group admins
	go func() {
		if api.Controller.Options.EmailServiceEnabled {
			api.sendTransferRequestNotification(transferReq, targetUser, group, toGroup)
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message":   "Transfer request created",
		"requestId": transferReq.Id,
	})
}

// Group Admin - Approve/Reject Transfer Request
func (api *Api) GroupAdminApproveTransferHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	user, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	var request struct {
		RequestId uint64 `json:"requestId"`
		Approve   bool   `json:"approve"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	transferReq := api.Controller.TransferRequests.Get(request.RequestId)
	if transferReq == nil {
		api.exitWithError(w, http.StatusNotFound, "Transfer request not found")
		return
	}

	// Only approve if request is to this group
	if transferReq.ToGroupId != group.Id {
		api.exitWithError(w, http.StatusForbidden, "Transfer request is not for your group")
		return
	}

	if transferReq.Status != "pending" {
		api.exitWithError(w, http.StatusBadRequest, "Transfer request is not pending")
		return
	}

	if request.Approve {
		// Approve transfer
		targetUser := api.Controller.Users.GetUserById(transferReq.UserId)
		if targetUser == nil {
			api.exitWithError(w, http.StatusNotFound, "User not found")
			return
		}

		// Get the old group for billing transition handling
		oldGroup := api.Controller.UserGroups.Get(transferReq.FromGroupId)

		// Handle billing transitions (cancel/create subscriptions as needed)
		if err := api.handleUserGroupBillingTransition(targetUser, oldGroup, group); err != nil {
			log.Printf("Warning: Failed to handle billing transition for user %s: %v", targetUser.Email, err)
			// Continue with transfer anyway
		}

		// Update user group
		oldGroupId := targetUser.UserGroupId
		targetUser.SetGroupIds([]uint64{group.Id})
		// Remove group admin status if user was a group admin in the old group
		if targetUser.IsGroupAdmin && oldGroupId > 0 {
			targetUser.IsGroupAdmin = false
		}
		// Clear user's individual delay settings - they will use the group's delay settings
		api.clearUserDelayValues(targetUser)
		// Sync user's connection limit with the group's connection limit
		api.syncUserConnectionLimit(targetUser)
		api.Controller.Users.Update(targetUser)
		api.Controller.Users.Write(api.Controller.Database)

		// Sync config to file if enabled
		api.Controller.SyncConfigToFile()

		// Send email notifications asynchronously
		go func() {
			// Email the user about the group change
			if api.Controller.Options.EmailServiceEnabled {
				api.Controller.EmailService.SendUserGroupChangeEmail(targetUser, group, oldGroup)
			}

			// Email original group admin(s) if they exist
			if oldGroupId > 0 {
				api.sendGroupAdminNotification(oldGroupId, targetUser, group)
			}
		}()

		transferReq.Status = "approved"
		transferReq.ApprovedBy = user.Id
		transferReq.ApprovedAt = time.Now().Unix()
	} else {
		transferReq.Status = "rejected"
		transferReq.ApprovedBy = user.Id
		transferReq.ApprovedAt = time.Now().Unix()
	}

	if err := api.Controller.TransferRequests.Update(transferReq, api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Failed to update transfer request")
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Transfer request updated",
	})
}

// Group Admin - Approve Transfer Request via Email Link (no login required)
func (api *Api) GroupAdminApproveTransferLinkHandler(w http.ResponseWriter, r *http.Request) {
	// Handle root path requests (for old email links or URL normalization issues)
	if r.URL.Path == "/" {
		requestId := r.URL.Query().Get("requestId")
		token := r.URL.Query().Get("token")
		if requestId != "" && token != "" {
			newURL := fmt.Sprintf("/approve-transfer?requestId=%s&token=%s", requestId, token)
			http.Redirect(w, r, newURL, http.StatusTemporaryRedirect)
			return
		}
	}

	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	requestIdStr := r.URL.Query().Get("requestId")
	token := r.URL.Query().Get("token")

	if requestIdStr == "" || token == "" {
		api.sendTransferApprovalPage(w, false, "Missing request ID or token")
		return
	}

	requestId, err := strconv.ParseUint(requestIdStr, 10, 64)
	if err != nil {
		api.sendTransferApprovalPage(w, false, "Invalid request ID")
		return
	}

	// Get transfer request from database
	transferReq := api.Controller.TransferRequests.Get(requestId)
	if transferReq == nil {
		api.sendTransferApprovalPage(w, false, "Transfer request not found")
		return
	}

	if transferReq.Status != "pending" {
		api.sendTransferApprovalPage(w, false, fmt.Sprintf("Transfer request is already %s", transferReq.Status))
		return
	}

	// Validate token from database
	if transferReq.ApprovalToken == "" {
		api.sendTransferApprovalPage(w, false, "No approval token found for this transfer request")
		return
	}

	if transferReq.ApprovalTokenUsed {
		api.sendTransferApprovalPage(w, false, "Approval token has already been used")
		return
	}

	if transferReq.ApprovalTokenExpiresAt > 0 && transferReq.ApprovalTokenExpiresAt < time.Now().Unix() {
		api.sendTransferApprovalPage(w, false, "Approval token has expired")
		return
	}

	// Verify token matches
	if transferReq.ApprovalToken != token {
		api.sendTransferApprovalPage(w, false, "Invalid approval token")
		return
	}

	// Get the target group
	toGroup := api.Controller.UserGroups.Get(transferReq.ToGroupId)
	if toGroup == nil {
		api.sendTransferApprovalPage(w, false, "Target group not found")
		return
	}

	// Check max users limit for the target group
	if toGroup.MaxUsers > 0 {
		currentUserCount := api.Controller.UserGroups.GetUserCount(toGroup.Id, api.Controller.Users)
		if currentUserCount >= toGroup.MaxUsers {
			api.sendTransferApprovalPage(w, false, fmt.Sprintf("Target group has reached maximum user limit of %d", toGroup.MaxUsers))
			return
		}
	}

	// Get the user to transfer
	targetUser := api.Controller.Users.GetUserById(transferReq.UserId)
	if targetUser == nil {
		api.sendTransferApprovalPage(w, false, "User not found")
		return
	}

	// Get the old group for billing transition handling
	oldGroup := api.Controller.UserGroups.Get(transferReq.FromGroupId)

	// Handle billing transitions (cancel/create subscriptions as needed)
	if err := api.handleUserGroupBillingTransition(targetUser, oldGroup, toGroup); err != nil {
		log.Printf("Warning: Failed to handle billing transition for user %s: %v", targetUser.Email, err)
		// Continue with transfer anyway
	}

	// Update user group
	oldGroupId := targetUser.UserGroupId
	targetUser.SetGroupIds([]uint64{toGroup.Id})
	// Remove group admin status if user was a group admin in the old group
	if targetUser.IsGroupAdmin && oldGroupId > 0 {
		targetUser.IsGroupAdmin = false
	}
	// Clear user's individual delay settings - they will use the group's delay settings
	api.clearUserDelayValues(targetUser)
	api.Controller.Users.Update(targetUser)
	api.Controller.Users.Write(api.Controller.Database)

	// Sync config to file if enabled
	api.Controller.SyncConfigToFile()

	// Send email notifications asynchronously
	go func() {
		// Email the user about the group change
		if api.Controller.Options.EmailServiceEnabled {
			api.Controller.EmailService.SendUserGroupChangeEmail(targetUser, toGroup, oldGroup)
		}

		// Email original group admin(s) if they exist
		if oldGroupId > 0 {
			api.sendGroupAdminNotification(oldGroupId, targetUser, toGroup)
		}
	}()

	transferReq.Status = "approved"
	transferReq.ApprovedBy = 0 // System approved via email link
	transferReq.ApprovedAt = time.Now().Unix()
	transferReq.ApprovalTokenUsed = true // Mark token as used
	api.Controller.TransferRequests.Update(transferReq, api.Controller.Database)

	api.sendTransferApprovalPage(w, true, "Transfer request approved successfully")
}

// sendTransferApprovalPage sends an HTML page indicating the result of transfer approval
func (api *Api) sendTransferApprovalPage(w http.ResponseWriter, success bool, message string) {
	branding := api.Controller.Options.Branding
	if branding == "" {
		branding = "ThinLine Radio"
	}

	statusColor := "#f44336"
	statusIcon := "❌"
	if success {
		statusColor = "#4CAF50"
		statusIcon = "✅"
	}

	html := fmt.Sprintf(`<!DOCTYPE html>
<html lang="en">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <meta http-equiv="X-UA-Compatible" content="IE=edge">
    <meta name="robots" content="noindex, nofollow">
    <meta http-equiv="Content-Security-Policy" content="default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https:; font-src 'self' data:;">
    <title>Transfer Request - %s</title>
    <style>
        * {
            margin: 0;
            padding: 0;
            box-sizing: border-box;
        }
        html, body {
            height: 100%%;
            width: 100%%;
            overflow: hidden;
        }
        body {
            font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, sans-serif;
            display: flex;
            justify-content: center;
            align-items: center;
            min-height: 100vh;
            margin: 0;
            background-color: #f5f5f5;
        }
        .container {
            background: white;
            border-radius: 12px;
            padding: 40px;
            box-shadow: 0 4px 12px rgba(0,0,0,0.1);
            text-align: center;
            max-width: 500px;
            margin: 20px;
        }
        .icon {
            font-size: 64px;
            margin-bottom: 20px;
            line-height: 1;
        }
        h1 {
            color: %s;
            margin: 0 0 20px 0;
            font-size: 24px;
            font-weight: 600;
        }
        p {
            color: #555;
            font-size: 16px;
            margin: 10px 0;
            line-height: 1.5;
        }
    </style>
    <script>
        (function() {
            // Immediately unregister service workers to prevent Angular app from loading
            if ('serviceWorker' in navigator) {
                navigator.serviceWorker.getRegistrations().then(function(registrations) {
                    for(let i = 0; i < registrations.length; i++) {
                        registrations[i].unregister();
                    }
                });
            }
            // Prevent any further script loading
            window.stop = function() {};
        })();
    </script>
</head>
<body>
    <div class="container">
        <div class="icon">%s</div>
        <h1>%s</h1>
        <p>%s</p>
        <p style="margin-top: 20px; font-size: 14px; color: #999;">You can close this window.</p>
    </div>
</body>
</html>`, branding, statusColor, statusIcon, message, message)

	// Set headers to prevent Angular app from loading and ensure standalone page
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate, private")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Service-Worker-Allowed", "/")
	// Write response immediately to prevent any middleware from interfering
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte(html)); err != nil {
		log.Printf("Error writing approval page response: %v", err)
	}
}

// Group Admin - Get Available Groups for Transfer
func (api *Api) GroupAdminAvailableGroupsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	_, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	// Get all groups except the current group
	allGroups := api.Controller.UserGroups.GetAll()
	availableGroups := []map[string]interface{}{}
	for _, g := range allGroups {
		if g.Id != group.Id {
			availableGroups = append(availableGroups, map[string]interface{}{
				"id":   g.Id,
				"name": g.Name,
			})
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"groups": availableGroups,
	})
}

// Group Admin - Get Transfer Requests
func (api *Api) GroupAdminTransferRequestsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	_, group, err := api.getGroupAdminUser(r)
	if err != nil {
		api.exitWithError(w, http.StatusUnauthorized, err.Error())
		return
	}

	requests := api.Controller.TransferRequests.GetByGroup(group.Id)
	requestList := []map[string]interface{}{}
	for _, req := range requests {
		requestUser := api.Controller.Users.GetUserById(req.UserId)
		fromGroup := api.Controller.UserGroups.Get(req.FromGroupId)
		toGroup := api.Controller.UserGroups.Get(req.ToGroupId)

		requestList = append(requestList, map[string]interface{}{
			"id":     req.Id,
			"userId": req.UserId,
			"userEmail": func() string {
				if requestUser != nil {
					return requestUser.Email
				}
				return ""
			}(),
			"fromGroupId": req.FromGroupId,
			"fromGroupName": func() string {
				if fromGroup != nil {
					return fromGroup.Name
				}
				return ""
			}(),
			"toGroupId": req.ToGroupId,
			"toGroupName": func() string {
				if toGroup != nil {
					return toGroup.Name
				}
				return ""
			}(),
			"status":      req.Status,
			"requestedAt": req.RequestedAt,
		})
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"requests": requestList,
	})
}

// User device token registration handler
func (api *Api) RelayServerAuthKeyHandler(w http.ResponseWriter, r *http.Request) {
	// Return the authorization key for relay server API requests
	// This is computed from a hash, not stored in plain text
	key := getRelayServerAuthKey()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"authKey": key,
	})
}

func (api *Api) UserDeviceTokenHandler(w http.ResponseWriter, r *http.Request) {
	client := api.getClient(r)
	if client == nil || client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	switch r.Method {
	case http.MethodPost:
		// Register or update device token
		var request struct {
			Token     string `json:"token"`      // Legacy field, ignored for new registrations
			FCMToken  string `json:"fcm_token"`  // Firebase Cloud Messaging token
			VoIPToken string `json:"voip_token"` // iOS PushKit VoIP token (prefixed "voip:…" stored as FCMToken for VoIP records)
			PushType  string `json:"push_type"`  // "fcm" or "voip"
			Platform  string `json:"platform"`   // "ios" or "android"
			Sound     string `json:"sound"`      // Notification sound preference
		}

		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
			return
		}

		// Accept either FCM token or VoIP token.
		if request.FCMToken == "" && request.VoIPToken == "" {
			api.exitWithError(w, http.StatusBadRequest, "fcm_token is required")
			return
		}
		request.PushType = "fcm"

		if request.Platform != "ios" && request.Platform != "android" {
			request.Platform = "android"
		}
		if request.Sound == "" {
			request.Sound = "startup.wav"
		}

		// Clean up any remaining legacy tokens for this user now that they've registered via FCM.
		if err := api.Controller.DeviceTokens.RemoveAllLegacyTokensForUser(client.User.Id, api.Controller.Database, api.Controller.Clients); err != nil {
			log.Printf("Error removing legacy tokens for user %d: %v", client.User.Id, err)
		}

		lookupToken := request.FCMToken

		// Check if device token already exists for this user
		existingToken := api.Controller.DeviceTokens.FindByUserAndToken(client.User.Id, lookupToken)
		if existingToken != nil {
			// Update existing token
			existingToken.Platform = request.Platform
			existingToken.Sound = request.Sound
			existingToken.FCMToken = request.FCMToken
			existingToken.PushType = request.PushType
			if err := api.Controller.DeviceTokens.Update(existingToken, api.Controller.Database); err != nil {
				api.exitWithError(w, http.StatusInternalServerError, "Failed to update device token")
				return
			}
		} else {
			// Create new device token
			deviceToken := &DeviceToken{
				UserId:    client.User.Id,
				Token:     lookupToken,
				FCMToken:  request.FCMToken,
				PushType:  request.PushType,
				Platform:  request.Platform,
				Sound:     request.Sound,
				CreatedAt: time.Now().Unix(),
				LastUsed:  time.Now().Unix(),
			}

			if err := api.Controller.DeviceTokens.Add(deviceToken, api.Controller.Database); err != nil {
				api.exitWithError(w, http.StatusInternalServerError, "Failed to register device token")
				return
			}
		}

		// Register VoIP token as a separate device token record if provided.
		// The token is stored as FCMToken with value "voip:{rawToken}" so it flows
		// naturally through the push notification batch to the relay server, which
		// then routes it to APNs based on the "voip:" prefix.
		if request.VoIPToken != "" {
			var voipRaw string
			if len(request.VoIPToken) > 5 && request.VoIPToken[:5] == "voip:" {
				voipRaw = request.VoIPToken
			} else {
				voipRaw = "voip:" + request.VoIPToken
			}

			existingVoIP := api.Controller.DeviceTokens.FindByUserAndToken(client.User.Id, voipRaw)
			if existingVoIP != nil {
				existingVoIP.Platform = "ios"
				existingVoIP.PushType = "voip"
				existingVoIP.FCMToken = voipRaw
				api.Controller.DeviceTokens.Update(existingVoIP, api.Controller.Database) //nolint:errcheck
			} else {
				voipDeviceToken := &DeviceToken{
					UserId:    client.User.Id,
					Token:     voipRaw,
					FCMToken:  voipRaw,
					PushType:  "voip",
					Platform:  "ios",
					Sound:     request.Sound,
					CreatedAt: time.Now().Unix(),
					LastUsed:  time.Now().Unix(),
				}
				api.Controller.DeviceTokens.Add(voipDeviceToken, api.Controller.Database) //nolint:errcheck
			}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Device token registered successfully",
		})

	case http.MethodDelete:
		// Unregister device token
		var request struct {
			Token string `json:"token"`
		}

		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
			return
		}

		deviceToken := api.Controller.DeviceTokens.FindByUserAndToken(client.User.Id, request.Token)
		if deviceToken == nil {
			api.exitWithError(w, http.StatusNotFound, "Device token not found")
			return
		}

		if err := api.Controller.DeviceTokens.Delete(deviceToken.Id, api.Controller.Database, api.Controller.Clients); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "Failed to delete device token")
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"message": "Device token unregistered successfully",
		})

	default:
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}

// UserTransferToPublicHandler allows users to transfer themselves to the public registration group
func (api *Api) UserTransferToPublicHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	// Authenticate user via PIN
	var request struct {
		Pin string `json:"pin"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Pin == "" {
		api.exitWithError(w, http.StatusBadRequest, "PIN is required")
		return
	}

	// Find user by PIN
	user := api.Controller.Users.GetUserByPin(request.Pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}

	// Find public registration group
	publicGroup := api.Controller.UserGroups.GetPublicRegistrationGroup()
	if publicGroup == nil {
		api.exitWithError(w, http.StatusNotFound, "Public registration group not found")
		return
	}

	// Check if user is already in the public registration group
	if user.UserGroupId == publicGroup.Id {
		api.exitWithError(w, http.StatusBadRequest, "User is already in the public registration group")
		return
	}

	// Get the old group for billing transition and notifications
	oldGroup := api.Controller.UserGroups.Get(user.UserGroupId)

	// Log the transfer details for debugging
	log.Printf("Transfer to public group: user=%s, oldGroupId=%d, newGroupId=%d, oldBillingEnabled=%v, newBillingEnabled=%v, oldBillingMode=%s, newBillingMode=%s",
		user.Email, user.UserGroupId, publicGroup.Id,
		oldGroup != nil && oldGroup.BillingEnabled, publicGroup.BillingEnabled,
		func() string {
			if oldGroup != nil {
				return oldGroup.BillingMode
			} else {
				return "none"
			}
		}(),
		publicGroup.BillingMode)

	// Handle billing transitions (cancel/create subscriptions as needed)
	if err := api.handleUserGroupBillingTransition(user, oldGroup, publicGroup); err != nil {
		log.Printf("ERROR: Failed to handle billing transition for user %s: %v", user.Email, err)
		// Continue with transfer anyway, but log the error
	} else {
		log.Printf("Successfully handled billing transition for user %s, customer ID: %s", user.Email, user.StripeCustomerId)
	}

	// Update user group
	oldGroupId := user.UserGroupId
	user.SetGroupIds([]uint64{publicGroup.Id})
	// Remove group admin status if user was a group admin in the old group
	if user.IsGroupAdmin && oldGroupId > 0 {
		user.IsGroupAdmin = false
	}
	// Clear user's individual delay settings - they will use the group's delay settings
	api.clearUserDelayValues(user)
	api.Controller.Users.Update(user)
	api.Controller.Users.Write(api.Controller.Database)

	// Send email notifications asynchronously
	go func() {
		// Email the user about the group change
		if api.Controller.Options.EmailServiceEnabled {
			api.Controller.EmailService.SendUserGroupChangeEmail(user, publicGroup, oldGroup)
		}

		// Email original group admin(s) if they exist
		if oldGroupId > 0 {
			api.sendGroupAdminNotification(oldGroupId, user, publicGroup)
		}
	}()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"message": "Successfully transferred to public registration group",
		"groupId": publicGroup.Id,
	})
}

// UserContinueFreeHandler moves a user whose access has expired onto the free
// sign-up plan, so they can keep listening without paying.
func (api *Api) UserContinueFreeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Pin string `json:"pin"`
		// ConfirmCancelPaidPlan is set once the listener has been told their
		// paid plan will be canceled and chose the free plan anyway.
		ConfirmCancelPaidPlan bool `json:"confirmCancelPaidPlan"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Pin == "" {
		api.exitWithError(w, http.StatusBadRequest, "PIN is required")
		return
	}

	user := api.Controller.Users.GetUserByPin(request.Pin)
	if user == nil {
		api.exitWithError(w, http.StatusUnauthorized, "Invalid PIN")
		return
	}
	if !user.PinExpired() {
		api.exitWithError(w, http.StatusBadRequest, "Your access hasn't expired")
		return
	}

	freeGroup := api.Controller.UserGroups.GetFreePlanGroup()
	if freeGroup == nil {
		api.exitWithError(w, http.StatusNotFound, "This server has no free plan")
		return
	}

	oldGroup := api.Controller.UserGroups.Get(user.UserGroupId)
	leavingPaidGroup := oldGroup != nil && oldGroup.Id != freeGroup.Id && oldGroup.BillingEnabled

	// Moving to the free plan cancels the paid subscription on the spot. A
	// subscription that is only behind on a payment can still be saved by
	// updating the card, so say so and ask before canceling it.
	if leavingPaidGroup && !request.ConfirmCancelPaidPlan {
		if status := api.paidPlanStatusForContinueFree(user, oldGroup); status != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(continueFreeConflict(status, oldGroup.Name, freeGroup.Name))
			return
		}
	}

	hadSubscription := user.StripeSubscriptionId != ""
	if oldGroup == nil || oldGroup.Id != freeGroup.Id {
		if err := api.handleUserGroupBillingTransition(user, oldGroup, freeGroup); err != nil {
			log.Printf("continue free: billing transition for user %s: %v", user.Email, err)
		}
		user.IsGroupAdmin = false
	}
	user.SetGroupIds([]uint64{freeGroup.Id})
	user.PinExpiresAt = 0
	api.Controller.Users.Update(user)
	if err := api.Controller.Users.Write(api.Controller.Database); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, "Could not save your plan")
		return
	}
	log.Printf("continue free: user %s moved from %q to free plan %q", user.Email, groupNameOrNone(oldGroup), freeGroup.Name)

	// Every other group move emails the listener; this one used to happen
	// without a word, even when it canceled a paid plan.
	if leavingPaidGroup && api.Controller.Options.EmailServiceEnabled && api.Controller.EmailService != nil {
		canceled := hadSubscription && user.StripeSubscriptionId == ""
		go func(u *User, from, to *UserGroup) {
			if err := api.Controller.EmailService.SendSwitchedToFreePlanEmail(u, from, to, canceled); err != nil {
				log.Printf("continue free: email to %s: %v", u.Email, err)
			}
		}(user, oldGroup, freeGroup)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"groupId": freeGroup.Id, "name": freeGroup.Name})
}

// PublicRegistrationInfoHandler returns public registration group information including pricing
func (api *Api) PublicRegistrationInfoHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	publicGroups := api.Controller.UserGroups.GetPublicRegistrationGroups()
	if len(publicGroups) == 0 {
		api.exitWithError(w, http.StatusNotFound, "Public registration group not found")
		return
	}

	// Build a tier per public group with pricing + an access summary.
	bundleEnv := api.newBundleEnv()
	tiers := make([]map[string]interface{}, 0, len(publicGroups))
	for _, g := range publicGroups {
		channels := api.groupAvailableChannels(g)
		talkgroupCount := 0
		for _, sys := range channels {
			if tgs, ok := sys["talkgroups"].([]map[string]interface{}); ok {
				talkgroupCount += len(tgs)
			}
		}
		tiers = append(tiers, map[string]interface{}{
			"groupId":        g.Id,
			"name":           g.Name,
			"description":    g.Description,
			"billingEnabled": g.BillingEnabled,
			"billingMode":    g.BillingMode,
			"selfBillable":   g.IsSelfBillable(),
			"pricingOptions": api.bundleTierOptions(bundleEnv, g.Id, nil, g.GetVisiblePricingOptions()),
			"systemCount":    len(channels),
			"talkgroupCount": talkgroupCount,
		})
	}

	// Legacy top-level fields (first tier) for clients that predate multi-tier.
	first := publicGroups[0]
	response := map[string]interface{}{
		"name":           first.Name,
		"description":    first.Description,
		"billingEnabled": first.BillingEnabled,
		"pricingOptions": api.bundleTierOptions(bundleEnv, first.Id, nil, first.GetVisiblePricingOptions()),
		"tiers":          tiers,
		"bundles":        []map[string]interface{}{},
	}
	// Bundles can be bought at signup when checkout can sell them.
	if api.Controller.Options.StripePaywallEnabled && api.Controller.Options.StripeSecretKey != "" && api.Controller.Options.StripePublishableKey != "" {
		response["bundles"] = api.bundleAccountInfo(nil, nil)
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// groupAvailableChannels returns the systems (each with its accessible
// talkgroups) that the given group grants, sorted for display.
func (api *Api) groupAvailableChannels(group *UserGroup) []map[string]interface{} {
	availableSystems := []map[string]interface{}{}
	if group == nil {
		return availableSystems
	}
	for _, system := range api.Controller.Systems.List {
		if !group.HasSystemAccess(uint64(system.SystemRef)) {
			continue
		}
		talkgroups := []map[string]interface{}{}
		for _, tg := range system.Talkgroups.List {
			if tg.Hidden {
				continue
			}
			if !group.HasTalkgroupAccess(uint64(system.SystemRef), tg.TalkgroupRef) {
				continue
			}
			tagLabel := ""
			if tg.TagId > 0 {
				if tag, ok := api.Controller.Tags.GetTagById(tg.TagId); ok {
					tagLabel = tag.Label
				}
			}
			talkgroups = append(talkgroups, map[string]interface{}{
				"id":          tg.TalkgroupRef,
				"label":       tg.Label,
				"name":        tg.Name,
				"description": tg.Name,
				"tag":         tagLabel,
			})
		}
		if len(talkgroups) > 0 {
			availableSystems = append(availableSystems, map[string]interface{}{
				"id":         system.SystemRef,
				"label":      system.Label,
				"talkgroups": talkgroups,
			})
		}
	}
	for _, sys := range availableSystems {
		if talkgroups, ok := sys["talkgroups"].([]map[string]interface{}); ok {
			sort.Slice(talkgroups, func(i, j int) bool {
				tagI := talkgroups[i]["tag"].(string)
				tagJ := talkgroups[j]["tag"].(string)
				if tagI != tagJ {
					return tagI < tagJ
				}
				return talkgroups[i]["label"].(string) < talkgroups[j]["label"].(string)
			})
		}
	}
	sort.Slice(availableSystems, func(i, j int) bool {
		return availableSystems[i]["label"].(string) < availableSystems[j]["label"].(string)
	})
	return availableSystems
}

// PublicRegistrationChannelsHandler returns available systems/channels for a
// public registration tier. Pass ?groupId= to target a specific tier; without
// it, the first public group is summarized (back-compat).
func (api *Api) PublicRegistrationChannelsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var group *UserGroup
	if v := strings.TrimSpace(r.URL.Query().Get("groupId")); v != "" {
		if id, err := strconv.ParseUint(v, 10, 64); err == nil {
			if g := api.Controller.UserGroups.Get(id); g != nil && (g.IsPublicRegistration || api.newBundleEnv().signupSelectable(g)) {
				group = g
			}
		}
	}
	if group == nil {
		group = api.Controller.UserGroups.GetPublicRegistrationGroup()
	}
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Public registration group not found")
		return
	}

	response := map[string]interface{}{
		"groupId": group.Id,
		"systems": api.groupAvailableChannels(group),
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// RegistrationSettingsHandler returns registration settings (public/invite-only mode)
func (api *Api) RegistrationSettingsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	cmEnabled := api.Controller.Options.CentralManagementEnabled &&
		strings.TrimSpace(api.Controller.Options.CentralManagementURL) != ""
	response := map[string]interface{}{
		"publicRegistrationEnabled":  api.Controller.Options.PublicRegistrationEnabled,
		"emailVerificationRequired":  api.Controller.Options.EmailVerificationRequired,
		"centralManagementEnabled":   cmEnabled,
		"centralManagementPortalUrl": "",
	}
	if cmEnabled {
		response["centralManagementPortalUrl"] = strings.TrimRight(strings.TrimSpace(api.Controller.Options.CentralManagementURL), "/")
		response["centralManagementServerName"] = strings.TrimSpace(api.Controller.Options.CentralManagementServerName)
		if branding := strings.TrimSpace(api.Controller.Options.Branding); branding != "" {
			response["scannerName"] = branding
		} else if name, ok := response["centralManagementServerName"].(string); ok && name != "" {
			response["scannerName"] = name
		}
		// CM-managed scanners always allow AlertPage signup on the auth screen.
		response["publicRegistrationEnabled"] = true
		response["emailVerificationRequired"] = false
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// ValidateAccessCodeHandler validates a registration or invitation code before showing the form
func (api *Api) ValidateAccessCodeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	var request struct {
		Code string `json:"code"`
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	if request.Code == "" {
		api.exitWithError(w, http.StatusBadRequest, "Code is required")
		return
	}

	// First try as invitation code
	var invitation struct {
		Id          int64
		Email       string
		UserGroupId uint64
		Status      string
		ExpiresAt   int64
		UsedAt      sql.NullInt64
	}

	err := api.Controller.Database.Sql.QueryRow(
		`SELECT "userInvitationId", "email", "userGroupId", "status", "expiresAt", "usedAt" 
		 FROM "userInvitations" WHERE "code" = $1`,
		request.Code,
	).Scan(&invitation.Id, &invitation.Email, &invitation.UserGroupId, &invitation.Status, &invitation.ExpiresAt, &invitation.UsedAt)

	if err == nil {
		// Check if invitation is valid
		if invitation.Status != "pending" {
			log.Printf("ValidateAccessCode - Invitation status check failed - code: %s, email: %s, status: %s (expected: pending)", request.Code, invitation.Email, invitation.Status)
			api.exitWithError(w, http.StatusBadRequest, "Invitation has been revoked or is inactive")
			return
		}

		if invitation.UsedAt.Valid && invitation.UsedAt.Int64 > 0 {
			log.Printf("ValidateAccessCode - Invitation already used - code: %s, email: %s, status: %s, usedAt: %d, UsedAt.Valid: %v", request.Code, invitation.Email, invitation.Status, invitation.UsedAt.Int64, invitation.UsedAt.Valid)
			api.exitWithError(w, http.StatusBadRequest, "Invitation code has already been used")
			return
		}

		if invitation.ExpiresAt > 0 && time.Now().Unix() > invitation.ExpiresAt {
			api.exitWithError(w, http.StatusBadRequest, "Invitation code has expired")
			return
		}

		group := api.Controller.UserGroups.Get(invitation.UserGroupId)
		if group != nil {
			response := map[string]interface{}{
				"valid": true,
				"type":  "invitation",
				"groupInfo": map[string]interface{}{
					"name":        group.Name,
					"description": group.Description,
				},
			}
			if invitation.Email != "" {
				response["email"] = invitation.Email
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
			return
		}
	}

	// Try as registration code
	regCode, err := api.Controller.RegistrationCodes.Validate(request.Code)
	if err == nil && regCode != nil {
		group := api.Controller.UserGroups.Get(regCode.UserGroupId)
		if group != nil {
			response := map[string]interface{}{
				"valid": true,
				"type":  "registration",
				"groupInfo": map[string]interface{}{
					"name":        group.Name,
					"description": group.Description,
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(response)
			return
		}
	}

	// Code not found or invalid
	api.exitWithError(w, http.StatusBadRequest, "Invalid or expired code")
}

// isSystemAlertVisibleToUser returns whether an alert should appear in GET /api/system-alerts for the user.
func isSystemAlertVisibleToUser(alertType string, systemAdmin bool) bool {
	if systemAdmin {
		return true
	}
	switch alertType {
	case "manual", dispatchAlertType, "no_audio", "no_audio_received", "api_key_no_audio", "tone_detection_issue",
		"sdrtrunk_control_lost", "sdrtrunk_tuner_error", "sdrtrunk_uploader_error", "sdrtrunk_offline", "sdrtrunk_sample_overflow":
		return true
	default:
		return false
	}
}

// SystemAlertsHandler handles GET/POST for system alerts
func (api *Api) SystemAlertsHandler(w http.ResponseWriter, r *http.Request) {
	client := api.getClient(r)
	if client == nil || client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	switch r.Method {
	case http.MethodGet:
		// Get system alerts - all authenticated users can view
		limitStr := r.URL.Query().Get("limit")
		includeDismissed := r.URL.Query().Get("includeDismissed") == "true"

		limit := 50
		if limitStr != "" {
			if parsedLimit, err := strconv.Atoi(limitStr); err == nil {
				limit = parsedLimit
			}
		}

		// Listeners only see some alerts, so read a wider window before filtering
		// or their own alerts get crowded out by everyone else's.
		fetch := limit
		if !client.User.SystemAdmin {
			fetch = 500
		}
		alerts, err := api.Controller.GetSystemAlerts(fetch, includeDismissed)
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to get system alerts: %v", err))
			return
		}

		// Filter by alert type and user/group system/talkgroup access.
		filteredAlerts := []*SystemAlert{}
		for _, alert := range alerts {
			if len(filteredAlerts) >= limit && limit > 0 {
				break
			}
			if api.Controller.userHasSystemAlertAccess(client.User, alert) {
				if alert.AlertType == dispatchAlertType && !client.User.SystemAdmin {
					alert = listenerDispatchAlert(alert)
				}
				filteredAlerts = append(filteredAlerts, alert)
			}
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"alerts":              filteredAlerts,
			"isSystemAdmin":       client.User.SystemAdmin,
			"canViewSystemAlerts": api.Controller.userCanViewSystemAlerts(client.User),
		})

	case http.MethodPost:
		// Only system admins can create alerts
		if !client.User.SystemAdmin {
			api.exitWithError(w, http.StatusForbidden, "system admin access required")
			return
		}
		// Create a manual system alert
		var request struct {
			Title    string                 `json:"title"`
			Message  string                 `json:"message"`
			Severity string                 `json:"severity"` // "info", "warning", "error", "critical"
			Data     map[string]interface{} `json:"data"`
		}

		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			api.exitWithError(w, http.StatusBadRequest, "invalid request body")
			return
		}

		if request.Title == "" || request.Message == "" {
			api.exitWithError(w, http.StatusBadRequest, "title and message are required")
			return
		}

		// Default severity to info if not specified or invalid
		if request.Severity == "" {
			request.Severity = "info"
		}
		validSeverities := map[string]bool{"info": true, "warning": true, "error": true, "critical": true}
		if !validSeverities[request.Severity] {
			request.Severity = "info"
		}

		// Create system alert data
		var data *SystemAlertData
		if request.Data != nil {
			data = &SystemAlertData{}
			// Try to parse the data map into SystemAlertData
			if callId, ok := request.Data["callId"].(float64); ok {
				data.CallId = uint64(callId)
			}
			if systemId, ok := request.Data["systemId"].(float64); ok {
				data.SystemId = uint64(systemId)
			}
			if talkgroupId, ok := request.Data["talkgroupId"].(float64); ok {
				data.TalkgroupId = uint64(talkgroupId)
			}
			if errorMsg, ok := request.Data["error"].(string); ok {
				data.Error = errorMsg
			}
			if count, ok := request.Data["count"].(float64); ok {
				data.Count = int(count)
			}
			if service, ok := request.Data["service"].(string); ok {
				data.Service = service
			}
		}

		if err := api.Controller.CreateSystemAlert("manual", request.Severity, request.Title, request.Message, data, client.User.Id); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to create system alert: %v", err))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"message": "system alert created successfully",
		})

	default:
		api.exitWithError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// SystemAlertDismissHandler handles PUT /api/system-alerts/:id/dismiss (system admins only)
func (api *Api) SystemAlertDismissHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		api.exitWithError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	client := api.getClient(r)
	if client == nil || client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	// Check if user is a system admin
	if !client.User.SystemAdmin {
		api.exitWithError(w, http.StatusForbidden, "system admin access required")
		return
	}

	// Get alert ID from URL path
	pathParts := strings.Split(r.URL.Path, "/")
	if len(pathParts) < 4 {
		api.exitWithError(w, http.StatusBadRequest, "invalid request path")
		return
	}

	alertIdStr := pathParts[len(pathParts)-2] // Get ID before /dismiss
	alertId, err := strconv.ParseUint(alertIdStr, 10, 64)
	if err != nil {
		api.exitWithError(w, http.StatusBadRequest, "invalid alert ID")
		return
	}

	if err := api.Controller.DismissSystemAlert(alertId); err != nil {
		api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("failed to dismiss alert: %v", err))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "alert dismissed successfully",
	})
}

// AdminApplyGroupTaxRateHandler applies the group's Fixed Rate tax to all existing active subscriptions
// POST /api/admin/groups/apply-tax-rate
func (api *Api) AdminApplyGroupTaxRateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{"message": "Unauthorized"})
		return
	}

	var request struct {
		GroupId uint64 `json:"groupId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	group := api.Controller.UserGroups.Get(request.GroupId)
	if group == nil {
		api.exitWithError(w, http.StatusNotFound, "Group not found")
		return
	}

	if group.TaxMode != "fixed" {
		api.exitWithError(w, http.StatusBadRequest, "Group tax mode is not set to Fixed Rate")
		return
	}

	if group.StripeTaxRateId == "" {
		api.exitWithError(w, http.StatusBadRequest, "No Stripe Tax Rate ID configured for this group")
		return
	}

	stripeKey := api.Controller.Options.StripeSecretKey
	if stripeKey == "" {
		api.exitWithError(w, http.StatusInternalServerError, "Stripe is not configured")
		return
	}
	stripe.Key = stripeKey

	// Find all users in this group with an active Stripe subscription
	allUsers := api.Controller.Users.GetAllUsers()
	type result struct {
		Email          string `json:"email"`
		SubscriptionId string `json:"subscriptionId"`
		Status         string `json:"status"`
		Error          string `json:"error,omitempty"`
	}
	var results []result
	updated := 0
	failed := 0
	skipped := 0

	for _, user := range allUsers {
		if user.UserGroupId != group.Id {
			continue
		}
		if user.StripeSubscriptionId == "" {
			skipped++
			continue
		}
		// Only touch active or trialing subscriptions
		if user.SubscriptionStatus != "active" && user.SubscriptionStatus != "trialing" {
			skipped++
			continue
		}

		params := &stripe.SubscriptionParams{
			// Disable Stripe Automatic Tax first — Stripe does not allow manual
			// tax rates on a subscription that has automatic_tax enabled
			AutomaticTax: &stripe.SubscriptionAutomaticTaxParams{
				Enabled: stripe.Bool(false),
			},
			DefaultTaxRates: stripe.StringSlice([]string{group.StripeTaxRateId}),
		}
		_, err := subscription.Update(user.StripeSubscriptionId, params)
		if err != nil {
			log.Printf("AdminApplyGroupTaxRate: failed to update subscription %s for user %s: %v", user.StripeSubscriptionId, user.Email, err)
			results = append(results, result{
				Email:          user.Email,
				SubscriptionId: user.StripeSubscriptionId,
				Status:         "failed",
				Error:          err.Error(),
			})
			failed++
		} else {
			log.Printf("AdminApplyGroupTaxRate: applied tax rate %s to subscription %s for user %s", group.StripeTaxRateId, user.StripeSubscriptionId, user.Email)
			results = append(results, result{
				Email:          user.Email,
				SubscriptionId: user.StripeSubscriptionId,
				Status:         "updated",
			})
			updated++
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"updated": updated,
		"failed":  failed,
		"skipped": skipped,
		"results": results,
	})
}

func routeCallToSystem(call *Call, system *System) {
	talkgroupRef := call.TalkgroupId
	if talkgroupRef == 0 {
		talkgroupRef = call.Meta.TalkgroupRef
	}
	call.System = system
	call.SystemId = system.SystemRef
	call.Meta.SystemRef = system.SystemRef
	call.Talkgroup = nil
	if talkgroup, ok := system.Talkgroups.GetTalkgroupByRef(talkgroupRef); ok {
		call.Talkgroup = talkgroup
	}
}
