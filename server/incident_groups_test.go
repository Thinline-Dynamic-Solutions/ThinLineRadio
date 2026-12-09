// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"reflect"
	"testing"
)

func TestExtractIncidentUnits(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"Engine 7, Ladder 3, Medic 12 respond structure fire 1200 W Jackson", []string{"Engine 7", "Ladder 3", "Medic 12"}},
		{"Eng 7 on scene, batt 1 command", []string{"Engine 7", "Battalion 1"}},
		{"Medic 12 transporting one to Ball", []string{"Medic 12"}},
		{"Engine 14 respond 6026 Madison Ave", []string{"Engine 14"}},
		{"respond to apartment unit 4 for a fall, Medic 19", []string{"Medic 19"}},
		{"Deputy 43 and Car 45 en route", []string{"Deputy 43", "Car 45"}},
		{"County Road 600 East", nil},
		{"Medic 12 copy, medic 12 en route", []string{"Medic 12"}},
	}
	for _, c := range cases {
		if got := extractIncidentUnits(c.in, ""); !reflect.DeepEqual(got, c.want) {
			t.Errorf("extractIncidentUnits(%q) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := extractIncidentUnits("Rig 4 respond", "rig=Rig"); !reflect.DeepEqual(got, []string{"Rig 4"}) {
		t.Errorf("custom unit words = %v", got)
	}
}

func TestNormalizeIncidentAddress(t *testing.T) {
	same := [][2]string{
		{"1200 W Jackson St", "1200 West Jackson Street"},
		{"1200 W JACKSON", "1200 w. jackson st."},
		{"County Road 600 East", "CR 600 E"},
		{"6026 Madison Ave, Muncie", "6026 Madison Avenue"},
	}
	for _, p := range same {
		if a, b := normalizeIncidentAddress(p[0]), normalizeIncidentAddress(p[1]); a != b {
			t.Errorf("%q -> %q, %q -> %q: want equal", p[0], a, p[1], b)
		}
	}
	if normalizeIncidentAddress("1200 W Jackson St") == normalizeIncidentAddress("1210 W Jackson St") {
		t.Error("different house numbers must not match")
	}
}

func TestDefaultIncidentSeverity(t *testing.T) {
	cases := map[string]string{
		"SHOTS FIRED":                  IncidentSeverityHigh,
		"STRUCTURE FIRE":               IncidentSeverityHigh,
		"CARDIAC ARREST":               IncidentSeverityHigh,
		"PURSUIT":                      IncidentSeverityHigh,
		"ENTRAPMENT/RESCUE":            IncidentSeverityHigh,
		"CRASH WITH REPORTED INJURIES": IncidentSeverityModerate,
		"VEHICLE FIRE":                 IncidentSeverityModerate,
		"SMOKE INVESTIGATION":          IncidentSeverityModerate,
		"OVERDOSE":                     IncidentSeverityModerate,
		"CHEST PAINS":                  IncidentSeverityModerate,
		"DOMESTIC":                     IncidentSeverityModerate,
		"FIRE ALARM DROP":              IncidentSeverityLow,
		"FIREWORKS COMPLAINT":          IncidentSeverityLow,
		"LIFT ASSIST":                  IncidentSeverityLow,
		"DISTURBANCE":                  IncidentSeverityLow,
	}
	for label, want := range cases {
		if got := defaultIncidentSeverity(label); got != want {
			t.Errorf("defaultIncidentSeverity(%q) = %q, want %q", label, got, want)
		}
	}
	if got := effectiveIncidentSeverity("DISTURBANCE", "high"); got != IncidentSeverityHigh {
		t.Errorf("admin severity ignored: %q", got)
	}
}

func TestStartsIncident(t *testing.T) {
	cases := []struct {
		c    incidentCallFacts
		want bool
	}{
		{incidentCallFacts{HasTones: true, Transcript: "Medic 12 on scene"}, true},
		{incidentCallFacts{Transcript: "Medic 12 respond 400 Walnut for a fall", Nature: "FALL", Address: "400 Walnut"}, true},
		{incidentCallFacts{Transcript: "Copy, en route", Nature: "UNKNOWN PROBLEM"}, false},
		{incidentCallFacts{Transcript: "Engine 7 on scene at 1200 W Jackson", Address: "1200 W Jackson"}, false},
		{incidentCallFacts{Transcript: "Medic 12 transporting one"}, false},
		{incidentCallFacts{Transcript: "10-8", Nature: ""}, false},
	}
	for _, c := range cases {
		if got := startsIncident(c.c); got != c.want {
			t.Errorf("startsIncident(%q) = %v, want %v", c.c.Transcript, got, c.want)
		}
	}
}

func TestChooseIncident(t *testing.T) {
	min := int64(60 * 1000)
	w := incidentGroupingWindows{ActiveMs: 45 * min, UnitMs: 75 * min}
	t0 := int64(1_000_000_000_000)
	fire := incidentCandidate{Id: 1, Address: "1200 W Jackson St", Units: []string{"Engine 7", "Medic 12"}, StartedAt: t0, LastActivityAt: t0 + 5*min}
	cands := []incidentCandidate{fire}

	call := func(offsetMin int64, transcript, address string, tones bool, nature string) incidentCallFacts {
		return incidentCallFacts{Timestamp: t0 + offsetMin*min, Transcript: transcript, Address: address, HasTones: tones,
			Nature: nature, Units: extractIncidentUnits(transcript, "")}
	}

	// Second tone-out to the same address joins.
	if id, by, start := chooseIncident(call(10, "Ladder 3 respond 1200 West Jackson Street", "1200 West Jackson Street", true, "STRUCTURE FIRE"), cands, w); id != 1 || by != "address" || start {
		t.Errorf("same address: got %d %q %v", id, by, start)
	}
	// A unit already on it joins, with no address.
	if id, by, _ := chooseIncident(call(40, "Medic 12 transporting one", "", false, ""), cands, w); id != 1 || by != "unit" {
		t.Errorf("unit follow-up: got %d %q", id, by)
	}
	// ...but a different address means the unit went somewhere else.
	if id, by, start := chooseIncident(call(40, "Medic 12 respond 400 Walnut for a fall", "400 Walnut", false, "FALL"), cands, w); id != 0 || by != "dispatch" || !start {
		t.Errorf("unit elsewhere: got %d %q %v", id, by, start)
	}
	// Same address after the active window starts a new incident.
	if id, _, start := chooseIncident(call(60, "Ladder 5 respond 1200 W Jackson St", "1200 W Jackson St", true, "STRUCTURE FIRE"), cands, w); id != 0 || !start {
		t.Errorf("address after active window: got %d %v", id, start)
	}
	// A unit after the unit window does not join, and a follow-up never starts one.
	if id, by, start := chooseIncident(call(90, "Medic 12 clear", "", false, ""), cands, w); id != 0 || by != "" || start {
		t.Errorf("stale unit follow-up: got %d %q %v", id, by, start)
	}
}

func TestRebuildIncidentSnapshot(t *testing.T) {
	calls := []incidentCallFacts{
		{CallId: 1, Timestamp: 100, HasTones: true, Nature: "SMOKE INVESTIGATION", Address: "1200 W Jackson St",
			Transcript: "Engine 7 respond smoke investigation 1200 W Jackson", Units: []string{"Engine 7"}, TagLabel: "Fire"},
		{CallId: 2, Timestamp: 200, Nature: "STRUCTURE FIRE", Address: "1200 W Jackson St", Lat: 40.19, Lon: -85.39, GeoStatus: "geocoded",
			Units: []string{"Engine 7", "Ladder 3"}},
		{CallId: 3, Timestamp: 300, Transcript: "Medic 12 on scene", Units: []string{"Medic 12"}},
	}
	s := rebuildIncidentSnapshot(calls, defaultIncidentSeverity)
	if s.Title != "STRUCTURE FIRE" || s.Severity != IncidentSeverityHigh || s.Kind != "fire" {
		t.Errorf("title/severity/kind = %q %q %q", s.Title, s.Severity, s.Kind)
	}
	if !reflect.DeepEqual(s.Units, []string{"Engine 7", "Ladder 3", "Medic 12"}) {
		t.Errorf("units = %v", s.Units)
	}
	if s.DispatchCallId != 1 || s.StartedAt != 100 || s.LastActivityAt != 300 || s.CallCount != 3 {
		t.Errorf("dispatch/start/last/count = %d %d %d %d", s.DispatchCallId, s.StartedAt, s.LastActivityAt, s.CallCount)
	}
	if s.PinQuality != "exact" || s.Lat != 40.19 {
		t.Errorf("pin = %q %v", s.PinQuality, s.Lat)
	}

	tone := rebuildIncidentSnapshot([]incidentCallFacts{{CallId: 9, HasTones: true, Transcript: "tones"}}, defaultIncidentSeverity)
	if tone.Title != "TONE-OUT" || tone.Severity != IncidentSeverityLow {
		t.Errorf("tone-only = %q %q", tone.Title, tone.Severity)
	}
}

func TestIncidentKindAndPrefix(t *testing.T) {
	kinds := map[[2]string]string{
		{"SHOTS FIRED", "Law"}:               "shots",
		{"STRUCTURE FIRE", "Fire"}:           "fire",
		{"CRASH WITH REPORTED INJURIES", ""}: "crash",
		{"CARDIAC ARREST", "Fire"}:           "ems",
		{"DISTURBANCE", "Law"}:               "police",
		{"FIRE ALARM DROP", "Fire Dispatch"}: "fire",
		{"UNKNOWN PROBLEM", "EMS Dispatch"}:  "ems",
	}
	for in, want := range kinds {
		if got := incidentKind(in[0], in[1]); got != want {
			t.Errorf("incidentKind(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
	for in, want := range map[string]string{"Delaware County": "DEL", "Jay County": "JAY", "911": "INC", "OH": "OH"} {
		if got := incidentNumberPrefix(in); got != want {
			t.Errorf("incidentNumberPrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseIncidentTalkgroupRefs(t *testing.T) {
	got := parseIncidentTalkgroupRefs("12, 7,12,x,", 7)
	if len(got) != 2 || got[0] != 7 || got[1] != 12 {
		t.Fatalf("got %v, want [7 12] with the dispatch talkgroup first", got)
	}
	if got := parseIncidentTalkgroupRefs("", 0); len(got) != 0 {
		t.Fatalf("empty list: got %v", got)
	}
}
