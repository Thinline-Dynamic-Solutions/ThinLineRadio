package main

import (
	"testing"
	"time"
)

func testCooldownEngine(tgId uint64, cooldownSecs uint) *AlertEngine {
	tg := &Talkgroup{Id: tgId, TalkgroupRef: 100, AlertCooldownSeconds: cooldownSecs}
	sys := &System{Id: 1, SystemRef: 1, Talkgroups: &Talkgroups{List: []*Talkgroup{tg}}}
	// GetTalkgroupById needs a proper Talkgroups helper — use List lookup via Systems.
	sys.Talkgroups = NewTalkgroups()
	sys.Talkgroups.List = []*Talkgroup{tg}
	ctrl := &Controller{
		Systems: &Systems{List: []*System{sys}},
		Logs:    NewLogs(),
	}
	return NewAlertEngine(ctrl)
}

func TestAlertCooldownAllowsSameCallUpgrade(t *testing.T) {
	const tgID = uint64(42)
	engine := testCooldownEngine(tgID, 60)

	engine.recordPreAlertCooldown(tgID, 1001)
	if !engine.isPreAlertCooldownActive(tgID) {
		t.Fatal("pre cooldown should be active after pre-alert")
	}
	if engine.isTonePushCooldownBlocked(tgID, 1001) {
		t.Fatal("same call should upgrade pre → full")
	}
	if !engine.isTonePushCooldownBlocked(tgID, 1002) {
		t.Fatal("a different call's full alert should be blocked by the pre-alert window")
	}

	engine.recordToneAlertCooldown(tgID)
	if !engine.isTonePushCooldownBlocked(tgID, 1001) {
		t.Fatal("after a full push, even the same call should not push again")
	}
	if !engine.isPreAlertCooldownActive(tgID) {
		t.Fatal("pre-alerts should stay blocked after a full push")
	}
}

func TestAlertCooldownExpires(t *testing.T) {
	const tgID = uint64(7)
	engine := testCooldownEngine(tgID, 1)
	engine.recordPreAlertCooldown(tgID, 55)
	engine.cooldownMu.Lock()
	engine.lastPreAlertFiredAt[tgID] = time.Now().Add(-2 * time.Second)
	engine.cooldownMu.Unlock()
	if engine.isPreAlertCooldownActive(tgID) {
		t.Fatal("expired pre cooldown should not block")
	}
	if engine.isTonePushCooldownBlocked(tgID, 99) {
		t.Fatal("expired pre cooldown should not block a later full alert")
	}
}
