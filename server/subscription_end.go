package main

import (
	"github.com/stripe/stripe-go/v76"
	"github.com/stripe/stripe-go/v76/subscription"
)

// Ending a subscription when a listener removes their last paid tier.
//
// A paying subscriber keeps what they paid for: the subscription is set to
// cancel at the end of the current period and their tiers stay until then.
// When the period ends Stripe deletes the subscription and the
// customer.subscription.deleted webhook drops the paid tiers and restores any
// fallback tier. A subscription still in its free trial has no paid period to
// keep, so it is canceled immediately.

// subscriptionPeriodEnd returns when the current paid (or trial) period ends.
func subscriptionPeriodEnd(sub *stripe.Subscription) int64 {
	if sub == nil {
		return 0
	}
	if sub.CurrentPeriodEnd > 0 {
		return sub.CurrentPeriodEnd
	}
	if sub.Status == stripe.SubscriptionStatusTrialing && sub.TrialEnd > 0 {
		return sub.TrialEnd
	}
	return 0
}

// cancelsImmediately reports whether removing every tier should end the
// subscription right away instead of at period end.
func cancelsImmediately(sub *stripe.Subscription) bool {
	return sub == nil || sub.Status == stripe.SubscriptionStatusTrialing || subscriptionPeriodEnd(sub) == 0
}

// endSubscriptionForLastTier ends the subscription after the user removed
// their last paid tier. It returns atPeriodEnd=true when the subscription was
// scheduled to cancel at period end (tiers kept until then) and false when it
// was canceled immediately (paid tiers dropped, fallback tiers restored).
func (api *Api) endSubscriptionForLastTier(user *User, sub *stripe.Subscription) (atPeriodEnd bool, err error) {
	if cancelsImmediately(sub) {
		return false, api.cancelSubscriptionAndDropPaid(user, sub)
	}
	if _, err := subscription.Update(sub.ID, &stripe.SubscriptionParams{
		CancelAtPeriodEnd: stripe.Bool(true),
	}); err != nil {
		return false, err
	}
	// Status stays active until Stripe ends the subscription; the deleted
	// webhook handles memberships then.
	return true, nil
}

// resumeIfCanceling clears a scheduled cancellation when the user changes
// their plan again before it takes effect.
func resumeIfCanceling(sub *stripe.Subscription, params *stripe.SubscriptionParams) {
	if sub != nil && sub.CancelAtPeriodEnd && params != nil {
		params.CancelAtPeriodEnd = stripe.Bool(false)
	}
}

// subscriptionEnded reports whether a subscription can no longer bill, so any
// tier still attached to the user through it is unbilled.
func subscriptionEnded(sub *stripe.Subscription) bool {
	if sub == nil {
		return true
	}
	switch sub.Status {
	case stripe.SubscriptionStatusCanceled, stripe.SubscriptionStatusIncompleteExpired:
		return true
	}
	return false
}

// paymentProblemMessage is what a listener sees when they try to change a plan
// while their subscription has an unpaid invoice.
const paymentProblemMessage = "You already have a subscription with a payment problem. Use Manage Billing to update your payment method."

// subscriptionChangeable reports whether a subscription can be changed in
// place (active or trialing).
func subscriptionChangeable(sub *stripe.Subscription) bool {
	return sub != nil && (sub.Status == stripe.SubscriptionStatusActive || sub.Status == stripe.SubscriptionStatusTrialing)
}

// subscriptionNeedsPayment reports whether a subscription still bills but has
// an unpaid invoice (past_due or unpaid). It can't be changed in place, and a
// checkout must not be offered instead: that would start a second
// subscription, or, where Checkout limits customers to one subscription, send
// the listener to the billing portal with no way to change their plan.
func subscriptionNeedsPayment(sub *stripe.Subscription) bool {
	return sub != nil && (sub.Status == stripe.SubscriptionStatusPastDue || sub.Status == stripe.SubscriptionStatusUnpaid)
}
