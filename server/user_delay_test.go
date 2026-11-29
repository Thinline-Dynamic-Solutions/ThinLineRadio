package main

import "testing"

func TestLiveTierBeatsDelayedTierOnSharedSystem(t *testing.T) {
	c := freeGroupController(
		&UserGroup{Name: "Delayed", SystemAccess: "[1,2]", Delay: 30},
		&UserGroup{Name: "Live", SystemAccess: "[2]"},
	)
	u := &User{}
	u.SetGroupIds([]uint64{1, 2})
	if got := c.userEffectiveDelay(u, testCall(2, 10), 0); got != 0 {
		t.Fatalf("system 2 is live via the second group, got delay %d", got)
	}
	if got := c.userEffectiveDelay(u, testCall(1, 10), 0); got != 30 {
		t.Fatalf("system 1 is only in the delayed group, got delay %d", got)
	}
}

func TestDelayFallsBackToUserWhenNoGroupConfigures(t *testing.T) {
	c := freeGroupController(&UserGroup{Name: "Plain", SystemAccess: "[1]"})
	u := &User{Delay: 5}
	u.SetGroupIds([]uint64{1})
	if got := c.userEffectiveDelay(u, testCall(1, 10), 0); got != 5 {
		t.Fatalf("user-level delay should apply when no group configures one, got %d", got)
	}
}
