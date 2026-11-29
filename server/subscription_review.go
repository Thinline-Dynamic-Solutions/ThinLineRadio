package main

// Reviewing a plan change before it's applied: a preview of what Stripe will
// charge now and at renewal, and the option to replace regular (non-bundle)
// paid tiers in the same update so a listener switching plans isn't left
// paying for both.

import (
	"errors"
	"fmt"
	"time"

	"github.com/stripe/stripe-go/v76"
	"github.com/stripe/stripe-go/v76/invoice"
	"github.com/stripe/stripe-go/v76/invoiceitem"
)

// planChangePreview is what the review dialog shows for a change to a live
// subscription. Amounts are in the subscription's currency, smallest unit,
// tax included where Stripe could calculate it.
type planChangePreview struct {
	// DueNow is charged when the change is confirmed: prorated additions minus
	// prorated credits. Negative means the change leaves a credit on the
	// account for the next invoice.
	DueNow int64 `json:"dueNow"`
	// Renewal is the next regular invoice for the changed plan, including any
	// items that were already pending before this change.
	Renewal     int64  `json:"renewal"`
	RenewalDate int64  `json:"renewalDate"`
	Currency    string `json:"currency"`
	Trialing    bool   `json:"trialing"`
	// ProrationDate pins the proration to the moment of the preview, so the
	// amount confirmed matches the amount charged.
	ProrationDate int64                   `json:"prorationDate"`
	Lines         []planChangePreviewLine `json:"lines"`
}

type planChangePreviewLine struct {
	Description string `json:"description"`
	Amount      int64  `json:"amount"`
	Now         bool   `json:"now"` // billed when the change is confirmed
}

// previewPlanChange asks Stripe what the subscription's invoices look like
// with items applied, without changing anything.
func (api *Api) previewPlanChange(sub *stripe.Subscription, ch *bundleChange) (*planChangePreview, error) {
	now := time.Now().Unix()
	build := func(items []*stripe.SubscriptionItemsParams, enableTax bool) *stripe.InvoiceUpcomingParams {
		params := &stripe.InvoiceUpcomingParams{
			Customer:                      stripe.String(sub.Customer.ID),
			Subscription:                  stripe.String(sub.ID),
			SubscriptionItems:             items,
			SubscriptionProrationBehavior: stripe.String(prorationDeferred),
			SubscriptionProrationDate:     stripe.Int64(now),
		}
		if enableTax {
			params.AutomaticTax = &stripe.InvoiceAutomaticTaxParams{Enabled: stripe.Bool(true)}
			params.SubscriptionDefaultTaxRates = []*string{}
		}
		if sub.CancelAtPeriodEnd {
			// Confirming a change resumes a subscription that was set to cancel.
			params.SubscriptionCancelAtPeriodEnd = stripe.Bool(false)
		}
		return params
	}
	var inv *stripe.Invoice
	var err error
	if taxItems, ok := automaticTaxItems(sub, ch); ok {
		inv, err = invoice.Upcoming(build(taxItems, true))
		if isTaxLocationError(err) {
			inv, err = invoice.Upcoming(build(ch.Items, false))
		}
	} else {
		inv, err = invoice.Upcoming(build(ch.Items, false))
	}
	if err != nil {
		return nil, err
	}
	// Items already pending (from earlier changes billed with
	// create_prorations) stay pending: the immediate invoice for this change
	// carries only this change's prorations, so they belong to the renewal.
	pending := map[string]bool{}
	iter := invoiceitem.List(&stripe.InvoiceItemListParams{
		Customer: stripe.String(sub.Customer.ID),
		Pending:  stripe.Bool(true),
	})
	for iter.Next() {
		pending[iter.InvoiceItem().ID] = true
	}
	if err := iter.Err(); err != nil {
		return nil, err
	}
	p := &planChangePreview{
		Currency:      string(inv.Currency),
		Trialing:      sub.Status == stripe.SubscriptionStatusTrialing,
		RenewalDate:   sub.CurrentPeriodEnd,
		ProrationDate: now,
	}
	// Line amounts are before discounts and exclusive tax. Stripe Tax doesn't
	// always itemize tax per line in a preview, so tax the invoice reports
	// beyond what the lines carry is spread over now and renewal by amount.
	var nowBase, renewBase, lineTax int64
	if inv.Lines != nil {
		for _, l := range inv.Lines.Data {
			if l == nil {
				continue
			}
			amount := l.Amount
			for _, d := range l.DiscountAmounts {
				if d != nil {
					amount -= d.Amount
				}
			}
			base := amount
			for _, t := range l.TaxAmounts {
				if t != nil && !t.Inclusive {
					amount += t.Amount
					lineTax += t.Amount
				}
			}
			// The preview runs with create_prorations, so this change's prorated
			// lines are what always_invoice bills now; the rest, including items
			// that were already pending, is the next regular invoice.
			alreadyPending := l.InvoiceItem != nil && pending[l.InvoiceItem.ID]
			if l.Proration && !alreadyPending {
				p.DueNow += amount
				nowBase += base
				p.Lines = append(p.Lines, planChangePreviewLine{Description: l.Description, Amount: amount, Now: true})
			} else {
				p.Renewal += amount
				renewBase += base
				p.Lines = append(p.Lines, planChangePreviewLine{Description: l.Description, Amount: amount})
			}
		}
	}
	if extra := inv.Tax - lineTax; extra > 0 {
		pos := func(n int64) int64 {
			if n < 0 {
				return 0
			}
			return n
		}
		if total := pos(nowBase) + pos(renewBase); total > 0 {
			nowShare := extra * pos(nowBase) / total
			p.DueNow += nowShare
			p.Renewal += extra - nowShare
		}
	}
	if p.Trialing {
		// Nothing is billed during a trial; the change shows up on the first
		// invoice after it.
		p.DueNow = 0
	}
	return p, nil
}

