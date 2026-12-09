// Copyright (C) 2025 Thinline Dynamic Solutions

package main

// Incident grouping.
//
// Incident mapping (incident_mapping.go) classifies each call on its own: a
// call nature, a scene address and a map pin. Incident grouping ties a
// dispatch and the radio traffic that follows it into one incident:
//
//   - a call at the same address as an active incident joins it;
//   - a call that names a unit already on an incident joins it, unless it
//     gives a different address (the unit was sent somewhere else);
//   - otherwise a dispatch (tones, or a classified nature / address that is not
//     just "on scene", "clear", ...) starts a new incident.
//
// Each time a call joins, the incident is rebuilt from all of its calls: the
// most serious nature heard becomes the title, units are the union of every
// unit named, and the pin is the best geocoded call. Listeners get an IGR
// message ({event: created|updated, incident}) and the feed reads
// /api/incident-groups.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"rdio-scanner/server/mapping"
)

const (
	defaultIncidentActiveMinutes     = 45
	defaultIncidentUnitWindowMinutes = 75
	// incidentLookbackHours bounds how old an incident can be and still take a
	// new call, however recent its last traffic.
	incidentLookbackHours = 8
	// incidentRetentionDays keeps a year of incidents for address history.
	incidentRetentionDays = 365
	// incidentBackfillHours is how far back startup grouping looks for mapped
	// calls that are not in an incident yet (enabling the feature, restarts).
	incidentBackfillHours = 24
	// incidentSameSpotMiles: two geocoded pins this close are the same scene.
	incidentSameSpotMiles = 0.05
)

// defaultIncidentUnitWords are the apparatus words that make "<word> <number>"
// a unit. "alias=Name" maps a spoken abbreviation to the display word.
const defaultIncidentUnitWords = "engine, eng=Engine, ladder, truck, tower, quint, medic, med=Medic, " +
	"ambulance, amb=Ambulance, rescue, squad, tanker, brush, battalion, batt=Battalion, chief, " +
	"car, unit, deputy, trooper, sergeant, sgt=Sergeant"

const (
	IncidentSeverityHigh     = "high"
	IncidentSeverityModerate = "moderate"
	IncidentSeverityLow      = "low"
)

func normalizeIncidentSeverity(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case IncidentSeverityHigh:
		return IncidentSeverityHigh
	case IncidentSeverityModerate, "medium", "med":
		return IncidentSeverityModerate
	case IncidentSeverityLow:
		return IncidentSeverityLow
	default:
		return ""
	}
}

func incidentSeverityRank(s string) int {
	switch s {
	case IncidentSeverityHigh:
		return 3
	case IncidentSeverityModerate:
		return 2
	case IncidentSeverityLow:
		return 1
	}
	return 0
}

var (
	incidentHighSeverityTerms = []string{
		"SHOT", "SHOOT", "PERSON WITH GUN", "STRUCTURE FIRE", "CARDIAC ARREST", "RESPIRATORY ARREST",
		"ENTRAPMENT", "PURSUIT", "HOMICIDE", "MASS CASUALT", "AIRCRAFT CRASH", "STABB",
	}
	incidentModerateSeverityTerms = []string{
		"INJUR", "FIRE", "SMOKE", "OVERDOSE", "BREATH", "CHEST PAIN", "HEART", "DOMESTIC", "BURGLARY",
		"BREAKING AND ENTERING", "ROBBERY", "ASSAULT", "FIGHT", "PERSON WITH KNIFE", "UNCONSCIOUS",
		"STROKE", "SEIZURE", "SUICIDE", "GAS LEAK", "HAZMAT", "DROWNING",
	}
	// Labels that contain FIRE but are not a fire.
	incidentNotFireTerms = []string{"FIRE ALARM", "FIREWORKS", "ASSIST FIRE"}
)

