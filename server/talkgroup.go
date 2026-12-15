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
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type Talkgroup struct {
	Id                      uint64
	Delay                   uint
	Frequency               uint
	GroupIds                []uint64
	Kind                    string
	Label                   string
	Name                    string
	Order                   uint
	TagId                   uint64
	TalkgroupRef            uint
	ToneDetectionEnabled     bool
	ToneSets                 []ToneSet
	// Per-channel ThinLine 911 forwarding (forwards all tone sets for this talkgroup)
	ToneDownstreamEnabled bool   `json:"toneDownstreamEnabled"`
	ToneDownstreamURL     string `json:"toneDownstreamURL"`
	ToneDownstreamAPIKey  string `json:"toneDownstreamAPIKey"`
	// Alert cooldown: suppress repeat notifications on this talkgroup for N seconds after an alert fires.
	// 0 = disabled (default, existing behaviour unchanged).
	AlertCooldownSeconds uint `json:"alertCooldownSeconds"`

	// Cross-talkgroup voice association (Scenario 2).
	// When tones are detected on this talkgroup, the server also watches LinkedVoiceTalkgroupRef for a
	// voice call within LinkedVoiceWindowSeconds. Useful when an agency pages on a dedicated signalling
	// channel (TGID A) but dispatches voice on a separate tactical channel (TGID B).
	// 0 values disable the feature (default, fully backward compatible).
	LinkedVoiceTalkgroupRef      uint `json:"linkedVoiceTalkgroupRef"`
	LinkedVoiceWindowSeconds     uint `json:"linkedVoiceWindowSeconds"`
	LinkedVoiceMinDurationSeconds uint `json:"linkedVoiceMinDurationSeconds"`

	// Admin toggle: false suppresses all alerts & transcription for this talkgroup regardless of user prefs.
	// Default true preserves existing behaviour.
	AlertsEnabled bool `json:"alertsEnabled"`

	// Alerting talkgroup: always transcribe voiced calls, bypassing the minimum call duration.
	AlertingTalkgroup bool `json:"alertingTalkgroup"`

	// AlertEveryCall: on an alerting talkgroup, alert on every voiced call without tone
	// or keyword matching. When false, the talkgroup still transcribes every call but
	// alerts only through keyword alerts. Default true.
	AlertEveryCall bool `json:"alertEveryCall"`

	// Hidden: the channel is removed from the list shown to users and new calls for it
	// are dropped at ingest. The talkgroup row stays, so all existing calls, transcripts
	// and alerts are preserved.
	Hidden bool `json:"hidden"`

	// TranscriptionExclude: never queue STT for this talkgroup (alert-driven or
	// TranscribeAllCalls). Use to opt a channel out when transcribe-all is on.
	TranscriptionExclude bool `json:"transcriptionExclude"`

	// TranscribeOnToneOnly: after local tone detection, only queue STT when a tone
	// set matched (or HasTones). Cuts STT cost on busy channels (issue #387).
	TranscribeOnToneOnly bool `json:"transcribeOnToneOnly"`

	// DuplicateDetectionExclude: skip duplicate-call suppression for this talkgroup
	// (single-site conventional or simplex channels where back-to-back transmissions
	// would otherwise be dropped as duplicates).
	DuplicateDetectionExclude bool `json:"duplicateDetectionExclude"`

	// Custom transcription prompt for this talkgroup. Overrides the system-level and global prompt when non-empty.
	TranscriptionPrompt string `json:"transcriptionPrompt"`

	// When true, observe paging patterns for auto-learn on this talkgroup.
	AutoLearnToneSets bool `json:"autoLearnToneSets"`

	// When true, learn radio unitRef → label mappings on this talkgroup.
	AutoLearnUnitAliases bool `json:"autoLearnUnitAliases"`

	// Days to retain calls; 0 = inherit system retention, then global pruneDays.
	RetentionDays uint `json:"retentionDays"`

	IncidentMapping IncidentMappingConfig `json:"incidentMapping"`
}

func NewTalkgroup() *Talkgroup {
	return &Talkgroup{
		GroupIds:       []uint64{},
		AlertEveryCall: true,
	}
}

// AlertsOnEveryCall reports whether every voiced call on this talkgroup alerts,
// in place of tone and keyword matching.
func (talkgroup *Talkgroup) AlertsOnEveryCall() bool {
	return talkgroup.AlertingTalkgroup && talkgroup.AlertEveryCall
}

