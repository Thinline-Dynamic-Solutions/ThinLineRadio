// Copyright (C) 2026 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// setupContinueFree is a listener whose access expired, on a paid group,
// with a free public group on offer.
func setupContinueFree(t *testing.T, subStatus string) *bundleE2E {
	t.Helper()
	e := setupBundleE2E(t)
	e.api.Controller.Options.StripePaywallEnabled = true
	e.api.Controller.UserGroups.groups[300] = &UserGroup{Id: 300, Name: "Free Listening", IsPublicRegistration: true}
	e.fake.subs["sub_1"].status = subStatus
	e.user.SubscriptionStatus = subStatus
	e.user.PinExpiresAt = 1 // expired
	return e
}

func TestContinueFreeAsksBeforeCancelingAPlanThatStillBills(t *testing.T) {
	for _, status := range []string{"past_due", "unpaid", "active", "trialing"} {
		e := setupContinueFree(t, status)
		groups := fmt.Sprint(e.user.GroupIds())

		code, res := e.post(t, e.api.UserContinueFreeHandler, "/api/user/continue-free", map[string]any{"pin": "1234"})
		if code != http.StatusConflict {
			t.Fatalf("%s: got %d %v, want 409", status, code, res)
		}
		if res["code"] != continueFreeCode || res["status"] != status {
			t.Fatalf("%s: unexpected body %v", status, res)
		}
		wantProblem := status == "past_due" || status == "unpaid"
		if res["paymentProblem"] != wantProblem {
			t.Fatalf("%s: paymentProblem = %v, want %v", status, res["paymentProblem"], wantProblem)
		}
		if msg, _ := res["error"].(string); !strings.Contains(msg, "cancels") {
			t.Fatalf("%s: the message must say the plan is canceled: %q", status, msg)
		}
		if e.fake.subs["sub_1"].status != status {
			t.Fatalf("%s: the subscription was canceled without confirmation (now %s)", status, e.fake.subs["sub_1"].status)
		}
		if e.user.StripeSubscriptionId != "sub_1" || fmt.Sprint(e.user.GroupIds()) != groups {
			t.Fatalf("%s: the account changed without confirmation: sub=%q groups=%v", status, e.user.StripeSubscriptionId, e.user.GroupIds())
		}
	}
}

func TestContinueFreeUsesStripeStatusOverStoredStatus(t *testing.T) {
	// Stored status can be stale (it said "canceled" while Stripe still
	// retried the renewal): Stripe decides.
	e := setupContinueFree(t, "past_due")
	e.user.SubscriptionStatus = "canceled"
	if got := e.api.paidPlanStatusForContinueFree(e.user, nil); got != "past_due" {
		t.Fatalf("got %q, want past_due from Stripe", got)
	}
	e.fake.subs["sub_1"].status = "canceled"
	e.user.SubscriptionStatus = "active"
	if got := e.api.paidPlanStatusForContinueFree(e.user, nil); got != "" {
		t.Fatalf("a canceled subscription has nothing to cancel, got %q", got)
	}
	e.user.StripeSubscriptionId = ""
	if got := e.api.paidPlanStatusForContinueFree(e.user, nil); got != "" {
		t.Fatalf("no subscription has nothing to cancel, got %q", got)
	}
}

func TestSwitchedToFreePlanEmailMentionsCancellationOnlyWhenItHappened(t *testing.T) {
	u := &User{Email: "a@example.com", FirstName: "Ashley"}
	paid := &UserGroup{Name: "Tri-State <Area>"}
	free := &UserGroup{Name: "Public Safety - Free"}
	with := switchedToFreePlanEmailHTML(u, paid, free, "TSSN", true)
	without := switchedToFreePlanEmailHTML(u, paid, free, "TSSN", false)
	if !strings.Contains(with, "was canceled") || strings.Contains(without, "was canceled") {
		t.Fatal("the cancellation line must follow the canceled flag")
	}
	if strings.Contains(with, "<Area>") || !strings.Contains(with, "&lt;Area&gt;") {
		t.Fatal("group names must be escaped")
	}
	if !strings.Contains(with, "Hi Ashley") || !strings.Contains(with, "Public Safety - Free") {
		t.Fatal("missing greeting or plan name")
	}
}

func TestContinueFreeDoesntAskWhenNothingWouldBeCanceled(t *testing.T) {
	e := setupContinueFree(t, "past_due")
	e.api.Controller.Options.StripePaywallEnabled = false
	if got := e.api.paidPlanStatusForContinueFree(e.user, nil); got != "" {
		t.Fatalf("without the paywall nothing is canceled, got %q", got)
	}
	e.api.Controller.Options.StripePaywallEnabled = true
	e.user.IsGroupAdmin = true
	if got := e.api.paidPlanStatusForContinueFree(e.user, &UserGroup{BillingEnabled: true, BillingMode: "group_admin"}); got != "" {
		t.Fatalf("a group admin's shared plan isn't canceled here, got %q", got)
	}
}
