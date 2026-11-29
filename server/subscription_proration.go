package main

import (
	"errors"
	"net/http"

	"github.com/stripe/stripe-go/v76"
)

// Mid-cycle plan changes are billed immediately. With Stripe's
// create_prorations the prorated amount waits for the next renewal invoice,
// which on an annual plan can be most of a year away, so an upgrade looked
// free until then.
//
// always_invoice charges an upgrade's prorated difference right away and puts
// a downgrade's credit on the customer's balance for their next invoice.
// error_if_incomplete makes Stripe reject the change (HTTP 402) when that
// charge fails or needs customer authentication, so a declined card never
// leaves a half-applied change or an unpaid invoice behind.
//
// Trials keep create_prorations: nothing is billed during a trial, and
// always_invoice would only produce $0 invoices.
const (
	prorationImmediate  = "always_invoice"
	prorationDeferred   = "create_prorations"
	paymentAllOrNothing = "error_if_incomplete"
)

// changeBilling returns the proration and payment behavior for a mid-cycle
// change to sub. paymentBehavior is nil when no charge can result.
func changeBilling(sub *stripe.Subscription) (proration string, paymentBehavior *string) {
	if sub == nil || sub.Status == stripe.SubscriptionStatusTrialing {
		return prorationDeferred, nil
	}
	return prorationImmediate, stripe.String(paymentAllOrNothing)
}

// applyChangeBilling sets the proration and payment behavior on a
// subscription update.
func applyChangeBilling(sub *stripe.Subscription, params *stripe.SubscriptionParams) {
	proration, payment := changeBilling(sub)
	params.ProrationBehavior = stripe.String(proration)
	params.PaymentBehavior = payment
}

// planChangeError turns an error from a plan change into the message and HTTP
// status shown to the listener. A failed or unauthenticated charge means
// nothing was changed, which the listener needs to know. Other Stripe errors
// get the action as a prefix; errors that already explain themselves (such as
// "your plan was changed but saving failed") pass through unchanged.
func planChangeError(action string, err error) (string, int) {
	var se *stripe.Error
	if !errors.As(err, &se) {
		return err.Error(), http.StatusInternalServerError
	}
	if se.HTTPStatusCode == http.StatusPaymentRequired || se.Type == stripe.ErrorTypeCard {
		msg := "Your card was declined, so nothing was changed. Update your payment method in Manage Billing and try again."
		if se.Code == stripe.ErrorCodeAuthenticationRequired || se.DeclineCode == stripe.DeclineCodeAuthenticationRequired {
			msg = "Your bank needs to confirm this payment, so nothing was changed. Update or confirm your payment method in Manage Billing and try again."
		}
		return msg, http.StatusPaymentRequired
	}
	return action + ": " + err.Error(), http.StatusInternalServerError
}

// isPlanChangeInvoice reports whether an invoice was created by a mid-cycle
// plan change rather than a signup or renewal. Its payment outcome says
// nothing about the standing of the subscription: a failed change charge is
// rejected without changing the plan.
func isPlanChangeInvoice(inv *stripe.Invoice) bool {
	return inv != nil && inv.BillingReason == stripe.InvoiceBillingReasonSubscriptionUpdate
}