func (talkgroup *Talkgroup) FromMap(m map[string]any) *Talkgroup {
	// Handle both "id" and "_id" fields for backward compatibility
	if v, ok := m["id"].(float64); ok {
		talkgroup.Id = uint64(v)
	} else if v, ok := m["_id"].(float64); ok {
		talkgroup.Id = uint64(v)
	}

	switch v := m["delay"].(type) {
	case float64:
		talkgroup.Delay = uint(v)
	}

	switch v := m["frequency"].(type) {
	case float64:
		talkgroup.Frequency = uint(v)
	}

	switch v := m["groupIds"].(type) {
	case []any:
		talkgroup.GroupIds = []uint64{}
		for _, v := range v {
			switch i := v.(type) {
			case float64:
				talkgroup.GroupIds = append(talkgroup.GroupIds, uint64(i))
			}
		}
	}

	switch v := m["type"].(type) {
	case string:
		talkgroup.Kind = v
	}

	switch v := m["label"].(type) {
	case string:
		talkgroup.Label = v
	}

	switch v := m["name"].(type) {
	case string:
		talkgroup.Name = v
	}

	switch v := m["order"].(type) {
	case float64:
		talkgroup.Order = uint(v)
	}

	switch v := m["tagId"].(type) {
	case float64:
		talkgroup.TagId = uint64(v)
	}

	switch v := m["talkgroupRef"].(type) {
	case float64:
		talkgroup.TalkgroupRef = uint(v)
	}

	switch v := m["toneDetectionEnabled"].(type) {
	case bool:
		talkgroup.ToneDetectionEnabled = v
	}

	switch v := m["toneSets"].(type) {
	case string:
		if toneSets, err := ParseToneSets(v); err == nil {
			talkgroup.ToneSets = toneSets
		}
	case []any:
		// Handle array format
		toneSetsJson, _ := json.Marshal(v)
		if toneSets, err := ParseToneSets(string(toneSetsJson)); err == nil {
			talkgroup.ToneSets = toneSets
		}
	}

	// Parse per-channel ThinLine 911 forwarding
	switch v := m["toneDownstreamEnabled"].(type) {
	case bool:
		talkgroup.ToneDownstreamEnabled = v
	}

	switch v := m["toneDownstreamURL"].(type) {
	case string:
		talkgroup.ToneDownstreamURL = v
	}

	switch v := m["toneDownstreamAPIKey"].(type) {
	case string:
		talkgroup.ToneDownstreamAPIKey = v
	}

	switch v := m["alertCooldownSeconds"].(type) {
	case float64:
		talkgroup.AlertCooldownSeconds = uint(v)
	}

	switch v := m["linkedVoiceTalkgroupRef"].(type) {
	case float64:
		talkgroup.LinkedVoiceTalkgroupRef = uint(v)
	}

	switch v := m["linkedVoiceWindowSeconds"].(type) {
	case float64:
		talkgroup.LinkedVoiceWindowSeconds = uint(v)
	}

	switch v := m["linkedVoiceMinDurationSeconds"].(type) {
	case float64:
		talkgroup.LinkedVoiceMinDurationSeconds = uint(v)
	}

	// Parse alertsEnabled (defaults to true — no change in behaviour for existing data)
	switch v := m["alertsEnabled"].(type) {
	case bool:
		talkgroup.AlertsEnabled = v
	default:
		talkgroup.AlertsEnabled = true
	}

	switch v := m["alertingTalkgroup"].(type) {
	case bool:
		talkgroup.AlertingTalkgroup = v
	}

	switch v := m["alertEveryCall"].(type) {
	case bool:
		talkgroup.AlertEveryCall = v
	default:
		talkgroup.AlertEveryCall = true
	}

	switch v := m["hidden"].(type) {
	case bool:
		talkgroup.Hidden = v
	}

	switch v := m["transcriptionExclude"].(type) {
	case bool:
		talkgroup.TranscriptionExclude = v
	}

	switch v := m["transcribeOnToneOnly"].(type) {
	case bool:
		talkgroup.TranscribeOnToneOnly = v
	}

	switch v := m["duplicateDetectionExclude"].(type) {
	case bool:
		talkgroup.DuplicateDetectionExclude = v
	}

	// Parse transcriptionPrompt (empty string = inherit from system or global)
	switch v := m["transcriptionPrompt"].(type) {
	case string:
		talkgroup.TranscriptionPrompt = v
	}

	switch v := m["autoLearnToneSets"].(type) {
	case bool:
		talkgroup.AutoLearnToneSets = v
	}

	switch v := m["autoLearnUnitAliases"].(type) {
	case bool:
		talkgroup.AutoLearnUnitAliases = v
	}

	switch v := m["retentionDays"].(type) {
	case float64:
		talkgroup.RetentionDays = uint(v)
	}

	if v, ok := m["incidentMapping"].(map[string]any); ok {
		applyIncidentMappingFromMap(&talkgroup.IncidentMapping, v)
	}

	return talkgroup
}

