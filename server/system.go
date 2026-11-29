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
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type System struct {
	Id                      uint64
	AutoPopulate            bool
	Blacklists              Blacklists
	Delay                   uint
	Kind                    string
	Label                   string
	Order                   uint
	Sites                   *Sites
	SystemRef               uint
	Talkgroups              *Talkgroups
	Units                   *Units
	NoAudioAlertsEnabled    bool    // Enable no-audio alerts for this system
	NoAudioThresholdMinutes uint    // Minutes without audio before alerting
	RetentionDays           uint    // Days to retain calls; 0 = use global pruneDays
	DuplicateDetectionEnabled bool  // Per-system duplicate suppression; default true when global is on
	AlertsEnabled           bool    // Admin toggle: false suppresses all alerts & transcription for this system
	// When true (default), talkgroups created by auto-populate get alertsEnabled true; when false, they are created with alerts off.
	AutoPopulateAlertsEnabled bool `json:"autoPopulateAlertsEnabled"`
	// When true, heard unit refs + labels from calls are merged into this system's unit list (independent of AutoPopulate).
	AutoPopulateUnits bool `json:"autoPopulateUnits"`
	TranscriptionPrompt string // Custom Whisper/AssemblyAI prompt; overrides the global prompt when non-empty
	// When true, talkgroups with autoLearnToneSets may observe paging patterns for admin review emails.
	AutoLearnToneSets              bool     `json:"autoLearnToneSets"`
	AutoLearnToneSetsTagIds        []uint64 `json:"autoLearnToneSetsTagIds"`
	AutoLearnToneSetsAutoOffDays   uint     `json:"autoLearnToneSetsAutoOffDays"`
	AutoLearnToneSetsExpiresAt     int64    `json:"autoLearnToneSetsExpiresAt"`
	// Bulk tone detection rollout: enable tone detection on talkgroups with selected tags.
	BulkToneDetectionEnabled     bool     `json:"bulkToneDetectionEnabled"`
	BulkToneDetectionTagIds      []uint64 `json:"bulkToneDetectionTagIds"`
	// Deprecated: bulk tone detection no longer auto-expires; kept for DB compat.
	BulkToneDetectionAutoOffDays uint  `json:"bulkToneDetectionAutoOffDays"`
	BulkToneDetectionExpiresAt   int64 `json:"bulkToneDetectionExpiresAt"`
	// When true, talkgroups with autoLearnUnitAliases may learn radio unitRef → label mappings.
	AutoLearnUnitAliases            bool     `json:"autoLearnUnitAliases"`
	AutoLearnUnitAliasesTagIds      []uint64 `json:"autoLearnUnitAliasesTagIds"`
	AutoLearnUnitAliasesAutoOffDays uint     `json:"autoLearnUnitAliasesAutoOffDays"` // 0 = no auto-off
	AutoLearnUnitAliasesExpiresAt   int64    `json:"autoLearnUnitAliasesExpiresAt"`   // unix ms
	IncidentMapping                 IncidentMappingConfig `json:"incidentMapping"`
	// A main system takes uploads and hands each call to the subsystem that owns its
	// talkgroup. Listeners never see it.
	IsMain bool
	// Database IDs of the main systems this subsystem is under.
	ParentIds []uint64
	// For a subsystem under more than one main system: which main system each
	// talkgroup belongs to. Talkgroups left out route from every main system.
	TalkgroupNetworks map[uint]uint64
	RadioReference    RadioReferenceLink
}

func NewSystem() *System {
	return &System{
		Sites:      NewSites(),
		Talkgroups: NewTalkgroups(),
		Units:      NewUnits(),
	}
}

