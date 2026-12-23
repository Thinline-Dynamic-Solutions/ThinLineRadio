// Copyright (C) 2026 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package main

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stripe/stripe-go/v76"
)

func TestInvoiceSubscriptionIDReadsBothShapes(t *testing.T) {
	cases := []struct {
		name, raw, want string
	}{
		{"top-level field", `{"id":"in_1","subscription":"sub_top"}`, "sub_top"},
		{"parent id", `{"id":"in_1","parent":{"type":"subscription_details","subscription_details":{"subscription":"sub_parent"}}}`, "sub_parent"},
		{"parent expanded", `{"id":"in_1","parent":{"subscription_details":{"subscription":{"id":"sub_obj","object":"subscription"}}}}`, "sub_obj"},
		{"one-time invoice", `{"id":"in_1","parent":null}`, ""},
		{"no parent details", `{"id":"in_1","parent":{"type":"quote_details","quote_details":{"quote":"qt_1"}}}`, ""},
	}
	for _, c := range cases {
		var inv stripe.Invoice
		if err := json.Unmarshal([]byte(c.raw), &inv); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := invoiceSubscriptionID([]byte(c.raw), &inv); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestIgnoreSubscriptionEvent(t *testing.T) {
	cases := []struct {
		name          string
		current, curS string
		sub, status   string
		ignore        bool
	}{
		{"expired checkout attempt while paid plan is active", "sub_paid", "active", "sub_try", "incomplete_expired", true},
		{"incomplete checkout attempt", "sub_paid", "active", "sub_try", "incomplete", true},
		{"first checkout attempt with no subscription yet", "", "", "sub_try", "incomplete", true},
		{"old subscription canceled after a new one started", "sub_new", "active", "sub_old", "canceled", true},
		{"other subscription past due while current is trialing", "sub_new", "trialing", "sub_old", "past_due", true},
		{"new subscription takes over", "sub_old", "canceled", "sub_new", "active", false},
		{"new trial takes over a live plan", "sub_old", "active", "sub_new", "trialing", false},
		{"current subscription canceled", "sub_paid", "active", "sub_paid", "canceled", false},
		{"current subscription past due", "sub_paid", "active", "sub_paid", "past_due", false},
		{"current incomplete subscription expires", "sub_paid", "incomplete", "sub_paid", "incomplete_expired", false},
		{"other subscription ends when nothing else bills", "sub_old", "canceled", "sub_other", "canceled", false},
		{"no subscription linked yet", "", "", "sub_new", "active", false},
		{"cancellation after moving to the free plan", "", "not_billed", "sub_paid", "canceled", true},
		{"late past_due after the cancellation", "sub_paid", "canceled", "sub_paid", "past_due", true},
		{"late unpaid after the cancellation", "sub_paid", "canceled", "sub_paid", "unpaid", true},
		{"renewed active on a subscription recorded as canceled", "sub_paid", "canceled", "sub_paid", "active", false},
		{"repeated cancellation", "sub_paid", "canceled", "sub_paid", "canceled", false},
		{"subscribing again from the free plan", "", "not_billed", "sub_new", "active", false},
	}
	for _, c := range cases {
		u := &User{StripeSubscriptionId: c.current, SubscriptionStatus: c.curS}
		if got, _ := ignoreSubscriptionEvent(u, c.sub, c.status); got != c.ignore {
			t.Errorf("%s: ignore = %v, want %v", c.name, got, c.ignore)
		}
	}
}

func TestStatusAfterPaidInvoice(t *testing.T) {
	for status, want := range map[stripe.SubscriptionStatus]bool{
		"active": true, "trialing": true, "past_due": true, "unpaid": true,
		"canceled": false, "incomplete_expired": false, "incomplete": false,
	} {
		got, ok := statusAfterPaidInvoice(&stripe.Subscription{Status: status})
		if ok != want || got != string(status) {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", status, got, ok, status, want)
		}
	}
	if _, ok := statusAfterPaidInvoice(nil); ok {
		t.Fatal("no subscription should restore nothing")
	}
}

// The webhook handlers below return before saving when they ignore an event,
// so these run without a database: any change to the user would mean the
// event was applied.

func webhookUser(e *bundleE2E) (status string, pin uint64, sub string, groups string) {
	return e.user.SubscriptionStatus, e.user.PinExpiresAt, e.user.StripeSubscriptionId, fmt.Sprint(e.user.GroupIds())
}

func expectUserUnchanged(t *testing.T, e *bundleE2E, what string, run func()) {
	t.Helper()
	s, p, sub, g := webhookUser(e)
	run()
	s2, p2, sub2, g2 := webhookUser(e)
	if s != s2 || p != p2 || sub != sub2 || g != g2 {
		t.Fatalf("%s changed the user: status %q->%q pin %d->%d sub %q->%q groups %s->%s", what, s, s2, p, p2, sub, sub2, g, g2)
	}
}

func TestExpiredCheckoutAttemptLeavesPaidPlanAlone(t *testing.T) {
	e := setupBundleE2E(t)
	e.user.PinExpiresAt = 4102444800
	raw := []byte(`{"id":"sub_try","object":"subscription","customer":"cus_1","status":"incomplete_expired","metadata":{"rdio_user_id":"1"}}`)
	expectUserUnchanged(t, e, "an expired checkout attempt", func() {
		e.api.handleSubscriptionEvent(raw, "incomplete_expired")
	})
}

func TestOldSubscriptionEndingLeavesNewOneAlone(t *testing.T) {
	e := setupBundleE2E(t)
	e.user.PinExpiresAt = 4102444800
	raw := []byte(`{"id":"sub_old","object":"subscription","customer":"cus_1","status":"canceled","ended_at":1797000000}`)
	expectUserUnchanged(t, e, "the end of an older subscription", func() {
		e.api.handleSubscriptionEvent(raw, "canceled")
	})
}

func TestPayingAnInvoiceOfAnEndedSubscriptionRestoresNothing(t *testing.T) {
	e := setupBundleE2E(t)
	// The account moved to the free plan and its subscription was canceled;
	// the listener then paid the open renewal invoice from Stripe's email.
	e.fake.subs["sub_1"].status = "canceled"
	e.user.SubscriptionStatus = "canceled"
	e.user.PinExpiresAt = 0
	raw := []byte(`{"id":"in_late","object":"invoice","customer":"cus_1","billing_reason":"subscription_cycle","status":"paid",
		"parent":{"type":"subscription_details","subscription_details":{"subscription":"sub_1"}}}`)
	expectUserUnchanged(t, e, "a late payment on a canceled subscription", func() {
		e.api.handleInvoicePaymentSucceeded(raw)
	})
	if e.user.SubscriptionStatus == "active" {
		t.Fatal("a canceled subscription must not be shown as active")
	}
}

func TestFailedFirstPaymentLeavesAccountAlone(t *testing.T) {
	e := setupBundleE2E(t)
	e.user.PinExpiresAt = 0 // a free listener keeps listening
	raw := []byte(`{"id":"in_first","object":"invoice","customer":"cus_1","billing_reason":"subscription_create","status":"open","amount_due":529,
		"parent":{"type":"subscription_details","subscription_details":{"subscription":"sub_try"}}}`)
	expectUserUnchanged(t, e, "a declined checkout", func() {
		e.api.handleInvoicePaymentFailed(raw)
	})
}

func TestFailedInvoiceOfAnotherSubscriptionLeavesCurrentAlone(t *testing.T) {
	e := setupBundleE2E(t)
	e.user.PinExpiresAt = 4102444800
	e.fake.addSub("sub_old", [2]any{"price_other_m", 1})
	e.fake.subs["sub_old"].status = "past_due"
	raw := []byte(`{"id":"in_old","object":"invoice","customer":"cus_1","billing_reason":"subscription_cycle","status":"open",
		"parent":{"type":"subscription_details","subscription_details":{"subscription":"sub_old"}}}`)
	expectUserUnchanged(t, e, "a failed renewal of an older subscription", func() {
		e.api.handleInvoicePaymentFailed(raw)
	})
}

const lastRetryInvoice = `{"id":"in_last","object":"invoice","customer":"cus_1","billing_reason":"subscription_cycle","status":"open","attempt_count":5,
	"parent":{"type":"subscription_details","subscription_details":{"subscription":"sub_1"}}}`

// The last retry failed and Stripe canceled the subscription. Its two events
// arrive in either order, and neither order may end on "past_due".
func TestLastFailedRetryAfterCancellationKeepsCanceled(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.subs["sub_1"].status = "canceled"
	e.user.SubscriptionStatus = "canceled"
	e.user.PinExpiresAt = 1797000000
	expectUserUnchanged(t, e, "a failed payment on a canceled subscription", func() {
		e.api.handleInvoicePaymentFailed([]byte(lastRetryInvoice))
	})
}

func TestLastFailedRetryBeforeCancellationWaitsForIt(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.subs["sub_1"].status = "canceled"
	e.user.SubscriptionStatus = "past_due"
	e.user.PinExpiresAt = 4102444800
	expectUserUnchanged(t, e, "a failed payment ahead of the cancellation event", func() {
		e.api.handleInvoicePaymentFailed([]byte(lastRetryInvoice))
	})
}

func TestFailedInvoiceOfEndedSubscription(t *testing.T) {
	sub := func(s string) *stripe.Subscription {
		return &stripe.Subscription{Status: stripe.SubscriptionStatus(s)}
	}
	cases := []struct {
		name          string
		current, curS string
		sub           *stripe.Subscription
		want          bool
	}{
		{"ordinary failed renewal", "sub_1", "active", sub("past_due"), false},
		{"later retry", "sub_1", "past_due", sub("past_due"), false},
		{"unpaid", "sub_1", "past_due", sub("unpaid"), false},
		{"canceled in Stripe", "sub_1", "past_due", sub("canceled"), true},
		{"Stripe unreachable, already canceled here", "sub_1", "canceled", nil, true},
		{"Stripe unreachable, still active here", "sub_1", "active", nil, false},
		{"other subscription ended here", "sub_0", "canceled", sub("past_due"), false},
	}
	for _, c := range cases {
		u := &User{StripeSubscriptionId: c.current, SubscriptionStatus: c.curS}
		if got := failedInvoiceOfEndedSubscription(u, "sub_1", c.sub); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if failedInvoiceOfEndedSubscription(&User{SubscriptionStatus: "canceled"}, "", nil) {
		t.Error("an invoice without a subscription is not an ended subscription")
	}
}
