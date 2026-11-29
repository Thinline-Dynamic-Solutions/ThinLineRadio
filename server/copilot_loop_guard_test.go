package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const bigintTimestampErr = `ERROR: operator does not exist: bigint >= timestamp with time zone (SQLSTATE 42883)`

func TestCopilotLoopGuardRefusesAnExactRepeat(t *testing.T) {
	g := newCopilotLoopGuard()
	key := copilotCallKey("db_query", `{"sql": "SELECT 1"}`)
	if _, ok := g.priorFailure(key); ok {
		t.Fatal("no failure recorded yet")
	}
	g.recordFailure(key, bigintTimestampErr)
	if e, ok := g.priorFailure(copilotCallKey("db_query", `{ "sql":"SELECT 1" }`)); !ok || e != bigintTimestampErr {
		t.Fatalf("same call with different whitespace should match the recorded failure, got %q %v", e, ok)
	}
}

func TestCopilotLoopGuardCountsTheSameMistakeWithDifferentValues(t *testing.T) {
	g := newCopilotLoopGuard()
	errs := []string{
		`ERROR: operator does not exist: bigint >= timestamp with time zone (SQLSTATE 42883)`,
		`ERROR: operator does not exist: bigint < timestamp with time zone (SQLSTATE 42883)`,
	}
	n := 0
	for i := 0; i < copilotStuckErrorRepeats; i++ {
		n = g.recordFailure(copilotCallKey("db_query", `{"sql":"q`+string(rune('a'+i))+`"}`), errs[i%2])
	}
	if g.stuck() {
		// The two messages differ by operator, so they are separate signatures.
		t.Fatalf("different operators should not merge into one signature (count %d)", n)
	}
	for i := 0; i < copilotStuckErrorRepeats; i++ {
		g.recordFailure(copilotCallKey("db_query", `{"sql":"r`+string(rune('a'+i))+`"}`), `column "talkgroupID" does not exist at position 12`)
	}
	if !g.stuck() {
		t.Fatal("the same error repeated should mark the turn as stuck")
	}
}

func TestCopilotResultErrorIgnoresQueuedChanges(t *testing.T) {
	if copilotResultError(`{"queued":true,"pendingId":"x"}`) != "" {
		t.Fatal("queued changes are not failures")
	}
	if copilotResultError(`{"ok":true,"rows":[]}`) != "" {
		t.Fatal("successful result is not a failure")
	}
	if copilotResultError(`{"ok":false,"error":"boom"}`) != "boom" {
		t.Fatal("expected error text")
	}
}

func TestCopilotAppendNoteKeepsTheResult(t *testing.T) {
	out := copilotAppendNote(`{"ok":false,"error":"boom"}`, "change approach")
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatal(err)
	}
	if m["error"] != "boom" || m["guidance"] != "change approach" {
		t.Fatalf("got %v", m)
	}
}

func TestCopilotSQLErrorHintExplainsEpochTimes(t *testing.T) {
	hint := copilotSQLErrorHint(bigintTimestampErr)
	if !strings.Contains(hint, "milliseconds") || !strings.Contains(hint, "EXTRACT(EPOCH") {
		t.Fatalf("hint should explain epoch milliseconds, got %q", hint)
	}
	if copilotSQLErrorHint(`syntax error at or near "FROM"`) != "" {
		t.Fatal("unrelated errors get no hint")
	}
}

func TestCopilotSystemPromptExplainsEpochTimes(t *testing.T) {
	if !strings.Contains(copilotSystemPromptBase, `"calls"."timestamp" is in milliseconds`) {
		t.Fatal("system prompt should say how call times are stored")
	}
}
