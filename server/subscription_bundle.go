// Copyright (C) 2025 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.
//
// You should have received a copy of the GNU General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>

package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/stripe/stripe-go/v76"
	"github.com/stripe/stripe-go/v76/price"
	"github.com/stripe/stripe-go/v76/subscription"
)

// SubscriptionBundle lets subscribers pick several member tiers (for example
// counties) under one scaled price. Member tiers carry $0 Stripe prices and
// grant access as usual; one extra "bundle" line item, priced with Stripe
// graduated or volume tiers, does the charging with quantity = member count.
// The bundle price maps to no group, so membership reconcile ignores it.
type SubscriptionBundle struct {
	Id              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	MonthlyPriceId  string   `json:"monthlyPriceId"`
	AnnualPriceId   string   `json:"annualPriceId"`
	MemberGroupIds  []uint64 `json:"memberGroupIds"`
	CeilingGroupId  uint64   `json:"ceilingGroupId"` // optional "All Access" tier, exclusive with members
	MaxMembers      int      `json:"maxMembers"`     // 0 = no cap
	TaxMode         string   `json:"taxMode"`        // none, automatic or fixed
	StripeTaxRateId string   `json:"stripeTaxRateId"`
	TrialDays       int      `json:"trialDays"`
}

func (b *SubscriptionBundle) hasMember(groupId uint64) bool {
	for _, id := range b.MemberGroupIds {
		if id == groupId {
			return true
		}
	}
	return false
}

func (b *SubscriptionBundle) isBundlePrice(priceId string) bool {
	return priceId != "" && (priceId == b.MonthlyPriceId || priceId == b.AnnualPriceId)
}

func (b *SubscriptionBundle) priceForInterval(interval string) string {
	switch interval {
	case "month":
		return b.MonthlyPriceId
	case "year":
		return b.AnnualPriceId
	}
	return ""
}

// GetSubscriptionBundles returns a copy of the configured bundles.
func (options *Options) GetSubscriptionBundles() []SubscriptionBundle {
	options.mutex.Lock()
	defer options.mutex.Unlock()
	out := make([]SubscriptionBundle, len(options.SubscriptionBundles))
	copy(out, options.SubscriptionBundles)
	return out
}

func validatePricingOptionCounts(opts []PricingOption) string {
	visible := 0
	for _, o := range opts {
		if !o.Hidden {
			visible++
		}
	}
	if visible > 3 {
		return "Maximum 3 offered pricing options allowed (hide older prices instead of deleting them)"
	}
	if len(opts) > 6 {
		return "Maximum 6 pricing options allowed, including hidden ones"
	}
	return ""
}

// ---------------------------------------------------------------------------
// Stripe price details (interval and tiers), cached briefly.

type bundlePriceTier struct {
	UpTo       int64 `json:"upTo"` // 0 = no upper bound
	UnitAmount int64 `json:"unitAmount"`
	FlatAmount int64 `json:"flatAmount"`
}

type stripePriceInfo struct {
	PriceId       string            `json:"priceId"`
	Interval      string            `json:"interval"`
	IntervalCount int64             `json:"intervalCount"`
	Currency      string            `json:"currency"`
	Scheme        string            `json:"scheme"`    // per_unit or tiered
	TiersMode     string            `json:"tiersMode"` // graduated or volume
	UnitAmount    int64             `json:"unitAmount"`
	Tiers         []bundlePriceTier `json:"tiers"`
}

// TotalCents is what Stripe charges per period for qty units of this price.
func (p *stripePriceInfo) TotalCents(qty int64) int64 {
	if p == nil || qty <= 0 {
		return 0
	}
	if p.Scheme != "tiered" || len(p.Tiers) == 0 {
		return p.UnitAmount * qty
	}
	if p.TiersMode == "volume" {
		for _, t := range p.Tiers {
			if t.UpTo == 0 || qty <= t.UpTo {
				return t.FlatAmount + t.UnitAmount*qty
			}
		}
		return 0
	}
	var total, prev int64
	for _, t := range p.Tiers {
		top := qty
		if t.UpTo != 0 && t.UpTo < qty {
			top = t.UpTo
		}
		if top > prev {
			total += t.FlatAmount + t.UnitAmount*(top-prev)
		}
		if t.UpTo == 0 || t.UpTo >= qty {
			break
		}
		prev = t.UpTo
	}
	return total
}

type stripePriceCacheEntry struct {
	info    *stripePriceInfo
	fetched time.Time
}

var stripePriceCache = struct {
	sync.Mutex
	m map[string]stripePriceCacheEntry
}{m: map[string]stripePriceCacheEntry{}}

const stripePriceCacheTTL = 10 * time.Minute

func stripePriceInfoFrom(p *stripe.Price) *stripePriceInfo {
	info := &stripePriceInfo{
		PriceId:    p.ID,
		Currency:   string(p.Currency),
		Scheme:     string(p.BillingScheme),
		TiersMode:  string(p.TiersMode),
		UnitAmount: p.UnitAmount,
		Tiers:      []bundlePriceTier{},
	}
	if p.Recurring != nil {
		info.Interval = string(p.Recurring.Interval)
		info.IntervalCount = p.Recurring.IntervalCount
	}
	for _, t := range p.Tiers {
		if t != nil {
			info.Tiers = append(info.Tiers, bundlePriceTier{UpTo: t.UpTo, UnitAmount: t.UnitAmount, FlatAmount: t.FlatAmount})
		}
	}
	return info
}