func (talkgroup *Talkgroup) MarshalJSON() ([]byte, error) {
	m := map[string]any{
		"id":           talkgroup.Id,
		"groupIds":     talkgroup.GroupIds,
		"label":        talkgroup.Label,
		"name":         talkgroup.Name,
		"talkgroupRef": talkgroup.TalkgroupRef,
	}

	if talkgroup.Delay > 0 {
		m["delay"] = talkgroup.Delay
	}

	if talkgroup.Frequency > 0 {
		m["frequency"] = talkgroup.Frequency
	}

	if len(talkgroup.Kind) > 0 {
		m["type"] = talkgroup.Kind
	}

	if talkgroup.Order > 0 {
		m["order"] = talkgroup.Order
	}

	if talkgroup.TagId > 0 {
		m["tagId"] = talkgroup.TagId
	}

	m["toneDetectionEnabled"] = talkgroup.ToneDetectionEnabled

	if len(talkgroup.ToneSets) > 0 {
		if toneSetsJson, err := SerializeToneSets(talkgroup.ToneSets); err == nil {
			m["toneSets"] = json.RawMessage(toneSetsJson)
		}
	}

	// Include per-channel ThinLine 911 forwarding
	m["toneDownstreamEnabled"] = talkgroup.ToneDownstreamEnabled
	if talkgroup.ToneDownstreamURL != "" {
		m["toneDownstreamURL"] = talkgroup.ToneDownstreamURL
	}
	if talkgroup.ToneDownstreamAPIKey != "" {
		m["toneDownstreamAPIKey"] = talkgroup.ToneDownstreamAPIKey
	}

	m["alertCooldownSeconds"] = talkgroup.AlertCooldownSeconds
	m["linkedVoiceTalkgroupRef"] = talkgroup.LinkedVoiceTalkgroupRef
	m["linkedVoiceWindowSeconds"] = talkgroup.LinkedVoiceWindowSeconds
	m["linkedVoiceMinDurationSeconds"] = talkgroup.LinkedVoiceMinDurationSeconds
	m["alertsEnabled"] = talkgroup.AlertsEnabled
	m["transcriptionPrompt"] = talkgroup.TranscriptionPrompt
	m["autoLearnToneSets"] = talkgroup.AutoLearnToneSets
	m["autoLearnUnitAliases"] = talkgroup.AutoLearnUnitAliases
	m["alertingTalkgroup"] = talkgroup.AlertingTalkgroup
	m["alertEveryCall"] = talkgroup.AlertEveryCall
	m["hidden"] = talkgroup.Hidden
	m["transcriptionExclude"] = talkgroup.TranscriptionExclude
	m["transcribeOnToneOnly"] = talkgroup.TranscribeOnToneOnly
	m["duplicateDetectionExclude"] = talkgroup.DuplicateDetectionExclude

	if talkgroup.RetentionDays > 0 {
		m["retentionDays"] = talkgroup.RetentionDays
	}

	m["incidentMapping"] = incidentMappingToMap(talkgroup.IncidentMapping)

	return json.Marshal(m)
}

type TalkgroupMap map[string]any

type Talkgroups struct {
	List  []*Talkgroup
	mutex sync.Mutex

	// deferredRemovals are removed talkgroups the last WriteTx kept because
	// they still had calls.
	deferredRemovals []uint64
}

func (talkgroups *Talkgroups) takeDeferredRemovals() []uint64 {
	talkgroups.mutex.Lock()
	defer talkgroups.mutex.Unlock()
	ids := talkgroups.deferredRemovals
	talkgroups.deferredRemovals = nil
	return ids
}

func NewTalkgroups() *Talkgroups {
	return &Talkgroups{
		List:  []*Talkgroup{},
		mutex: sync.Mutex{},
	}
}

func (talkgroups *Talkgroups) FromMap(f []any) *Talkgroups {
	talkgroups.mutex.Lock()
	defer talkgroups.mutex.Unlock()

	talkgroups.List = []*Talkgroup{}

	for _, r := range f {
		switch m := r.(type) {
		case map[string]any:
			talkgroup := NewTalkgroup().FromMap(m)
			talkgroups.List = append(talkgroups.List, talkgroup)
		}
	}

	return talkgroups
}

func (talkgroups *Talkgroups) GetTalkgroupById(id uint64) (system *Talkgroup, ok bool) {
	talkgroups.mutex.Lock()
	defer talkgroups.mutex.Unlock()

	for _, talkgroup := range talkgroups.List {
		if talkgroup.Id == id {
			return talkgroup, true
		}
	}

	return nil, false
}