// replaceableTier reports whether g is a regular paid tier: billed through
// self-service and not part of any bundle (members and ceilings are changed
// through the bundle itself).
func (env bundleEnv) replaceableTier(g *UserGroup) bool {
	if g == nil || !g.BillingEnabled || g.BillingMode != "all_users" {
		return false
	}
	for i := range env.bundles {
		b := &env.bundles[i]
		if b.hasMember(g.Id) || b.CeilingGroupId == g.Id {
			return false
		}
	}
	return true
}

// addReplacements removes the listener's regular paid tiers listed in
// replaceIds in the same update as the bundle change, so switching plans is
// one prorated change instead of paying for both.
func (api *Api) addReplacements(env bundleEnv, sub *stripe.Subscription, ch *bundleChange, replaceIds []uint64) error {
	seen := map[uint64]bool{}
	for _, gid := range replaceIds {
		if seen[gid] {
			continue
		}
		seen[gid] = true
		g := api.Controller.UserGroups.Get(gid)
		if !env.replaceableTier(g) {
			return fmt.Errorf("%s can't be replaced here", env.groupName(gid))
		}
		prices := map[string]bool{}
		for _, o := range g.GetPricingOptions() {
			prices[o.PriceId] = true
		}
		itemId := ""
		for _, it := range sub.Items.Data {
			if it != nil && it.Price != nil && prices[it.Price.ID] {
				itemId = it.ID
				break
			}
		}
		if itemId == "" {
			return fmt.Errorf("%s is not on your subscription", g.Name)
		}
		ch.Items = append(ch.Items, &stripe.SubscriptionItemsParams{ID: stripe.String(itemId), Deleted: stripe.Bool(true)})
		ch.Remaining--
	}
	return nil
}

// reviewedProrationDate returns the preview's proration date when it's still
// usable: recent, and inside the current billing period. Otherwise 0, and the
// change is prorated as of now.
func reviewedProrationDate(pd int64, sub *stripe.Subscription) int64 {
	if pd <= 0 || sub == nil || sub.Status == stripe.SubscriptionStatusTrialing {
		return 0
	}
	now := time.Now().Unix()
	if pd > now || now-pd > 30*60 || (sub.CurrentPeriodStart > 0 && pd < sub.CurrentPeriodStart) {
		return 0
	}
	return pd
}

// automaticTaxItems moves a subscription onto Stripe Tax when a change adds
// a bundle that collects tax automatically. Without it, a bundle added to a
// subscription that started on a plan without automatic tax (or with a fixed
// tax rate) would be billed with no tax at all. Stripe doesn't allow fixed
// tax rates on an automatic-tax subscription, so the returned items also
// clear every remaining item's rates. ok is false when nothing needs to
// change; ch is never modified, so the caller can fall back to ch.Items.
func automaticTaxItems(sub *stripe.Subscription, ch *bundleChange) (items []*stripe.SubscriptionItemsParams, ok bool) {
	if !ch.AutomaticTax || sub == nil || (sub.AutomaticTax != nil && sub.AutomaticTax.Enabled) {
		return nil, false
	}
	touched := map[string]bool{}
	for _, it := range ch.Items {
		cp := *it
		if cp.ID != nil {
			touched[*cp.ID] = true
		}
		if cp.Deleted == nil || !*cp.Deleted {
			cp.TaxRates = []*string{}
		}
		items = append(items, &cp)
	}
	if sub.Items != nil {
		for _, it := range sub.Items.Data {
			if it == nil || touched[it.ID] || len(it.TaxRates) == 0 {
				continue
			}
			items = append(items, &stripe.SubscriptionItemsParams{ID: stripe.String(it.ID), TaxRates: []*string{}})
		}
	}
	return items, true
}

// isTaxLocationError reports whether Stripe refused automatic tax because the
// customer has no usable address. Such a change goes ahead on the
// subscription's existing tax settings instead of failing.
func isTaxLocationError(err error) bool {
	var se *stripe.Error
	return errors.As(err, &se) && se.Code == stripe.ErrorCodeCustomerTaxLocationInvalid
}
