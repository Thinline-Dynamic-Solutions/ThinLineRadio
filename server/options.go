// Copyright (C) 2019-2024 Chrystian Huot <chrystian@huot.qc.ca>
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
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"
)

// anyToFloat64 coerces JSON map values (float64 / int / json.Number / string) to float64.
func anyToFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

// anyToBool coerces JSON map values to bool (bool / 0|1 / "true"|"false").
func anyToBool(v any) (bool, bool) {
	switch n := v.(type) {
	case bool:
		return n, true
	case float64:
		return n != 0, true
	case int:
		return n != 0, true
	case int64:
		return n != 0, true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return false, false
		}
		return i != 0, true
	case string:
		switch strings.ToLower(strings.TrimSpace(n)) {
		case "true", "1", "yes", "on":
			return true, true
		case "false", "0", "no", "off":
			return false, true
		default:
			return false, false
		}
	default:
		return false, false
	}
}

type Options struct {
	AudioConversion             uint   `json:"audioConversion"`
	AutoPopulate                bool   `json:"autoPopulate"`
	Branding                    string `json:"branding"`
	UIAccentColor               string `json:"uiAccentColor"`
	DefaultSystemDelay          uint   `json:"defaultSystemDelay"`
	DisableDuplicateDetection   bool   `json:"disableDuplicateDetection"`
	DuplicateDetectionTimeFrame   uint `json:"duplicateDetectionTimeFrame"`   // in-memory arrival-cache retention TTL (ms)
	DuplicateTimestampWindow      uint `json:"duplicateTimestampWindow"`      // server-arrival match window (ms); JSON key kept for compatibility
	DuplicateRadioTimestampWindow uint `json:"duplicateRadioTimestampWindow"` // radio/P25 timestamp match window (ms); last-pass dedup; 0 = disabled
	Email                       string `json:"email"`
	KeypadBeeps                 string `json:"keypadBeeps"`
	MaxClients                  uint   `json:"maxClients"`
	PlaybackGoesLive            bool   `json:"playbackGoesLive"`
	PruneDays                   uint   `json:"pruneDays"`
	PruneTime                   string `json:"pruneTime"` // "HH:MM" daily prune time in TimeZone; empty = legacy hourly check
	TimeZone                    string `json:"timeZone"`  // IANA zone for this instance (call times, alerts, prune schedule); empty = server local
	ShowListenersCount          bool   `json:"showListenersCount"`
	SortTalkgroups              bool   `json:"sortTalkgroups"`
	Time12hFormat               bool   `json:"time12hFormat"`
	RadioReferenceEnabled       bool   `json:"radioReferenceEnabled"`
	RadioReferenceUsername      string `json:"radioReferenceUsername"`
	RadioReferencePassword      string `json:"radioReferencePassword"`
	UserRegistrationEnabled     bool   `json:"userRegistrationEnabled"`
	// RequireListenerSignIn forces websocket clients to authenticate with a PIN.
	// Independent of whether user accounts exist — creating users no longer
	// implicitly locks the scanner. Defaults false; migration preserves prior
	// HasPins / UserRegistrationEnabled behavior for existing installs.
	RequireListenerSignIn       bool   `json:"requireListenerSignIn"`
	// RecordListenerVisits stores each scanner visit (IP address, browser,
	// referrer) and ties signed-in visits to the account. Off unless the
	// operator turns it on.
	RecordListenerVisits bool `json:"recordListenerVisits"`
	PublicRegistrationEnabled   bool   `json:"publicRegistrationEnabled"`
	PublicRegistrationMode      string `json:"publicRegistrationMode"` // "codes", "email", "both"
	EmailVerificationRequired   bool   `json:"emailVerificationRequired"`
	StripePaywallEnabled        bool   `json:"stripePaywallEnabled"`
	StripeAllowPromotionCodes   bool   `json:"stripeAllowPromotionCodes"` // promotion code box on Stripe Checkout
	StripeCollectReferral       bool   `json:"stripeCollectReferral"`     // optional "Referred by (email)" field on Stripe Checkout
	EmailServiceEnabled         bool   `json:"emailServiceEnabled"`
	EmailServiceType            string `json:"emailServiceType"` // "emailjs" or "smtp"
	EmailServiceApiKey          string `json:"emailServiceApiKey"`
	EmailServiceDomain          string `json:"emailServiceDomain"`
	EmailServiceTemplateId      string `json:"emailServiceTemplateId"`
	// Email provider selection
	EmailProvider string `json:"emailProvider"` // "sendgrid", "mailgun", or "smtp"
	// SendGrid settings
	EmailSendGridAPIKey string `json:"emailSendGridApiKey"`
	// Mailgun settings
	EmailMailgunAPIKey  string `json:"emailMailgunApiKey"`
	EmailMailgunDomain  string `json:"emailMailgunDomain"`
	EmailMailgunAPIBase string `json:"emailMailgunApiBase"` // "https://api.mailgun.net" (US) or "https://api.eu.mailgun.net" (EU)
	// SMTP settings
	EmailSmtpHost       string `json:"emailSmtpHost"`       // SMTP server hostname
	EmailSmtpPort       int    `json:"emailSmtpPort"`       // SMTP server port (25, 465, 587, etc.)
	EmailSmtpUsername   string `json:"emailSmtpUsername"`   // SMTP authentication username
	EmailSmtpPassword   string `json:"emailSmtpPassword"`   // SMTP authentication password
	EmailSmtpUseTLS     bool   `json:"emailSmtpUseTLS"`     // Use TLS/SSL connection
	EmailSmtpSkipVerify bool   `json:"emailSmtpSkipVerify"` // Skip certificate verification (for self-signed certs)
	// Email settings (common to all providers)
	EmailSmtpFromEmail string `json:"emailSmtpFromEmail"`
	EmailSmtpFromName  string `json:"emailSmtpFromName"`
	// Email logo settings
	EmailLogoFilename     string `json:"emailLogoFilename"`     // Filename of logo file (stored in base directory)
	EmailLogoBorderRadius string `json:"emailLogoBorderRadius"` // Border radius for email logo (e.g., "0px", "8px", "50%")
	// Favicon settings
	FaviconFilename               string              `json:"faviconFilename"` // Filename of favicon file (stored in base directory)
	StripePublishableKey          string              `json:"stripePublishableKey"`
	StripeSecretKey               string              `json:"stripeSecretKey"`
	StripeWebhookSecret           string              `json:"stripeWebhookSecret"`
	// StripeBillingPortalConfigurationId is optional (bpc_…). When set, Manage
	// billing opens that Customer Portal config so scanner products stay
	// separate from operator plans on a shared Stripe account.
	StripeBillingPortalConfigurationId string           `json:"stripeBillingPortalConfigurationId"`
	StripeGracePeriodDays         uint                `json:"stripeGracePeriodDays"`
	StripePriceId                 string              `json:"stripePriceId"`
	BaseUrl                       string              `json:"baseUrl"`
	// Optional overrides for mobile app store links (shown on post-verify welcome, emails, etc.)
	IOSAppStoreURL     string `json:"iosAppStoreUrl"`
	AndroidPlayStoreURL string `json:"androidPlayStoreUrl"`
	TranscriptionConfig           TranscriptionConfig `json:"transcriptionConfig"`
	OpenAIIntegration             OpenAIIntegration   `json:"openAIIntegration"`
	MappingIntegration            MappingIntegration  `json:"mappingIntegration"`
	// T911 is the ThinLine 911 connection. Saved only by the ThinLine 911
	// admin page (options key t911Connection), never by the bulk options save.
	T911 T911Connection `json:"-"`
	AudioStorage                  AudioStorageConfig  `json:"audioStorage"`
	AutoLearnToneSetConfig        AutoLearnToneSetConfig `json:"autoLearnToneSetConfig"`
	TranscriptionEnhancement      bool                `json:"transcriptionEnhancement"`
	TranscriptionFailureThreshold uint                `json:"transcriptionFailureThreshold"`
	TranscriptParserConfig        TranscriptConfig    `json:"transcriptParserConfig"`
	ToneDetectionIssueThreshold   uint                `json:"toneDetectionIssueThreshold"`
	AlertRetentionDays            uint                `json:"alertRetentionDays"`
	NoAudioThresholdMinutes       uint                `json:"noAudioThresholdMinutes"`
	NoAudioMultiplier             float64             `json:"noAudioMultiplier"`
	SystemHealthAlertsEnabled     bool                `json:"systemHealthAlertsEnabled"`
	// Individual alert type toggles
	TranscriptionFailureAlertsEnabled bool `json:"transcriptionFailureAlertsEnabled"`
	ToneDetectionAlertsEnabled        bool `json:"toneDetectionAlertsEnabled"`
	NoAudioAlertsEnabled              bool `json:"noAudioAlertsEnabled"`
	// Time windows (in hours)
	TranscriptionFailureTimeWindow uint `json:"transcriptionFailureTimeWindow"`
	ToneDetectionTimeWindow        uint `json:"toneDetectionTimeWindow"`
	NoAudioTimeWindow              uint `json:"noAudioTimeWindow"`
	// Historical data window for no audio (in days)
	NoAudioHistoricalDataDays uint `json:"noAudioHistoricalDataDays"`
	// Repeat alert intervals (in minutes)
	TranscriptionFailureRepeatMinutes uint   `json:"transcriptionFailureRepeatMinutes"`
	ToneDetectionRepeatMinutes        uint   `json:"toneDetectionRepeatMinutes"`
	NoAudioRepeatMinutes              uint   `json:"noAudioRepeatMinutes"`
	DiskSpaceAlertPercent             uint   `json:"-"` // managed by /api/admin/server-alerts; 0 turns the check off
	SdrtrunkOfflineRepeatMinutes      uint   `json:"-"` // managed by /api/admin/sdrtrunk-health; 0 alerts once
	DispatchAlertSound                string `json:"-"` // managed by /api/admin/dispatch-alerts
	RelayServerURL                    string `json:"relayServerURL"` // always getRelayServerURL(); persisted for compatibility only
	RelayServerAPIKey                 string `json:"relayServerAPIKey"`
	// True after at least one successful full listener-directory POST to the relay (persisted).
	// Startup and periodic syncs still full-replace regardless; this is mainly for logging/ops.
	RelayListenerEmailsInitialSyncDone bool `json:"relayListenerEmailsInitialSyncDone"`
	// When the relay has fully suspended this server, the operator may unlock the public web UI from admin;
	// push notifications stay disabled until the relay clears suspension.
	RelayOwnerUnlockedPublicClient bool `json:"relayOwnerUnlockedPublicClient"`
	// Audio encryption — requires relay server (RelayServerURL + RelayServerAPIKey) to be configured.
	// When enabled the TLR server fetches the AES-256-GCM master key from the relay
	// server on startup (via ECDH; raw key never transmitted) and encrypts all audio
	// bytes before sending over WebSocket. Clients decrypt using the same key obtained
	// via their own ECDH exchange with the relay server.
	// The client token is auto-fetched from the relay using RelayServerAPIKey — no
	// manual configuration required.
	AudioEncryptionEnabled bool `json:"audioEncryptionEnabled"`
	// Download rate limiting — applied per WebSocket connection.
	// Set MaxDownloadsPerWindow to 0 to disable.
	MaxDownloadsPerWindow uint   `json:"maxDownloadsPerWindow"` // max download requests in the window
	DownloadWindowMinutes uint   `json:"downloadWindowMinutes"` // rolling window size in minutes (1–60)
	RadioReferenceAPIKey  string `json:"radioReferenceAPIKey"`
	AdminLocalhostOnly    bool   `json:"adminLocalhostOnly"`
	// When true, the traditional admin password login form is disabled. Admin access is only
	// possible via system admin user SSO or Central Management one-click login.
	// Guard: the server refuses to set this if no SystemAdmin user exists.
	AdminPasswordLoginDisabled bool `json:"adminPasswordLoginDisabled"`
	// Comma or newline-separated list of IP addresses and/or CIDR ranges that are allowed to
	// access admin routes.  Localhost (127.0.0.1, ::1) is always allowed regardless of this list.
	// When non-empty this overrides AdminLocalhostOnly for IPs that are in the list.
	// When empty, AdminLocalhostOnly governs access as before.  Default: "" (no extra IPs).
	AdminAllowedIPs   string `json:"adminAllowedIPs"`
	ConfigSyncEnabled  bool   `json:"configSyncEnabled"`
	ConfigSyncPath     string `json:"configSyncPath"`
	ConfigSyncFileName string `json:"configSyncFileName"`
	// Cloudflare Turnstile configuration (for user registration/login and group admin login)
	TurnstileEnabled   bool   `json:"turnstileEnabled"`
	TurnstileSiteKey   string `json:"turnstileSiteKey"`
	TurnstileSecretKey string `json:"turnstileSecretKey"`
	// Reconnection manager configuration
	ReconnectionEnabled       bool `json:"reconnectionEnabled"`
	ReconnectionGracePeriod   uint `json:"reconnectionGracePeriod"`   // In seconds
	ReconnectionMaxBufferSize uint `json:"reconnectionMaxBufferSize"` // Maximum calls to buffer per user
	// Centralized Management Integration
	CentralManagementEnabled    bool   `json:"centralManagementEnabled"`
	CentralManagementURL        string `json:"centralManagementURL"`
	CentralManagementAPIKey     string `json:"centralManagementAPIKey"`
	CentralManagementServerName string `json:"centralManagementServerName"` // Optional friendly name for this server
	CentralManagementServerID   string `json:"centralManagementServerID"`   // CM correlation id; when provisioned from CM with Hydra, equals rr_system_id (Radio Reference system id)
	// Hydra transcription integration (provisioned from Central Management)
	HydraAPIKey               string `json:"hydraAPIKey"`               // Hydra API key for transcription retrieval
	HydraTranscriptionEnabled bool   `json:"hydraTranscriptionEnabled"` // Per-server toggle for Hydra transcription
	// Relay account sign-in (see relay_account.go). Requires RelayServerURL +
	// RelayServerAPIKey above to already be configured. Password is never
	// persisted — only used once at login/migrate time to obtain this
	// refresh token, which is what re-authenticates silently after restart.
	RelayAccountUsername     string `json:"relayAccountUsername"`
	RelayAccountRefreshToken string `json:"relayAccountRefreshToken"`
	// SubscriptionBundles price groups of tiers together (see subscription_bundle.go).
	// Saved only through the bundles admin endpoint.
	SubscriptionBundles []SubscriptionBundle `json:"subscriptionBundles"`
	// NominatimGatewayURL caches the last-known-good gateway URL learned from
	// the relay's /api/geocode/status poll. Persisted so a restart while the
	// relay is briefly misconfigured/unreachable doesn't silently disable
	// geocoding (a blank gateway URL is never written over a good one).
	NominatimGatewayURL string `json:"nominatimGatewayURL"`
	// NominatimSubscriptionStatus caches the last-known access-granting status
	// (active/trialing) for the same restart-resilience reason. The live poll
	// and the gateway's per-key allow-list still correct a lapsed subscription.
	NominatimSubscriptionStatus string `json:"nominatimSubscriptionStatus"`
	adminPassword             string
	adminPasswordNeedChange   bool
	mutex                     sync.Mutex
	secret                    string
}