func (api *Api) lookupStripePrice(priceId string) (*stripePriceInfo, error) {
	if priceId == "" {
		return nil, fmt.Errorf("no price ID")
	}
	stripePriceCache.Lock()
	if e, ok := stripePriceCache.m[priceId]; ok && time.Since(e.fetched) < stripePriceCacheTTL {
		stripePriceCache.Unlock()
		return e.info, nil
	}
	stripePriceCache.Unlock()

	if api.Controller.Options.StripeSecretKey == "" {
		return nil, fmt.Errorf("billing is not configured")
	}
	stripe.Key = api.Controller.Options.StripeSecretKey
	params := &stripe.PriceParams{}
	params.AddExpand("tiers")
	p, err := price.Get(priceId, params)
	if err != nil {
		return nil, err
	}
	info := stripePriceInfoFrom(p)
	stripePriceCache.Lock()
	stripePriceCache.m[priceId] = stripePriceCacheEntry{info: info, fetched: time.Now()}
	stripePriceCache.Unlock()
	return info, nil
}

// ---------------------------------------------------------------------------
// Planning (pure: no Stripe calls, so it can be unit tested).

type subLine struct {
	ID       string
	PriceID  string
	Quantity int64
	Interval string
}

func subLinesFrom(sub *stripe.Subscription) []subLine {
	lines := []subLine{}
	if sub == nil || sub.Items == nil {
		return lines
	}
	for _, it := range sub.Items.Data {
		if it == nil || it.Price == nil {
			continue
		}
		l := subLine{ID: it.ID, PriceID: it.Price.ID, Quantity: it.Quantity}
		if it.Price.Recurring != nil {
			l.Interval = string(it.Price.Recurring.Interval)
		}
		lines = append(lines, l)
	}
	return lines
}

// bundleEnv supplies the lookups planning needs.
type bundleEnv struct {
	bundles       []SubscriptionBundle
	groupOfPrice  func(priceId string) uint64
	groupPrices   func(groupId uint64) []PricingOption
	groupName     func(groupId uint64) string
	priceInterval func(priceId string) (string, error)
}

func (api *Api) newBundleEnv() bundleEnv {
	return bundleEnv{
		bundles: api.Controller.Options.GetSubscriptionBundles(),
		groupOfPrice: func(priceId string) uint64 {
			if g := api.groupForPriceId(priceId); g != nil {
				return g.Id
			}
			return 0
		},
		groupPrices: func(groupId uint64) []PricingOption {
			if g := api.Controller.UserGroups.Get(groupId); g != nil && g.BillingEnabled {
				return g.GetPricingOptions()
			}
			return nil
		},
		groupName: func(groupId uint64) string {
			if g := api.Controller.UserGroups.Get(groupId); g != nil {
				return g.Name
			}
			return fmt.Sprintf("Tier %d", groupId)
		},
		priceInterval: func(priceId string) (string, error) {
			info, err := api.lookupStripePrice(priceId)
			if err != nil {
				return "", err
			}
			return info.Interval, nil
		},
	}
}

func (env bundleEnv) bundleById(id string) *SubscriptionBundle {
	for i := range env.bundles {
		if env.bundles[i].Id == id {
			return &env.bundles[i]
		}
	}
	return nil
}

// bundleForGroup returns the bundle a group belongs to, as a member or as its
// ceiling tier.
func (env bundleEnv) bundleForGroup(groupId uint64) (b *SubscriptionBundle, isCeiling bool) {
	for i := range env.bundles {
		if env.bundles[i].hasMember(groupId) {
			return &env.bundles[i], false
		}
		if env.bundles[i].CeilingGroupId != 0 && env.bundles[i].CeilingGroupId == groupId {
			return &env.bundles[i], true
		}
	}
	return nil, false
}

func (env bundleEnv) isAnyBundlePrice(priceId string) bool {
	for i := range env.bundles {
		if env.bundles[i].isBundlePrice(priceId) {
			return true
		}
	}
	return false
}

// tierPriceForInterval picks the group's offered price billed on interval,
// preferring the caller's choice when it matches.
func (env bundleEnv) tierPriceForInterval(groupId uint64, interval, preferred string) (string, error) {
	opts := env.groupPrices(groupId)
	candidates := []string{}
	if preferred != "" {
		for _, o := range opts {
			if o.PriceId == preferred && !o.Hidden {
				candidates = append(candidates, preferred)
			}
		}
	}
	for _, o := range opts {
		if !o.Hidden && o.PriceId != preferred {
			candidates = append(candidates, o.PriceId)
		}
	}
	for _, pid := range candidates {
		if iv, err := env.priceInterval(pid); err == nil && iv == interval {
			return pid, nil
		}
	}
	return "", fmt.Errorf("%s has no %s price set up", env.groupName(groupId), intervalAdjective(interval))
}

func intervalAdjective(interval string) string {
	switch interval {
	case "month":
		return "monthly"
	case "year":
		return "annual"
	}
	return interval
}

type bundleLineState struct {
	members     map[uint64]subLine
	bundleLines []subLine
	ceiling     *subLine
}

func (env bundleEnv) stateOf(b *SubscriptionBundle, lines []subLine) bundleLineState {
	st := bundleLineState{members: map[uint64]subLine{}}
	for _, l := range lines {
		if b.isBundlePrice(l.PriceID) {
			st.bundleLines = append(st.bundleLines, l)
			continue
		}
		gid := env.groupOfPrice(l.PriceID)
		if gid == 0 {
			continue
		}
		if b.hasMember(gid) {
			st.members[gid] = l
		} else if b.CeilingGroupId != 0 && gid == b.CeilingGroupId {
			l := l
			st.ceiling = &l
		}
	}
	return st
}

func (st bundleLineState) bundleQty() int64 {
	var q int64
	for _, l := range st.bundleLines {
		q += l.Quantity
	}
	return q
}

func formatCents(c int64) string {
	return fmt.Sprintf("$%d.%02d", c/100, c%100)
}

