// Copyright (C) 2026 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package main

import (
	"fmt"
	"html"
	"log"
	"strings"

	"github.com/stripe/stripe-go/v76"
	"github.com/stripe/stripe-go/v76/subscription"
)

// continueFreeCode tells the client that moving to the free plan would cancel
// a paid plan that still bills, so it should ask before trying again with
// confirmCancelPaidPlan.
const continueFreeCode = "paid_plan_still_billing"

// paidPlanStatusForContinueFree returns the status of the listener's paid
// subscription when it still bills (active, trialing, past_due or unpaid),
// or "" when there's nothing left to cancel. Stripe is asked first; the
// stored status is the fallback.
func (api *Api) paidPlanStatusForContinueFree(user *User, oldGroup *UserGroup) string {
	if user == nil || strings.TrimSpace(user.StripeSubscriptionId) == "" {
		return ""
	}
	// Mirror handleUserGroupBillingTransition: it cancels nothing without the
	// paywall, or for the admin who pays a group-billed plan.
	if !api.Controller.Options.StripePaywallEnabled || api.Controller.Options.StripeSecretKey == "" {
		return ""
	}
	if oldGroup != nil && oldGroup.BillingMode == "group_admin" && user.IsGroupAdmin {
		return ""
	}
	status := user.SubscriptionStatus
	if key := api.Controller.Options.StripeSecretKey; key != "" {
		stripe.Key = key
		if sub, err := subscription.Get(user.StripeSubscriptionId, nil); err == nil {
			status = string(sub.Status)
		} else {
			log.Printf("continue free: could not read subscription %s for user %s, using stored status %q: %v", user.StripeSubscriptionId, user.Email, status, err)
		}
	}
	switch status {
	case "active", "trialing", "past_due", "unpaid":
		return status
	}
	return ""
}

// continueFreeConflict is the 409 body sent before a paid plan is canceled.
func continueFreeConflict(status, paidName, freeName string) map[string]any {
	paymentProblem := status == "past_due" || status == "unpaid"
	msg := fmt.Sprintf("Switching to %s cancels your %s plan right away.", freeName, paidName)
	if paymentProblem {
		msg = fmt.Sprintf("Your last payment for %s didn't go through, so your access is paused. Update your payment method to keep your plan. Switching to %s cancels %s right away.", paidName, freeName, paidName)
	}
	return map[string]any{
		"error":          msg,
		"code":           continueFreeCode,
		"status":         status,
		"paymentProblem": paymentProblem,
		"paidPlan":       paidName,
		"freePlan":       freeName,
	}
}

func groupNameOrNone(g *UserGroup) string {
	if g == nil {
		return "none"
	}
	return g.Name
}

// SendSwitchedToFreePlanEmail tells a listener they moved from a paid plan to
// the free plan, and that the paid plan was canceled.
func (es *EmailService) SendSwitchedToFreePlanEmail(user *User, oldGroup, freeGroup *UserGroup, canceled bool) error {
	if user == nil || strings.TrimSpace(user.Email) == "" {
		return fmt.Errorf("no email address")
	}
	opts := es.Controller.Options
	if !opts.EmailServiceEnabled {
		return fmt.Errorf("email service is disabled")
	}
	if opts.EmailSmtpFromEmail == "" {
		return fmt.Errorf("from email address not configured")
	}
	branding := opts.Branding
	if branding == "" {
		branding = "ThinLine Radio"
	}
	fromName := opts.EmailSmtpFromName
	if fromName == "" {
		fromName = branding
	}
	subject := fmt.Sprintf("You're now on %s - %s", groupNameOrNone(freeGroup), branding)
	es.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("sending switched-to-free-plan email to %s", user.Email))
	return es.sendEmail(fromName, opts.EmailSmtpFromEmail, user.Email, subject, switchedToFreePlanEmailHTML(user, oldGroup, freeGroup, branding, canceled))
}

func switchedToFreePlanEmailHTML(user *User, oldGroup, freeGroup *UserGroup, branding string, canceled bool) string {
	name := strings.TrimSpace(user.FirstName)
	if name == "" {
		name = "there"
	}
	e := html.EscapeString
	billing := ""
	if canceled {
		billing = fmt.Sprintf(" Your %s subscription was canceled and you won't be charged for it again.", e(groupNameOrNone(oldGroup)))
	}
	return fmt.Sprintf(`<!DOCTYPE html>
<html><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1.0"></head>
<body style="font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Arial, sans-serif; line-height: 1.6; color: #333; max-width: 600px; margin: 0 auto; padding: 20px;">
<h2 style="margin-top: 0;">You're now on %s</h2>
<p>Hi %s,</p>
<p>Your account moved from <strong>%s</strong> to the free plan, <strong>%s</strong>.%s</p>
<p>If you didn't mean to do this, you can subscribe again any time from <strong>Settings &rarr; Account</strong>.</p>
<p style="color: #777; font-size: 13px;">%s</p>
</body></html>`,
		e(groupNameOrNone(freeGroup)), e(name), e(groupNameOrNone(oldGroup)), e(groupNameOrNone(freeGroup)), billing, e(branding))
}