// TranscriptionConfig contains configuration for transcription
type TranscriptionConfig struct {
	Enabled                     bool     `json:"enabled"`
	// TranscribeAllCalls queues STT for every ingested call (all systems/talkgroups),
	// bypassing the usual “someone has alerts / auto-learn” gate. Per-talkgroup
	// TranscriptionExclude still skips a channel. Cloud providers will bill more.
	TranscribeAllCalls          bool     `json:"transcribeAllCalls"`
	Provider                    string   `json:"provider"`       // "whisper-api", "azure", "google", "assemblyai", "cloudflare", "gemini", "thinline"
	RelayAPIKey                 string   `json:"-"`              // copied from Options.RelayServerAPIKey when the queue is built; used by "thinline"
	BackupProvider              string   `json:"backupProvider"` // same ids as Provider; empty = none. Used only after primary Transcribe fails.
	Language                    string   `json:"language"` // "en", "auto"
	Prompt                      string   `json:"prompt"`   // Custom prompt for Whisper to guide transcription (e.g., terminology, formatting)
	WorkerPoolSize              int      `json:"workerPoolSize"`
	MinCallDuration             float64  `json:"minCallDuration"`             // Minimum call duration in seconds to transcribe (default: 0 = no duration floor)
	WhisperAPIURL               string   `json:"whisperAPIURL"`               // Base URL for external Whisper API server (e.g., "http://localhost:8000") or OpenAI API URL
	WhisperAPIKey               string   `json:"whisperAPIKey"`               // Optional API key for external Whisper API server or OpenAI API key
	WhisperAPIModel             string   `json:"whisperAPIModel"`             // Model to use for transcription (e.g., "whisper-1", "gpt-4o-transcribe")
	AzureKey                    string   `json:"azureKey"`                    // Azure Speech Services subscription key
	AzureRegion                 string   `json:"azureRegion"`                 // Azure Speech Services region (e.g., "eastus", "westus2")
	GoogleAPIKey                string   `json:"googleAPIKey"`                // Google Cloud Speech-to-Text API key
	GoogleCredentials           string   `json:"googleCredentials"`           // Google Cloud service account JSON credentials (alternative to API key)
	GeminiAPIKey                string   `json:"geminiAPIKey"`                // Google AI Studio / Gemini API key
	GeminiModel                 string   `json:"geminiModel"`                 // Gemini model id (default gemini-3.1-flash-lite)
	AssemblyAIKey               string   `json:"assemblyAIKey"`               // AssemblyAI API key
	AssemblyAISpeechModel       string   `json:"assemblyAISpeechModel"`       // AssemblyAI speech_models id; blank = API default (currently universal-3-5-pro + universal-2 fallback)
	AssemblyAIWordBoost         []string `json:"assemblyAIWordBoost"`         // Sent as AssemblyAI keyterms_prompt (max 100 terms, 50 chars each)
	CloudflareAccountID         string   `json:"cloudflareAccountID"`         // Cloudflare account ID for Workers AI
	CloudflareAPIToken          string   `json:"cloudflareAPIToken"`          // Cloudflare API token for Workers AI
	CloudflareModel             string   `json:"cloudflareModel"`             // Cloudflare Workers AI model (default: @cf/openai/whisper-large-v3-turbo)
	HallucinationPatterns       []string `json:"hallucinationPatterns"`       // Patterns to remove from transcripts (Whisper hallucinations)
	HallucinationDetectionMode         string   `json:"hallucinationDetectionMode"`         // "off", "learning", "auto-remove" (legacy: "manual", "auto")
	HallucinationMinOccurrences        int      `json:"hallucinationMinOccurrences"`        // Minimum times a phrase must appear in rejected calls before flagging (default: 5)
	HallucinationConfidenceThreshold   float64  `json:"hallucinationConfidenceThreshold"`   // 0.0-1.0; auto-removal requires score >= threshold*10 (default: 0.6)
	// TimeoutSeconds controls the maximum time to wait for a transcription response.
	// This sets both the overall HTTP client timeout and the per-transport response-header timeout,
	// which is the one most likely to fire on slow local Whisper servers (they don't send headers
	// until transcription is complete).  Default: 300 seconds (5 minutes).  Set higher for very
	// slow CPUs.  0 = use default.
	TimeoutSeconds int `json:"timeoutSeconds"`
	// SendLocationContext appends talkgroup/system incident-mapping location
	// context (LocationContext / GeoCity) to the STT prompt when available.
	SendLocationContext bool `json:"sendLocationContext"`
	// Whisper training export — reviewed transcripts sent to transcript-collector on approve.
	CollectorURL    string `json:"collectorURL"`
	CollectorAPIKey string `json:"collectorAPIKey"`
	// ProfanityFilterEnabled masks foul language in saved transcripts and alert
	// notifications. Nil (unset) means enabled so existing servers get the filter
	// without an admin save.
	ProfanityFilterEnabled    *bool    `json:"profanityFilterEnabled"`
	ProfanityFilterExtraWords []string `json:"profanityFilterExtraWords"`
}

// OpenAIIntegration holds server-wide OpenAI API credentials for TLR features
// (tone auto-learn naming, unit alias auto-learn, and future integrations). Separate from transcription.
type OpenAIIntegration struct {
	APIKey  string `json:"apiKey"`
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"` // chat model for naming (default gpt-5.4-mini)
	// AssistantModel overrides Model for the Admin Assistant; empty uses Model.
	AssistantModel string `json:"assistantModel,omitempty"`
}

const (
	AUDIO_CONVERSION_DISABLED          = 0
	AUDIO_CONVERSION_ENABLED           = 1
	AUDIO_CONVERSION_ENABLED_NORM      = 2 // loudnorm (auto target)
	AUDIO_CONVERSION_ENABLED_LOUD_NORM = 3 // loudnorm I=-16 (louder target)
)

const relayServerBaseURL = "https://app.thinlineradio.com"

// getRelayServerURL returns the fixed relay server base URL. All TLR instances
// talk to app.thinlineradio.com; any relayServerURL value stored in options is
// ignored at runtime and rewritten on load/save.
func getRelayServerURL() string {
	return relayServerBaseURL
}

// getRelayServerAuthKey returns the authorization key for relay server API requests
// This is derived from a hash to avoid exposing the key directly in source code
// The key is consistent across all installations (same seed = same hash)
func getRelayServerAuthKey() string {
	// Hash of a constant string - same result every time, but not obvious from code
	// This seed must match the one in relay-server/config/config.go
	const seed = "thinline-radio-relay-auth-2026"
	hash := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(hash[:])
}

func NewOptions() *Options {
	return &Options{
		mutex: sync.Mutex{},
	}
}