func (talkgroups *Talkgroups) GetTalkgroupByLabel(label string) (talkgroup *Talkgroup, ok bool) {
	talkgroups.mutex.Lock()
	defer talkgroups.mutex.Unlock()

	for _, talkgroup := range talkgroups.List {
		if talkgroup.Label == label {
			return talkgroup, true
		}
	}

	return nil, false
}

func (talkgroups *Talkgroups) GetTalkgroupByRef(ref uint) (talkgroup *Talkgroup, ok bool) {
	talkgroups.mutex.Lock()
	defer talkgroups.mutex.Unlock()

	for _, talkgroup := range talkgroups.List {
		if talkgroup.TalkgroupRef == ref {
			return talkgroup, true
		}
	}

	return nil, false
}

func (talkgroups *Talkgroups) ReadTx(tx *sql.Tx, systemId uint64, dbType string) error {
	var (
		err   error
		query string
		rows  *sql.Rows

		groupIds string
	)

	talkgroups.mutex.Lock()
	defer talkgroups.mutex.Unlock()

	talkgroups.List = []*Talkgroup{}

	formatError := errorFormatter("talkgroups", "read")

	if dbType == DbTypePostgresql {
		query = fmt.Sprintf(`SELECT t."talkgroupId", t."delay", t."frequency", t."label", t."name", t."order", t."tagId", t."talkgroupRef", t."type", t."toneDetectionEnabled", t."toneSets", t."preferredApiKeyId", t."excludeFromPreferredSite", t."toneDownstreamEnabled", t."toneDownstreamURL", t."toneDownstreamAPIKey", t."alertCooldownSeconds", t."linkedVoiceTalkgroupRef", t."linkedVoiceWindowSeconds", t."linkedVoiceMinDurationSeconds", t."alertsEnabled", t."transcriptionPrompt", t."autoLearnToneSets", t."alertingTalkgroup", t."alertEveryCall", t."autoLearnUnitAliases", t."retentionDays", t."hidden", COALESCE(t."transcriptionExclude", false), COALESCE(t."transcribeOnToneOnly", false), COALESCE(t."duplicateDetectionExclude", false), STRING_AGG(CAST(COALESCE(tg."groupId", 0) AS text), ',') FROM "talkgroups" AS t LEFT JOIN "talkgroupGroups" AS tg ON tg."talkgroupId" = t."talkgroupId" WHERE t."systemId" = %d GROUP BY t."talkgroupId", t."preferredApiKeyId", t."excludeFromPreferredSite", t."toneDownstreamEnabled", t."toneDownstreamURL", t."toneDownstreamAPIKey", t."alertCooldownSeconds", t."linkedVoiceTalkgroupRef", t."linkedVoiceWindowSeconds", t."linkedVoiceMinDurationSeconds", t."alertsEnabled", t."transcriptionPrompt", t."autoLearnToneSets", t."alertingTalkgroup", t."alertEveryCall", t."autoLearnUnitAliases", t."retentionDays", t."hidden", t."transcriptionExclude", t."transcribeOnToneOnly", t."duplicateDetectionExclude"`, systemId)

	} else {
		query = fmt.Sprintf(`SELECT t."talkgroupId", t."delay", t."frequency", t."label", t."name", t."order", t."tagId", t."talkgroupRef", t."type", t."toneDetectionEnabled", t."toneSets", t."preferredApiKeyId", t."excludeFromPreferredSite", t."toneDownstreamEnabled", t."toneDownstreamURL", t."toneDownstreamAPIKey", t."alertCooldownSeconds", t."linkedVoiceTalkgroupRef", t."linkedVoiceWindowSeconds", t."linkedVoiceMinDurationSeconds", t."alertsEnabled", t."transcriptionPrompt", t."autoLearnToneSets", t."alertingTalkgroup", t."alertEveryCall", t."autoLearnUnitAliases", t."retentionDays", t."hidden", COALESCE(t."transcriptionExclude", 0), COALESCE(t."transcribeOnToneOnly", 0), COALESCE(t."duplicateDetectionExclude", 0), GROUP_CONCAT(COALESCE(tg."groupId", 0)) FROM "talkgroups" AS t LEFT JOIN "talkgroupGroups" AS tg ON tg."talkgroupId" = t."talkgroupId" WHERE t."systemId" = %d GROUP BY t."talkgroupId"`, systemId)
	}

	if rows, err = tx.Query(query); err != nil {
		return formatError(err, query)
	}

	for rows.Next() {
		talkgroup := NewTalkgroup()
		var toneSetsJson string
		var preferredApiKeyUnused sql.NullInt64
		var excludePreferredUnused bool

		if err = rows.Scan(&talkgroup.Id, &talkgroup.Delay, &talkgroup.Frequency, &talkgroup.Label, &talkgroup.Name, &talkgroup.Order, &talkgroup.TagId, &talkgroup.TalkgroupRef, &talkgroup.Kind, &talkgroup.ToneDetectionEnabled, &toneSetsJson, &preferredApiKeyUnused, &excludePreferredUnused, &talkgroup.ToneDownstreamEnabled, &talkgroup.ToneDownstreamURL, &talkgroup.ToneDownstreamAPIKey, &talkgroup.AlertCooldownSeconds, &talkgroup.LinkedVoiceTalkgroupRef, &talkgroup.LinkedVoiceWindowSeconds, &talkgroup.LinkedVoiceMinDurationSeconds, &talkgroup.AlertsEnabled, &talkgroup.TranscriptionPrompt, &talkgroup.AutoLearnToneSets, &talkgroup.AlertingTalkgroup, &talkgroup.AlertEveryCall, &talkgroup.AutoLearnUnitAliases, &talkgroup.RetentionDays, &talkgroup.Hidden, &talkgroup.TranscriptionExclude, &talkgroup.TranscribeOnToneOnly, &talkgroup.DuplicateDetectionExclude, &groupIds); err != nil {
			break
		}

		// Parse tone sets
		if toneSetsJson != "" && toneSetsJson != "[]" {
			if toneSets, err := ParseToneSets(toneSetsJson); err == nil {
				talkgroup.ToneSets = toneSets
			}
		}

		for _, s := range strings.Split(groupIds, ",") {
			if i, err := strconv.Atoi(s); err == nil && i > 0 {
				talkgroup.GroupIds = append(talkgroup.GroupIds, uint64(i))
			}
		}

		talkgroups.List = append(talkgroups.List, talkgroup)
	}

	rows.Close()

	if err != nil {
		return formatError(err, "")
	}

	// Stable sort: primary by Order, secondary by Id to ensure consistent ordering
	sort.SliceStable(talkgroups.List, func(i int, j int) bool {
		if talkgroups.List[i].Order != talkgroups.List[j].Order {
			return talkgroups.List[i].Order < talkgroups.List[j].Order
		}
		// Secondary sort by talkgroup ID for stable ordering
		return talkgroups.List[i].Id < talkgroups.List[j].Id
	})

	return nil
}