func containsAnyTerm(s string, terms []string) bool {
	for _, t := range terms {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

func labelIsFire(label string) bool {
	return (strings.Contains(label, "FIRE") || strings.Contains(label, "SMOKE")) && !containsAnyTerm(label, incidentNotFireTerms)
}

// defaultIncidentSeverity is the severity of a call-nature label the admin has
// not set one for.
func defaultIncidentSeverity(label string) string {
	l := strings.ToUpper(strings.TrimSpace(label))
	if l == "" {
		return IncidentSeverityLow
	}
	if containsAnyTerm(l, incidentHighSeverityTerms) {
		return IncidentSeverityHigh
	}
	if containsAnyTerm(l, incidentNotFireTerms) {
		return IncidentSeverityLow
	}
	if containsAnyTerm(l, incidentModerateSeverityTerms) {
		return IncidentSeverityModerate
	}
	return IncidentSeverityLow
}

func effectiveIncidentSeverity(label, set string) string {
	if s := normalizeIncidentSeverity(set); s != "" {
		return s
	}
	return defaultIncidentSeverity(label)
}

// SeverityFor returns the effective severity of a call-nature label.
func (cache *CallNaturesCache) SeverityFor(label string) string {
	l := strings.ToUpper(strings.TrimSpace(label))
	if cache != nil {
		cache.mutex.RLock()
		for _, n := range cache.natures {
			if n != nil && n.Label == l {
				set := n.Severity
				cache.mutex.RUnlock()
				return effectiveIncidentSeverity(l, set)
			}
		}
		cache.mutex.RUnlock()
	}
	return defaultIncidentSeverity(l)
}

// ---------------------------------------------------------------------------
// Units

type incidentUnitMatcher struct {
	re      *regexp.Regexp
	display map[string]string
}

var (
	incidentUnitMatcherCache   = map[string]*incidentUnitMatcher{}
	incidentUnitMatcherCacheMu sync.Mutex
)

// Words just before "unit 4" that make it an apartment, not an apparatus.
var incidentUnitApartmentWords = map[string]bool{
	"apartment": true, "apt": true, "suite": true, "room": true, "lot": true, "building": true,
}

func newIncidentUnitMatcher(words string) *incidentUnitMatcher {
	if strings.TrimSpace(words) == "" {
		words = defaultIncidentUnitWords
	}
	incidentUnitMatcherCacheMu.Lock()
	defer incidentUnitMatcherCacheMu.Unlock()
	if m, ok := incidentUnitMatcherCache[words]; ok {
		return m
	}
	display := map[string]string{}
	var alts []string
	for _, raw := range strings.Split(words, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		spoken, shown := raw, ""
		if i := strings.Index(raw, "="); i >= 0 {
			spoken, shown = strings.TrimSpace(raw[:i]), strings.TrimSpace(raw[i+1:])
		}
		spoken = strings.ToLower(spoken)
		if spoken == "" || !regexp.MustCompile(`^[a-z][a-z .'-]*$`).MatchString(spoken) {
			continue
		}
		if shown == "" {
			shown = titleWord(spoken)
		}
		if _, dup := display[spoken]; dup {
			continue
		}
		display[spoken] = shown
		alts = append(alts, regexp.QuoteMeta(spoken))
	}
	// Longest first so "battalion" wins over "batt".
	sort.Slice(alts, func(i, j int) bool { return len(alts[i]) > len(alts[j]) })
	m := &incidentUnitMatcher{display: display}
	if len(alts) > 0 {
		m.re = regexp.MustCompile(`(?i)\b(` + strings.Join(alts, "|") + `)\.?\s*[-#]?\s*(\d{1,4}[a-z]?)\b`)
	}
	incidentUnitMatcherCache[words] = m
	return m
}

func titleWord(s string) string {
	parts := strings.Fields(s)
	for i, p := range parts {
		r := []rune(p)
		r[0] = unicode.ToUpper(r[0])
		parts[i] = string(r)
	}
	return strings.Join(parts, " ")
}

// extractIncidentUnits returns the units named in a transcript, in the order
// heard, as display names ("Eng 7" -> "Engine 7").
func extractIncidentUnits(transcript, words string) []string {
	m := newIncidentUnitMatcher(words)
	if m.re == nil || strings.TrimSpace(transcript) == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, loc := range m.re.FindAllStringSubmatchIndex(transcript, -1) {
		word := strings.ToLower(transcript[loc[2]:loc[3]])
		num := strings.ToUpper(transcript[loc[4]:loc[5]])
		if prev := previousWord(transcript[:loc[0]]); incidentUnitApartmentWords[prev] {
			continue
		}
		name := m.display[word] + " " + num
		key := strings.ToLower(name)
		if !seen[key] {
			seen[key] = true
			out = append(out, name)
		}
	}
	return out
}

func previousWord(s string) string {
	f := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

func unitsOverlap(a, b []string) bool {
	set := map[string]bool{}
	for _, u := range a {
		set[strings.ToLower(u)] = true
	}
	for _, u := range b {
		if set[strings.ToLower(u)] {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Addresses and calls

var incidentAddressTokenMap = map[string]string{
	"STREET": "ST", "AVENUE": "AVE", "AV": "AVE", "ROAD": "RD", "DRIVE": "DR", "LANE": "LN", "COURT": "CT",
	"BOULEVARD": "BLVD", "PLACE": "PL", "HIGHWAY": "HWY", "PIKE": "PIKE", "CIRCLE": "CIR", "TERRACE": "TER",
	"PARKWAY": "PKWY", "TRAIL": "TRL", "WEST": "W", "EAST": "E", "NORTH": "N", "SOUTH": "S",
}

// Street-type words dropped from the match key, so "1200 W Jackson" and
// "1200 West Jackson Street" are the same place.
var incidentAddressSuffixes = map[string]bool{
	"ST": true, "AVE": true, "RD": true, "DR": true, "LN": true, "CT": true, "BLVD": true, "PL": true,
	"CIR": true, "TER": true, "PKWY": true, "TRL": true, "WAY": true,
}

// normalizeIncidentAddress is the comparison key for two spoken addresses.
func normalizeIncidentAddress(addr string) string {
	addr = strings.ToUpper(addr)
	if i := strings.Index(addr, ","); i >= 0 {
		addr = addr[:i]
	}
	addr = strings.ReplaceAll(addr, "COUNTY ROAD", "CR")
	addr = strings.ReplaceAll(addr, "STATE ROAD", "SR")
	addr = strings.ReplaceAll(addr, "STATE ROUTE", "SR")
	tokens := strings.FieldsFunc(addr, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	out := tokens[:0]
	for _, t := range tokens {
		if m, ok := incidentAddressTokenMap[t]; ok {
			t = m
		}
		if incidentAddressSuffixes[t] {
			continue
		}
		out = append(out, t)
	}
	return strings.Join(out, " ")
}

// incidentCallFacts is what grouping needs to know about one call.
type incidentCallFacts struct {
	CallId         uint64
	SystemId       uint64
	TalkgroupId    uint64
	Timestamp      int64
	Transcript     string
	HasTones       bool
	Nature         string
	Address        string
	Lat            float64
	Lon            float64
	GeoStatus      string
	TalkgroupLabel string
	TagLabel       string
	Units          []string
}

func (c incidentCallFacts) hasPin() bool {
	if c.Lat == 0 && c.Lon == 0 {
		return false
	}
	switch c.GeoStatus {
	case "geocoded", "local", "manual", "approximate":
		return true
	}
	return false
}

func natureIsMeaningful(nature string) bool {
	n := strings.ToUpper(strings.TrimSpace(nature))
	return n != "" && !mapping.IsDefaultUnknownNatureLabel(n) && n != "FOLLOW UP"
}

var (
	incidentFollowUpRe = regexp.MustCompile(`(?i)\b(on scene|on location|en ?route|responding|clear(ed)?|transporting|10[- ]?(8|4|97|98)|disregard|cancel(led)?|copy|available|in service|in quarters|arrived|staging|returning)\b`)
	incidentDispatchRe = regexp.MustCompile(`(?i)\b(respond|dispatch(ed)?|reported|report of|caller|for an? |in reference to|to the area of|structure fire)\b`)
)

// isFollowUpOnly: radio traffic about an incident ("Medic 12 on scene") that
// never starts one by itself.
func isFollowUpOnly(transcript string) bool {
	return incidentFollowUpRe.MatchString(transcript) && !incidentDispatchRe.MatchString(transcript)
}

// startsIncident reports whether a call that joined nothing opens a new incident.
func startsIncident(c incidentCallFacts) bool {
	if c.HasTones {
		return true
	}
	if isFollowUpOnly(c.Transcript) {
		return false
	}
	return natureIsMeaningful(c.Nature) || strings.TrimSpace(c.Address) != ""
}

// ---------------------------------------------------------------------------
// Grouping decision

type incidentCandidate struct {
	Id             uint64
	Address        string
	Lat            float64
	Lon            float64
	PinQuality     string
	Units          []string
	StartedAt      int64
	LastActivityAt int64
}

type incidentGroupingWindows struct {
	ActiveMs int64
	UnitMs   int64
}

func sameIncidentPlace(c incidentCallFacts, cand incidentCandidate) bool {
	if a, b := normalizeIncidentAddress(c.Address), normalizeIncidentAddress(cand.Address); a != "" && a == b {
		return true
	}
	if c.hasPin() && cand.PinQuality == "exact" && (cand.Lat != 0 || cand.Lon != 0) &&
		strings.TrimSpace(c.Address) != "" && startsWithDigit(c.Address) {
		return milesBetween(c.Lat, c.Lon, cand.Lat, cand.Lon) <= incidentSameSpotMiles
	}
	return false
}

func startsWithDigit(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && s[0] >= '0' && s[0] <= '9'
}

// chooseIncident decides where a call goes. cands are the system's recent
// incidents, newest traffic first. Returns the incident to join and why, or
// start=true for a new incident; both empty means the call stays ungrouped.
func chooseIncident(c incidentCallFacts, cands []incidentCandidate, w incidentGroupingWindows) (joinId uint64, joinedBy string, start bool) {
	within := func(cand incidentCandidate, window int64) bool {
		// Calls can be transcribed out of order, so allow a call a little
		// before the incident's latest traffic, but not before it began.
		return c.Timestamp >= cand.StartedAt-2*60*1000 && c.Timestamp-cand.LastActivityAt <= window
	}
	if strings.TrimSpace(c.Address) != "" {
		for _, cand := range cands {
			if within(cand, w.ActiveMs) && sameIncidentPlace(c, cand) {
				return cand.Id, "address", false
			}
		}
	}
	if len(c.Units) > 0 {
		for _, cand := range cands {
			if !within(cand, w.UnitMs) || !unitsOverlap(c.Units, cand.Units) {
				continue
			}
			if strings.TrimSpace(c.Address) != "" && strings.TrimSpace(cand.Address) != "" && !sameIncidentPlace(c, cand) {
				// The unit was sent somewhere else.
				break
			}
			return cand.Id, "unit", false
		}
	}
	if startsIncident(c) {
		return 0, "dispatch", true
	}
	return 0, "", false
}

// ---------------------------------------------------------------------------
// Rebuilding an incident from its calls

type incidentSnapshot struct {
	Title          string
	Severity       string
	Kind           string
	Address        string
	Lat            float64
	Lon            float64
	PinQuality     string
	Units          []string
	DispatchCallId uint64
	StartedAt      int64
	LastActivityAt int64
	CallCount      int
}

func incidentPinQuality(c incidentCallFacts) string {
	if !c.hasPin() {
		return ""
	}
	if c.GeoStatus == "approximate" {
		return "approx"
	}
	if startsWithDigit(c.Address) {
		return "exact"
	}
	if strings.TrimSpace(c.Address) != "" {
		return "road"
	}
	return "approx"
}

func pinQualityRank(q string) int {
	switch q {
	case "exact":
		return 3
	case "road":
		return 2
	case "approx":
		return 1
	}
	return 0
}

var incidentEMSTerms = []string{
	"CARDIAC", "BREATH", "CHEST", "OVERDOSE", "UNCONSCIOUS", "STROKE", "SEIZURE", "FALL", "MEDICAL", "BLEEDING",
	"DIABETIC", "ILLNESS", "SICK", "PAIN", "ALLERGIC", "LIFT ASSIST", "CHOKING", "RESPIRATORY", "HEART",
	"DIZZINESS", "NAUSEA", "OB/GYN", "POISONING", "BURNS", "FRACTURE", "TRAUMATIC", "DOA", "EMS",
}

// incidentKind is the card's category: shots, fire, crash, ems or police.
func incidentKind(title, tagLabel string) string {
	t := strings.ToUpper(title)
	switch {
	case strings.Contains(t, "SHOT") || strings.Contains(t, "SHOOT") || strings.Contains(t, "GUN"):
		return "shots"
	case labelIsFire(t):
		return "fire"
	case strings.Contains(t, "CRASH") || strings.Contains(t, "HIT SKIP") || strings.Contains(t, "ENTRAPMENT"):
		return "crash"
	case containsAnyTerm(t, incidentEMSTerms):
		return "ems"
	}
	tag := strings.ToLower(tagLabel)
	switch {
	case strings.Contains(tag, "fire"):
		return "fire"
	case strings.Contains(tag, "ems") || strings.Contains(tag, "medic") || strings.Contains(tag, "ambulance") || strings.Contains(tag, "rescue"):
		return "ems"
	}
	return "police"
}

// rebuildIncidentSnapshot works out an incident's card from its calls, which
// must be sorted oldest first.
func rebuildIncidentSnapshot(calls []incidentCallFacts, severityOf func(string) string) incidentSnapshot {
	var s incidentSnapshot
	if len(calls) == 0 {
		return s
	}
	s.CallCount = len(calls)
	s.StartedAt = calls[0].Timestamp
	dispatch := calls[0]
	for _, c := range calls {
		if startsIncident(c) {
			dispatch = c
			break
		}
	}
	s.DispatchCallId = dispatch.CallId
	bestRank, bestPin := 0, 0
	seenUnit := map[string]bool{}
	for _, c := range calls {
		if c.Timestamp > s.LastActivityAt {
			s.LastActivityAt = c.Timestamp
		}
		if c.Timestamp < s.StartedAt {
			s.StartedAt = c.Timestamp
		}
		if natureIsMeaningful(c.Nature) {
			sev := severityOf(c.Nature)
			if r := incidentSeverityRank(sev); r > bestRank {
				bestRank = r
				s.Title = strings.ToUpper(strings.TrimSpace(c.Nature))
				s.Severity = sev
			}
		}
		if s.Address == "" && strings.TrimSpace(c.Address) != "" {
			s.Address = strings.TrimSpace(c.Address)
		}
		if q := incidentPinQuality(c); pinQualityRank(q) > bestPin {
			bestPin = pinQualityRank(q)
			s.Lat, s.Lon, s.PinQuality = c.Lat, c.Lon, q
		}
		for _, u := range c.Units {
			if k := strings.ToLower(u); !seenUnit[k] {
				seenUnit[k] = true
				s.Units = append(s.Units, u)
			}
		}
	}
	if s.Title == "" {
		if dispatch.HasTones {
			s.Title = "TONE-OUT"
		} else {
			s.Title = "UNKNOWN PROBLEM"
		}
		s.Severity = IncidentSeverityLow
	}
	s.Kind = incidentKind(s.Title, dispatch.TagLabel)
	return s
}

// incidentNumberPrefix is three letters from the system's label: "Delaware
// County" -> DEL.
func incidentNumberPrefix(systemLabel string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(systemLabel) {
		if r >= 'A' && r <= 'Z' {
			b.WriteRune(r)
			if b.Len() == 3 {
				break
			}
		} else if b.Len() > 0 {
			break
		}
	}
	if b.Len() == 0 {
		return "INC"
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Engine

type IncidentGroupEngine struct {
	controller *Controller
	mutex      sync.Mutex
	lastPrune  time.Time
}

func NewIncidentGroupEngine(controller *Controller) *IncidentGroupEngine {
	return &IncidentGroupEngine{controller: controller}
}

type incidentGroupSettings struct {
	Enabled   bool
	Windows   incidentGroupingWindows
	UnitWords string
}

func (e *IncidentGroupEngine) settings() incidentGroupSettings {
	opts := e.controller.Options
	opts.mutex.Lock()
	mi := opts.MappingIntegration
	opts.mutex.Unlock()
	active := mi.IncidentActiveMinutes
	if active == 0 {
		active = defaultIncidentActiveMinutes
	}
	unit := mi.IncidentUnitWindowMinutes
	if unit == 0 {
		unit = defaultIncidentUnitWindowMinutes
	}
	return incidentGroupSettings{
		Enabled:   mi.IncidentMappingEnabled && mi.IncidentGroupingEnabled,
		Windows:   incidentGroupingWindows{ActiveMs: int64(active) * 60000, UnitMs: int64(unit) * 60000},
		UnitWords: mi.IncidentUnitWords,
	}
}

func (e *IncidentGroupEngine) severityOf(label string) string {
	return e.controller.CallNaturesCache.SeverityFor(label)
}

func migrateIncidentGroups(db *Database) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS "incidentGroups" (
			"incidentGroupId" bigserial NOT NULL PRIMARY KEY,
			"number" text NOT NULL DEFAULT '',
			"systemId" bigint NOT NULL,
			"title" text NOT NULL DEFAULT '',
			"severity" text NOT NULL DEFAULT 'low',
			"kind" text NOT NULL DEFAULT '',
			"address" text NOT NULL DEFAULT '',
			"lat" double precision NOT NULL DEFAULT 0,
			"lon" double precision NOT NULL DEFAULT 0,
			"pinQuality" text NOT NULL DEFAULT '',
			"units" text NOT NULL DEFAULT '[]',
			"dispatchCallId" bigint NOT NULL DEFAULT 0,
			"startedAt" bigint NOT NULL,
			"lastActivityAt" bigint NOT NULL,
			"callCount" integer NOT NULL DEFAULT 0,
			"updatedAt" bigint NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS "incidentGroups_system_activity_idx" ON "incidentGroups" ("systemId", "lastActivityAt")`,
		`CREATE INDEX IF NOT EXISTS "incidentGroups_started_idx" ON "incidentGroups" ("startedAt")`,
		`CREATE TABLE IF NOT EXISTS "incidentGroupCalls" (
			"callId" bigint NOT NULL PRIMARY KEY,
			"incidentGroupId" bigint NOT NULL REFERENCES "incidentGroups" ("incidentGroupId") ON DELETE CASCADE,
			"joinedBy" text NOT NULL DEFAULT '',
			"timestamp" bigint NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS "incidentGroupCalls_group_idx" ON "incidentGroupCalls" ("incidentGroupId", "timestamp")`,
		// addressKey is the normalized address, for history at the same place.
		`ALTER TABLE "incidentGroups" ADD COLUMN IF NOT EXISTS "addressKey" text NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS "incidentGroups_address_idx" ON "incidentGroups" ("systemId", "addressKey", "startedAt")`,
	}
	for _, q := range queries {
		if _, err := db.Sql.Exec(q); err != nil {
			return fmt.Errorf("migrateIncidentGroups: %w", err)
		}
	}
	return nil
}

const incidentCallFactsSelect = `SELECT c."callId", c."systemId", c."talkgroupId", c."timestamp",
	COALESCE(c."transcript", ''), COALESCE(c."hasTones", false),
	COALESCE(c."incidentNature", ''), COALESCE(c."incidentAddress", ''),
	COALESCE(c."incidentLat", 0), COALESCE(c."incidentLon", 0), COALESCE(c."incidentGeocodeStatus", ''),
	COALESCE(t."label", ''), COALESCE(tg."label", '')
	FROM "calls" c
	LEFT JOIN "talkgroups" t ON t."talkgroupId" = c."talkgroupId" AND t."systemId" = c."systemId"
	LEFT JOIN "tags" tg ON tg."tagId" = t."tagId"`

func scanIncidentCallFacts(rows interface{ Scan(...any) error }, unitWords string) (incidentCallFacts, error) {
	var c incidentCallFacts
	err := rows.Scan(&c.CallId, &c.SystemId, &c.TalkgroupId, &c.Timestamp, &c.Transcript, &c.HasTones,
		&c.Nature, &c.Address, &c.Lat, &c.Lon, &c.GeoStatus, &c.TalkgroupLabel, &c.TagLabel)
	if err == nil {
		c.Units = extractIncidentUnits(c.Transcript, unitWords)
	}
	return c, err
}

// OnCallMapped groups a call once incident mapping has finished with it (and
// again after a transcript is re-mapped).
func (e *IncidentGroupEngine) OnCallMapped(callId uint64) {
	if e == nil || callId == 0 {
		return
	}
	cfg := e.settings()
	if !cfg.Enabled {
		return
	}
	e.mutex.Lock()
	event, group, trigger, err := e.groupCall(callId, cfg)
	e.mutex.Unlock()
	if err != nil {
		e.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("incident grouping call %d: %v", callId, err))
		return
	}
	if event != "" {
		e.broadcast(event, group, trigger)
	}
	e.pruneOld()
}

// groupCall puts one call in an incident. Returns the event to send
// (created/updated, or "" when the call joined nothing).
func (e *IncidentGroupEngine) groupCall(callId uint64, cfg incidentGroupSettings) (string, uint64, *incidentCallFacts, error) {
	db := e.controller.Database.Sql
	c, err := scanIncidentCallFacts(db.QueryRow(incidentCallFactsSelect+` WHERE c."callId" = $1`, callId), cfg.UnitWords)
	if err == sql.ErrNoRows {
		return "", 0, nil, nil
	}
	if err != nil {
		return "", 0, nil, err
	}
	// Not isVoiceForToneAlerts: it wants 8+ words, and short follow-ups
	// ("Medic 19 on scene") are exactly what joins an incident by unit. A short
	// call cannot start one on its own anyway (see startsIncident).
	if !c.HasTones && (strings.TrimSpace(c.Transcript) == "" || e.controller.transcriptLooksLikeTonesOnly(c.Transcript)) {
		return "", 0, nil, nil
	}

	var existing uint64
	switch err := db.QueryRow(`SELECT "incidentGroupId" FROM "incidentGroupCalls" WHERE "callId" = $1`, callId).Scan(&existing); err {
	case nil:
		if err := e.rebuild(existing, cfg); err != nil {
			return "", 0, nil, err
		}
		return "updated", existing, &c, nil
	case sql.ErrNoRows:
	default:
		return "", 0, nil, err
	}

	cands, err := e.loadCandidates(c, cfg)
	if err != nil {
		return "", 0, nil, err
	}
	joinId, joinedBy, start := chooseIncident(c, cands, cfg.Windows)
	switch {
	case joinId > 0:
		if _, err := db.Exec(`INSERT INTO "incidentGroupCalls" ("callId", "incidentGroupId", "joinedBy", "timestamp") VALUES ($1, $2, $3, $4)
			ON CONFLICT ("callId") DO NOTHING`, c.CallId, joinId, joinedBy, c.Timestamp); err != nil {
			return "", 0, nil, err
		}
		if err := e.rebuild(joinId, cfg); err != nil {
			return "", 0, nil, err
		}
		return "updated", joinId, &c, nil
	case start:
		id, err := e.create(c)
		if err != nil {
			return "", 0, nil, err
		}
		if err := e.rebuild(id, cfg); err != nil {
			return "", 0, nil, err
		}
		return "created", id, &c, nil
	}
	return "", 0, nil, nil
}

func (e *IncidentGroupEngine) loadCandidates(c incidentCallFacts, cfg incidentGroupSettings) ([]incidentCandidate, error) {
	window := cfg.Windows.UnitMs
	if cfg.Windows.ActiveMs > window {
		window = cfg.Windows.ActiveMs
	}
	rows, err := e.controller.Database.Sql.Query(`SELECT "incidentGroupId", "address", "lat", "lon", "pinQuality", "units", "startedAt", "lastActivityAt"
		FROM "incidentGroups"
		WHERE "systemId" = $1 AND "lastActivityAt" >= $2 AND "startedAt" >= $3 AND "startedAt" <= $4
		ORDER BY "lastActivityAt" DESC`,
		c.SystemId, c.Timestamp-window, c.Timestamp-incidentLookbackHours*3600*1000, c.Timestamp+2*60*1000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []incidentCandidate
	for rows.Next() {
		var cand incidentCandidate
		var units string
		if err := rows.Scan(&cand.Id, &cand.Address, &cand.Lat, &cand.Lon, &cand.PinQuality, &units, &cand.StartedAt, &cand.LastActivityAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(units), &cand.Units)
		out = append(out, cand)
	}
	return out, rows.Err()
}

func (e *IncidentGroupEngine) create(c incidentCallFacts) (uint64, error) {
	db := e.controller.Database.Sql
	label := ""
	if sys, ok := e.controller.Systems.GetSystemById(c.SystemId); ok && sys != nil {
		label = sys.Label
	}
	prefix := incidentNumberPrefix(label) + "-" + time.UnixMilli(c.Timestamp).Format("060102") + "-"
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM "incidentGroups" WHERE "number" LIKE $1`, prefix+"%").Scan(&count); err != nil {
		return 0, err
	}
	now := time.Now().UnixMilli()
	var id uint64
	err := db.QueryRow(`INSERT INTO "incidentGroups" ("number", "systemId", "startedAt", "lastActivityAt", "dispatchCallId", "updatedAt")
		VALUES ($1, $2, $3, $3, $4, $5) RETURNING "incidentGroupId"`,
		fmt.Sprintf("%s%03d", prefix, count+1), c.SystemId, c.Timestamp, c.CallId, now).Scan(&id)
	if err != nil {
		return 0, err
	}
	_, err = db.Exec(`INSERT INTO "incidentGroupCalls" ("callId", "incidentGroupId", "joinedBy", "timestamp") VALUES ($1, $2, 'dispatch', $3)`,
		c.CallId, id, c.Timestamp)
	return id, err
}

func (e *IncidentGroupEngine) loadIncidentCalls(groupId uint64, unitWords string) ([]incidentCallFacts, error) {
	rows, err := e.controller.Database.Sql.Query(incidentCallFactsSelect+`
		JOIN "incidentGroupCalls" igc ON igc."callId" = c."callId"
		WHERE igc."incidentGroupId" = $1 ORDER BY c."timestamp" ASC, c."callId" ASC`, groupId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []incidentCallFacts
	for rows.Next() {
		c, err := scanIncidentCallFacts(rows, unitWords)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (e *IncidentGroupEngine) rebuild(groupId uint64, cfg incidentGroupSettings) error {
	calls, err := e.loadIncidentCalls(groupId, cfg.UnitWords)
	if err != nil {
		return err
	}
	if len(calls) == 0 {
		_, err := e.controller.Database.Sql.Exec(`DELETE FROM "incidentGroups" WHERE "incidentGroupId" = $1`, groupId)
		return err
	}
	s := rebuildIncidentSnapshot(calls, e.severityOf)
	units, _ := json.Marshal(s.Units)
	if s.Units == nil {
		units = []byte("[]")
	}
	_, err = e.controller.Database.Sql.Exec(`UPDATE "incidentGroups" SET "title" = $1, "severity" = $2, "kind" = $3,
		"address" = $4, "lat" = $5, "lon" = $6, "pinQuality" = $7, "units" = $8, "dispatchCallId" = $9,
		"startedAt" = $10, "lastActivityAt" = $11, "callCount" = $12, "updatedAt" = $13, "addressKey" = $14
		WHERE "incidentGroupId" = $15`,
		s.Title, s.Severity, s.Kind, s.Address, s.Lat, s.Lon, s.PinQuality, string(units), s.DispatchCallId,
		s.StartedAt, s.LastActivityAt, s.CallCount, time.Now().UnixMilli(), normalizeIncidentAddress(s.Address), groupId)
	return err
}

// Backfill groups mapped calls from the last incidentBackfillHours that are not
// in an incident yet, oldest first: after the feature is switched on, or calls
// mapped while the server was down.
func (e *IncidentGroupEngine) Backfill() {
	if e == nil {
		return
	}
	cfg := e.settings()
	if !cfg.Enabled {
		return
	}
	e.fillAddressKeys()
	since := time.Now().Add(-incidentBackfillHours * time.Hour).UnixMilli()
	rows, err := e.controller.Database.Sql.Query(`SELECT c."callId" FROM "calls" c
		WHERE c."timestamp" >= $1 AND COALESCE(c."incidentMappingProcessedAt", 0) > 0
		AND NOT EXISTS (SELECT 1 FROM "incidentGroupCalls" igc WHERE igc."callId" = c."callId")
		ORDER BY c."timestamp" ASC, c."callId" ASC`, since)
	if err != nil {
		e.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("incident grouping backfill: %v", err))
		return
	}
	var ids []uint64
	for rows.Next() {
		var id uint64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	grouped := 0
	for _, id := range ids {
		e.mutex.Lock()
		event, _, _, err := e.groupCall(id, cfg)
		e.mutex.Unlock()
		if err != nil {
			e.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("incident grouping backfill call %d: %v", id, err))
			continue
		}
		if event != "" {
			grouped++
		}
	}
	if grouped > 0 {
		e.controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("incident grouping backfill: grouped %d of %d calls", grouped, len(ids)))
	}
}

// fillAddressKeys sets addressKey on incidents saved before the column existed.
func (e *IncidentGroupEngine) fillAddressKeys() {
	rows, err := e.controller.Database.Sql.Query(`SELECT "incidentGroupId", "address" FROM "incidentGroups"
		WHERE "addressKey" = '' AND "address" <> ''`)
	if err != nil {
		return
	}
	keys := map[uint64]string{}
	for rows.Next() {
		var id uint64
		var addr string
		if rows.Scan(&id, &addr) == nil {
			if key := normalizeIncidentAddress(addr); key != "" {
				keys[id] = key
			}
		}
	}
	rows.Close()
	for id, key := range keys {
		_, _ = e.controller.Database.Sql.Exec(`UPDATE "incidentGroups" SET "addressKey" = $1 WHERE "incidentGroupId" = $2`, key, id)
	}
}

func (e *IncidentGroupEngine) pruneOld() {
	e.mutex.Lock()
	due := time.Since(e.lastPrune) > time.Hour
	if due {
		e.lastPrune = time.Now()
	}
	e.mutex.Unlock()
	if !due {
		return
	}
	cutoff := time.Now().Add(-incidentRetentionDays * 24 * time.Hour).UnixMilli()
	if _, err := e.controller.Database.Sql.Exec(`DELETE FROM "incidentGroups" WHERE "lastActivityAt" < $1`, cutoff); err != nil {
		e.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("incident grouping prune: %v", err))
	}
}

func (e *IncidentGroupEngine) broadcast(event string, groupId uint64, trigger *incidentCallFacts) {
	if trigger == nil || e.controller.Clients == nil {
		return
	}
	row, err := e.loadGroupRow(groupId)
	if err != nil || row == nil {
		return
	}
	// The card shows the dispatch call, so send it to listeners who may hear
	// the dispatch talkgroup, timed by the call that changed the incident.
	dispatchSys, ok := e.controller.Systems.GetSystemById(row.SystemId)
	if !ok {
		return
	}
	dispatchTgId := trigger.TalkgroupId
	if row.DispatchTalkgroupId > 0 {
		dispatchTgId = row.DispatchTalkgroupId
	}
	tg, ok := dispatchSys.Talkgroups.GetTalkgroupById(dispatchTgId)
	if !ok {
		return
	}
	call := &Call{Id: trigger.CallId, System: dispatchSys, Talkgroup: tg, Timestamp: time.UnixMilli(trigger.Timestamp)}
	payload := map[string]any{"event": event, "incident": row.toJSON(e.settings().Windows.ActiveMs, time.Now().UnixMilli())}
	e.controller.Clients.emitToMapClients(e.controller, call, MessageCommandIncidentGroup, payload)
}

// ---------------------------------------------------------------------------
// Reading incidents back (feed, detail, broadcast)

type incidentGroupRow struct {
	Id                     uint64
	Number                 string
	SystemId               uint64
	SystemLabel            string
	Title                  string
	Severity               string
	Kind                   string
	Address                string
	AddressKey             string
	Lat                    float64
	Lon                    float64
	PinQuality             string
	Units                  []string
	DispatchCallId         uint64
	DispatchTalkgroupId    uint64
	DispatchTalkgroupLabel string
	DispatchTranscript     string
	DispatchTimestamp      int64
	DispatchHasTones       bool
	StartedAt              int64
	LastActivityAt         int64
	CallCount              int
	// SystemRef and TalkgroupRefs are the radio ids of the incident's system and
	// of every talkgroup its calls were on. Listeners' talkgroup selections are
	// keyed by these refs, so the feed can show only incidents on talkgroups
	// they have turned on.
	SystemRef     uint64
	TalkgroupRefs []uint64
}

const incidentGroupRowSelect = `SELECT g."incidentGroupId", g."number", g."systemId", COALESCE(s."label", ''),
	g."title", g."severity", g."kind", g."address", g."lat", g."lon", g."pinQuality", g."units",
	g."dispatchCallId", COALESCE(c."talkgroupId", 0), COALESCE(t."label", ''), COALESCE(c."transcript", ''),
	COALESCE(c."timestamp", 0), COALESCE(c."hasTones", false),
	g."startedAt", g."lastActivityAt", g."callCount", g."addressKey",
	COALESCE(s."systemRef", 0), COALESCE(t."talkgroupRef", 0),
	COALESCE((SELECT string_agg(DISTINCT t2."talkgroupRef"::text, ',')
		FROM "incidentGroupCalls" gc
		JOIN "calls" c2 ON c2."callId" = gc."callId"
		JOIN "talkgroups" t2 ON t2."talkgroupId" = c2."talkgroupId"
		WHERE gc."incidentGroupId" = g."incidentGroupId" AND c2."systemId" = g."systemId"), '')
	FROM "incidentGroups" g
	LEFT JOIN "systems" s ON s."systemId" = g."systemId"
	LEFT JOIN "calls" c ON c."callId" = g."dispatchCallId"
	LEFT JOIN "talkgroups" t ON t."talkgroupId" = c."talkgroupId" AND t."systemId" = c."systemId"`

func scanIncidentGroupRow(rows interface{ Scan(...any) error }) (*incidentGroupRow, error) {
	var r incidentGroupRow
	var units, talkgroupRefs string
	var dispatchTalkgroupRef uint64
	if err := rows.Scan(&r.Id, &r.Number, &r.SystemId, &r.SystemLabel, &r.Title, &r.Severity, &r.Kind, &r.Address,
		&r.Lat, &r.Lon, &r.PinQuality, &units, &r.DispatchCallId, &r.DispatchTalkgroupId, &r.DispatchTalkgroupLabel,
		&r.DispatchTranscript, &r.DispatchTimestamp, &r.DispatchHasTones, &r.StartedAt, &r.LastActivityAt, &r.CallCount,
		&r.AddressKey, &r.SystemRef, &dispatchTalkgroupRef, &talkgroupRefs); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(units), &r.Units)
	if r.Units == nil {
		r.Units = []string{}
	}
	r.TalkgroupRefs = parseIncidentTalkgroupRefs(talkgroupRefs, dispatchTalkgroupRef)
	return &r, nil
}

// parseIncidentTalkgroupRefs reads the comma-separated talkgroup refs of an
// incident's calls, with the dispatch talkgroup first.
func parseIncidentTalkgroupRefs(list string, dispatchTalkgroupRef uint64) []uint64 {
	ids := []uint64{}
	seen := map[uint64]bool{}
	add := func(id uint64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	add(dispatchTalkgroupRef)
	for _, part := range strings.Split(list, ",") {
		if id, err := strconv.ParseUint(strings.TrimSpace(part), 10, 64); err == nil {
			add(id)
		}
	}
	return ids
}

func (e *IncidentGroupEngine) loadGroupRow(id uint64) (*incidentGroupRow, error) {
	r, err := scanIncidentGroupRow(e.controller.Database.Sql.QueryRow(incidentGroupRowSelect+` WHERE g."incidentGroupId" = $1`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

func (r *incidentGroupRow) status(activeMs, nowMs int64) string {
	if nowMs-r.LastActivityAt < activeMs {
		return "active"
	}
	return "closed"
}

func (r *incidentGroupRow) toJSON(activeMs, nowMs int64) map[string]any {
	updates := r.CallCount - 1
	if updates < 0 {
		updates = 0
	}
	return map[string]any{
		"id":                     r.Id,
		"number":                 r.Number,
		"systemId":               r.SystemId,
		"systemLabel":            r.SystemLabel,
		"title":                  r.Title,
		"severity":               r.Severity,
		"kind":                   r.Kind,
		"side":                   map[bool]string{true: "police", false: "fire_ems"}[r.Kind == "police" || r.Kind == "shots"],
		"status":                 r.status(activeMs, nowMs),
		"address":                r.Address,
		"lat":                    r.Lat,
		"lon":                    r.Lon,
		"pinQuality":             r.PinQuality,
		"units":                  r.Units,
		"dispatchCallId":         r.DispatchCallId,
		"dispatchTalkgroupId":    r.DispatchTalkgroupId,
		"systemRef":              r.SystemRef,
		"talkgroupRefs":          r.TalkgroupRefs,
		"dispatchTalkgroupLabel": r.DispatchTalkgroupLabel,
		"dispatchTranscript":     r.DispatchTranscript,
		"dispatchHasTones":       r.DispatchHasTones,
		"startedAt":              r.StartedAt,
		"lastActivityAt":         r.LastActivityAt,
		"callCount":              r.CallCount,
		"updateCount":            updates,
		"activeUntil":            r.LastActivityAt + activeMs,
	}
}