// sanitizeConfigSyncFileName keeps only a base file name (no directories) and
// falls back to the default export name when empty or path-like.
func sanitizeConfigSyncFileName(name string) string {
	const fallback = "ThinLineRadioV7-config.json"
	name = strings.TrimSpace(name)
	if name == "" {
		return fallback
	}
	name = filepath.Base(name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return fallback
	}
	// Reject empty / weird Windows basenames.
	if strings.ContainsAny(name, `/\`) {
		return fallback
	}
	return name
}

func (options *Options) FromMap(m map[string]any) *Options {
	options.mutex.Lock()
	defer options.mutex.Unlock()

	switch v := m["audioConversion"].(type) {
	case float64:
		options.AudioConversion = uint(v)
	default:
		options.AudioConversion = defaults.options.audioConversion
	}

	switch v := m["autoPopulate"].(type) {
	case bool:
		options.AutoPopulate = v
	default:
		options.AutoPopulate = defaults.options.autoPopulate
	}

	switch v := m["defaultSystemDelay"].(type) {
	case float64:
		options.DefaultSystemDelay = uint(v)
	case int:
		options.DefaultSystemDelay = uint(v)
	case int64:
		options.DefaultSystemDelay = uint(v)
	default:
		options.DefaultSystemDelay = defaults.options.defaultSystemDelay
	}

	switch v := m["branding"].(type) {
	case string:
		options.Branding = v
	}

	switch v := m["uiAccentColor"].(type) {
	case string:
		options.UIAccentColor = normalizeUIAccentColor(v)
	default:
		options.UIAccentColor = defaults.options.uiAccentColor
	}

	switch v := m["disableDuplicateDetection"].(type) {
	case bool:
		options.DisableDuplicateDetection = v
	default:
		options.DisableDuplicateDetection = defaults.options.disableDuplicateDetection
	}

	switch v := m["duplicateDetectionTimeFrame"].(type) {
	case float64:
		u := uint(v)
		if u < 1000 {
			u = defaults.options.duplicateDetectionTimeFrame
		}
		options.DuplicateDetectionTimeFrame = u
	default:
		options.DuplicateDetectionTimeFrame = defaults.options.duplicateDetectionTimeFrame
	}

	switch v := m["duplicateTimestampWindow"].(type) {
	case float64:
		u := uint(v)
		if u == 0 {
			options.DuplicateTimestampWindow = defaults.options.duplicateTimestampWindow
		} else if u < 100 {
			options.DuplicateTimestampWindow = defaults.options.duplicateTimestampWindow
		} else if u > 30000 {
			options.DuplicateTimestampWindow = 30000
		} else {
			options.DuplicateTimestampWindow = u
		}
	default:
		options.DuplicateTimestampWindow = defaults.options.duplicateTimestampWindow
	}

	switch v := m["duplicateRadioTimestampWindow"].(type) {
	case float64:
		u := uint(v)
		if u == 0 {
			options.DuplicateRadioTimestampWindow = 0 // explicitly disabled
		} else if u < 100 {
			options.DuplicateRadioTimestampWindow = defaults.options.duplicateRadioTimestampWindow
		} else if u > 30000 {
			options.DuplicateRadioTimestampWindow = 30000
		} else {
			options.DuplicateRadioTimestampWindow = u
		}
	default:
		options.DuplicateRadioTimestampWindow = defaults.options.duplicateRadioTimestampWindow
	}

	switch v := m["email"].(type) {
	case string:
		options.Email = v
	}

	switch v := m["keypadBeeps"].(type) {
	case string:
		options.KeypadBeeps = v
	default:
		options.KeypadBeeps = defaults.options.keypadBeeps
	}

	switch v := m["maxClients"].(type) {
	case float64:
		options.MaxClients = uint(v)
	default:
		options.MaxClients = defaults.options.maxClients
	}

	switch v := m["playbackGoesLive"].(type) {
	case bool:
		options.PlaybackGoesLive = v
	}

	switch v := m["pruneDays"].(type) {
	case float64:
		options.PruneDays = uint(v)
	default:
		options.PruneDays = defaults.options.pruneDays
	}

	switch v := m["pruneTime"].(type) {
	case string:
		if norm, ok := normalizePruneTime(v); ok {
			options.PruneTime = norm
		} else {
			options.PruneTime = ""
		}
	default:
		options.PruneTime = ""
	}

	switch v := m["timeZone"].(type) {
	case string:
		v = strings.TrimSpace(v)
		if validTimeZone(v) {
			options.TimeZone = v
		} else {
			options.TimeZone = ""
		}
	default:
		options.TimeZone = ""
	}

	switch v := m["showListenersCount"].(type) {
	case bool:
		options.ShowListenersCount = v
	default:
		options.ShowListenersCount = defaults.options.showListenersCount
	}

	switch v := m["sortTalkgroups"].(type) {
	case bool:
		options.SortTalkgroups = v
	default:
		options.SortTalkgroups = defaults.options.sortTalkgroups
	}

	switch v := m["time12hFormat"].(type) {
	case bool:
		options.Time12hFormat = v
	default:
		options.Time12hFormat = defaults.options.time12hFormat
	}

	switch v := m["radioReferenceEnabled"].(type) {
	case bool:
		options.RadioReferenceEnabled = v
	default:
		options.RadioReferenceEnabled = defaults.options.radioReferenceEnabled
	}

	switch v := m["radioReferenceUsername"].(type) {
	case string:
		options.RadioReferenceUsername = v
	default:
		options.RadioReferenceUsername = defaults.options.radioReferenceUsername
	}

	switch v := m["radioReferencePassword"].(type) {
	case string:
		options.RadioReferencePassword = v
	default:
		options.RadioReferencePassword = defaults.options.radioReferencePassword
	}

	switch v := m["userRegistrationEnabled"].(type) {
	case bool:
		options.UserRegistrationEnabled = v
	default:
		options.UserRegistrationEnabled = defaults.options.userRegistrationEnabled
	}

	// A missing value (older backups or clients) keeps the current setting so a
	// locked scanner is never opened by accident.
	if v, ok := m["requireListenerSignIn"].(bool); ok {
		options.RequireListenerSignIn = v
	}
	if v, ok := m["recordListenerVisits"].(bool); ok {
		options.RecordListenerVisits = v
	}

	switch v := m["publicRegistrationEnabled"].(type) {
	case bool:
		options.PublicRegistrationEnabled = v
	default:
		options.PublicRegistrationEnabled = defaults.options.publicRegistrationEnabled
	}

	switch v := m["publicRegistrationMode"].(type) {
	case string:
		options.PublicRegistrationMode = v
	default:
		options.PublicRegistrationMode = defaults.options.publicRegistrationMode
	}

	switch v := m["emailVerificationRequired"].(type) {
	case bool:
		options.EmailVerificationRequired = v
	default:
		options.EmailVerificationRequired = defaults.options.emailVerificationRequired
	}

	switch v := m["stripePaywallEnabled"].(type) {
	case bool:
		options.StripePaywallEnabled = v
	default:
		options.StripePaywallEnabled = defaults.options.stripePaywallEnabled
	}

	switch v := m["stripeAllowPromotionCodes"].(type) {
	case bool:
		options.StripeAllowPromotionCodes = v
	default:
		options.StripeAllowPromotionCodes = defaults.options.stripeAllowPromotionCodes
	}

	switch v := m["stripeCollectReferral"].(type) {
	case bool:
		options.StripeCollectReferral = v
	default:
		options.StripeCollectReferral = defaults.options.stripeCollectReferral
	}

	switch v := m["emailServiceEnabled"].(type) {
	case bool:
		options.EmailServiceEnabled = v
	default:
		options.EmailServiceEnabled = defaults.options.emailServiceEnabled
	}

	switch v := m["emailServiceApiKey"].(type) {
	case string:
		options.EmailServiceApiKey = v
	default:
		options.EmailServiceApiKey = defaults.options.emailServiceApiKey
	}

	switch v := m["emailServiceDomain"].(type) {
	case string:
		options.EmailServiceDomain = v
	default:
		options.EmailServiceDomain = defaults.options.emailServiceDomain
	}

	switch v := m["emailServiceTemplateId"].(type) {
	case string:
		options.EmailServiceTemplateId = v
	default:
		options.EmailServiceTemplateId = defaults.options.emailServiceTemplateId
	}

	switch v := m["emailProvider"].(type) {
	case string:
		options.EmailProvider = v
	default:
		options.EmailProvider = defaults.options.emailProvider
	}

	switch v := m["emailSendGridApiKey"].(type) {
	case string:
		options.EmailSendGridAPIKey = v
	default:
		options.EmailSendGridAPIKey = defaults.options.emailSendGridAPIKey
	}

	switch v := m["emailMailgunApiKey"].(type) {
	case string:
		options.EmailMailgunAPIKey = v
	default:
		options.EmailMailgunAPIKey = defaults.options.emailMailgunAPIKey
	}

	switch v := m["emailMailgunDomain"].(type) {
	case string:
		options.EmailMailgunDomain = v
	default:
		options.EmailMailgunDomain = defaults.options.emailMailgunDomain
	}

	switch v := m["emailMailgunApiBase"].(type) {
	case string:
		options.EmailMailgunAPIBase = v
	default:
		options.EmailMailgunAPIBase = defaults.options.emailMailgunAPIBase
	}

	switch v := m["emailSmtpHost"].(type) {
	case string:
		options.EmailSmtpHost = v
	default:
		options.EmailSmtpHost = defaults.options.emailSmtpHost
	}

	switch v := m["emailSmtpPort"].(type) {
	case float64:
		options.EmailSmtpPort = int(v)
	case int:
		options.EmailSmtpPort = v
	default:
		options.EmailSmtpPort = defaults.options.emailSmtpPort
	}

	switch v := m["emailSmtpUsername"].(type) {
	case string:
		options.EmailSmtpUsername = v
	default:
		options.EmailSmtpUsername = defaults.options.emailSmtpUsername
	}

	switch v := m["emailSmtpPassword"].(type) {
	case string:
		options.EmailSmtpPassword = v
	default:
		options.EmailSmtpPassword = defaults.options.emailSmtpPassword
	}

	switch v := m["emailSmtpUseTLS"].(type) {
	case bool:
		options.EmailSmtpUseTLS = v
	default:
		options.EmailSmtpUseTLS = defaults.options.emailSmtpUseTLS
	}

	switch v := m["emailSmtpSkipVerify"].(type) {
	case bool:
		options.EmailSmtpSkipVerify = v
	default:
		options.EmailSmtpSkipVerify = defaults.options.emailSmtpSkipVerify
	}

	switch v := m["emailSmtpFromEmail"].(type) {
	case string:
		options.EmailSmtpFromEmail = v
	default:
		options.EmailSmtpFromEmail = defaults.options.emailSmtpFromEmail
	}

	switch v := m["emailSmtpFromName"].(type) {
	case string:
		options.EmailSmtpFromName = v
	default:
		options.EmailSmtpFromName = defaults.options.emailSmtpFromName
	}

	switch v := m["emailLogoFilename"].(type) {
	case string:
		options.EmailLogoFilename = v
	default:
		options.EmailLogoFilename = defaults.options.emailLogoFilename
	}

	switch v := m["emailLogoBorderRadius"].(type) {
	case string:
		options.EmailLogoBorderRadius = v
	default:
		options.EmailLogoBorderRadius = defaults.options.emailLogoBorderRadius
	}

	switch v := m["faviconFilename"].(type) {
	case string:
		options.FaviconFilename = v
	default:
		options.FaviconFilename = defaults.options.faviconFilename
	}

	switch v := m["stripePublishableKey"].(type) {
	case string:
		options.StripePublishableKey = v
	default:
		options.StripePublishableKey = defaults.options.stripePublishableKey
	}

	switch v := m["stripeSecretKey"].(type) {
	case string:
		options.StripeSecretKey = v
	default:
		options.StripeSecretKey = defaults.options.stripeSecretKey
	}

	switch v := m["stripeWebhookSecret"].(type) {
	case string:
		options.StripeWebhookSecret = v
	default:
		options.StripeWebhookSecret = defaults.options.stripeWebhookSecret
	}

	switch v := m["stripeBillingPortalConfigurationId"].(type) {
	case string:
		options.StripeBillingPortalConfigurationId = v
	default:
		options.StripeBillingPortalConfigurationId = defaults.options.stripeBillingPortalConfigurationId
	}

	switch v := m["stripeGracePeriodDays"].(type) {
	case float64:
		options.StripeGracePeriodDays = uint(v)
	case int:
		options.StripeGracePeriodDays = uint(v)
	default:
		options.StripeGracePeriodDays = defaults.options.stripeGracePeriodDays
	}

	switch v := m["stripePriceId"].(type) {
	case string:
		options.StripePriceId = v
	default:
		options.StripePriceId = defaults.options.stripePriceId
	}

	switch v := m["baseUrl"].(type) {
	case string:
		options.BaseUrl = v
	default:
		options.BaseUrl = defaults.options.baseUrl
	}

	switch v := m["iosAppStoreUrl"].(type) {
	case string:
		options.IOSAppStoreURL = v
	}
	switch v := m["androidPlayStoreUrl"].(type) {
	case string:
		options.AndroidPlayStoreURL = v
	}

	switch v := m["centralManagementEnabled"].(type) {
	case bool:
		options.CentralManagementEnabled = v
	default:
		options.CentralManagementEnabled = false
	}

	switch v := m["centralManagementURL"].(type) {
	case string:
		options.CentralManagementURL = v
	default:
		options.CentralManagementURL = ""
	}

	switch v := m["centralManagementAPIKey"].(type) {
	case string:
		options.CentralManagementAPIKey = v
	default:
		options.CentralManagementAPIKey = ""
	}

	switch v := m["centralManagementServerName"].(type) {
	case string:
		options.CentralManagementServerName = v
	default:
		options.CentralManagementServerName = ""
	}

	switch v := m["centralManagementServerID"].(type) {
	case string:
		options.CentralManagementServerID = v
	default:
		options.CentralManagementServerID = ""
	}

	switch v := m["alertRetentionDays"].(type) {
	case float64:
		options.AlertRetentionDays = uint(v)
	case int:
		options.AlertRetentionDays = uint(v)
	case int64:
		options.AlertRetentionDays = uint(v)
	default:
		options.AlertRetentionDays = defaults.options.alertRetentionDays
	}

	switch v := m["transcriptionFailureThreshold"].(type) {
	case float64:
		options.TranscriptionFailureThreshold = uint(v)
	case int:
		options.TranscriptionFailureThreshold = uint(v)
	case int64:
		options.TranscriptionFailureThreshold = uint(v)
	default:
		options.TranscriptionFailureThreshold = defaults.options.transcriptionFailureThreshold
	}

	switch v := m["toneDetectionIssueThreshold"].(type) {
	case float64:
		options.ToneDetectionIssueThreshold = uint(v)
	case int:
		options.ToneDetectionIssueThreshold = uint(v)
	case int64:
		options.ToneDetectionIssueThreshold = uint(v)
	default:
		options.ToneDetectionIssueThreshold = defaults.options.toneDetectionIssueThreshold
	}

	options.RelayServerURL = getRelayServerURL()

	switch v := m["relayServerAPIKey"].(type) {
	case string:
		options.RelayServerAPIKey = v
	default:
		options.RelayServerAPIKey = ""
	}

	// The relay sign-in is only ever cleared by RelayAccountLogout. Config saves
	// omit these fields or send them masked, and must not sign the server out.
	if v, ok := m["relayAccountUsername"].(string); ok && strings.TrimSpace(v) != "" {
		options.RelayAccountUsername = v
	}

	if v, ok := m["relayAccountRefreshToken"].(string); ok && strings.TrimSpace(v) != "" {
		options.RelayAccountRefreshToken = v
	}

	switch v := m["nominatimGatewayURL"].(type) {
	case string:
		options.NominatimGatewayURL = v
	default:
		options.NominatimGatewayURL = ""
	}

	switch v := m["nominatimSubscriptionStatus"].(type) {
	case string:
		options.NominatimSubscriptionStatus = v
	default:
		options.NominatimSubscriptionStatus = ""
	}

	switch v := m["relayListenerEmailsInitialSyncDone"].(type) {
	case bool:
		options.RelayListenerEmailsInitialSyncDone = v
	default:
		options.RelayListenerEmailsInitialSyncDone = false
	}

	switch v := m["relayOwnerUnlockedPublicClient"].(type) {
	case bool:
		options.RelayOwnerUnlockedPublicClient = v
	default:
		options.RelayOwnerUnlockedPublicClient = false
	}

	switch v := m["audioEncryptionEnabled"].(type) {
	case bool:
		options.AudioEncryptionEnabled = v
	default:
		options.AudioEncryptionEnabled = false
	}

	switch v := m["maxDownloadsPerWindow"].(type) {
	case float64:
		options.MaxDownloadsPerWindow = uint(v)
	case uint:
		options.MaxDownloadsPerWindow = v
	default:
		options.MaxDownloadsPerWindow = 0
	}

	switch v := m["downloadWindowMinutes"].(type) {
	case float64:
		options.DownloadWindowMinutes = uint(v)
	case uint:
		options.DownloadWindowMinutes = v
	default:
		options.DownloadWindowMinutes = 60
	}

	switch v := m["hydraAPIKey"].(type) {
	case string:
		options.HydraAPIKey = v
	default:
		options.HydraAPIKey = ""
	}

	switch v := m["hydraTranscriptionEnabled"].(type) {
	case bool:
		options.HydraTranscriptionEnabled = v
	default:
		options.HydraTranscriptionEnabled = false
	}

	switch v := m["radioReferenceAPIKey"].(type) {
	case string:
		options.RadioReferenceAPIKey = v
	default:
		options.RadioReferenceAPIKey = ""
	}

	switch v := m["adminLocalhostOnly"].(type) {
	case bool:
		options.AdminLocalhostOnly = v
	default:
		options.AdminLocalhostOnly = defaults.options.adminLocalhostOnly
	}

	switch v := m["adminPasswordLoginDisabled"].(type) {
	case bool:
		options.AdminPasswordLoginDisabled = v
	}

	switch v := m["adminAllowedIPs"].(type) {
	case string:
		options.AdminAllowedIPs = v
	}

	// Note: systemHealthAlertsEnabled and sub-alert toggles are managed via their
	// own dedicated API endpoints (System Health tab), NOT the main options form.
	// Only update them if explicitly provided in the map; otherwise preserve the
	// current in-memory value so a main-config save doesn't silently reset them.
	if v, ok := m["systemHealthAlertsEnabled"].(bool); ok {
		options.SystemHealthAlertsEnabled = v
	}

	if v, ok := m["transcriptionFailureAlertsEnabled"].(bool); ok {
		options.TranscriptionFailureAlertsEnabled = v
	}

	if v, ok := m["toneDetectionAlertsEnabled"].(bool); ok {
		options.ToneDetectionAlertsEnabled = v
	}

	if v, ok := m["noAudioAlertsEnabled"].(bool); ok {
		options.NoAudioAlertsEnabled = v
	}

	switch v := m["transcriptionFailureTimeWindow"].(type) {
	case float64:
		options.TranscriptionFailureTimeWindow = uint(v)
	case int:
		options.TranscriptionFailureTimeWindow = uint(v)
	case int64:
		options.TranscriptionFailureTimeWindow = uint(v)
	default:
		options.TranscriptionFailureTimeWindow = defaults.options.transcriptionFailureTimeWindow
	}

	switch v := m["toneDetectionTimeWindow"].(type) {
	case float64:
		options.ToneDetectionTimeWindow = uint(v)
	case int:
		options.ToneDetectionTimeWindow = uint(v)
	case int64:
		options.ToneDetectionTimeWindow = uint(v)
	default:
		options.ToneDetectionTimeWindow = defaults.options.toneDetectionTimeWindow
	}

	switch v := m["noAudioTimeWindow"].(type) {
	case float64:
		options.NoAudioTimeWindow = uint(v)
	case int:
		options.NoAudioTimeWindow = uint(v)
	case int64:
		options.NoAudioTimeWindow = uint(v)
	default:
		options.NoAudioTimeWindow = defaults.options.noAudioTimeWindow
	}

	switch v := m["noAudioHistoricalDataDays"].(type) {
	case float64:
		options.NoAudioHistoricalDataDays = uint(v)
	case int:
		options.NoAudioHistoricalDataDays = uint(v)
	case int64:
		options.NoAudioHistoricalDataDays = uint(v)
	default:
		options.NoAudioHistoricalDataDays = defaults.options.noAudioHistoricalDataDays
	}

	switch v := m["configSyncEnabled"].(type) {
	case bool:
		options.ConfigSyncEnabled = v
	default:
		options.ConfigSyncEnabled = defaults.options.configSyncEnabled
	}

	switch v := m["configSyncPath"].(type) {
	case string:
		options.ConfigSyncPath = v
	default:
		options.ConfigSyncPath = defaults.options.configSyncPath
	}

	switch v := m["configSyncFileName"].(type) {
	case string:
		options.ConfigSyncFileName = sanitizeConfigSyncFileName(v)
	default:
		options.ConfigSyncFileName = defaults.options.configSyncFileName
	}

	switch v := m["turnstileEnabled"].(type) {
	case bool:
		options.TurnstileEnabled = v
	default:
		options.TurnstileEnabled = false
	}

	switch v := m["turnstileSiteKey"].(type) {
	case string:
		options.TurnstileSiteKey = v
	default:
		options.TurnstileSiteKey = ""
	}

	switch v := m["turnstileSecretKey"].(type) {
	case string:
		options.TurnstileSecretKey = v
	default:
		options.TurnstileSecretKey = ""
	}

	// Enabling Turnstile requires both keys (issue #259).
	if options.TurnstileEnabled {
		if strings.TrimSpace(options.TurnstileSiteKey) == "" || strings.TrimSpace(options.TurnstileSecretKey) == "" {
			options.TurnstileEnabled = false
		}
	}

	switch v := m["reconnectionEnabled"].(type) {
	case bool:
		options.ReconnectionEnabled = v
	default:
		options.ReconnectionEnabled = defaults.options.reconnectionEnabled
	}

	switch v := m["reconnectionGracePeriod"].(type) {
	case float64:
		options.ReconnectionGracePeriod = uint(v)
	case int:
		options.ReconnectionGracePeriod = uint(v)
	default:
		options.ReconnectionGracePeriod = defaults.options.reconnectionGracePeriod
	}

	switch v := m["reconnectionMaxBufferSize"].(type) {
	case float64:
		options.ReconnectionMaxBufferSize = uint(v)
	case int:
		options.ReconnectionMaxBufferSize = uint(v)
	default:
		options.ReconnectionMaxBufferSize = defaults.options.reconnectionMaxBufferSize
	}

	if v, ok := m["transcriptionEnhancement"].(bool); ok {
		options.TranscriptionEnhancement = v
	}

	// Transcription: allow flat toggle and nested config from admin UI.
	// Apply nested first, then flat transcriptionEnabled so a PATCH that only
	// sends the top-level toggle wins over the stale nested enabled flag that
	// ApplyPartial copies from the current options marshal.
	if tc, ok := m["transcriptionConfig"].(map[string]any); ok {
		if v, ok := tc["enabled"].(bool); ok {
			options.TranscriptionConfig.Enabled = v
		}
		if v, ok := anyToBool(tc["transcribeAllCalls"]); ok {
			options.TranscriptionConfig.TranscribeAllCalls = v
		}
		if v, ok := tc["provider"].(string); ok && v != "" {
			options.TranscriptionConfig.Provider = v
		}
		if v, ok := tc["backupProvider"].(string); ok {
			options.TranscriptionConfig.BackupProvider = strings.TrimSpace(v)
		}
		if v, ok := tc["language"].(string); ok && v != "" {
			options.TranscriptionConfig.Language = v
		}
		if v, ok := tc["prompt"].(string); ok {
			options.TranscriptionConfig.Prompt = v
		}
		if v, ok := tc["workerPoolSize"].(float64); ok && v > 0 {
			options.TranscriptionConfig.WorkerPoolSize = int(v)
		}
		if v, ok := anyToFloat64(tc["minCallDuration"]); ok {
			options.TranscriptionConfig.MinCallDuration = v
		}
		if v, ok := tc["whisperAPIURL"].(string); ok {
			options.TranscriptionConfig.WhisperAPIURL = v
		}
		if v, ok := tc["whisperAPIKey"].(string); ok {
			options.TranscriptionConfig.WhisperAPIKey = v
		}
		if v, ok := tc["whisperAPIModel"].(string); ok {
			options.TranscriptionConfig.WhisperAPIModel = v
		}
		if v, ok := tc["azureKey"].(string); ok {
			options.TranscriptionConfig.AzureKey = v
		}
		if v, ok := tc["azureRegion"].(string); ok {
			options.TranscriptionConfig.AzureRegion = v
		}
		if v, ok := tc["googleAPIKey"].(string); ok {
			options.TranscriptionConfig.GoogleAPIKey = v
		}
		if v, ok := tc["googleCredentials"].(string); ok {
			options.TranscriptionConfig.GoogleCredentials = v
		}
		if v, ok := tc["geminiAPIKey"].(string); ok {
			options.TranscriptionConfig.GeminiAPIKey = v
		}
		if v, ok := tc["geminiModel"].(string); ok {
			options.TranscriptionConfig.GeminiModel = v
		}
		if v, ok := tc["assemblyAIKey"].(string); ok {
			options.TranscriptionConfig.AssemblyAIKey = v
		}
		if v, ok := tc["assemblyAISpeechModel"].(string); ok {
			v = strings.TrimSpace(v)
			// Drop deprecated pin so blank → AssemblyAI's current recommended default.
			if v == "universal-3-pro" {
				v = ""
			}
			options.TranscriptionConfig.AssemblyAISpeechModel = v
		}
		if v, ok := tc["cloudflareAccountID"].(string); ok {
			options.TranscriptionConfig.CloudflareAccountID = v
		}
		if v, ok := tc["cloudflareAPIToken"].(string); ok {
			options.TranscriptionConfig.CloudflareAPIToken = v
		}
		if v, ok := tc["cloudflareModel"].(string); ok {
			options.TranscriptionConfig.CloudflareModel = v
		}
		if v, ok := tc["assemblyAIWordBoost"].([]interface{}); ok {
			wordBoost := make([]string, 0, len(v))
			for _, wb := range v {
				if str, ok := wb.(string); ok && str != "" {
					wordBoost = append(wordBoost, str)
				}
			}
			options.TranscriptionConfig.AssemblyAIWordBoost = wordBoost
		}
		if v, ok := tc["hallucinationPatterns"].([]interface{}); ok {
			patterns := make([]string, 0, len(v))
			for _, p := range v {
				if str, ok := p.(string); ok && str != "" {
					patterns = append(patterns, str)
				}
			}
			options.TranscriptionConfig.HallucinationPatterns = patterns
		}
		if v, ok := tc["hallucinationDetectionMode"].(string); ok {
			options.TranscriptionConfig.HallucinationDetectionMode = v
		}
		if v, ok := tc["hallucinationMinOccurrences"].(float64); ok {
			options.TranscriptionConfig.HallucinationMinOccurrences = int(v)
		}
		if v, ok := tc["hallucinationConfidenceThreshold"].(float64); ok {
			options.TranscriptionConfig.HallucinationConfidenceThreshold = v
		}
		if v, ok := tc["timeoutSeconds"].(float64); ok && v > 0 {
			options.TranscriptionConfig.TimeoutSeconds = int(v)
		}
		if v, ok := anyToBool(tc["profanityFilterEnabled"]); ok {
			options.TranscriptionConfig.ProfanityFilterEnabled = &v
		}
		if v, ok := tc["profanityFilterExtraWords"].([]interface{}); ok {
			extra := make([]string, 0, len(v))
			for _, p := range v {
				if str, ok := p.(string); ok && str != "" {
					extra = append(extra, str)
				}
			}
			options.TranscriptionConfig.ProfanityFilterExtraWords = extra
		}
		// Legacy: sendLocationContext used to live under transcriptionConfig.
		// Prefer mappingIntegration when present; otherwise migrate from here.
		if v, ok := anyToBool(tc["sendLocationContext"]); ok {
			options.TranscriptionConfig.SendLocationContext = v
		}
	}
	if v, ok := anyToBool(m["transcriptionEnabled"]); ok {
		options.TranscriptionConfig.Enabled = v
	}

	if oai, ok := m["openAIIntegration"].(map[string]any); ok {
		applyOpenAIIntegrationFromMap(&options.OpenAIIntegration, oai)
	}

	if as, ok := m["audioStorage"].(map[string]any); ok {
		applyAudioStorageFromMap(&options.AudioStorage, as)
	}

	mappingHadSendLocation := false
	if mi, ok := m["mappingIntegration"].(map[string]any); ok {
		_, mappingHadSendLocation = mi["sendLocationContext"]
		applyMappingIntegrationFromMap(&options.MappingIntegration, mi)
	}
	if !mappingHadSendLocation && options.TranscriptionConfig.SendLocationContext {
		options.MappingIntegration.SendLocationContext = true
	}

	if alc, ok := m["autoLearnToneSetConfig"].(map[string]any); ok {
		applyAutoLearnToneSetConfigFromMap(&options.AutoLearnToneSetConfig, alc)
		migrateLegacyOpenAIIntegration(options, alc)
	}

	return options
}

func applyOpenAIIntegrationFromMap(cfg *OpenAIIntegration, m map[string]any) {
	if v, ok := m["apiKey"].(string); ok {
		cfg.APIKey = v
	}
	if v, ok := m["baseUrl"].(string); ok {
		cfg.BaseURL = v
	}
	if v, ok := m["model"].(string); ok {
		cfg.Model = v
	}
	if v, ok := m["assistantModel"].(string); ok {
		cfg.AssistantModel = strings.TrimSpace(v)
	}
}

func applyMappingIntegrationFromMap(cfg *MappingIntegration, m map[string]any) {
	if v, ok := m["geocodeCacheMaxAgeDays"].(float64); ok {
		cfg.GeocodeCacheMaxAgeDays = uint(v)
	}
	if v, ok := m["autoLearnKnownPlaces"].(bool); ok {
		cfg.AutoLearnKnownPlaces = v
	}
	if v, ok := m["maxGeocodeCandidatesPerCall"].(float64); ok {
		cfg.MaxGeocodeCandidates = uint(v)
	}
	if v, ok := m["openAIModel"].(string); ok {
		cfg.OpenAIModel = v
	}
	if v, ok := m["mappingEngine"].(string); ok {
		cfg.MappingEngine = v
	}
	if v, ok := anyToBool(m["incidentMappingEnabled"]); ok {
		cfg.IncidentMappingEnabled = v
		cfg.IncidentMappingEnabledConfigured = true
	}
	if v, ok := m["callNatureOpenAIClassify"].(bool); ok {
		cfg.CallNatureOpenAIClassify = v
		cfg.CallNatureOpenAIClassifyConfigured = true
	}
	if v, ok := anyToBool(m["callNaturePhraseLearn"]); ok {
		cfg.CallNaturePhraseLearn = v
	}
	if v, ok := m["callNaturePhraseLearnMinSightings"].(float64); ok {
		cfg.CallNaturePhraseLearnMinSightings = uint(v)
	}
	if v, ok := anyToBool(m["suppressUnknownNaturePins"]); ok {
		cfg.SuppressUnknownNaturePins = v
	}
	if v, ok := m["mapBoundariesEnabled"].(bool); ok {
		cfg.MapBoundariesEnabled = v
	}
	if v, ok := m["mapBoundaryLayers"].([]any); ok {
		var layers []string
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				layers = append(layers, strings.TrimSpace(s))
			}
		}
		cfg.MapBoundaryLayers = layers
	}
	if v, ok := anyToBool(m["sendLocationContext"]); ok {
		cfg.SendLocationContext = v
	}
	if v, ok := m["newPinFlashSeconds"].(float64); ok {
		cfg.NewPinFlashSeconds = uint(v)
	}
	if v, ok := anyToBool(m["newPinToneEnabled"]); ok {
		cfg.NewPinToneEnabled = v
	}
	if v, ok := m["newPinToneSound"].(string); ok {
		cfg.NewPinToneSound = strings.TrimSpace(v)
	}
	if v, ok := anyToBool(m["incidentGroupingEnabled"]); ok {
		cfg.IncidentGroupingEnabled = v
	}
	if v, ok := m["incidentActiveMinutes"].(float64); ok && v >= 0 {
		cfg.IncidentActiveMinutes = uint(v)
	}
	if v, ok := m["incidentUnitWindowMinutes"].(float64); ok && v >= 0 {
		cfg.IncidentUnitWindowMinutes = uint(v)
	}
	if v, ok := m["incidentUnitWords"].(string); ok {
		cfg.IncidentUnitWords = strings.TrimSpace(v)
	}
}

// migrateLegacyOpenAIIntegration copies OpenAI credentials stored under autoLearnToneSetConfig (older builds).
func migrateLegacyOpenAIIntegration(options *Options, autoLearn map[string]any) {
	if options == nil || strings.TrimSpace(options.OpenAIIntegration.APIKey) != "" {
		return
	}
	if v, ok := autoLearn["openAIAPIKey"].(string); ok && strings.TrimSpace(v) != "" {
		options.OpenAIIntegration.APIKey = v
	}
	if v, ok := autoLearn["openAIAPIURL"].(string); ok && strings.TrimSpace(v) != "" {
		options.OpenAIIntegration.BaseURL = v
	}
}

func applyAutoLearnToneSetConfigFromMap(cfg *AutoLearnToneSetConfig, m map[string]any) {
	if v, ok := m["aToneMinDuration"].(float64); ok {
		cfg.AToneMinDuration = v
	}
	if v, ok := m["aToneMaxDuration"].(float64); ok {
		cfg.AToneMaxDuration = v
	}
	if v, ok := m["bToneMinDuration"].(float64); ok {
		cfg.BToneMinDuration = v
	}
	if v, ok := m["bToneMaxDuration"].(float64); ok {
		cfg.BToneMaxDuration = v
	}
	if v, ok := m["longToneMinDuration"].(float64); ok {
		cfg.LongToneMinDuration = v
	}
	if v, ok := m["longToneMaxDuration"].(float64); ok {
		cfg.LongToneMaxDuration = v
	}
	if v, ok := m["callsRequired"].(float64); ok {
		cfg.CallsRequired = int(v)
	}
	if v, ok := m["frequencyToleranceHz"].(float64); ok {
		cfg.FrequencyToleranceHz = v
	}
}

func (options *Options) Read(db *Database) error {
	var (
		defaultPassword []byte
		err             error
		f               any
		query           string
		rows            *sql.Rows

		key   sql.NullString
		value sql.NullString
	)

	options.mutex.Lock()
	defer options.mutex.Unlock()

	defaultPassword, _ = bcrypt.GenerateFromPassword([]byte(defaults.adminPassword), bcrypt.DefaultCost)

	options.adminPassword = string(defaultPassword)
	options.adminPasswordNeedChange = defaults.adminPasswordNeedChange
	options.AudioConversion = defaults.options.audioConversion
	options.AutoPopulate = defaults.options.autoPopulate
	options.Branding = defaults.options.branding
	options.UIAccentColor = defaults.options.uiAccentColor
	options.DefaultSystemDelay = defaults.options.defaultSystemDelay
	options.DisableDuplicateDetection = defaults.options.disableDuplicateDetection
	options.DuplicateDetectionTimeFrame = defaults.options.duplicateDetectionTimeFrame
	options.DuplicateTimestampWindow = defaults.options.duplicateTimestampWindow
	options.DuplicateRadioTimestampWindow = defaults.options.duplicateRadioTimestampWindow
	options.Email = defaults.options.email
	options.KeypadBeeps = defaults.options.keypadBeeps
	options.MaxClients = defaults.options.maxClients
	options.PlaybackGoesLive = defaults.options.playbackGoesLive
	options.PruneDays = defaults.options.pruneDays
	options.PruneTime = ""
	options.TimeZone = ""
	options.AudioStorage = defaultAudioStorageConfig()
	options.ShowListenersCount = defaults.options.showListenersCount
	options.SortTalkgroups = defaults.options.sortTalkgroups
	options.Time12hFormat = defaults.options.time12hFormat
	options.AlertRetentionDays = defaults.options.alertRetentionDays
	options.DiskSpaceAlertPercent = defaultDiskSpaceAlertPct
	options.SdrtrunkOfflineRepeatMinutes = defaultSdrtrunkOfflineRepeatMinutes
	options.DispatchAlertSound = defaultDispatchAlertSound
	options.TranscriptionFailureThreshold = defaults.options.transcriptionFailureThreshold
	options.ToneDetectionIssueThreshold = defaults.options.toneDetectionIssueThreshold
	options.NoAudioThresholdMinutes = defaults.options.noAudioThresholdMinutes
	options.NoAudioMultiplier = defaults.options.noAudioMultiplier
	options.SystemHealthAlertsEnabled = defaults.options.systemHealthAlertsEnabled
	options.TranscriptionFailureAlertsEnabled = defaults.options.transcriptionFailureAlertsEnabled
	options.ToneDetectionAlertsEnabled = defaults.options.toneDetectionAlertsEnabled
	options.NoAudioAlertsEnabled = defaults.options.noAudioAlertsEnabled
	options.TranscriptionFailureTimeWindow = defaults.options.transcriptionFailureTimeWindow
	options.ToneDetectionTimeWindow = defaults.options.toneDetectionTimeWindow
	options.NoAudioTimeWindow = defaults.options.noAudioTimeWindow
	options.NoAudioHistoricalDataDays = defaults.options.noAudioHistoricalDataDays
	options.TranscriptionFailureRepeatMinutes = defaults.options.transcriptionFailureRepeatMinutes
	options.ToneDetectionRepeatMinutes = defaults.options.toneDetectionRepeatMinutes
	options.NoAudioRepeatMinutes = defaults.options.noAudioRepeatMinutes
	options.AdminLocalhostOnly = defaults.options.adminLocalhostOnly
	options.ConfigSyncEnabled = defaults.options.configSyncEnabled
	options.ConfigSyncPath = defaults.options.configSyncPath
	options.ConfigSyncFileName = defaults.options.configSyncFileName
	options.ReconnectionEnabled = defaults.options.reconnectionEnabled
	options.ReconnectionGracePeriod = defaults.options.reconnectionGracePeriod
	options.ReconnectionMaxBufferSize = defaults.options.reconnectionMaxBufferSize
	options.AutoLearnToneSetConfig = DefaultAutoLearnToneSetConfig()

	// Initialize Radio Reference credentials with defaults, but they will be overridden by database values
	options.RadioReferenceEnabled = defaults.options.radioReferenceEnabled
	options.RadioReferenceUsername = defaults.options.radioReferenceUsername
	options.RadioReferencePassword = defaults.options.radioReferencePassword

	formatError := errorFormatter("options", "read")

	query = `SELECT "key", "value" FROM "options"`
	if rows, err = db.Sql.Query(query); err != nil {
		return formatError(err, query)
	}
	defer rows.Close()

	for rows.Next() {
		if err = rows.Scan(&key, &value); err != nil {
			continue
		}

		if !key.Valid || !value.Valid {
			continue
		}

		switch key.String {
		case "adminPassword":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.adminPassword = v
				}
			}
		case "adminPasswordNeedChange":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.adminPasswordNeedChange = v
				}
			}
		case "audioConversion":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.AudioConversion = uint(v)
				}
			}
		case "autoPopulate":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.AutoPopulate = v
				}
			}
		case "branding":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.Branding = v
				}
			}
		case "uiAccentColor":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.UIAccentColor = normalizeUIAccentColor(v)
				}
			}
		case "defaultSystemDelay":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.DefaultSystemDelay = uint(v)
				}
			}
		case "disableDuplicateDetection":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.DisableDuplicateDetection = v
				}
			}
		case "duplicateDetectionTimeFrame":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					u := uint(v)
					if u < 1000 {
						u = defaults.options.duplicateDetectionTimeFrame
					}
					options.DuplicateDetectionTimeFrame = u
				}
			}
		case "duplicateTimestampWindow":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					u := uint(v)
					if u == 0 {
						break
					}
					if u < 100 {
						u = defaults.options.duplicateTimestampWindow
					} else if u > 30000 {
						u = 30000
					}
					options.DuplicateTimestampWindow = u
				}
			}
		case "duplicateRadioTimestampWindow":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					u := uint(v)
					if u == 0 {
						options.DuplicateRadioTimestampWindow = 0
						break
					}
					if u < 100 {
						u = defaults.options.duplicateRadioTimestampWindow
					} else if u > 30000 {
						u = 30000
					}
					options.DuplicateRadioTimestampWindow = u
				}
			}
		case "email":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.Email = v
				}
			}
		case "keypadBeeps":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.KeypadBeeps = v
				}
			}
		case "maxClients":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.MaxClients = uint(v)
				}
			}
		case "playbackGoesLive":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.PlaybackGoesLive = v
				}
			}
		case "pruneDays":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.PruneDays = uint(v)
				}
			}
		case "pruneTime":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					if norm, ok := normalizePruneTime(v); ok {
						options.PruneTime = norm
					}
				}
			}
		case "timeZone":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					if validTimeZone(v) {
						options.TimeZone = v
					}
				}
			}
		case "showListenersCount":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.ShowListenersCount = v
				}
			}
		case "sortTalkgroups":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.SortTalkgroups = v
				}
			}
		case "time12hFormat":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.Time12hFormat = v
				}
			}
		case "radioReferenceEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.RadioReferenceEnabled = v
				}
			}
		case "radioReferenceUsername":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.RadioReferenceUsername = v
				}
			}
		case "radioReferencePassword":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.RadioReferencePassword = v
				}
			}
		case "userRegistrationEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.UserRegistrationEnabled = v
				}
			}
		case "requireListenerSignIn":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.RequireListenerSignIn = v
				}
			}
		case "recordListenerVisits":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.RecordListenerVisits = v
				}
			}
		case "publicRegistrationEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.PublicRegistrationEnabled = v
				}
			}
		case "publicRegistrationMode":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.PublicRegistrationMode = v
				}
			}
		case "emailVerificationRequired":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.EmailVerificationRequired = v
				}
			}
		case "centralManagementEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.CentralManagementEnabled = v
				}
			}
		case "centralManagementURL":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.CentralManagementURL = v
				}
			}
		case "centralManagementAPIKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.CentralManagementAPIKey = v
				}
			}
		case "centralManagementServerName":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.CentralManagementServerName = v
				}
			}
		case "centralManagementServerID":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.CentralManagementServerID = v
				}
			}
		case "stripePaywallEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.StripePaywallEnabled = v
				}
			}
		case "stripeAllowPromotionCodes":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.StripeAllowPromotionCodes = v
				}
			}
		case "stripeCollectReferral":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.StripeCollectReferral = v
				}
			}
		case "emailServiceEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.EmailServiceEnabled = v
				}
			}
		case "emailServiceApiKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailServiceApiKey = v
				}
			}
		case "emailServiceDomain":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailServiceDomain = v
				}
			}
		case "emailServiceTemplateId":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailServiceTemplateId = v
				}
			}
		case "emailSmtpFromEmail":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailSmtpFromEmail = v
				}
			}
		case "emailSmtpFromName":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailSmtpFromName = v
				}
			}
		case "emailSendGridApiKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailSendGridAPIKey = v
				}
			}
		case "emailMailgunApiKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailMailgunAPIKey = v
				}
			}
		case "emailMailgunDomain":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailMailgunDomain = v
				}
			}
		case "emailMailgunApiBase":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailMailgunAPIBase = v
				}
			}
		case "emailProvider":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailProvider = v
				}
			}
		case "emailSmtpHost":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailSmtpHost = v
				}
			}
		case "emailSmtpPort":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.EmailSmtpPort = int(v)
				case int:
					options.EmailSmtpPort = v
				}
			}
		case "emailSmtpUsername":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailSmtpUsername = v
				}
			}
		case "emailSmtpPassword":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailSmtpPassword = v
				}
			}
		case "emailSmtpUseTLS":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.EmailSmtpUseTLS = v
				}
			}
		case "emailSmtpSkipVerify":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.EmailSmtpSkipVerify = v
				}
			}
		case "emailLogoFilename":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailLogoFilename = v
				}
			}
		case "emailLogoBorderRadius":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.EmailLogoBorderRadius = v
				}
			}
		case "faviconFilename":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.FaviconFilename = v
				}
			}
		case "stripePublishableKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.StripePublishableKey = v
				}
			}
		case "stripeSecretKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.StripeSecretKey = v
				}
			}
		case "stripeWebhookSecret":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.StripeWebhookSecret = v
				}
			}
		case "stripeBillingPortalConfigurationId":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.StripeBillingPortalConfigurationId = v
				}
			}
		case "stripePriceId":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.StripePriceId = v
				}
			}
		case "baseUrl":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.BaseUrl = v
				}
			}
		case "iosAppStoreUrl":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.IOSAppStoreURL = v
				}
			}
		case "androidPlayStoreUrl":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.AndroidPlayStoreURL = v
				}
			}
		case "transcriptionConfig":
			var cfg TranscriptionConfig
			if err := json.Unmarshal([]byte(value.String), &cfg); err == nil {
				options.TranscriptionConfig = cfg
			}
		case "openAIIntegration":
			var cfg OpenAIIntegration
			if err := json.Unmarshal([]byte(value.String), &cfg); err == nil {
				options.OpenAIIntegration = cfg
			}
		case "audioStorage":
			var raw map[string]any
			if err := json.Unmarshal([]byte(value.String), &raw); err == nil {
				applyAudioStorageFromMap(&options.AudioStorage, raw)
			}
		case "t911Connection":
			_ = json.Unmarshal([]byte(value.String), &options.T911)
		case "mappingIntegration":
			var raw map[string]any
			if err := json.Unmarshal([]byte(value.String), &raw); err == nil {
				applyMappingIntegrationFromMap(&options.MappingIntegration, raw)
			}
		case "autoLearnToneSetConfig":
			var raw map[string]json.RawMessage
			if err := json.Unmarshal([]byte(value.String), &raw); err == nil {
				var cfg AutoLearnToneSetConfig
				if err := json.Unmarshal([]byte(value.String), &cfg); err == nil {
					options.AutoLearnToneSetConfig = cfg
				}
				legacy := map[string]any{}
				var legacyKey, legacyURL string
				if b, ok := raw["openAIAPIKey"]; ok {
					_ = json.Unmarshal(b, &legacyKey)
					if legacyKey != "" {
						legacy["openAIAPIKey"] = legacyKey
					}
				}
				if b, ok := raw["openAIAPIURL"]; ok {
					_ = json.Unmarshal(b, &legacyURL)
					if legacyURL != "" {
						legacy["openAIAPIURL"] = legacyURL
					}
				}
				migrateLegacyOpenAIIntegration(options, legacy)
			}
		case "transcriptParserConfig":
			var cfg TranscriptConfig
			if err := json.Unmarshal([]byte(value.String), &cfg); err == nil {
				options.TranscriptParserConfig = cfg
			}
		case "transcriptionEnhancement":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.TranscriptionEnhancement = v
				}
			}
		case "alertRetentionDays":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.AlertRetentionDays = uint(v)
				}
			}
		case "transcriptionFailureThreshold":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.TranscriptionFailureThreshold = uint(v)
				}
			}
		case "toneDetectionIssueThreshold":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.ToneDetectionIssueThreshold = uint(v)
				}
			}
		case "noAudioThresholdMinutes":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.NoAudioThresholdMinutes = uint(v)
				}
			}
		case "noAudioMultiplier":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.NoAudioMultiplier = v
				}
			}
		case "systemHealthAlertsEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.SystemHealthAlertsEnabled = v
				}
			}
		case "transcriptionFailureAlertsEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.TranscriptionFailureAlertsEnabled = v
				}
			}
		case "toneDetectionAlertsEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.ToneDetectionAlertsEnabled = v
				}
			}
		case "noAudioAlertsEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.NoAudioAlertsEnabled = v
				}
			}
		case "transcriptionFailureTimeWindow":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.TranscriptionFailureTimeWindow = uint(v)
				}
			}
		case "toneDetectionTimeWindow":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.ToneDetectionTimeWindow = uint(v)
				}
			}
		case "noAudioTimeWindow":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.NoAudioTimeWindow = uint(v)
				}
			}
		case "noAudioHistoricalDataDays":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.NoAudioHistoricalDataDays = uint(v)
				}
			}
		case "transcriptionFailureRepeatMinutes":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.TranscriptionFailureRepeatMinutes = uint(v)
				}
			}
		case "toneDetectionRepeatMinutes":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.ToneDetectionRepeatMinutes = uint(v)
				}
			}
		case "noAudioRepeatMinutes":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.NoAudioRepeatMinutes = uint(v)
				}
			}
		case "dispatchAlertSound":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				if v, ok := f.(string); ok {
					options.DispatchAlertSound = v
				}
			}
		case "diskSpaceAlertPercent":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.DiskSpaceAlertPercent = uint(v)
				}
			}
		case "sdrtrunkOfflineRepeatMinutes":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.SdrtrunkOfflineRepeatMinutes = uint(v)
				}
			}
		case "relayServerURL":
			// Ignored — always app.thinlineradio.com (see getRelayServerURL).
		case "relayServerAPIKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.RelayServerAPIKey = v
				}
			}
		case "relayAccountUsername":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.RelayAccountUsername = v
				}
			}
		case "relayAccountRefreshToken":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.RelayAccountRefreshToken = v
				}
			}
		case "subscriptionBundles":
			var bundles []SubscriptionBundle
			if err = json.Unmarshal([]byte(value.String), &bundles); err == nil {
				options.SubscriptionBundles = bundles
			}
		case "nominatimGatewayURL":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.NominatimGatewayURL = v
				}
			}
		case "nominatimSubscriptionStatus":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.NominatimSubscriptionStatus = v
				}
			}
		case "relayListenerEmailsInitialSyncDone":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.RelayListenerEmailsInitialSyncDone = v
				}
			}
		case "relayOwnerUnlockedPublicClient":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.RelayOwnerUnlockedPublicClient = v
				}
			}
		case "audioEncryptionEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.AudioEncryptionEnabled = v
				}
			}
		case "maxDownloadsPerWindow":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.MaxDownloadsPerWindow = uint(v)
				}
			}
		case "downloadWindowMinutes":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.DownloadWindowMinutes = uint(v)
				}
			}
		case "hydraAPIKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.HydraAPIKey = v
				}
			}
		case "hydraTranscriptionEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.HydraTranscriptionEnabled = v
				}
			}
		case "radioReferenceAPIKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.RadioReferenceAPIKey = v
				}
			}
		case "adminLocalhostOnly":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.AdminLocalhostOnly = v
				}
			}
		case "adminPasswordLoginDisabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.AdminPasswordLoginDisabled = v
				}
			}
		case "adminAllowedIPs":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.AdminAllowedIPs = v
				}
			}
		case "configSyncEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.ConfigSyncEnabled = v
				}
			}
		case "configSyncPath":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.ConfigSyncPath = v
				}
			}
		case "configSyncFileName":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.ConfigSyncFileName = sanitizeConfigSyncFileName(v)
				}
			}
		case "turnstileEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.TurnstileEnabled = v
				}
			}
		case "turnstileSiteKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.TurnstileSiteKey = v
				}
			}
		case "turnstileSecretKey":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case string:
					options.TurnstileSecretKey = v
				}
			}
		case "reconnectionEnabled":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case bool:
					options.ReconnectionEnabled = v
				}
			}
		case "reconnectionGracePeriod":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.ReconnectionGracePeriod = uint(v)
				}
			}
		case "reconnectionMaxBufferSize":
			if err = json.Unmarshal([]byte(value.String), &f); err == nil {
				switch v := f.(type) {
				case float64:
					options.ReconnectionMaxBufferSize = uint(v)
				}
			}
		}
	}

	options.RelayServerURL = getRelayServerURL()

	options.AutoLearnToneSetConfig.normalize()
	if migrateLegacyAutoLearnToneDurations(&options.AutoLearnToneSetConfig) {
		cfg := options.AutoLearnToneSetConfig
		if err := options.WriteKey(db, "autoLearnToneSetConfig", cfg, func() {
			options.AutoLearnToneSetConfig = cfg
		}); err != nil {
			return formatError(err, "autoLearnToneSetConfig migration")
		}
	}

	// The admin form always saves a tone sound, so an empty one means the new-pin
	// settings were never saved. Fill in the defaults here so a later save of a
	// single setting (such as turning the tone off) is not overridden by them.
	if strings.TrimSpace(options.MappingIntegration.NewPinToneSound) == "" {
		options.MappingIntegration.NewPinFlashSeconds = 5
		options.MappingIntegration.NewPinToneEnabled = true
		options.MappingIntegration.NewPinToneSound = "quiet"
	}

	if !options.MappingIntegration.IncidentMappingEnabledConfigured {
		options.MappingIntegration.IncidentMappingEnabled = detectIncidentMappingAlreadySetup(db)
		options.MappingIntegration.IncidentMappingEnabledConfigured = true
		// Persist while Options.Read still holds the mutex (WriteKey would deadlock).
		if b, err := json.Marshal(options.MappingIntegration); err == nil {
			valStr := string(b)
			res, err := db.Sql.Exec(`UPDATE "options" SET "value" = $1 WHERE "key" = $2`, valStr, "mappingIntegration")
			if err != nil {
				return formatError(err, "incidentMappingEnabled migration")
			}
			if n, _ := res.RowsAffected(); n == 0 {
				if _, err = db.Sql.Exec(`INSERT INTO "options" ("key", "value") VALUES ($1, $2)`, "mappingIntegration", valStr); err != nil {
					return formatError(err, "incidentMappingEnabled migration insert")
				}
			}
		}
	}

	return nil
}

func (options *Options) Write(db *Database) error {
	var (
		err error
		res sql.Result
		tx  *sql.Tx
	)
	options.mutex.Lock()
	defer options.mutex.Unlock()

	formatError := errorFormatter("options", "write")

	var setErr error
	set := func(key string, val any) {
		if setErr != nil {
			return
		}
		var marshaled []byte
		if marshaled, err = json.Marshal(val); err != nil {
			setErr = formatError(err, "")
			return
		}
		valStr := string(marshaled)
		query := `UPDATE "options" SET "value" = $1 WHERE "key" = $2`
		if res, err = tx.Exec(query, valStr, key); err != nil {
			setErr = formatError(err, query)
			return
		}
		if i, err := res.RowsAffected(); err == nil && i == 0 {
			query = `INSERT INTO "options" ("key", "value") VALUES ($1, $2)`
			if _, err = tx.Exec(query, key, valStr); err != nil {
				setErr = formatError(err, query)
			}
		}
	}

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	set("adminPassword", options.adminPassword)
	set("adminPasswordNeedChange", options.adminPasswordNeedChange)
	set("audioConversion", options.AudioConversion)
	set("autoPopulate", options.AutoPopulate)
	set("branding", options.Branding)
	set("uiAccentColor", options.UIAccentColor)
	set("defaultSystemDelay", options.DefaultSystemDelay)
	set("disableDuplicateDetection", options.DisableDuplicateDetection)
	set("duplicateDetectionTimeFrame", options.DuplicateDetectionTimeFrame)
	set("duplicateTimestampWindow", options.DuplicateTimestampWindow)
	set("duplicateRadioTimestampWindow", options.DuplicateRadioTimestampWindow)
	set("email", options.Email)
	set("keypadBeeps", options.KeypadBeeps)
	set("maxClients", options.MaxClients)
	set("playbackGoesLive", options.PlaybackGoesLive)
	set("pruneDays", options.PruneDays)
	set("pruneTime", options.PruneTime)
	set("timeZone", options.TimeZone)
	set("secret", options.secret)
	set("showListenersCount", options.ShowListenersCount)
	set("sortTalkgroups", options.SortTalkgroups)
	set("time12hFormat", options.Time12hFormat)
	set("radioReferenceEnabled", options.RadioReferenceEnabled)
	set("radioReferenceUsername", options.RadioReferenceUsername)
	set("radioReferencePassword", options.RadioReferencePassword)
	set("userRegistrationEnabled", options.UserRegistrationEnabled)
	set("requireListenerSignIn", options.RequireListenerSignIn)
	set("recordListenerVisits", options.RecordListenerVisits)
	set("publicRegistrationEnabled", options.PublicRegistrationEnabled)
	set("publicRegistrationMode", options.PublicRegistrationMode)
	set("emailVerificationRequired", options.EmailVerificationRequired)
	set("centralManagementEnabled", options.CentralManagementEnabled)
	set("centralManagementURL", options.CentralManagementURL)
	set("centralManagementAPIKey", options.CentralManagementAPIKey)
	set("centralManagementServerName", options.CentralManagementServerName)
	set("centralManagementServerID", options.CentralManagementServerID)
	set("stripePaywallEnabled", options.StripePaywallEnabled)
	set("stripeAllowPromotionCodes", options.StripeAllowPromotionCodes)
	set("stripeCollectReferral", options.StripeCollectReferral)
	set("emailServiceEnabled", options.EmailServiceEnabled)
	set("emailServiceApiKey", options.EmailServiceApiKey)
	set("emailServiceDomain", options.EmailServiceDomain)
	set("emailServiceTemplateId", options.EmailServiceTemplateId)
	set("emailProvider", options.EmailProvider)
	set("emailSmtpFromEmail", options.EmailSmtpFromEmail)
	set("emailSmtpFromName", options.EmailSmtpFromName)
	set("emailSendGridApiKey", options.EmailSendGridAPIKey)
	set("emailMailgunApiKey", options.EmailMailgunAPIKey)
	set("emailMailgunDomain", options.EmailMailgunDomain)
	set("emailMailgunApiBase", options.EmailMailgunAPIBase)
	set("emailSmtpHost", options.EmailSmtpHost)
	set("emailSmtpPort", options.EmailSmtpPort)
	set("emailSmtpUsername", options.EmailSmtpUsername)
	set("emailSmtpPassword", options.EmailSmtpPassword)
	set("emailSmtpUseTLS", options.EmailSmtpUseTLS)
	set("emailSmtpSkipVerify", options.EmailSmtpSkipVerify)
	set("emailLogoFilename", options.EmailLogoFilename)
	set("emailLogoBorderRadius", options.EmailLogoBorderRadius)
	set("faviconFilename", options.FaviconFilename)
	set("stripePublishableKey", options.StripePublishableKey)
	set("stripeSecretKey", options.StripeSecretKey)
	set("stripeWebhookSecret", options.StripeWebhookSecret)
	set("stripeBillingPortalConfigurationId", options.StripeBillingPortalConfigurationId)
	set("stripeGracePeriodDays", options.StripeGracePeriodDays)
	set("stripePriceId", options.StripePriceId)
	set("baseUrl", options.BaseUrl)
	set("iosAppStoreUrl", options.IOSAppStoreURL)
	set("androidPlayStoreUrl", options.AndroidPlayStoreURL)
	set("alertRetentionDays", options.AlertRetentionDays)
	set("transcriptionFailureThreshold", options.TranscriptionFailureThreshold)
	set("toneDetectionIssueThreshold", options.ToneDetectionIssueThreshold)
	set("noAudioThresholdMinutes", options.NoAudioThresholdMinutes)
	set("noAudioMultiplier", options.NoAudioMultiplier)
	set("systemHealthAlertsEnabled", options.SystemHealthAlertsEnabled)
	set("transcriptionFailureAlertsEnabled", options.TranscriptionFailureAlertsEnabled)
	set("toneDetectionAlertsEnabled", options.ToneDetectionAlertsEnabled)
	set("noAudioAlertsEnabled", options.NoAudioAlertsEnabled)
	set("transcriptionFailureTimeWindow", options.TranscriptionFailureTimeWindow)
	set("toneDetectionTimeWindow", options.ToneDetectionTimeWindow)
	set("noAudioTimeWindow", options.NoAudioTimeWindow)
	set("noAudioHistoricalDataDays", options.NoAudioHistoricalDataDays)
	set("transcriptionFailureRepeatMinutes", options.TranscriptionFailureRepeatMinutes)
	set("toneDetectionRepeatMinutes", options.ToneDetectionRepeatMinutes)
	set("noAudioRepeatMinutes", options.NoAudioRepeatMinutes)
	set("relayServerURL", getRelayServerURL())
	set("relayServerAPIKey", options.RelayServerAPIKey)
	set("relayAccountUsername", options.RelayAccountUsername)
	set("relayAccountRefreshToken", options.RelayAccountRefreshToken)
	set("subscriptionBundles", options.SubscriptionBundles)
	set("nominatimGatewayURL", options.NominatimGatewayURL)
	set("nominatimSubscriptionStatus", options.NominatimSubscriptionStatus)
	set("relayListenerEmailsInitialSyncDone", options.RelayListenerEmailsInitialSyncDone)
	set("relayOwnerUnlockedPublicClient", options.RelayOwnerUnlockedPublicClient)
	set("audioEncryptionEnabled", options.AudioEncryptionEnabled)
	set("maxDownloadsPerWindow", options.MaxDownloadsPerWindow)
	set("downloadWindowMinutes", options.DownloadWindowMinutes)
	set("hydraAPIKey", options.HydraAPIKey)
	set("hydraTranscriptionEnabled", options.HydraTranscriptionEnabled)
	set("radioReferenceAPIKey", options.RadioReferenceAPIKey)
	set("adminLocalhostOnly", options.AdminLocalhostOnly)
	set("adminPasswordLoginDisabled", options.AdminPasswordLoginDisabled)
	set("adminAllowedIPs", options.AdminAllowedIPs)
	set("configSyncEnabled", options.ConfigSyncEnabled)
	set("configSyncPath", options.ConfigSyncPath)
	set("configSyncFileName", options.ConfigSyncFileName)
	set("turnstileEnabled", options.TurnstileEnabled)
	set("turnstileSiteKey", options.TurnstileSiteKey)
	set("turnstileSecretKey", options.TurnstileSecretKey)
	set("reconnectionEnabled", options.ReconnectionEnabled)
	set("reconnectionGracePeriod", options.ReconnectionGracePeriod)
	set("reconnectionMaxBufferSize", options.ReconnectionMaxBufferSize)
	// Persist entire transcription config as a single JSON blob
	set("transcriptionConfig", options.TranscriptionConfig)
	set("openAIIntegration", options.OpenAIIntegration)
	set("audioStorage", options.AudioStorage)
	set("mappingIntegration", options.MappingIntegration)
	set("autoLearnToneSetConfig", options.AutoLearnToneSetConfig)
	set("transcriptionEnhancement", options.TranscriptionEnhancement)
	set("transcriptParserConfig", options.TranscriptParserConfig)

	if setErr != nil {
		tx.Rollback()
		return setErr
	}

	if err = tx.Commit(); err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	return nil
}

// ApplyPartial merges the provided keys over the current options and persists.
// Only keys present in `partial` change; every other option keeps its current
// value (unlike FromMap, which resets missing keys to defaults). Nested objects
// (transcriptionConfig, openAIIntegration, autoLearnToneSetConfig) are deep-merged
// so a partial nested update does not drop sibling fields.
//
// This is the single entry point used by the API-driven admin UI to save one or
// more option fields at a time. Callers should trigger EmitConfig() afterwards so
// live clients pick up the change.
func (options *Options) ApplyPartial(db *Database, partial map[string]any) error {
	options.mutex.Lock()
	currentJSON, err := json.Marshal(options)
	options.mutex.Unlock()
	if err != nil {
		return fmt.Errorf("options ApplyPartial marshal: %w", err)
	}

	merged := map[string]any{}
	if err := json.Unmarshal(currentJSON, &merged); err != nil {
		return fmt.Errorf("options ApplyPartial unmarshal: %w", err)
	}

	for k, v := range partial {
		if existing, ok := merged[k].(map[string]any); ok {
			if incoming, ok := v.(map[string]any); ok {
				for ik, iv := range incoming {
					existing[ik] = iv
				}
				merged[k] = existing
				continue
			}
		}
		merged[k] = v
	}

	// Keep nested transcriptionConfig.enabled aligned with the flat admin toggle
	// so marshal→merge→FromMap never leaves a stale nested enabled value.
	if v, ok := partial["transcriptionEnabled"]; ok {
		if tc, ok := merged["transcriptionConfig"].(map[string]any); ok {
			tc["enabled"] = v
			merged["transcriptionConfig"] = tc
		}
	}

	// FromMap mutates the same Options in place, only overwriting fields it knows
	// about; unhandled fields (e.g. transcriptParserConfig) keep their values.
	secretsBefore := options.transcriptionSecretSnapshot()
	options.FromMap(merged)
	if changes := describeSecretChanges(secretsBefore, options.transcriptionSecretSnapshot()); len(changes) > 0 {
		log.Printf("options: API key changed via options patch: %s", strings.Join(changes, ", "))
	}

	return options.Write(db)
}

// OptionsPatchTouchesTranscription reports whether a partial options update requires
// restarting the transcription worker queue. The active provider and its credentials
// are fixed when the queue is created; changing them via PATCH must restart the queue
// without clearing stored settings for other providers.
//
// A geminiAPIKey/geminiModel-only nested update does not restart the queue unless
// Gemini is currently the active STT provider — the key is also used for non-STT
// features (e.g. location suggest) and may be saved from External Integrations
// without enabling transcription.
func OptionsPatchTouchesTranscription(partial map[string]any) bool {
	return OptionsPatchTouchesTranscriptionWithCurrent(partial, nil)
}

// OptionsPatchTouchesTranscriptionWithCurrent is like OptionsPatchTouchesTranscription
// but uses current options to decide whether Gemini credential-only patches need a
// queue restart.
func OptionsPatchTouchesTranscriptionWithCurrent(partial map[string]any, current *Options) bool {
	if partial == nil {
		return false
	}
	if _, ok := partial["transcriptionEnabled"]; ok {
		return true
	}
	tc, ok := partial["transcriptionConfig"].(map[string]any)
	if !ok {
		if _, present := partial["transcriptionConfig"]; present {
			return true
		}
		return false
	}
	onlyGeminiCreds := len(tc) > 0
	for k := range tc {
		if k != "geminiAPIKey" && k != "geminiModel" {
			onlyGeminiCreds = false
			break
		}
	}
	if onlyGeminiCreds {
		if current == nil {
			return false
		}
		if !current.TranscriptionConfig.Enabled {
			return false
		}
		return strings.EqualFold(strings.TrimSpace(current.TranscriptionConfig.Provider), "gemini") ||
			strings.EqualFold(strings.TrimSpace(current.TranscriptionConfig.BackupProvider), "gemini")
	}
	return true
}

// OptionsPatchTouchesNoAudioMonitoring reports whether a partial options update
// requires restarting per-system and per-API-key no-audio monitor goroutines.
func OptionsPatchTouchesNoAudioMonitoring(partial map[string]any) bool {
	if partial == nil {
		return false
	}
	for _, key := range []string{"systemHealthAlertsEnabled", "noAudioAlertsEnabled", "noAudioRepeatMinutes"} {
		if _, ok := partial[key]; ok {
			return true
		}
	}
	return false
}

// WriteKey writes a single options key directly to the database and updates
// the in-memory value via the provided setter function.  This avoids the
// bulk Options.Write overwriting keys that are managed by dedicated endpoints.
func (options *Options) WriteKey(db *Database, key string, val any, setInMemory func()) error {
	valJSON, err := json.Marshal(val)
	if err != nil {
		return fmt.Errorf("options WriteKey marshal: %w", err)
	}
	valStr := string(valJSON)

	res, err := db.Sql.Exec(`UPDATE "options" SET "value" = $1 WHERE "key" = $2`, valStr, key)
	if err != nil {
		return fmt.Errorf("options WriteKey update: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err = db.Sql.Exec(`INSERT INTO "options" ("key", "value") VALUES ($1, $2)`, key, valStr); err != nil {
			return fmt.Errorf("options WriteKey insert: %w", err)
		}
	}

	options.mutex.Lock()
	setInMemory()
	options.mutex.Unlock()
	return nil
}

const (
	defaultIOSAppStoreURL     = "https://apps.apple.com/us/app/ohiorsn/id6740734031"
	defaultAndroidPlayStoreURL = "https://play.google.com/store/apps/details?id=com.thinlinedynamicsolutions.ohiorsn"
)

func (o *Options) EffectiveIOSAppStoreURL() string {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if s := strings.TrimSpace(o.IOSAppStoreURL); s != "" {
		return s
	}
	return defaultIOSAppStoreURL
}

func (o *Options) EffectiveAndroidPlayStoreURL() string {
	o.mutex.Lock()
	defer o.mutex.Unlock()
	if s := strings.TrimSpace(o.AndroidPlayStoreURL); s != "" {
		return s
	}
	return defaultAndroidPlayStoreURL
}