func (system *System) FromMap(m map[string]any) *System {
	// Handle both "id" and "_id" fields for backward compatibility
	if v, ok := m["id"].(float64); ok {
		system.Id = uint64(v)
	} else if v, ok := m["_id"].(float64); ok {
		system.Id = uint64(v)
	}

	switch v := m["autoPopulate"].(type) {
	case bool:
		system.AutoPopulate = v
	}

	switch v := m["blacklists"].(type) {
	case string:
		system.Blacklists = Blacklists(v)
	}

	switch v := m["delay"].(type) {
	case float64:
		system.Delay = uint(v)
	}

	switch v := m["type"].(type) {
	case string:
		system.Kind = v
	}

	switch v := m["label"].(type) {
	case string:
		system.Label = v
	}

	switch v := m["order"].(type) {
	case float64:
		system.Order = uint(v)
	}

	switch v := m["sites"].(type) {
	case []any:
		system.Sites.FromMap(v)
	}

	switch v := m["systemRef"].(type) {
	case float64:
		system.SystemRef = uint(v)
	}

	switch v := m["talkgroups"].(type) {
	case []any:
		system.Talkgroups.FromMap(v)
	}

	switch v := m["units"].(type) {
	case []any:
		system.Units.FromMap(v)
	}

	// Parse noAudioAlertsEnabled (defaults to true if not specified)
	switch v := m["noAudioAlertsEnabled"].(type) {
	case bool:
		system.NoAudioAlertsEnabled = v
	default:
		system.NoAudioAlertsEnabled = true // Default to enabled
	}

	// Parse noAudioThresholdMinutes (defaults to 30 if not specified)
	switch v := m["noAudioThresholdMinutes"].(type) {
	case float64:
		system.NoAudioThresholdMinutes = uint(v)
	default:
		system.NoAudioThresholdMinutes = 30 // Default to 30 minutes
	}

	switch v := m["retentionDays"].(type) {
	case float64:
		system.RetentionDays = uint(v)
	}

	switch v := m["duplicateDetectionEnabled"].(type) {
	case bool:
		system.DuplicateDetectionEnabled = v
	default:
		system.DuplicateDetectionEnabled = true
	}

	// Parse alertsEnabled (defaults to true — no change in behaviour for existing data)
	switch v := m["alertsEnabled"].(type) {
	case bool:
		system.AlertsEnabled = v
	default:
		system.AlertsEnabled = true
	}

	// Parse autoPopulateAlertsEnabled (defaults true — new autopop TGs allow alerts unless disabled)
	switch v := m["autoPopulateAlertsEnabled"].(type) {
	case bool:
		system.AutoPopulateAlertsEnabled = v
	default:
		system.AutoPopulateAlertsEnabled = true
	}

	// Parse autoPopulateUnits (defaults false — persist heard units only when explicitly enabled)
	switch v := m["autoPopulateUnits"].(type) {
	case bool:
		system.AutoPopulateUnits = v
	default:
		system.AutoPopulateUnits = false
	}

	// Parse transcriptionPrompt (empty string = use global prompt)
	switch v := m["transcriptionPrompt"].(type) {
	case string:
		system.TranscriptionPrompt = v
	}

	switch v := m["autoLearnToneSets"].(type) {
	case bool:
		system.AutoLearnToneSets = v
	}
	switch v := m["autoLearnToneSetsAutoOffDays"].(type) {
	case float64:
		system.AutoLearnToneSetsAutoOffDays = uint(v)
	}
	switch v := m["autoLearnToneSetsExpiresAt"].(type) {
	case float64:
		system.AutoLearnToneSetsExpiresAt = int64(v)
	}
	switch v := m["autoLearnToneSetsTagIds"].(type) {
	case []any:
		for _, item := range v {
			if f, ok := item.(float64); ok && f > 0 {
				system.AutoLearnToneSetsTagIds = append(system.AutoLearnToneSetsTagIds, uint64(f))
			}
		}
	case string:
		system.AutoLearnToneSetsTagIds = parseBulkToneTagIds(v)
	}

	switch v := m["bulkToneDetectionEnabled"].(type) {
	case bool:
		system.BulkToneDetectionEnabled = v
	}
	switch v := m["bulkToneDetectionAutoOffDays"].(type) {
	case float64:
		system.BulkToneDetectionAutoOffDays = uint(v)
	}
	switch v := m["bulkToneDetectionExpiresAt"].(type) {
	case float64:
		system.BulkToneDetectionExpiresAt = int64(v)
	}
	switch v := m["bulkToneDetectionTagIds"].(type) {
	case []any:
		for _, item := range v {
			if f, ok := item.(float64); ok && f > 0 {
				system.BulkToneDetectionTagIds = append(system.BulkToneDetectionTagIds, uint64(f))
			}
		}
	case string:
		system.BulkToneDetectionTagIds = parseBulkToneTagIds(v)
	}

	switch v := m["autoLearnUnitAliases"].(type) {
	case bool:
		system.AutoLearnUnitAliases = v
	}
	switch v := m["autoLearnUnitAliasesAutoOffDays"].(type) {
	case float64:
		system.AutoLearnUnitAliasesAutoOffDays = uint(v)
	}
	switch v := m["autoLearnUnitAliasesExpiresAt"].(type) {
	case float64:
		system.AutoLearnUnitAliasesExpiresAt = int64(v)
	}
	switch v := m["autoLearnUnitAliasesTagIds"].(type) {
	case []any:
		for _, item := range v {
			if f, ok := item.(float64); ok && f > 0 {
				system.AutoLearnUnitAliasesTagIds = append(system.AutoLearnUnitAliasesTagIds, uint64(f))
			}
		}
	case string:
		system.AutoLearnUnitAliasesTagIds = parseBulkToneTagIds(v)
	}

	if v, ok := m["incidentMapping"].(map[string]any); ok {
		applyIncidentMappingFromMap(&system.IncidentMapping, v)
	}

	routingFromMap(system, m)

	return system
}

func (system *System) MarshalJSON() ([]byte, error) {
	m := map[string]any{
		"id":           system.Id,
		"autoPopulate": system.AutoPopulate,
		"label":        system.Label,
		"sites":        system.Sites.List,
		"systemRef":    system.SystemRef,
		"talkgroups":   system.Talkgroups.List,
		"units":        system.Units.List,
	}

	if len(system.Blacklists) > 0 {
		m["blacklists"] = system.Blacklists
	}

	if system.Delay > 0 {
		m["delay"] = system.Delay
	}

	if len(system.Kind) > 0 {
		m["type"] = system.Kind
	}

	if system.Order > 0 {
		m["order"] = system.Order
	}

	// Always include noAudioAlertsEnabled
	m["noAudioAlertsEnabled"] = system.NoAudioAlertsEnabled

	// Always include noAudioThresholdMinutes
	m["noAudioThresholdMinutes"] = system.NoAudioThresholdMinutes

	if system.RetentionDays > 0 {
		m["retentionDays"] = system.RetentionDays
	}

	m["duplicateDetectionEnabled"] = system.DuplicateDetectionEnabled

	// Always include alertsEnabled
	m["alertsEnabled"] = system.AlertsEnabled

	// Always include autoPopulateAlertsEnabled
	m["autoPopulateAlertsEnabled"] = system.AutoPopulateAlertsEnabled

	// Always include autoPopulateUnits (default off — merge heard units into system config when true)
	m["autoPopulateUnits"] = system.AutoPopulateUnits

	// Always include transcriptionPrompt (empty string is valid — means "use global")
	m["transcriptionPrompt"] = system.TranscriptionPrompt

	m["autoLearnToneSets"] = system.AutoLearnToneSets
	m["autoLearnToneSetsTagIds"] = system.AutoLearnToneSetsTagIds
	m["autoLearnToneSetsAutoOffDays"] = system.AutoLearnToneSetsAutoOffDays
	if system.AutoLearnToneSetsExpiresAt > 0 {
		m["autoLearnToneSetsExpiresAt"] = system.AutoLearnToneSetsExpiresAt
	}
	m["bulkToneDetectionEnabled"] = system.BulkToneDetectionEnabled
	m["bulkToneDetectionTagIds"] = system.BulkToneDetectionTagIds
	m["bulkToneDetectionAutoOffDays"] = system.BulkToneDetectionAutoOffDays
	if system.BulkToneDetectionExpiresAt > 0 {
		m["bulkToneDetectionExpiresAt"] = system.BulkToneDetectionExpiresAt
	}

	m["autoLearnUnitAliases"] = system.AutoLearnUnitAliases
	m["autoLearnUnitAliasesTagIds"] = system.AutoLearnUnitAliasesTagIds
	m["autoLearnUnitAliasesAutoOffDays"] = system.AutoLearnUnitAliasesAutoOffDays
	if system.AutoLearnUnitAliasesExpiresAt > 0 {
		m["autoLearnUnitAliasesExpiresAt"] = system.AutoLearnUnitAliasesExpiresAt
	}

	m["incidentMapping"] = incidentMappingToMap(system.IncidentMapping)
	routingToMap(system, m)

	return json.Marshal(m)
}

