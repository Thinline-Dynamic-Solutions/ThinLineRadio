package main

import (
	"testing"

	"github.com/stripe/stripe-go/v76"
)

func TestTrialCancelsImmediately(t *testing.T) {
	sub := &stripe.Subscription{Status: stripe.SubscriptionStatusTrialing, TrialEnd: 2000, CurrentPeriodEnd: 2000}
	if !cancelsImmediately(sub) {
		t.Fatal("a trial has no paid period to keep and should cancel immediately")
	}
}

func TestPaidSubscriptionCancelsAtPeriodEnd(t *testing.T) {
	sub := &stripe.Subscription{Status: stripe.SubscriptionStatusActive, CurrentPeriodEnd: 3000}
	if cancelsImmediately(sub) {
		t.Fatal("an active paid subscription should cancel at period end")
	}
	if got := subscriptionPeriodEnd(sub); got != 3000 {
		t.Fatalf("period end: got %d, want 3000", got)
	}
}

func TestUnknownPeriodEndCancelsImmediately(t *testing.T) {
	if !cancelsImmediately(&stripe.Subscription{Status: stripe.SubscriptionStatusActive}) {
		t.Fatal("without a known period end there is nothing to schedule against")
	}
	if !cancelsImmediately(nil) {
		t.Fatal("nil subscription should cancel immediately")
	}
}

func TestResumeIfCanceling(t *testing.T) {
	p := &stripe.SubscriptionParams{}
	resumeIfCanceling(&stripe.Subscription{CancelAtPeriodEnd: true}, p)
	if p.CancelAtPeriodEnd == nil || *p.CancelAtPeriodEnd {
		t.Fatal("a plan change during a scheduled cancellation should clear it")
	}
	q := &stripe.SubscriptionParams{}
	resumeIfCanceling(&stripe.Subscription{}, q)
	if q.CancelAtPeriodEnd != nil {
		t.Fatal("no scheduled cancellation means nothing to clear")
	}
}