// bundleTierOptions relabels a bundle member's $0 pricing options with what
// the tier actually adds to the bill, for clients that list tiers one at a
// time instead of using the bundle picker.
func (api *Api) bundleTierOptions(env bundleEnv, groupId uint64, lines []subLine, opts []PricingOption) []PricingOption {
	b, isCeiling := env.bundleForGroup(groupId)
	if b == nil || isCeiling || len(opts) == 0 {
		return opts
	}
	st := env.stateOf(b, lines)
	others := int64(len(st.members))
	if _, ok := st.members[groupId]; ok {
		others--
	}
	out := make([]PricingOption, len(opts))
	for i, o := range opts {
		out[i] = o
		iv, err := env.priceInterval(o.PriceId)
		if err != nil {
			continue
		}
		bp, err := api.lookupStripePrice(b.priceForInterval(iv))
		if err != nil {
			continue
		}
		add := bp.TotalCents(others+1) - bp.TotalCents(others)
		switch {
		case add <= 0:
			out[i].Amount = fmt.Sprintf("Included in %s", b.Name)
		case others == 0:
			out[i].Amount = fmt.Sprintf("%s/%s with %s", formatCents(add), iv, b.Name)
		default:
			out[i].Amount = fmt.Sprintf("+%s/%s with %s", formatCents(add), iv, b.Name)
		}
	}
	return out
}

func (env bundleEnv) capError(b *SubscriptionBundle) error {
	msg := fmt.Sprintf("You can choose up to %d in %s", b.MaxMembers, b.Name)
	if b.CeilingGroupId != 0 {
		msg += fmt.Sprintf(". Choose %s to get everything", env.groupName(b.CeilingGroupId))
	}
	return fmt.Errorf("%s", msg)
}

type bundleChange struct {
	Items     []*stripe.SubscriptionItemsParams
	Remaining int // line items left on the subscription afterwards
	// ProrationDate, when set, bills the change as of the moment the listener
	// reviewed it, so the confirmed amount is the amount charged.
	ProrationDate int64
	// AutomaticTax is set for bundles that collect tax with Stripe Tax.
	AutomaticTax bool
	// RestartCycle restarts the billing cycle today (option B): unused time
	// is credited and a full new period is charged now.
	RestartCycle bool
}

// planBundleChange turns a desired selection for one bundle into a single
// subscription update: member items and the bundle quantity change together,
// and taking the ceiling tier swaps out every member plus the bundle item.
func (env bundleEnv) planBundleChange(b *SubscriptionBundle, lines []subLine, want []uint64, wantCeiling bool, fixedTaxRate string) (*bundleChange, error) {
	if len(lines) == 0 {
		return nil, fmt.Errorf("no active subscription")
	}
	interval := lines[0].Interval
	st := env.stateOf(b, lines)
	ch := &bundleChange{AutomaticTax: b.TaxMode == "automatic"}
	deleted := 0
	del := func(id string) {
		ch.Items = append(ch.Items, &stripe.SubscriptionItemsParams{ID: stripe.String(id), Deleted: stripe.Bool(true)})
		deleted++
	}

	if wantCeiling {
		if b.CeilingGroupId == 0 {
			return nil, fmt.Errorf("%s has no all-access tier", b.Name)
		}
		if st.ceiling != nil {
			return nil, fmt.Errorf("You already have %s", env.groupName(b.CeilingGroupId))
		}
		pid, err := env.tierPriceForInterval(b.CeilingGroupId, interval, "")
		if err != nil {
			return nil, err
		}
		ch.Items = append(ch.Items, &stripe.SubscriptionItemsParams{Price: stripe.String(pid), Quantity: stripe.Int64(1)})
		for _, gid := range sortedGroupIds(st.members) {
			del(st.members[gid].ID)
		}
		for _, l := range st.bundleLines {
			del(l.ID)
		}
		ch.Remaining = len(lines) - deleted + 1
		return ch, nil
	}

	wantSet := map[uint64]bool{}
	for _, gid := range want {
		if !b.hasMember(gid) {
			return nil, fmt.Errorf("%s is not part of %s", env.groupName(gid), b.Name)
		}
		wantSet[gid] = true
	}
	if b.MaxMembers > 0 && len(wantSet) > b.MaxMembers {
		return nil, env.capError(b)
	}

	added := 0
	// Not asking for the ceiling means not holding it: swapping to picked
	// members, or clearing the bundle entirely, both drop All Access.
	if st.ceiling != nil {
		del(st.ceiling.ID)
	}
	for _, gid := range sortedGroupIds(st.members) {
		if !wantSet[gid] {
			del(st.members[gid].ID)
		}
	}
	addIds := []uint64{}
	for gid := range wantSet {
		if _, held := st.members[gid]; !held {
			addIds = append(addIds, gid)
		}
	}
	sort.Slice(addIds, func(i, j int) bool { return addIds[i] < addIds[j] })
	for _, gid := range addIds {
		pid, err := env.tierPriceForInterval(gid, interval, "")
		if err != nil {
			return nil, err
		}
		ch.Items = append(ch.Items, &stripe.SubscriptionItemsParams{Price: stripe.String(pid), Quantity: stripe.Int64(1)})
		added++
	}

	qty := int64(len(wantSet))
	switch {
	case qty == 0:
		for _, l := range st.bundleLines {
			del(l.ID)
		}
	case len(st.bundleLines) == 0:
		bp := b.priceForInterval(interval)
		if bp == "" {
			return nil, fmt.Errorf("%s is not offered with %s billing", b.Name, intervalAdjective(interval))
		}
		item := &stripe.SubscriptionItemsParams{Price: stripe.String(bp), Quantity: stripe.Int64(qty)}
		if fixedTaxRate != "" {
			item.TaxRates = stripe.StringSlice([]string{fixedTaxRate})
		}
		ch.Items = append(ch.Items, item)
		added++
	default:
		if st.bundleLines[0].Quantity != qty {
			ch.Items = append(ch.Items, &stripe.SubscriptionItemsParams{ID: stripe.String(st.bundleLines[0].ID), Quantity: stripe.Int64(qty)})
		}
		for _, l := range st.bundleLines[1:] {
			del(l.ID)
		}
	}

	if len(ch.Items) == 0 {
		return nil, fmt.Errorf("No changes to make")
	}
	ch.Remaining = len(lines) - deleted + added
	return ch, nil
}