type SystemMap map[string]any

type Systems struct {
	List   []*System
	mutex  sync.RWMutex
	routes map[uint64]map[uint]*System
}

func NewSystems() *Systems {
	return &Systems{
		List:  []*System{},
		mutex: sync.RWMutex{},
	}
}

func (systems *Systems) FromMap(f []any) *Systems {
	systems.mutex.Lock()
	defer systems.mutex.Unlock()

	systems.List = []*System{}

	for _, r := range f {
		switch m := r.(type) {
		case map[string]any:
			system := NewSystem()
			system.FromMap(m)
			systems.List = append(systems.List, system)
		}
	}
	systems.buildRoutesLocked()

	return systems
}

func (systems *Systems) GetNewSystemRef() uint {
	systems.mutex.Lock()
	defer systems.mutex.Unlock()

NextRef:
	for i := uint(1); i < 2e16; i++ {
		for _, s := range systems.List {
			if s.SystemRef == i {
				continue NextRef
			}
		}
		return i
	}
	return 0
}

func (systems *Systems) GetSystemById(id uint64) (system *System, ok bool) {
	systems.mutex.RLock()
	defer systems.mutex.RUnlock()

	for _, system := range systems.List {
		if system.Id == id {
			return system, true
		}
	}

	return nil, false
}

// getSystemByIdInternal is an internal helper that doesn't use mutex (caller must hold lock)
func (systems *Systems) getSystemByIdInternal(id uint64) (system *System, ok bool) {
	for _, system := range systems.List {
		if system.Id == id {
			return system, true
		}
	}

	return nil, false
}

func (systems *Systems) GetSystemByLabel(label string) (system *System, ok bool) {
	systems.mutex.RLock()
	defer systems.mutex.RUnlock()

	for _, system := range systems.List {
		if system.Label == label {
			return system, true
		}
	}

	return nil, false
}

func (systems *Systems) GetSystemByRef(ref uint) (system *System, ok bool) {
	systems.mutex.RLock()
	defer systems.mutex.RUnlock()

	for _, system := range systems.List {
		if system.SystemRef == ref {
			return system, true
		}
	}

	return nil, false
}