func (talkgroups *Talkgroups) WriteTx(tx *sql.Tx, systemId uint64, dbType string) error {
	var (
		err   error
		query string
		res   sql.Result
		rows  *sql.Rows

		talkgroupGroupIds = []uint64{}
		talkgroupIds      = []uint64{}
	)

	talkgroups.mutex.Lock()
	defer talkgroups.mutex.Unlock()

	formatError := errorFormatter("talkgroups", "writetx")

	talkgroups.deferredRemovals = nil
	storedRefs := map[uint64]uint{}
	stored := map[uint64]bool{}

	query = fmt.Sprintf(`SELECT "talkgroupId", "talkgroupRef" FROM "talkgroups" WHERE "systemId" = %d`, systemId)
	if rows, err = tx.Query(query); err != nil {
		return formatError(err, query)
	}

	for rows.Next() {
		var talkgroupId uint64
		var talkgroupRef uint
		if err = rows.Scan(&talkgroupId, &talkgroupRef); err != nil {
			break
		}
		storedRefs[talkgroupId] = talkgroupRef
		stored[talkgroupId] = true
		remove := true
		for _, talkgroup := range talkgroups.List {
			if talkgroupId == 0 || talkgroup.Id == talkgroupId {
				remove = false
				break
			}
		}
		if remove {
			talkgroupIds = append(talkgroupIds, talkgroupId)
		}
	}

	rows.Close()

	if err != nil {
		return formatError(err, "")
	}

	// Deleting a talkgroup cascades to its calls, so talkgroups that still have
	// calls are left for a background purge instead of being deleted here.
	talkgroupIds = adoptRemovedTalkgroupRefs(talkgroups.List, talkgroupIds, storedRefs, stored)
	if talkgroupIds, talkgroups.deferredRemovals, err = splitTalkgroupsWithCalls(tx, talkgroupIds); err != nil {
		return formatError(err, "")
	}

	if len(talkgroupIds) > 0 {
		if b, err := json.Marshal(talkgroupIds); err == nil {
			in := strings.ReplaceAll(strings.ReplaceAll(string(b), "[", "("), "]", ")")

			query = fmt.Sprintf(`DELETE FROM "talkgroups" WHERE "talkgroupId" IN %s`, in)
			if _, err = tx.Exec(query); err != nil {
				return formatError(err, query)
			}

			query = fmt.Sprintf(`DELETE FROM "talkgroupGroups" WHERE "talkgroupId" IN %s`, in)
			if _, err = tx.Exec(query); err != nil {
				return formatError(err, query)
			}
		}
	}

	for _, talkgroup := range talkgroups.List {
		var count uint

		if talkgroup.Id > 0 {
			query = fmt.Sprintf(`SELECT COUNT(*) FROM "talkgroups" WHERE "talkgroupId" = %d`, talkgroup.Id)
			if err = tx.QueryRow(query).Scan(&count); err != nil {
				break
			}
		}

		// Validate that tagId exists - if not, use first available tag or "Untagged"
		var tagExists uint
		var validTagId uint64 = talkgroup.TagId
		if talkgroup.TagId > 0 {
			query = fmt.Sprintf(`SELECT COUNT(*) FROM "tags" WHERE "tagId" = %d`, talkgroup.TagId)
			if err = tx.QueryRow(query).Scan(&tagExists); err != nil {
				break
			}
			if tagExists == 0 {
				// Tag doesn't exist, try to get "Untagged" tag
				query = `SELECT "tagId" FROM "tags" WHERE "label" = 'Untagged' LIMIT 1`
				err = tx.QueryRow(query).Scan(&validTagId)
				if err == sql.ErrNoRows {
					// "Untagged" doesn't exist, get first available tag
					query = `SELECT "tagId" FROM "tags" ORDER BY "tagId" LIMIT 1`
					err = tx.QueryRow(query).Scan(&validTagId)
					if err == sql.ErrNoRows {
						// No tags exist at all - this should not happen if tags are written first
						// but we'll skip this talkgroup to avoid foreign key violation
						continue
					} else if err != nil {
						break
					}
				} else if err != nil {
					break
				}
			}
		} else {
			// TagId is 0 or invalid, try to get "Untagged" tag
			query = `SELECT "tagId" FROM "tags" WHERE "label" = 'Untagged' LIMIT 1`
			err = tx.QueryRow(query).Scan(&validTagId)
			if err == sql.ErrNoRows {
				// "Untagged" doesn't exist, get first available tag
				query = `SELECT "tagId" FROM "tags" ORDER BY "tagId" LIMIT 1`
				err = tx.QueryRow(query).Scan(&validTagId)
				if err == sql.ErrNoRows {
					// No tags exist at all - skip this talkgroup
					continue
				} else if err != nil {
					break
				}
			} else if err != nil {
				break
			}
		}

		// Serialize tone sets
		toneSetsJson := "[]"
		if len(talkgroup.ToneSets) > 0 {
			if json, err := SerializeToneSets(talkgroup.ToneSets); err == nil {
				toneSetsJson = json
			}
		}

		preferredApiKeyIdSQL := "NULL"

		if count == 0 {
			if talkgroup.Id > 0 {
				// Preserve the explicit ID when inserting
				query = fmt.Sprintf(`INSERT INTO "talkgroups" ("talkgroupId", "delay", "frequency", "label", "name", "order", "systemId", "tagId", "talkgroupRef", "type", "toneDetectionEnabled", "toneSets", "preferredApiKeyId", "excludeFromPreferredSite", "toneDownstreamEnabled", "toneDownstreamURL", "toneDownstreamAPIKey", "alertCooldownSeconds", "linkedVoiceTalkgroupRef", "linkedVoiceWindowSeconds", "linkedVoiceMinDurationSeconds", "alertsEnabled", "transcriptionPrompt", "autoLearnToneSets", "alertingTalkgroup", "alertEveryCall", "autoLearnUnitAliases", "retentionDays", "hidden", "transcriptionExclude", "transcribeOnToneOnly", "duplicateDetectionExclude") VALUES (%d, %d, %d, '%s', '%s', %d, %d, %d, %d, '%s', %t, '%s', %s, %t, %t, '%s', '%s', %d, %d, %d, %d, %t, '%s', %t, %t, %t, %t, %d, %t, %t, %t, %t)`, talkgroup.Id, talkgroup.Delay, talkgroup.Frequency, escapeQuotes(talkgroup.Label), escapeQuotes(talkgroup.Name), talkgroup.Order, systemId, validTagId, talkgroup.TalkgroupRef, talkgroup.Kind, talkgroup.ToneDetectionEnabled, escapeQuotes(toneSetsJson), preferredApiKeyIdSQL, false, talkgroup.ToneDownstreamEnabled, escapeQuotes(talkgroup.ToneDownstreamURL), escapeQuotes(talkgroup.ToneDownstreamAPIKey), talkgroup.AlertCooldownSeconds, talkgroup.LinkedVoiceTalkgroupRef, talkgroup.LinkedVoiceWindowSeconds, talkgroup.LinkedVoiceMinDurationSeconds, talkgroup.AlertsEnabled, escapeQuotes(talkgroup.TranscriptionPrompt), talkgroup.AutoLearnToneSets, talkgroup.AlertingTalkgroup, talkgroup.AlertEveryCall, talkgroup.AutoLearnUnitAliases, talkgroup.RetentionDays, talkgroup.Hidden, talkgroup.TranscriptionExclude, talkgroup.TranscribeOnToneOnly, talkgroup.DuplicateDetectionExclude)
			} else {
				// Let database assign auto-increment ID
				query = fmt.Sprintf(`INSERT INTO "talkgroups" ("delay", "frequency", "label", "name", "order", "systemId", "tagId", "talkgroupRef", "type", "toneDetectionEnabled", "toneSets", "preferredApiKeyId", "excludeFromPreferredSite", "toneDownstreamEnabled", "toneDownstreamURL", "toneDownstreamAPIKey", "alertCooldownSeconds", "linkedVoiceTalkgroupRef", "linkedVoiceWindowSeconds", "linkedVoiceMinDurationSeconds", "alertsEnabled", "transcriptionPrompt", "autoLearnToneSets", "alertingTalkgroup", "alertEveryCall", "autoLearnUnitAliases", "retentionDays", "hidden", "transcriptionExclude", "transcribeOnToneOnly", "duplicateDetectionExclude") VALUES (%d, %d, '%s', '%s', %d, %d, %d, %d, '%s', %t, '%s', %s, %t, %t, '%s', '%s', %d, %d, %d, %d, %t, '%s', %t, %t, %t, %t, %d, %t, %t, %t, %t)`, talkgroup.Delay, talkgroup.Frequency, escapeQuotes(talkgroup.Label), escapeQuotes(talkgroup.Name), talkgroup.Order, systemId, validTagId, talkgroup.TalkgroupRef, talkgroup.Kind, talkgroup.ToneDetectionEnabled, escapeQuotes(toneSetsJson), preferredApiKeyIdSQL, false, talkgroup.ToneDownstreamEnabled, escapeQuotes(talkgroup.ToneDownstreamURL), escapeQuotes(talkgroup.ToneDownstreamAPIKey), talkgroup.AlertCooldownSeconds, talkgroup.LinkedVoiceTalkgroupRef, talkgroup.LinkedVoiceWindowSeconds, talkgroup.LinkedVoiceMinDurationSeconds, talkgroup.AlertsEnabled, escapeQuotes(talkgroup.TranscriptionPrompt), talkgroup.AutoLearnToneSets, talkgroup.AlertingTalkgroup, talkgroup.AlertEveryCall, talkgroup.AutoLearnUnitAliases, talkgroup.RetentionDays, talkgroup.Hidden, talkgroup.TranscriptionExclude, talkgroup.TranscribeOnToneOnly, talkgroup.DuplicateDetectionExclude)
			}

			if dbType == DbTypePostgresql {
				query = query + ` RETURNING "talkgroupId"`

				if err = tx.QueryRow(query).Scan(&talkgroup.Id); err != nil {
					break
				}

			} else {
				if res, err = tx.Exec(query); err == nil {
					if id, err := res.LastInsertId(); err == nil {
						talkgroup.Id = uint64(id)
					}
				} else {
					break
				}
			}

		} else {
			// Serialize tone sets (already done above, but we're in else block so need to recalculate)
			toneSetsJson := "[]"
			if len(talkgroup.ToneSets) > 0 {
				if json, err := SerializeToneSets(talkgroup.ToneSets); err == nil {
					toneSetsJson = json
				}
			}
			// preferredApiKeyIdSQL is already calculated above
			query = fmt.Sprintf(`UPDATE "talkgroups" SET "delay" = %d, "frequency" = %d, "label" = '%s', "name" = '%s', "order" = %d, "tagId" = %d, "talkgroupRef" = %d, "type" = '%s', "toneDetectionEnabled" = %t, "toneSets" = '%s', "preferredApiKeyId" = %s, "excludeFromPreferredSite" = %t, "toneDownstreamEnabled" = %t, "toneDownstreamURL" = '%s', "toneDownstreamAPIKey" = '%s', "alertCooldownSeconds" = %d, "linkedVoiceTalkgroupRef" = %d, "linkedVoiceWindowSeconds" = %d, "linkedVoiceMinDurationSeconds" = %d, "alertsEnabled" = %t, "transcriptionPrompt" = '%s', "autoLearnToneSets" = %t, "alertingTalkgroup" = %t, "alertEveryCall" = %t, "autoLearnUnitAliases" = %t, "retentionDays" = %d, "hidden" = %t, "transcriptionExclude" = %t, "transcribeOnToneOnly" = %t, "duplicateDetectionExclude" = %t WHERE "talkgroupId" = %d`, talkgroup.Delay, talkgroup.Frequency, escapeQuotes(talkgroup.Label), escapeQuotes(talkgroup.Name), talkgroup.Order, validTagId, talkgroup.TalkgroupRef, talkgroup.Kind, talkgroup.ToneDetectionEnabled, escapeQuotes(toneSetsJson), preferredApiKeyIdSQL, false, talkgroup.ToneDownstreamEnabled, escapeQuotes(talkgroup.ToneDownstreamURL), escapeQuotes(talkgroup.ToneDownstreamAPIKey), talkgroup.AlertCooldownSeconds, talkgroup.LinkedVoiceTalkgroupRef, talkgroup.LinkedVoiceWindowSeconds, talkgroup.LinkedVoiceMinDurationSeconds, talkgroup.AlertsEnabled, escapeQuotes(talkgroup.TranscriptionPrompt), talkgroup.AutoLearnToneSets, talkgroup.AlertingTalkgroup, talkgroup.AlertEveryCall, talkgroup.AutoLearnUnitAliases, talkgroup.RetentionDays, talkgroup.Hidden, talkgroup.TranscriptionExclude, talkgroup.TranscribeOnToneOnly, talkgroup.DuplicateDetectionExclude, talkgroup.Id)
			if _, err = tx.Exec(query); err != nil {
				break
			}
		}

		query = fmt.Sprintf(`SELECT "groupId", "talkgroupGroupId" FROM "talkgroupGroups" WHERE "talkgroupId" = %d`, talkgroup.Id)
		if rows, err = tx.Query(query); err != nil {
			break
		}

		for rows.Next() {
			var (
				groupId          uint64
				talkgroupGroupId uint64
			)
			if err = rows.Scan(&groupId, &talkgroupGroupId); err != nil {
				break
			}
			remove := true
			for _, id := range talkgroup.GroupIds {
				if id == 0 || id == groupId {
					remove = false
					break
				}
			}
			if remove {
				talkgroupGroupIds = append(talkgroupGroupIds, talkgroupGroupId)
			}
		}

		rows.Close()

		if err != nil {
			return formatError(err, "")
		}

		if len(talkgroupGroupIds) > 0 {
			if b, err := json.Marshal(talkgroupGroupIds); err == nil {
				in := strings.ReplaceAll(strings.ReplaceAll(string(b), "[", "("), "]", ")")
				query = fmt.Sprintf(`DELETE FROM "talkgroupGroups" WHERE "talkgroupGroupId" IN %s`, in)
				if _, err = tx.Exec(query); err != nil {
					return formatError(err, query)
				}
			}
		}

		for _, groupId := range talkgroup.GroupIds {
			// groupId == 0 means the group was not yet persisted (race during auto-populate).
			// Skip it to avoid a foreign-key violation; the next call will write it correctly.
			if groupId == 0 {
				continue
			}

			var groupExists uint
			query = fmt.Sprintf(`SELECT COUNT(*) FROM "groups" WHERE "groupId" = %d`, groupId)
			if err = tx.QueryRow(query).Scan(&groupExists); err != nil {
				break
			}
			if groupExists == 0 {
				continue
			}

			query = fmt.Sprintf(`SELECT COUNT(*) FROM "talkgroupGroups" WHERE "talkgroupId" = %d AND "groupId" = %d`, talkgroup.Id, groupId)
			if err = tx.QueryRow(query).Scan(&count); err != nil {
				break
			}

			if count == 0 {
				query = fmt.Sprintf(`INSERT INTO "talkgroupGroups" ("groupId", "talkgroupId") VALUES (%d, %d)`, groupId, talkgroup.Id)
				if _, err = tx.Exec(query); err != nil {
					break
				}
			}
		}

		// If the groupId inner loop encountered an error (e.g. FK violation on a deleted
		// group), break out of the outer talkgroup loop immediately.  Without this break,
		// the outer loop would continue running queries on a transaction that PostgreSQL
		// has already marked aborted (SQLSTATE 25P02), masking the real error.
		if err != nil {
			break
		}
	}

	if err != nil {
		return formatError(err, query)
	}

	return nil
}

type TalkgroupsMap []TalkgroupMap
