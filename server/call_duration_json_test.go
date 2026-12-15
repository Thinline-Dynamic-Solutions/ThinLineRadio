package main

import (
	"encoding/json"
	"testing"
	"time"
)

func TestCallMarshalJSONIncludesDuration(t *testing.T) {
	call := &Call{
		Id:        42,
		Timestamp: time.Unix(1_700_000_000, 0).UTC(),
		Duration:  14.2,
		AudioMime: "audio/mp4",
	}
	b, err := call.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	d, ok := m["duration"].(float64)
	if !ok || d != 14.2 {
		t.Fatalf("duration = %v (%T), want 14.2", m["duration"], m["duration"])
	}

	call.Duration = 0
	b, err = call.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	m = map[string]any{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["duration"]; ok {
		t.Fatalf("zero duration should be omitted, got %v", m["duration"])
	}
}