func (systems *Systems) GetScopedSystems(client *Client, groups *Groups, tags *Tags, sortTalkgroups bool) SystemsMap {
	var (
		rawSystems = []System{}
		systemsMap = SystemsMap{}
	)

	user := client.User

	// Resolve group memberships; visible scope is the UNION.
	// Anonymous clients with free groups use those groups as the ceiling
	// (empty membership would otherwise mean All systems).
	var memberGroups []*UserGroup
	if client.Controller != nil {
		if user != nil {
			memberGroups = client.Controller.userGroups(user)
		} else if client.ListenLink != nil || client.Controller.allowAnonymousFreeListening() {
			memberGroups = client.Controller.anonymousScope(client.ListenLink)
		}
	}

	// Helper: a system is allowed when the user has no groups, or ANY group grants it.
	isSystemAllowed := func(systemRef uint) bool {
		if len(memberGroups) == 0 {
			return true
		}
		for _, g := range memberGroups {
			if g.HasSystemAccess(uint64(systemRef)) {
				return true
			}
		}
		return false
	}

	// Helper: a talkgroup is allowed when the user has no groups, or ANY group grants it.
	groupAllowsTalkgroup := func(systemRef uint, talkgroupRef uint) bool {
		if len(memberGroups) == 0 {
			return true
		}
		for _, g := range memberGroups {
			if g.HasTalkgroupAccess(uint64(systemRef), talkgroupRef) {
				return true
			}
		}
		return false
	}

	// Helper function to filter talkgroups based on group restrictions (union)
	filterTalkgroupsByGroup := func(system *System) *System {
		if len(memberGroups) == 0 {
			return system
		}

		filteredSystem := *system
		filteredSystem.Talkgroups = NewTalkgroups()

		for _, tg := range system.Talkgroups.List {
			if groupAllowsTalkgroup(system.SystemRef, tg.TalkgroupRef) {
				filteredSystem.Talkgroups.List = append(filteredSystem.Talkgroups.List, tg)
			}
		}

		return &filteredSystem
	}

	if user == nil || user.systemsData == nil {
		// No user-level restrictions, but still need to check group restrictions
		for _, system := range systems.List {
			if isSystemAllowed(system.SystemRef) {
				filteredSystem := filterTalkgroupsByGroup(system)
				rawSystems = append(rawSystems, *filteredSystem)
			}
		}

	} else {
		switch v := user.systemsData.(type) {
		case nil:
			// No user-level restrictions, but still need to check group restrictions
			for _, system := range systems.List {
				if isSystemAllowed(system.SystemRef) {
					filteredSystem := filterTalkgroupsByGroup(system)
					rawSystems = append(rawSystems, *filteredSystem)
				}
			}

		case string:
			if strings.TrimSpace(v) == "" || v == "*" {
				// User allows all systems, but still need to check group restrictions
				for _, system := range systems.List {
					if isSystemAllowed(system.SystemRef) {
						filteredSystem := filterTalkgroupsByGroup(system)
						rawSystems = append(rawSystems, *filteredSystem)
					}
				}
			}

		case []any:
			for _, fSystem := range v {
				switch v := fSystem.(type) {
				case map[string]any:
					var (
						mSystemId   = v["id"]
						mTalkgroups = v["talkgroups"]
						systemId    uint
					)

					switch v := mSystemId.(type) {
					case float64:
						systemId = uint(v)
					default:
						continue
					}

				system, ok := systems.GetSystemByRef(systemId)
				if !ok {
					continue
				}

				// Check group access first - if group doesn't allow this system, skip it
				if !isSystemAllowed(system.SystemRef) {
					continue
				}

				switch v := mTalkgroups.(type) {
				case string:
					if mTalkgroups == "*" {
						// User allows all talkgroups, but filter by group restrictions
						filteredSystem := filterTalkgroupsByGroup(system)
						rawSystems = append(rawSystems, *filteredSystem)
						continue
					}

				case []any:
					rawSystem := *system
					rawSystem.Talkgroups = NewTalkgroups()
					for _, fTalkgroupId := range v {
						switch v := fTalkgroupId.(type) {
						case float64:
							rawTalkgroup, ok := system.Talkgroups.GetTalkgroupByRef(uint(v))
							if !ok {
								continue
							}
							// Check group access for this talkgroup (union across groups)
							if !groupAllowsTalkgroup(system.SystemRef, rawTalkgroup.TalkgroupRef) {
								continue
							}
							rawSystem.Talkgroups.List = append(rawSystem.Talkgroups.List, rawTalkgroup)
						default:
							continue
						}
					}
					rawSystems = append(rawSystems, rawSystem)
				}
				}
			}
		}
	}

	for _, rawSystem := range rawSystems {
		if rawSystem.IsMain {
			continue
		}
		talkgroupsMap := TalkgroupsMap{}

		for _, rawTalkgroup := range rawSystem.Talkgroups.List {
			var (
				groupLabel  string
				groupLabels = []string{}
			)

			for _, id := range rawTalkgroup.GroupIds {
				if group, ok := groups.GetGroupById(id); ok {
					groupLabels = append(groupLabels, group.Label)
				}
			}

			if len(groupLabels) > 0 {
				groupLabel = groupLabels[0]
			}

			// Hidden talkgroups are removed from the channel list shown to users.
			// The row (and its calls, transcripts and alerts) stays in the database.
			if rawTalkgroup.Hidden {
				continue
			}

			tag, ok := tags.GetTagById(rawTalkgroup.TagId)
			if !ok {
				continue
			}

			talkgroupMap := TalkgroupMap{
				"id":                      rawTalkgroup.TalkgroupRef,
				"talkgroupId":             rawTalkgroup.Id,           // Database ID for admin/backend use
				"talkgroupRef":            rawTalkgroup.TalkgroupRef, // Radio reference ID
				"frequency":               rawTalkgroup.Frequency,
				"group":                   groupLabel,
				"groups":                  groupLabels,
				"label":                   rawTalkgroup.Label,
				"name":                    rawTalkgroup.Name,
				"order":                   rawTalkgroup.Order,
				"tag":                     tag.Label,
				"type":                    rawTalkgroup.Kind,
				"toneDetectionEnabled":    rawTalkgroup.ToneDetectionEnabled,
				"toneDownstreamEnabled":   rawTalkgroup.ToneDownstreamEnabled,
				"toneDownstreamURL":       rawTalkgroup.ToneDownstreamURL,
				"toneDownstreamAPIKey":    rawTalkgroup.ToneDownstreamAPIKey,
				"alertsEnabled":           rawTalkgroup.AlertsEnabled,
			}

			if len(rawTalkgroup.ToneSets) > 0 {
				if toneSetsJson, err := SerializeToneSets(rawTalkgroup.ToneSets); err == nil {
					var toneSets []map[string]any
					if err := json.Unmarshal([]byte(toneSetsJson), &toneSets); err == nil {
						talkgroupMap["toneSets"] = toneSets
					}
				}
			}

			talkgroupsMap = append(talkgroupsMap, talkgroupMap)
		}

		// Sort talkgroups: either by custom order (from database) or alphabetically by label
		if sortTalkgroups {
			// Sort alphabetically by label
			sort.Slice(talkgroupsMap, func(i int, j int) bool {
				labelA := fmt.Sprintf("%v", talkgroupsMap[i]["label"])
				labelB := fmt.Sprintf("%v", talkgroupsMap[j]["label"])
				return labelA < labelB
			})
		} else {
			// Stable sort by custom order field with secondary sort by talkgroupId
			sort.SliceStable(talkgroupsMap, func(i int, j int) bool {
				orderA := 0
				orderB := 0

				if a, err := strconv.Atoi(fmt.Sprintf("%v", talkgroupsMap[i]["order"])); err == nil {
					orderA = a
				}
				if b, err := strconv.Atoi(fmt.Sprintf("%v", talkgroupsMap[j]["order"])); err == nil {
					orderB = b
				}

				if orderA != orderB {
					return orderA < orderB
				}

				// Secondary sort by talkgroupId for stable ordering
				idA := 0
				idB := 0
				if a, err := strconv.Atoi(fmt.Sprintf("%v", talkgroupsMap[i]["talkgroupId"])); err == nil {
					idA = a
				}
				if b, err := strconv.Atoi(fmt.Sprintf("%v", talkgroupsMap[j]["talkgroupId"])); err == nil {
					idB = b
				}
				return idA < idB
			})
		}

		systemMap := SystemMap{
			"id":            rawSystem.SystemRef,
			"systemId":      rawSystem.Id,        // Database ID for admin/backend use
			"systemRef":     rawSystem.SystemRef, // Radio reference ID
			"label":         rawSystem.Label,
			"order":         rawSystem.Order,
			"talkgroups":    talkgroupsMap,
			"units":         rawSystem.Units.List,
			"type":          rawSystem.Kind,
			"alertsEnabled": rawSystem.AlertsEnabled,
		}

		systemsMap = append(systemsMap, systemMap)
	}

	sort.Slice(systemsMap, func(i int, j int) bool {
		if a, err := strconv.Atoi(fmt.Sprintf("%v", systemsMap[i]["order"])); err == nil {
			if b, err := strconv.Atoi(fmt.Sprintf("%v", systemsMap[j]["order"])); err == nil {
				return a < b
			}
		}
		return false
	})

	return systemsMap
}