func sortedGroupIds(m map[uint64]subLine) []uint64 {
	ids := make([]uint64, 0, len(m))
	for id := range m {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

type checkoutPick struct {
	GroupId uint64
	PriceId string
}

type bundleCheckoutLine struct {
	Bundle   *SubscriptionBundle
	PriceId  string
	Quantity int64
}

// planBundleCheckout adds a bundle line for every bundle with selected members,
// moves member picks onto prices billed on the checkout's interval, and
// enforces the cap and ceiling exclusivity.
func (env bundleEnv) planBundleCheckout(picks []checkoutPick) ([]checkoutPick, []bundleCheckoutLine, error) {
	if len(env.bundles) == 0 || len(picks) == 0 {
		return picks, nil, nil
	}
	interval := ""
	out := make([]checkoutPick, len(picks))
	copy(out, picks)
	extra := []bundleCheckoutLine{}
	for i := range env.bundles {
		b := &env.bundles[i]
		memberIdx := []int{}
		ceiling := false
		for j, p := range out {
			if b.hasMember(p.GroupId) {
				memberIdx = append(memberIdx, j)
			} else if b.CeilingGroupId != 0 && p.GroupId == b.CeilingGroupId {
				ceiling = true
			}
		}
		if len(memberIdx) == 0 {
			continue
		}
		if ceiling {
			return nil, nil, fmt.Errorf("Choose either %s or individual tiers from %s, not both", env.groupName(b.CeilingGroupId), b.Name)
		}
		if b.MaxMembers > 0 && len(memberIdx) > b.MaxMembers {
			return nil, nil, env.capError(b)
		}
		if interval == "" {
			iv, err := env.priceInterval(picks[0].PriceId)
			if err != nil {
				return nil, nil, fmt.Errorf("Could not read the billing period for this plan: %v", err)
			}
			interval = iv
		}
		for _, j := range memberIdx {
			iv, err := env.priceInterval(out[j].PriceId)
			if err == nil && iv == interval {
				continue
			}
			pid, err := env.tierPriceForInterval(out[j].GroupId, interval, "")
			if err != nil {
				return nil, nil, err
			}
			out[j].PriceId = pid
		}
		bp := b.priceForInterval(interval)
		if bp == "" {
			return nil, nil, fmt.Errorf("%s is not offered with %s billing", b.Name, intervalAdjective(interval))
		}
		extra = append(extra, bundleCheckoutLine{Bundle: b, PriceId: bp, Quantity: int64(len(memberIdx))})
	}
	return out, extra, nil
}

// bundleIssues lists billing mismatches on a subscription. They are reported
// to admins, never used to revoke access.
func (env bundleEnv) bundleIssues(lines []subLine) []string {
	issues := []string{}
	for i := range env.bundles {
		b := &env.bundles[i]
		st := env.stateOf(b, lines)
		n := int64(len(st.members))
		if q := st.bundleQty(); q != n {
			issues = append(issues, fmt.Sprintf("%s bills %d but the subscription has %d of its tiers", b.Name, q, n))
		}
		if st.ceiling != nil && n > 0 {
			issues = append(issues, fmt.Sprintf("%s: holds %s and %d individual tiers at once", b.Name, env.groupName(b.CeilingGroupId), n))
		}
		if b.MaxMembers > 0 && n > int64(b.MaxMembers) {
			issues = append(issues, fmt.Sprintf("%s: %d tiers is over the cap of %d", b.Name, n, b.MaxMembers))
		}
	}
	return issues
}

// nonBundleLineCount counts the line items that grant something, so removing
// the last real tier cancels the subscription even if a bundle line remains.
func (env bundleEnv) nonBundleLineCount(lines []subLine) int {
	n := 0
	for _, l := range lines {
		if !env.isAnyBundlePrice(l.PriceID) {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------------------
// Admin-visible mismatch log.

type bundleIssueEntry struct {
	UserId   uint64    `json:"userId"`
	Email    string    `json:"email"`
	Issues   []string  `json:"issues"`
	Detected time.Time `json:"detected"`
}

var bundleIssueLog = struct {
	sync.Mutex
	m map[uint64]bundleIssueEntry
}{m: map[uint64]bundleIssueEntry{}}

func (api *Api) recordBundleIssues(user *User, sub *stripe.Subscription) {
	if user == nil || sub == nil {
		return
	}
	env := api.newBundleEnv()
	if len(env.bundles) == 0 {
		return
	}
	issues := env.bundleIssues(subLinesFrom(sub))
	bundleIssueLog.Lock()
	defer bundleIssueLog.Unlock()
	if len(issues) == 0 {
		delete(bundleIssueLog.m, user.Id)
		return
	}
	log.Printf("Bundle billing mismatch for user %s (subscription %s): %s", user.Email, sub.ID, strings.Join(issues, "; "))
	bundleIssueLog.m[user.Id] = bundleIssueEntry{UserId: user.Id, Email: user.Email, Issues: issues, Detected: time.Now()}
}

// ---------------------------------------------------------------------------
// Subscription helpers.

// fixedTaxRateForBundle returns the tax rate to attach to a new bundle line,
// or "" when tax is automatic or not collected.
func fixedTaxRateForBundle(b *SubscriptionBundle, sub *stripe.Subscription) string {
	if b.TaxMode != "fixed" || b.StripeTaxRateId == "" {
		return ""
	}
	if sub != nil && sub.AutomaticTax != nil && sub.AutomaticTax.Enabled {
		return ""
	}
	return b.StripeTaxRateId
}

func (api *Api) cancelSubscriptionAndDropPaid(user *User, sub *stripe.Subscription) error {
	if _, err := subscription.Cancel(sub.ID, nil); err != nil {
		return err
	}
	user.StripeSubscriptionId = ""
	user.SubscriptionStatus = "canceled"
	for _, gid := range user.GroupIds() {
		if g := api.Controller.UserGroups.Get(gid); g != nil && g.BillingEnabled && g.BillingMode == "all_users" {
			user.RemoveGroup(gid)
		}
	}
	api.applyFallbackGroups(user)
	return nil
}

// applyBundleChange runs a planned change against the user's subscription and
// syncs memberships from the result. It returns canceled=true when the change
// left nothing on the subscription.
func (api *Api) applyBundleChange(user *User, sub *stripe.Subscription, ch *bundleChange) (canceled bool, err error) {
	if ch.Remaining <= 0 {
		if _, err := api.endSubscriptionForLastTier(user, sub); err != nil {
			return false, fmt.Errorf("Failed to cancel subscription: %v", err)
		}
		if err := api.persistTierMembership(user); err != nil {
			return true, fmt.Errorf("Subscription was canceled but saving your membership failed: %v", err)
		}
		return true, nil
	}
	build := func(items []*stripe.SubscriptionItemsParams, enableTax bool) *stripe.SubscriptionParams {
		params := &stripe.SubscriptionParams{Items: items}
		if enableTax {
			params.AutomaticTax = &stripe.SubscriptionAutomaticTaxParams{Enabled: stripe.Bool(true)}
			params.DefaultTaxRates = []*string{}
		}
		applyChangeBilling(sub, params)
		if ch.RestartCycle {
			params.BillingCycleAnchorNow = stripe.Bool(true)
		} else if pd := reviewedProrationDate(ch.ProrationDate, sub); pd > 0 {
			params.ProrationDate = stripe.Int64(pd)
		}
		resumeIfCanceling(sub, params)
		return params
	}
	if taxItems, ok := automaticTaxItems(sub, ch); ok {
		_, err = subscription.Update(sub.ID, build(taxItems, true))
		if isTaxLocationError(err) {
			log.Printf("Subscription %s: customer has no tax location, keeping its existing tax settings", sub.ID)
			_, err = subscription.Update(sub.ID, build(ch.Items, false))
		}
	} else {
		_, err = subscription.Update(sub.ID, build(ch.Items, false))
	}
	if err != nil {
		return false, err
	}
	updated, err := subscription.Get(sub.ID, nil)
	if err != nil {
		return false, fmt.Errorf("Your plan was changed but could not be confirmed: %v", err)
	}
	api.reconcilePaidMembershipsFromSubscription(user, updated)
	user.PinExpiresAt = api.calculatePinExpiration(updated, false)
	if err := api.persistTierMembership(user); err != nil {
		return false, fmt.Errorf("Your plan was changed but saving your membership failed: %v", err)
	}
	return false, nil
}

// linkedSubscription returns the user's linked Stripe subscription whatever
// its status, or nil when there is none or it can't be loaded.
func (api *Api) linkedSubscription(user *User) *stripe.Subscription {
	if user.StripeSubscriptionId == "" || api.Controller.Options.StripeSecretKey == "" {
		return nil
	}
	stripe.Key = api.Controller.Options.StripeSecretKey
	sub, err := subscription.Get(user.StripeSubscriptionId, nil)
	if err != nil {
		return nil
	}
	return sub
}

// activeSubscription returns the user's subscription when it can be changed
// in place (active or trialing).
func (api *Api) activeSubscription(user *User) *stripe.Subscription {
	if sub := api.linkedSubscription(user); subscriptionChangeable(sub) {
		return sub
	}
	return nil
}

// ---------------------------------------------------------------------------
// Listener endpoint: set the whole selection for one bundle.

// SubscriptionBundleSetHandler handles POST /api/subscription/bundle with
// {bundleId, groupIds, ceiling, interval}. With an active subscription the
// change is applied in one prorated update; otherwise the response carries
// the checkout items to pay for.
func (api *Api) SubscriptionBundleSetHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		api.exitWithJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	user := api.userFromRequestPin(r)
	if user == nil {
		api.exitWithJSONError(w, http.StatusUnauthorized, "PIN required")
		return
	}
	unlock := tierMutations.lock(user.Id)
	defer unlock()

	var request struct {
		BundleId string   `json:"bundleId"`
		GroupIds []uint64 `json:"groupIds"`
		Ceiling  bool     `json:"ceiling"`
		Interval string   `json:"interval"`
		// Preview returns what the change would cost without applying it.
		Preview bool `json:"preview"`
		// ReplaceGroupIds are regular paid tiers to drop in the same update.
		ReplaceGroupIds []uint64 `json:"replaceGroupIds"`
		// ProrationDate echoes the reviewed preview so the charge matches it.
		ProrationDate int64 `json:"prorationDate"`
		// RestartCycle starts the new plan today instead of keeping the
		// renewal date.
		RestartCycle bool `json:"restartCycle"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	env := api.newBundleEnv()
	b := env.bundleById(request.BundleId)
	if b == nil {
		api.exitWithJSONError(w, http.StatusBadRequest, "That bundle is no longer offered")
		return
	}
	if primary := api.Controller.UserGroups.Get(user.UserGroupId); primary != nil && primary.BillingMode == "group_admin" {
		api.exitWithJSONError(w, http.StatusBadRequest, "Your billing is managed by a group admin; paid tiers cannot be self-added")
		return
	}
	want := []uint64{}
	seen := map[uint64]bool{}
	for _, gid := range request.GroupIds {
		if seen[gid] {
			continue
		}
		seen[gid] = true
		if !b.hasMember(gid) {
			api.exitWithJSONError(w, http.StatusBadRequest, fmt.Sprintf("%s is not part of %s", env.groupName(gid), b.Name))
			return
		}
		g := api.Controller.UserGroups.Get(gid)
		if g == nil || !g.BillingEnabled || g.BillingMode != "all_users" {
			api.exitWithJSONError(w, http.StatusBadRequest, fmt.Sprintf("%s is not available for self-service subscription", env.groupName(gid)))
			return
		}
		if g.MaxUsers > 0 && !user.IsMemberOf(gid) &&
			api.Controller.UserGroups.GetUserCount(gid, api.Controller.Users) >= g.MaxUsers {
			api.exitWithJSONError(w, http.StatusForbidden, fmt.Sprintf("%s is full", g.Name))
			return
		}
		want = append(want, gid)
	}
	if b.MaxMembers > 0 && len(want) > b.MaxMembers && !request.Ceiling {
		api.exitWithJSONError(w, http.StatusBadRequest, env.capError(b).Error())
		return
	}
	if api.Controller.Options.StripeSecretKey == "" {
		api.exitWithJSONError(w, http.StatusBadRequest, "Billing is not configured")
		return
	}

	linked := api.linkedSubscription(user)
	if subscriptionNeedsPayment(linked) {
		// Past due: pay the open invoice first. A checkout would start a
		// second subscription.
		api.exitWithJSONError(w, http.StatusConflict, paymentProblemMessage)
		return
	}
	if sub := linked; subscriptionChangeable(sub) {
		ch, err := env.planBundleChange(b, subLinesFrom(sub), want, request.Ceiling, fixedTaxRateForBundle(b, sub))
		if err != nil {
			api.exitWithJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(request.ReplaceGroupIds) > 0 {
			if err := api.addReplacements(env, sub, ch, request.ReplaceGroupIds); err != nil {
				api.exitWithJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			if ch.Remaining <= 0 {
				api.exitWithJSONError(w, http.StatusBadRequest, "Choose at least one tier to keep")
				return
			}
		}
		if request.Preview {
			if ch.Remaining <= 0 {
				// Ending the subscription goes through the cancel warning, not a preview.
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]interface{}{"cancels": true})
				return
			}
			previews, err := api.previewBothWays(sub, ch)
			if err != nil {
				msg, status := planChangeError("Could not preview the change", err)
				api.exitWithJSONError(w, status, msg)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(previews)
			return
		}
		if request.RestartCycle && sub.Status == stripe.SubscriptionStatusTrialing {
			api.exitWithJSONError(w, http.StatusBadRequest, "Your billing date can't be restarted during a free trial")
			return
		}
		ch.ProrationDate = request.ProrationDate
		ch.RestartCycle = request.RestartCycle
		canceled, err := api.applyBundleChange(user, sub, ch)
		if err != nil {
			msg, status := planChangeError("Failed to update subscription", err)
			api.exitWithJSONError(w, status, msg)
			return
		}
		log.Printf("Bundle %q updated for user %s: members=%v ceiling=%v canceled=%v", b.Name, user.Email, want, request.Ceiling, canceled)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"updated": true, "canceled": canceled, "groupIds": user.GroupIds()})
		return
	}

	// No subscription to change: hand back checkout items. The checkout
	// handler adds the bundle line itself.
	interval := request.Interval
	if interval != "month" && interval != "year" {
		interval = "month"
		if b.MonthlyPriceId == "" {
			interval = "year"
		}
	}
	if b.priceForInterval(interval) == "" && !request.Ceiling {
		api.exitWithJSONError(w, http.StatusBadRequest, fmt.Sprintf("%s is not offered with %s billing", b.Name, intervalAdjective(interval)))
		return
	}
	items := []map[string]interface{}{}
	pickIds := want
	if request.Ceiling {
		pickIds = []uint64{b.CeilingGroupId}
	}
	if len(pickIds) == 0 || (request.Ceiling && b.CeilingGroupId == 0) {
		api.exitWithJSONError(w, http.StatusBadRequest, "Choose at least one tier")
		return
	}
	for _, gid := range pickIds {
		pid, err := env.tierPriceForInterval(gid, interval, "")
		if err != nil {
			api.exitWithJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		items = append(items, map[string]interface{}{"groupId": gid, "priceId": pid, "name": env.groupName(gid)})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"updated":       false,
		"needsCheckout": true,
		"items":         items,
		"email":         user.Email,
	})
}

// ---------------------------------------------------------------------------
// Account info.

// bundleAccountInfo describes each bundle for the listener's plan picker,
// including live Stripe pricing so clients can show the running total.
func (api *Api) bundleAccountInfo(user *User, lines []subLine) []map[string]interface{} {
	env := api.newBundleEnv()
	out := []map[string]interface{}{}
	interval := ""
	if len(lines) > 0 {
		interval = lines[0].Interval
	}
	for i := range env.bundles {
		b := &env.bundles[i]
		prices := []*stripePriceInfo{}
		for _, pid := range []string{b.MonthlyPriceId, b.AnnualPriceId} {
			if pid == "" {
				continue
			}
			if info, err := api.lookupStripePrice(pid); err == nil {
				prices = append(prices, info)
			} else {
				log.Printf("Bundle %q: could not load Stripe price %s: %v", b.Name, pid, err)
			}
		}
		members := []map[string]interface{}{}
		selected := []uint64{}
		for _, gid := range b.MemberGroupIds {
			g := api.Controller.UserGroups.Get(gid)
			if g == nil {
				continue
			}
			member := map[string]interface{}{"groupId": g.Id, "name": g.Name, "description": g.Description}
			// Per-period prices let signup (which has no subscription to read
			// an interval from) put the member on the chosen billing period.
			if pid, err := env.tierPriceForInterval(g.Id, "month", ""); err == nil {
				member["monthlyPriceId"] = pid
			}
			if pid, err := env.tierPriceForInterval(g.Id, "year", ""); err == nil {
				member["annualPriceId"] = pid
			}
			members = append(members, member)
			if user != nil && user.IsMemberOf(gid) {
				selected = append(selected, gid)
			}
		}
		st := env.stateOf(b, lines)
		paid := []uint64{}
		for gid := range st.members {
			paid = append(paid, gid)
		}
		sort.Slice(paid, func(i, j int) bool { return paid[i] < paid[j] })
		entry := map[string]interface{}{
			"id":               b.Id,
			"name":             b.Name,
			"description":      b.Description,
			"maxMembers":       b.MaxMembers,
			"trialDays":        b.TrialDays,
			"prices":           prices,
			"members":          members,
			"selectedGroupIds": selected,
			"paidGroupIds":     paid,
			"hasCeiling":       st.ceiling != nil,
			"interval":         interval,
		}
		if b.CeilingGroupId != 0 {
			if g := api.Controller.UserGroups.Get(b.CeilingGroupId); g != nil {
				ceilingPrices := []*stripePriceInfo{}
				for _, o := range g.GetVisiblePricingOptions() {
					if info, err := api.lookupStripePrice(o.PriceId); err == nil {
						ceilingPrices = append(ceilingPrices, info)
					}
				}
				entry["ceiling"] = map[string]interface{}{
					"groupId":        g.Id,
					"name":           g.Name,
					"description":    g.Description,
					"pricingOptions": g.GetVisiblePricingOptions(),
					"prices":         ceilingPrices,
				}
			}
		}
		out = append(out, entry)
	}
	return out
}

// signupSelectable reports whether a group can be picked at signup through a
// bundle (as a member or its All Access tier) even though it is not itself
// public: it must be billed per listener so checkout can sell it.
func (env bundleEnv) signupSelectable(g *UserGroup) bool {
	if g == nil || !g.BillingEnabled || !g.IsSelfBillable() {
		return false
	}
	b, _ := env.bundleForGroup(g.Id)
	return b != nil
}

// signupBundleError checks a signup's picks against each bundle: All Access
// and individual tiers of the same bundle are exclusive, and the member cap
// applies, so a new account never holds a selection checkout would refuse.
func (env bundleEnv) signupBundleError(groupIds []uint64) error {
	chosen := map[uint64]bool{}
	for _, gid := range groupIds {
		chosen[gid] = true
	}
	for i := range env.bundles {
		b := &env.bundles[i]
		n := 0
		for _, gid := range b.MemberGroupIds {
			if chosen[gid] {
				n++
			}
		}
		if n == 0 {
			continue
		}
		if b.CeilingGroupId != 0 && chosen[b.CeilingGroupId] {
			return fmt.Errorf("Choose either %s or individual tiers from %s, not both", env.groupName(b.CeilingGroupId), b.Name)
		}
		if b.MaxMembers > 0 && n > b.MaxMembers {
			return env.capError(b)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Admin endpoint.

func newBundleId() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("b%d", time.Now().UnixNano())
	}
	return "b" + hex.EncodeToString(b)
}

// validateBundles normalizes bundles and returns a blocking error, or soft
// warnings an operator should see (for example a price that is not graduated).
func (api *Api) validateBundles(bundles []SubscriptionBundle, checkStripe bool) (errMsg string, warnings []string) {
	warnings = []string{}
	seenIds := map[string]bool{}
	memberOf := map[uint64]string{}
	groupPrices := map[string]string{}
	for _, g := range api.Controller.UserGroups.GetAll() {
		if g == nil {
			continue
		}
		for _, o := range g.GetPricingOptions() {
			groupPrices[o.PriceId] = g.Name
		}
	}
	for i := range bundles {
		b := &bundles[i]
		b.Name = strings.TrimSpace(b.Name)
		b.MonthlyPriceId = strings.TrimSpace(b.MonthlyPriceId)
		b.AnnualPriceId = strings.TrimSpace(b.AnnualPriceId)
		b.StripeTaxRateId = strings.TrimSpace(b.StripeTaxRateId)
		if b.Id == "" {
			b.Id = newBundleId()
		}
		if seenIds[b.Id] {
			return "Two bundles share the same ID", nil
		}
		seenIds[b.Id] = true
		if b.Name == "" {
			return fmt.Sprintf("Bundle %d needs a name", i+1), nil
		}
		if b.MonthlyPriceId == "" && b.AnnualPriceId == "" {
			return fmt.Sprintf("%s needs a monthly or annual bundle price", b.Name), nil
		}
		if b.MonthlyPriceId != "" && b.MonthlyPriceId == b.AnnualPriceId {
			return fmt.Sprintf("%s uses the same price for monthly and annual", b.Name), nil
		}
		for _, pid := range []string{b.MonthlyPriceId, b.AnnualPriceId} {
			if owner, ok := groupPrices[pid]; ok && pid != "" {
				return fmt.Sprintf("%s: bundle price %s is also a pricing option on %s. Bundle prices must not belong to a group", b.Name, pid, owner), nil
			}
		}
		if len(b.MemberGroupIds) == 0 {
			return fmt.Sprintf("%s needs at least one member tier", b.Name), nil
		}
		if b.MaxMembers < 0 {
			b.MaxMembers = 0
		}
		if b.TrialDays < 0 || b.TrialDays > 30 {
			return fmt.Sprintf("%s: trial must be 0 to 30 days", b.Name), nil
		}
		switch b.TaxMode {
		case "", "none":
			b.TaxMode = "none"
		case "automatic":
		case "fixed":
			if b.StripeTaxRateId == "" {
				return fmt.Sprintf("%s: fixed tax needs a Stripe Tax Rate ID", b.Name), nil
			}
		default:
			return fmt.Sprintf("%s: unknown tax mode %q", b.Name, b.TaxMode), nil
		}
		dedup := []uint64{}
		seenMember := map[uint64]bool{}
		for _, gid := range b.MemberGroupIds {
			if seenMember[gid] {
				continue
			}
			seenMember[gid] = true
			g := api.Controller.UserGroups.Get(gid)
			if g == nil {
				return fmt.Sprintf("%s: member tier %d no longer exists", b.Name, gid), nil
			}
			if !g.BillingEnabled || g.BillingMode != "all_users" {
				return fmt.Sprintf("%s: %s must have billing enabled with All Users billing", b.Name, g.Name), nil
			}
			if other, ok := memberOf[gid]; ok {
				return fmt.Sprintf("%s is in both %s and %s. A tier can belong to one bundle", g.Name, other, b.Name), nil
			}
			memberOf[gid] = b.Name
			if gid == b.CeilingGroupId {
				return fmt.Sprintf("%s: %s can't be both a member and the all-access tier", b.Name, g.Name), nil
			}
			dedup = append(dedup, gid)
		}
		b.MemberGroupIds = dedup
		if b.CeilingGroupId != 0 {
			g := api.Controller.UserGroups.Get(b.CeilingGroupId)
			if g == nil {
				return fmt.Sprintf("%s: the all-access tier no longer exists", b.Name), nil
			}
			if !g.BillingEnabled || g.BillingMode != "all_users" {
				return fmt.Sprintf("%s: all-access tier %s must have billing enabled with All Users billing", b.Name, g.Name), nil
			}
		}
	}
	for i := range bundles {
		if ceiling := bundles[i].CeilingGroupId; ceiling != 0 {
			if other, ok := memberOf[ceiling]; ok {
				return fmt.Sprintf("%s is the all-access tier of %s and a member of %s", api.Controller.UserGroups.Get(ceiling).Name, bundles[i].Name, other), nil
			}
		}
	}
	if !checkStripe || api.Controller.Options.StripeSecretKey == "" {
		return "", warnings
	}
	for i := range bundles {
		b := &bundles[i]
		for _, iv := range []string{"month", "year"} {
			pid := b.priceForInterval(iv)
			if pid == "" {
				continue
			}
			info, err := api.lookupStripePrice(pid)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: could not load %s bundle price %s from Stripe: %v", b.Name, intervalAdjective(iv), pid, err))
				continue
			}
			if info.Interval != iv {
				warnings = append(warnings, fmt.Sprintf("%s: the %s bundle price bills every %s", b.Name, intervalAdjective(iv), info.Interval))
			}
			if info.Scheme != "tiered" {
				warnings = append(warnings, fmt.Sprintf("%s: the %s bundle price is not tiered, so every tier costs the same", b.Name, intervalAdjective(iv)))
			}
			for _, gid := range b.MemberGroupIds {
				api.warnTierPrice(b, gid, iv, true, &warnings)
			}
			if b.CeilingGroupId != 0 {
				api.warnTierPrice(b, b.CeilingGroupId, iv, false, &warnings)
			}
		}
	}
	return "", warnings
}

func (api *Api) warnTierPrice(b *SubscriptionBundle, gid uint64, interval string, wantFree bool, warnings *[]string) {
	g := api.Controller.UserGroups.Get(gid)
	if g == nil {
		return
	}
	for _, o := range g.GetVisiblePricingOptions() {
		info, err := api.lookupStripePrice(o.PriceId)
		if err != nil || info.Interval != interval {
			continue
		}
		if wantFree && info.TotalCents(1) != 0 {
			*warnings = append(*warnings, fmt.Sprintf("%s: %s's %s price %s is not $0, so members would pay twice", b.Name, g.Name, intervalAdjective(interval), o.PriceId))
		}
		return
	}
	*warnings = append(*warnings, fmt.Sprintf("%s: %s has no %s price, so it can't be picked with %s billing", b.Name, g.Name, intervalAdjective(interval), intervalAdjective(interval)))
}

// AdminSubscriptionBundlesHandler handles GET and PUT /api/admin/subscription-bundles.
func (api *Api) AdminSubscriptionBundlesHandler(w http.ResponseWriter, r *http.Request) {
	client := api.getClient(r)
	if client == nil || !api.isAdmin(client) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{"message": "Unauthorized"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		bundles := api.Controller.Options.GetSubscriptionBundles()
		_, warnings := api.validateBundles(append([]SubscriptionBundle(nil), bundles...), r.URL.Query().Get("check") == "1")
		bundleIssueLog.Lock()
		issues := make([]bundleIssueEntry, 0, len(bundleIssueLog.m))
		for _, e := range bundleIssueLog.m {
			issues = append(issues, e)
		}
		bundleIssueLog.Unlock()
		sort.Slice(issues, func(i, j int) bool { return issues[i].Detected.After(issues[j].Detected) })
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"bundles": bundles, "warnings": warnings, "mismatches": issues})
	case http.MethodPut:
		var request struct {
			Bundles []SubscriptionBundle `json:"bundles"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			api.exitWithError(w, http.StatusBadRequest, "Invalid JSON")
			return
		}
		if request.Bundles == nil {
			request.Bundles = []SubscriptionBundle{}
		}
		errMsg, warnings := api.validateBundles(request.Bundles, true)
		if errMsg != "" {
			api.exitWithError(w, http.StatusBadRequest, errMsg)
			return
		}
		bundles := request.Bundles
		if err := api.Controller.Options.WriteKey(api.Controller.Database, "subscriptionBundles", bundles, func() {
			api.Controller.Options.SubscriptionBundles = bundles
		}); err != nil {
			api.exitWithError(w, http.StatusInternalServerError, fmt.Sprintf("Failed to save bundles: %v", err))
			return
		}
		log.Printf("Admin saved %d subscription bundle(s)", len(bundles))
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"bundles": bundles, "warnings": warnings})
	default:
		api.exitWithError(w, http.StatusMethodNotAllowed, "Method not allowed")
	}
}
