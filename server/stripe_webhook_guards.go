// Copyright (C) 2026 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package main

import (
	"encoding/json"
	"strings"

	"github.com/stripe/stripe-go/v76"
)

// invoiceSubscriptionID returns the subscription an invoice belongs to.
// Newer Stripe API versions moved it from the top-level "subscription" field
// to parent.subscription_details.subscription, which this SDK doesn't read.
// Without the fallback a renewal invoice looks like it has no subscription.
func invoiceSubscriptionID(raw []byte, inv *stripe.Invoice) string {
	if inv != nil && inv.Subscription != nil && inv.Subscription.ID != "" {
		return inv.Subscription.ID
	}
	var shape struct {
		Parent *struct {
			SubscriptionDetails *struct {
				Subscription json.RawMessage `json:"subscription"`
			} `json:"subscription_details"`
		} `json:"parent"`
	}
	if json.Unmarshal(raw, &shape) != nil || shape.Parent == nil || shape.Parent.SubscriptionDetails == nil {
		return ""
	}
	ref := shape.Parent.SubscriptionDetails.Subscription
	var id string
	if json.Unmarshal(ref, &id) == nil {
		return strings.TrimSpace(id)
	}
	var obj struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(ref, &obj) == nil {
		return strings.TrimSpace(obj.ID)
	}
	return ""
}

// subscriptionStillBills reports whether a subscription status still gives or
// owes access: everything except an ended or never-started subscription.
func subscriptionStillBills(status string) bool {
	switch status {
	case "active", "trialing", "past_due", "unpaid":
		return true
	}
	return false
}

// subscriptionStatusEnded reports whether a subscription is over for good. Stripe
// never bills or reopens it; subscribing again creates a new one.
func subscriptionStatusEnded(status string) bool {
	return status == "canceled" || status == "incomplete_expired"
}

// ignoreSubscriptionEvent decides whether a subscription event should leave
// the user alone. A customer can have several subscriptions: checkout
// attempts whose first payment failed stay "incomplete" for a day and then
// expire, and an old subscription can end after a new one started. Those
// events used to overwrite the user's current subscription and take their
// access away.
func ignoreSubscriptionEvent(user *User, subID, status string) (bool, string) {
	current := user.StripeSubscriptionId
	if status == "incomplete" || status == "incomplete_expired" {
		if current != subID {
			return true, "its first payment never went through, so it never gave access"
		}
		return false, ""
	}
	if current == "" && user.SubscriptionStatus == "not_billed" && status != "active" && status != "trialing" {
		// The user moved to a group without billing and TLR canceled their
		// subscription itself; Stripe's cancellation event comes after.
		return true, "the user is on a plan without billing"
	}
	if current == subID && subscriptionStatusEnded(user.SubscriptionStatus) && (status == "past_due" || status == "unpaid") {
		// Stripe doesn't deliver events in order. An ended subscription never
		// comes back, so this event is older than the cancellation.
		return true, "it already ended"
	}
	if current == "" || current == subID {
		return false, ""
	}
	if status == "active" || status == "trialing" {
		return false, "" // a new subscription takes over
	}
	if subscriptionStillBills(user.SubscriptionStatus) {
		return true, "the user's current subscription " + current + " is still " + user.SubscriptionStatus
	}
	return false, ""
}

// ignoreInvoiceEvent decides whether an invoice event belongs to a
// subscription other than the user's current one while that one still bills.
func ignoreInvoiceEvent(user *User, subID string) bool {
	return subID != "" && user.StripeSubscriptionId != "" && subID != user.StripeSubscriptionId &&
		subscriptionStillBills(user.SubscriptionStatus)
}

// failedInvoiceOfEndedSubscription reports whether a failed payment belongs to
// a subscription that is already over. When the last retry fails, Stripe
// cancels the subscription and sends customer.subscription.deleted and
// invoice.payment_failed in the same second, in either order. Recording
// "past_due" then leaves the user stuck on a dead subscription with no invoice
// to pay. sub is the subscription as Stripe has it now, nil if unknown.
func failedInvoiceOfEndedSubscription(user *User, subID string, sub *stripe.Subscription) bool {
	if sub != nil && subscriptionStatusEnded(string(sub.Status)) {
		return true
	}
	return subID != "" && subID == user.StripeSubscriptionId && subscriptionStatusEnded(user.SubscriptionStatus)
}

// statusAfterPaidInvoice is the status to record after an invoice is paid.
// It comes from the subscription, so a trial's $0 invoice keeps "trialing"
// and a late payment on a canceled subscription doesn't mark it "active".
// ok is false when the payment doesn't restore anything.
func statusAfterPaidInvoice(sub *stripe.Subscription) (status string, ok bool) {
	if sub == nil {
		return "", false
	}
	s := string(sub.Status)
	if !subscriptionStillBills(s) {
		return s, false
	}
	return s, true
}