// Read loads all systems with their sites, talkgroups, and units using 4 bulk queries
// instead of 3N+1 per-system queries. For large installations this reduces startup
// time from O(systems) queries to a constant 4 queries regardless of system count.
func (systems *Systems) Read(db *Database) error {
	systems.mutex.Lock()
	defer systems.mutex.Unlock()

	systems.List = []*System{}

	formatError := errorFormatter("systems", "read")

	// --- Query 1: systems ---
	query := `SELECT "systemId", "autoPopulate", "blacklists", "delay", "label", "order", "systemRef", "type", "preferredApiKeyId", "noAudioAlertsEnabled", "noAudioThresholdMinutes", "retentionDays", "duplicateDetectionEnabled", "alertsEnabled", "autoPopulateAlertsEnabled", "autoPopulateUnits", "transcriptionPrompt", "autoLearnToneSets", "autoLearnToneSetsTagIds", "autoLearnToneSetsAutoOffDays", "autoLearnToneSetsExpiresAt", "bulkToneDetectionEnabled", "bulkToneDetectionTagIds", "bulkToneDetectionAutoOffDays", "bulkToneDetectionExpiresAt", "autoLearnUnitAliases", "autoLearnUnitAliasesTagIds", "autoLearnUnitAliasesAutoOffDays", "autoLearnUnitAliasesExpiresAt" FROM "systems"`
	rows, err := db.Sql.Query(query)
	if err != nil {
		return formatError(err, query)
	}
	defer rows.Close()

	systemById := make(map[uint64]*System)
	for rows.Next() {
		system := NewSystem()
		var preferredApiKeyUnused sql.NullInt64
		var bulkTagIdsJson string
		var toneLearnTagIdsJson string
		var unitLearnTagIdsJson string
		if err = rows.Scan(&system.Id, &system.AutoPopulate, &system.Blacklists, &system.Delay, &system.Label, &system.Order, &system.SystemRef, &system.Kind, &preferredApiKeyUnused, &system.NoAudioAlertsEnabled, &system.NoAudioThresholdMinutes, &system.RetentionDays, &system.DuplicateDetectionEnabled, &system.AlertsEnabled, &system.AutoPopulateAlertsEnabled, &system.AutoPopulateUnits, &system.TranscriptionPrompt, &system.AutoLearnToneSets, &toneLearnTagIdsJson, &system.AutoLearnToneSetsAutoOffDays, &system.AutoLearnToneSetsExpiresAt, &system.BulkToneDetectionEnabled, &bulkTagIdsJson, &system.BulkToneDetectionAutoOffDays, &system.BulkToneDetectionExpiresAt, &system.AutoLearnUnitAliases, &unitLearnTagIdsJson, &system.AutoLearnUnitAliasesAutoOffDays, &system.AutoLearnUnitAliasesExpiresAt); err != nil {
			return formatError(err, query)
		}
		system.AutoLearnToneSetsTagIds = parseBulkToneTagIds(toneLearnTagIdsJson)
		system.BulkToneDetectionTagIds = parseBulkToneTagIds(bulkTagIdsJson)
		system.AutoLearnUnitAliasesTagIds = parseBulkToneTagIds(unitLearnTagIdsJson)
		systems.List = append(systems.List, system)
		systemById[system.Id] = system
	}
	rows.Close()

	if len(systems.List) == 0 {
		return nil
	}

	// --- Query 2: all sites (bulk, no per-system loop) ---
	siteQuery := `SELECT "siteId", "systemId", "label", "order", "siteRef", "rfss", "frequencies", "preferred" FROM "sites" ORDER BY "systemId", "order"`
	siteRows, err := db.Sql.Query(siteQuery)
	if err != nil {
		return formatError(err, siteQuery)
	}
	defer siteRows.Close()

	for siteRows.Next() {
		site := NewSite()
		var systemId uint64
		var frequenciesJSON string
		var sitePreferredUnused bool
		if err = siteRows.Scan(&site.Id, &systemId, &site.Label, &site.Order, &site.SiteRef, &site.RFSS, &frequenciesJSON, &sitePreferredUnused); err != nil {
			return formatError(err, siteQuery)
		}
		if len(frequenciesJSON) > 0 {
			json.Unmarshal([]byte(frequenciesJSON), &site.Frequencies)
		}
		if site.Frequencies == nil {
			site.Frequencies = []float64{}
		}
		if sys, ok := systemById[systemId]; ok {
			sys.Sites.mutex.Lock()
			sys.Sites.List = append(sys.Sites.List, site)
			sys.Sites.mutex.Unlock()
		}
	}
	siteRows.Close()

	// Sort sites per system
	for _, sys := range systems.List {
		sort.Slice(sys.Sites.List, func(i, j int) bool {
			return sys.Sites.List[i].Order < sys.Sites.List[j].Order
		})
	}

	// --- Query 3: all talkgroups (bulk, no per-system loop) ---
	var tgQuery string
	if db.Config.DbType == DbTypePostgresql {
		tgQuery = `SELECT t."talkgroupId", t."systemId", t."delay", t."frequency", t."label", t."name", t."order", t."tagId", t."talkgroupRef", t."type", t."toneDetectionEnabled", t."toneSets", t."preferredApiKeyId", t."excludeFromPreferredSite", t."toneDownstreamEnabled", t."toneDownstreamURL", t."toneDownstreamAPIKey", t."alertCooldownSeconds", t."linkedVoiceTalkgroupRef", t."linkedVoiceWindowSeconds", t."linkedVoiceMinDurationSeconds", t."alertsEnabled", t."transcriptionPrompt", t."autoLearnToneSets", t."alertingTalkgroup", t."alertEveryCall", t."autoLearnUnitAliases", t."retentionDays", t."hidden", COALESCE(t."transcriptionExclude", false), COALESCE(t."duplicateDetectionExclude", false), STRING_AGG(CAST(COALESCE(tg."groupId", 0) AS text), ',') FROM "talkgroups" AS t LEFT JOIN "talkgroupGroups" AS tg ON tg."talkgroupId" = t."talkgroupId" GROUP BY t."talkgroupId", t."systemId", t."preferredApiKeyId", t."excludeFromPreferredSite", t."toneDownstreamEnabled", t."toneDownstreamURL", t."toneDownstreamAPIKey", t."alertCooldownSeconds", t."linkedVoiceTalkgroupRef", t."linkedVoiceWindowSeconds", t."linkedVoiceMinDurationSeconds", t."alertsEnabled", t."transcriptionPrompt", t."autoLearnToneSets", t."alertingTalkgroup", t."alertEveryCall", t."autoLearnUnitAliases", t."retentionDays", t."hidden", t."transcriptionExclude", t."duplicateDetectionExclude" ORDER BY t."systemId", t."order", t."talkgroupId"`
	} else {
		tgQuery = `SELECT t."talkgroupId", t."systemId", t."delay", t."frequency", t."label", t."name", t."order", t."tagId", t."talkgroupRef", t."type", t."toneDetectionEnabled", t."toneSets", t."preferredApiKeyId", t."excludeFromPreferredSite", t."toneDownstreamEnabled", t."toneDownstreamURL", t."toneDownstreamAPIKey", t."alertCooldownSeconds", t."linkedVoiceTalkgroupRef", t."linkedVoiceWindowSeconds", t."linkedVoiceMinDurationSeconds", t."alertsEnabled", t."transcriptionPrompt", t."autoLearnToneSets", t."alertingTalkgroup", t."alertEveryCall", t."autoLearnUnitAliases", t."retentionDays", t."hidden", COALESCE(t."transcriptionExclude", 0), COALESCE(t."duplicateDetectionExclude", 0), GROUP_CONCAT(COALESCE(tg."groupId", 0)) FROM "talkgroups" AS t LEFT JOIN "talkgroupGroups" AS tg ON tg."talkgroupId" = t."talkgroupId" GROUP BY t."talkgroupId" ORDER BY t."systemId", t."order", t."talkgroupId"`
	}

	tgRows, err := db.Sql.Query(tgQuery)
	if err != nil {
		return formatError(err, tgQuery)
	}
	defer tgRows.Close()

	for tgRows.Next() {
		talkgroup := NewTalkgroup()
		var systemId uint64
		var toneSetsJson string
		var groupIds string
		var preferredApiKeyUnused sql.NullInt64
		var excludePreferredUnused bool

		if err = tgRows.Scan(&talkgroup.Id, &systemId, &talkgroup.Delay, &talkgroup.Frequency, &talkgroup.Label, &talkgroup.Name, &talkgroup.Order, &talkgroup.TagId, &talkgroup.TalkgroupRef, &talkgroup.Kind, &talkgroup.ToneDetectionEnabled, &toneSetsJson, &preferredApiKeyUnused, &excludePreferredUnused, &talkgroup.ToneDownstreamEnabled, &talkgroup.ToneDownstreamURL, &talkgroup.ToneDownstreamAPIKey, &talkgroup.AlertCooldownSeconds, &talkgroup.LinkedVoiceTalkgroupRef, &talkgroup.LinkedVoiceWindowSeconds, &talkgroup.LinkedVoiceMinDurationSeconds, &talkgroup.AlertsEnabled, &talkgroup.TranscriptionPrompt, &talkgroup.AutoLearnToneSets, &talkgroup.AlertingTalkgroup, &talkgroup.AlertEveryCall, &talkgroup.AutoLearnUnitAliases, &talkgroup.RetentionDays, &talkgroup.Hidden, &talkgroup.TranscriptionExclude, &talkgroup.DuplicateDetectionExclude, &groupIds); err != nil {
			return formatError(err, tgQuery)
		}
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
		if sys, ok := systemById[systemId]; ok {
			sys.Talkgroups.mutex.Lock()
			sys.Talkgroups.List = append(sys.Talkgroups.List, talkgroup)
			sys.Talkgroups.mutex.Unlock()
		}
	}
	tgRows.Close()

	// Sort talkgroups per system
	for _, sys := range systems.List {
		sort.SliceStable(sys.Talkgroups.List, func(i, j int) bool {
			if sys.Talkgroups.List[i].Order != sys.Talkgroups.List[j].Order {
				return sys.Talkgroups.List[i].Order < sys.Talkgroups.List[j].Order
			}
			return sys.Talkgroups.List[i].Id < sys.Talkgroups.List[j].Id
		})
	}

	// --- Query 4: all units (bulk, no per-system loop) ---
	unitQuery := `SELECT "unitId", "systemId", "label", "order", "unitRef", "unitFrom", "unitTo" FROM "units" ORDER BY "systemId", "order"`
	unitRows, err := db.Sql.Query(unitQuery)
	if err != nil {
		return formatError(err, unitQuery)
	}
	defer unitRows.Close()

	for unitRows.Next() {
		unit := NewUnit()
		var systemId uint64
		if err = unitRows.Scan(&unit.Id, &systemId, &unit.Label, &unit.Order, &unit.UnitRef, &unit.UnitFrom, &unit.UnitTo); err != nil {
			return formatError(err, unitQuery)
		}
		if sys, ok := systemById[systemId]; ok {
			sys.Units.mutex.Lock()
			sys.Units.List = append(sys.Units.List, unit)
			sys.Units.mutex.Unlock()
		}
	}
	unitRows.Close()

	sort.Slice(systems.List, func(i, j int) bool {
		return systems.List[i].Order < systems.List[j].Order
	})

	if err := systems.loadIncidentMappingConfigs(db); err != nil {
		return formatError(err, "loadIncidentMappingConfigs")
	}
	if err := systems.loadTalkgroupIncidentMappingConfigs(db); err != nil {
		return formatError(err, "loadTalkgroupIncidentMappingConfigs")
	}
	if err := systems.loadSystemRouting(db); err != nil {
		return formatError(err, "loadSystemRouting")
	}

	return nil
}

