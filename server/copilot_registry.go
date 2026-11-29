// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"fmt"
	"strings"
)

// copilotAdminRoute is an allowlisted admin/API path the assistant may invoke.
type copilotAdminRoute struct {
	ID          string
	Method      string
	Path        string
	Write       bool
	Description string
}

func copilotAdminRouteRegistry() []copilotAdminRoute {
	return []copilotAdminRoute{
		// Config / options
		{ID: "get_config", Method: "GET", Path: "/api/admin/config", Description: "Full admin config export (prefer narrower tools)"},
		{ID: "patch_options", Method: "PATCH", Path: "/api/admin/options", Write: true, Description: "Partial options update"},
		{ID: "get_apikeys", Method: "GET", Path: "/api/admin/apikeys", Description: "List API keys"},
		{ID: "save_apikeys", Method: "PUT", Path: "/api/admin/apikeys", Write: true, Description: "Replace API keys list"},
		{ID: "get_tags", Method: "GET", Path: "/api/admin/tags", Description: "List tags"},
		{ID: "save_tags", Method: "PUT", Path: "/api/admin/tags", Write: true, Description: "Replace tags"},
		{ID: "get_talkgroup_groups", Method: "GET", Path: "/api/admin/talkgroup-groups", Description: "List talkgroup groups"},
		{ID: "save_talkgroup_groups", Method: "PUT", Path: "/api/admin/talkgroup-groups", Write: true, Description: "Replace talkgroup groups"},
		{ID: "get_downstreams", Method: "GET", Path: "/api/admin/downstreams", Description: "List downstreams"},
		{ID: "save_downstreams", Method: "PUT", Path: "/api/admin/downstreams", Write: true, Description: "Replace downstreams"},
		{ID: "get_dirwatch", Method: "GET", Path: "/api/admin/dirwatch", Description: "List dirwatch entries"},
		{ID: "save_dirwatch", Method: "PUT", Path: "/api/admin/dirwatch", Write: true, Description: "Replace dirwatch"},
		{ID: "save_system", Method: "PUT", Path: "/api/admin/systems/save", Write: true, Description: "Save one system"},
		{ID: "systems_order", Method: "PUT", Path: "/api/admin/systems/order", Write: true, Description: "Reorder systems"},
		{ID: "fs_browse", Method: "GET", Path: "/api/admin/fs/browse", Description: "Browse server filesystem folders"},
		{ID: "search_logs", Method: "POST", Path: "/api/admin/logs", Description: "Search logs"},
		{ID: "get_system_health", Method: "GET", Path: "/api/admin/systemhealth", Description: "System health alerts"},
		{ID: "get_sdrtrunk_health", Method: "GET", Path: "/api/admin/sdrtrunk-health", Description: "SDRTrunk health reports"},
		{ID: "sdrtrunk_command", Method: "POST", Path: "/api/admin/sdrtrunk-command", Description: "Send a command to a connected SDRTrunk"},
		{ID: "purge", Method: "POST", Path: "/api/admin/purge", Write: true, Description: "Purge data (destructive)"},
		{ID: "stripe_sync", Method: "POST", Path: "/api/admin/stripe-sync", Write: true, Description: "Stripe sync"},
		// Users / groups
		{ID: "list_users", Method: "GET", Path: "/api/admin/users", Description: "List users"},
		{ID: "create_user", Method: "POST", Path: "/api/admin/users/create", Write: true, Description: "Create user"},
		{ID: "bulk_delete_users", Method: "POST", Path: "/api/admin/users/bulk-delete", Write: true, Description: "Bulk delete users"},
		// Mapping
		{ID: "mapping_config", Method: "GET", Path: "/api/admin/mapping/config", Description: "Incident mapping config"},
		{ID: "mapping_data", Method: "GET", Path: "/api/admin/mapping/data", Description: "Mapping system data"},
		{ID: "mapping_boundaries_stats", Method: "GET", Path: "/api/admin/mapping/boundaries/stats", Description: "Boundary stats"},
		{ID: "mapping_tone_set_locations", Method: "GET", Path: "/api/admin/mapping/tone-set-locations", Description: "Tone-set locations"},
		{ID: "mapping_apply_tone_set_locations", Method: "POST", Path: "/api/admin/mapping/apply-tone-set-locations", Write: true, Description: "Apply tone-set locations"},
		{ID: "mapping_suggest_tone_set_locations", Method: "POST", Path: "/api/admin/mapping/suggest-tone-set-locations", Description: "Suggest tone-set locations"},
		{ID: "mapping_talkgroup_locations", Method: "GET", Path: "/api/admin/mapping/talkgroup-locations", Description: "Talkgroup locations"},
		{ID: "mapping_apply_talkgroup_locations", Method: "POST", Path: "/api/admin/mapping/apply-talkgroup-locations", Write: true, Description: "Apply talkgroup locations"},
		{ID: "mapping_suggest_talkgroup_locations", Method: "POST", Path: "/api/admin/mapping/suggest-talkgroup-locations", Description: "Suggest talkgroup locations"},
		{ID: "mapping_regeocode", Method: "POST", Path: "/api/admin/mapping/regeocode/", Write: true, Description: "Regeocode a mapped call"},
		// Unit aliases
		{ID: "unit_alias_suggestions", Method: "GET", Path: "/api/admin/unit-alias-suggestions", Description: "Unit alias suggestions"},
		{ID: "unit_alias_apply", Method: "POST", Path: "/api/admin/unit-alias-suggestions/", Write: true, Description: "Apply/reject unit alias suggestion"},
		{ID: "unit_alias_history_scan", Method: "POST", Path: "/api/admin/unit-alias-history-scan", Write: true, Description: "Scan history for unit aliases"},
		// Transcript review
		{ID: "transcript_review", Method: "GET", Path: "/api/admin/transcript-review", Description: "Transcript review queue"},
		{ID: "transcript_review_call", Method: "GET", Path: "/api/admin/transcript-review/", Description: "Transcript review call detail/actions"},
		{ID: "transcript_parser", Method: "GET", Path: "/api/admin/transcript-parser", Description: "Transcript parser config"},
		// System settings
		{ID: "system_retention", Method: "GET", Path: "/api/admin/system-retention-settings", Description: "Per-system retention"},
		{ID: "system_retention_save", Method: "PUT", Path: "/api/admin/system-retention-settings", Write: true, Description: "Save retention settings"},
		{ID: "system_dupe_detection", Method: "GET", Path: "/api/admin/system-duplicate-detection-settings", Description: "Duplicate detection settings"},
		{ID: "system_dupe_detection_save", Method: "PUT", Path: "/api/admin/system-duplicate-detection-settings", Write: true, Description: "Save duplicate detection"},
		{ID: "system_no_audio", Method: "PUT", Path: "/api/admin/system-no-audio-settings", Write: true, Description: "Per-system no-audio settings"},
		{ID: "system_health_alert_settings", Method: "GET", Path: "/api/admin/system-health-alert-settings", Description: "Health alert settings"},
		{ID: "system_health_alert_settings_save", Method: "PUT", Path: "/api/admin/system-health-alert-settings", Write: true, Description: "Save health alert settings"},
		// Relay
		{ID: "relay_account_status", Method: "GET", Path: "/api/admin/relay-account/status", Description: "Relay account status"},
		{ID: "relay_suspension", Method: "GET", Path: "/api/admin/relay-suspension", Description: "Relay suspension status"},
		{ID: "relay_unlock_public", Method: "POST", Path: "/api/admin/relay-unlock-public-client", Write: true, Description: "Unlock public client"},
		{ID: "relay_billing_catalog", Method: "GET", Path: "/api/admin/relay-billing/catalog", Description: "Relay billing catalog"},
		// Call natures
		{ID: "list_call_natures", Method: "GET", Path: "/api/call-natures", Description: "List call natures"},
		{ID: "create_call_nature", Method: "POST", Path: "/api/call-natures", Write: true, Description: "Create call nature"},
		{ID: "call_nature", Method: "GET", Path: "/api/call-natures/", Description: "Get/update/delete one call nature"},
		{ID: "call_nature_phrase_suggestions", Method: "GET", Path: "/api/call-nature-phrase-suggestions", Description: "Call nature phrase suggestions"},
		{ID: "call_nature_phrase_apply", Method: "POST", Path: "/api/call-nature-phrase-suggestions/", Write: true, Description: "Apply/reject phrase suggestion"},
		{ID: "call_nature_phrase_scan", Method: "POST", Path: "/api/call-nature-phrase-scan", Write: true, Description: "Scan transcripts for phrase suggestions"},
		// Transcription
		{ID: "transcription_failures", Method: "GET", Path: "/api/admin/transcription-failures", Description: "Transcription failures"},
		{ID: "reset_transcription_failures", Method: "POST", Path: "/api/admin/transcription-failures", Write: true, Description: "Reset transcription failures"},
	}
}

// copilotCompactActionIndex lists every API route the server registers so the
// model starts each chat knowing the whole surface.
func copilotCompactActionIndex() string {
	copilotLoadSource()
	var b strings.Builder
	b.WriteString("Every API route on this server (path [methods] handler@file:line). Read the handler with read_code before calling an unfamiliar route:\n")
	for _, r := range copilotAPIRoutes {
		if copilotAPIPathDenied(r.Path) {
			continue
		}
		methods := strings.Join(r.Methods, ",")
		if methods == "" {
			methods = "?"
		}
		fmt.Fprintf(&b, "%s [%s] %s@%s:%d\n", r.Path, methods, r.Handler, r.File, r.Line)
	}
	return b.String()
}