func (systems *Systems) Write(db *Database) error {
	var (
		err       error
		query     string
		res       sql.Result
		rows      *sql.Rows
		systemIds = []uint64{}
		tx        *sql.Tx
	)

	systems.mutex.Lock()
	defer systems.mutex.Unlock()

	formatError := errorFormatter("systems", "write")

	if tx, err = db.Sql.Begin(); err != nil {
		return formatError(err, "")
	}

	// Ensure the transaction is always rolled back if Commit is never reached
	// (covers early returns, panics, and any unhandled error path).
	// Calling Rollback after a successful Commit is harmless – it returns ErrTxDone.
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && rbErr != sql.ErrTxDone {
			log.Printf("systems.write: tx.Rollback() failed: %v", rbErr)
		}
	}()

	query = `SELECT "systemId" FROM "systems"`
	if rows, err = tx.Query(query); err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	for rows.Next() {
		var systemId uint64
		if err = rows.Scan(&systemId); err != nil {
			break
		}
		remove := true
		for _, system := range systems.List {
			if system.Id == 0 || system.Id == systemId {
				remove = false
				break
			}
		}
		if remove {
			systemIds = append(systemIds, systemId)
		}
	}

	rows.Close()

	if err != nil {
		tx.Rollback()
		return formatError(err, "")
	}

	if len(systemIds) > 0 {
		if b, err := json.Marshal(systemIds); err == nil {
			in := strings.ReplaceAll(strings.ReplaceAll(string(b), "[", "("), "]", ")")

			query = fmt.Sprintf(`DELETE FROM "systems" WHERE "systemId" IN %s`, in)
			if res, err = tx.Exec(query); err != nil {
				tx.Rollback()
				return formatError(err, query)
			}

			if count, err := res.RowsAffected(); err == nil && count > 0 {
				query = fmt.Sprintf(`DELETE FROM "sites" WHERE "systemId" IN %s`, in)
				if _, err = tx.Exec(query); err != nil {
					tx.Rollback()
					return formatError(err, query)
				}

				query = fmt.Sprintf(`DELETE FROM "talkgroups" WHERE "systemId" IN %s`, in)
				if _, err = tx.Exec(query); err != nil {
					tx.Rollback()
					return formatError(err, query)
				}

				query = fmt.Sprintf(`DELETE FROM "units" WHERE "systemId" IN %s`, in)
				if _, err = tx.Exec(query); err != nil {
					tx.Rollback()
					return formatError(err, query)
				}
			}
		}
	}

	for _, system := range systems.List {
		var count uint
		var existingId uint64

		// First check if a system with this ID already exists
		if system.Id > 0 {
			query = fmt.Sprintf(`SELECT COUNT(*) FROM "systems" WHERE "systemId" = %d`, system.Id)
			if err = tx.QueryRow(query).Scan(&count); err != nil {
				break
			}
		}

		// If not found by ID, check if a system with the same SystemRef exists
		// This prevents duplicates when auto-creating systems
		if count == 0 && system.SystemRef > 0 {
			query = fmt.Sprintf(`SELECT "systemId" FROM "systems" WHERE "systemRef" = %d LIMIT 1`, system.SystemRef)
			if err = tx.QueryRow(query).Scan(&existingId); err == nil && existingId > 0 {
				// Found existing system with same SystemRef, use its ID
				system.Id = existingId
				count = 1
			} else if err != nil && err != sql.ErrNoRows {
				// Real error occurred
				break
			}
		}

		preferredApiKeyIdSQL := "NULL"

		if count == 0 {
			if system.Id > 0 {
				// Preserve the explicit ID when inserting
				query = fmt.Sprintf(`INSERT INTO "systems" ("systemId", "autoPopulate", "blacklists", "delay", "label", "order", "systemRef", "type", "preferredApiKeyId", "noAudioAlertsEnabled", "noAudioThresholdMinutes", "retentionDays", "duplicateDetectionEnabled", "alertsEnabled", "autoPopulateAlertsEnabled", "autoPopulateUnits", "transcriptionPrompt", "autoLearnToneSets", "autoLearnToneSetsTagIds", "autoLearnToneSetsAutoOffDays", "autoLearnToneSetsExpiresAt", "bulkToneDetectionEnabled", "bulkToneDetectionTagIds", "bulkToneDetectionAutoOffDays", "bulkToneDetectionExpiresAt", "autoLearnUnitAliases", "autoLearnUnitAliasesTagIds", "autoLearnUnitAliasesAutoOffDays", "autoLearnUnitAliasesExpiresAt") VALUES (%d, %t, '%s', %d, '%s', %d, %d, '%s', %s, %t, %d, %d, %t, %t, %t, %t, '%s', %t, '%s', %d, %d, %t, '%s', %d, %d, %t, '%s', %d, %d)`, system.Id, system.AutoPopulate, system.Blacklists, system.Delay, escapeQuotes(system.Label), system.Order, system.SystemRef, system.Kind, preferredApiKeyIdSQL, system.NoAudioAlertsEnabled, system.NoAudioThresholdMinutes, system.RetentionDays, system.DuplicateDetectionEnabled, system.AlertsEnabled, system.AutoPopulateAlertsEnabled, system.AutoPopulateUnits, escapeQuotes(system.TranscriptionPrompt), system.AutoLearnToneSets, escapeQuotes(serializeBulkToneTagIds(system.AutoLearnToneSetsTagIds)), system.AutoLearnToneSetsAutoOffDays, system.AutoLearnToneSetsExpiresAt, system.BulkToneDetectionEnabled, escapeQuotes(serializeBulkToneTagIds(system.BulkToneDetectionTagIds)), system.BulkToneDetectionAutoOffDays, system.BulkToneDetectionExpiresAt, system.AutoLearnUnitAliases, escapeQuotes(serializeBulkToneTagIds(system.AutoLearnUnitAliasesTagIds)), system.AutoLearnUnitAliasesAutoOffDays, system.AutoLearnUnitAliasesExpiresAt)
			} else {
				// Let database assign auto-increment ID
				query = fmt.Sprintf(`INSERT INTO "systems" ("autoPopulate", "blacklists", "delay", "label", "order", "systemRef", "type", "preferredApiKeyId", "noAudioAlertsEnabled", "noAudioThresholdMinutes", "retentionDays", "duplicateDetectionEnabled", "alertsEnabled", "autoPopulateAlertsEnabled", "autoPopulateUnits", "transcriptionPrompt", "autoLearnToneSets", "autoLearnToneSetsTagIds", "autoLearnToneSetsAutoOffDays", "autoLearnToneSetsExpiresAt", "bulkToneDetectionEnabled", "bulkToneDetectionTagIds", "bulkToneDetectionAutoOffDays", "bulkToneDetectionExpiresAt", "autoLearnUnitAliases", "autoLearnUnitAliasesTagIds", "autoLearnUnitAliasesAutoOffDays", "autoLearnUnitAliasesExpiresAt") VALUES (%t, '%s', %d, '%s', %d, %d, '%s', %s, %t, %d, %d, %t, %t, %t, %t, '%s', %t, '%s', %d, %d, %t, '%s', %d, %d, %t, '%s', %d, %d)`, system.AutoPopulate, system.Blacklists, system.Delay, escapeQuotes(system.Label), system.Order, system.SystemRef, system.Kind, preferredApiKeyIdSQL, system.NoAudioAlertsEnabled, system.NoAudioThresholdMinutes, system.RetentionDays, system.DuplicateDetectionEnabled, system.AlertsEnabled, system.AutoPopulateAlertsEnabled, system.AutoPopulateUnits, escapeQuotes(system.TranscriptionPrompt), system.AutoLearnToneSets, escapeQuotes(serializeBulkToneTagIds(system.AutoLearnToneSetsTagIds)), system.AutoLearnToneSetsAutoOffDays, system.AutoLearnToneSetsExpiresAt, system.BulkToneDetectionEnabled, escapeQuotes(serializeBulkToneTagIds(system.BulkToneDetectionTagIds)), system.BulkToneDetectionAutoOffDays, system.BulkToneDetectionExpiresAt, system.AutoLearnUnitAliases, escapeQuotes(serializeBulkToneTagIds(system.AutoLearnUnitAliasesTagIds)), system.AutoLearnUnitAliasesAutoOffDays, system.AutoLearnUnitAliasesExpiresAt)
			}

			if db.Config.DbType == DbTypePostgresql {
				if system.Id > 0 {
					// When inserting with explicit ID, don't use RETURNING as it's already set
					if _, err = tx.Exec(query); err != nil {
						break
					}
				} else {
					// Only use RETURNING when database assigns the ID
					query = query + ` RETURNING "systemId"`
					if err = tx.QueryRow(query).Scan(&system.Id); err != nil {
						break
					}
				}

			} else {
				if res, err = tx.Exec(query); err == nil {
					// Only get LastInsertId when we didn't specify an explicit ID
					if system.Id == 0 {
						if id, err := res.LastInsertId(); err == nil {
							system.Id = uint64(id)
						}
					}
					// If system.Id > 0, we already have the ID, so don't override it
				} else {
					break
				}
			}

		} else {
			query = fmt.Sprintf(`UPDATE "systems" SET "autoPopulate" = %t, "blacklists" = '%s', "delay" = %d, "label" = '%s', "order" = %d, "systemRef" = %d, "type" = '%s', "preferredApiKeyId" = %s, "noAudioAlertsEnabled" = %t, "noAudioThresholdMinutes" = %d, "retentionDays" = %d, "duplicateDetectionEnabled" = %t, "alertsEnabled" = %t, "autoPopulateAlertsEnabled" = %t, "autoPopulateUnits" = %t, "transcriptionPrompt" = '%s', "autoLearnToneSets" = %t, "autoLearnToneSetsTagIds" = '%s', "autoLearnToneSetsAutoOffDays" = %d, "autoLearnToneSetsExpiresAt" = %d, "bulkToneDetectionEnabled" = %t, "bulkToneDetectionTagIds" = '%s', "bulkToneDetectionAutoOffDays" = %d, "bulkToneDetectionExpiresAt" = %d, "autoLearnUnitAliases" = %t, "autoLearnUnitAliasesTagIds" = '%s', "autoLearnUnitAliasesAutoOffDays" = %d, "autoLearnUnitAliasesExpiresAt" = %d WHERE "systemId" = %d`, system.AutoPopulate, system.Blacklists, system.Delay, escapeQuotes(system.Label), system.Order, system.SystemRef, system.Kind, preferredApiKeyIdSQL, system.NoAudioAlertsEnabled, system.NoAudioThresholdMinutes, system.RetentionDays, system.DuplicateDetectionEnabled, system.AlertsEnabled, system.AutoPopulateAlertsEnabled, system.AutoPopulateUnits, escapeQuotes(system.TranscriptionPrompt), system.AutoLearnToneSets, escapeQuotes(serializeBulkToneTagIds(system.AutoLearnToneSetsTagIds)), system.AutoLearnToneSetsAutoOffDays, system.AutoLearnToneSetsExpiresAt, system.BulkToneDetectionEnabled, escapeQuotes(serializeBulkToneTagIds(system.BulkToneDetectionTagIds)), system.BulkToneDetectionAutoOffDays, system.BulkToneDetectionExpiresAt, system.AutoLearnUnitAliases, escapeQuotes(serializeBulkToneTagIds(system.AutoLearnUnitAliasesTagIds)), system.AutoLearnUnitAliasesAutoOffDays, system.AutoLearnUnitAliasesExpiresAt, system.Id)
			if _, err = tx.Exec(query); err != nil {
				break
			}
		}

		query = ""

		system.applyBulkToneDetection()
		system.applyAutoLearnToneSetsRollout()
		system.applyAutoLearnUnitAliasesRollout()

		if err = system.Sites.WriteTx(tx, system.Id); err != nil {
			break
		}

		if err = system.Talkgroups.WriteTx(tx, system.Id, db.Config.DbType); err != nil {
			break
		}

		if err = system.Units.WriteTx(tx, system.Id); err != nil {
			break
		}
	}

	if err != nil {
		tx.Rollback()
		return formatError(err, query)
	}

	if err = tx.Commit(); err != nil {
		log.Printf("systems.write: tx.Commit() failed: %v", err)
		// defer will call tx.Rollback(); no need to call it explicitly here.
		return formatError(err, "")
	}

	for _, system := range systems.List {
		if ids := system.Talkgroups.takeDeferredRemovals(); len(ids) > 0 && onDeferredTalkgroupRemovals != nil {
			onDeferredTalkgroupRemovals(system.Id, ids)
		}
	}

	// Idempotent cleanup: delete user alert preferences for any talkgroup or system
	// that now has alertsEnabled = false. Runs on every config save but only touches
	// rows that are actually disabled, so it's safe and self-healing.
	cleanupQuery := `
		DELETE FROM "userAlertPreferences"
		WHERE "talkgroupId" IN (
			SELECT t."talkgroupId" FROM "talkgroups" t
			JOIN "systems" s ON s."systemId" = t."systemId"
			WHERE t."alertsEnabled" = false OR s."alertsEnabled" = false
		)`
	if _, err := db.Sql.Exec(cleanupQuery); err != nil {
		log.Printf("systems.write: cleanup userAlertPreferences failed: %v", err)
	}

	if err := systems.saveIncidentMappingConfigs(db); err != nil {
		return formatError(err, "saveIncidentMappingConfigs")
	}
	if err := systems.saveSystemRouting(db); err != nil {
		return formatError(err, "saveSystemRouting")
	}

	return nil
}

type SystemsMap []SystemMap
