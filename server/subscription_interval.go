// Copyright (C) 2026 Thinline Dynamic Solutions
//
// Licensed under the GNU GPL v3 (or later). See LICENSE.

package main

// Switching a live subscription between monthly and annual billing. Every
// item moves to its price on the other period in one update; the billing
// cycle restarts today, unused time is credited and the new period is charged
// now. The subscription (and any discount on it) stays the same.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"github.com/stripe/stripe-go/v76"
)

func otherInterval(interval string) string {
	switch interval {
	case "month":
		return "year"
	case "year":
		return "month"
	}
	return ""
}

// planIntervalChange moves every line onto its price billed on interval.
// Lines must all bill on the same period today; tiers without a price on the
// target period (for example a retired plan with hidden prices) block the
// switch with a message naming them.
func (env bundleEnv) planIntervalChange(lines []subLine, interval string) (*bundleChange, error) {
	if len(lines) == 0 {
		return nil, fmt.Errorf("no active subscription")
	}
	if interval != "month" && interval != "year" {
		return nil, fmt.Errorf("Choose monthly or annual billing")
	}
	from := lines[0].Interval
	for _, l := range lines {
		if l.Interval != from {
			return nil, fmt.Errorf("Your subscription mixes billing periods, so it can't be switched here. Please contact support.")
		}
	}
	if from == interval {
		return nil, fmt.Errorf("Your subscription is already billed %s", intervalAdjective(interval))
	}
	ch := &bundleChange{Remaining: len(lines), RestartCycle: true}
	for _, l := range lines {
		var target string
		if b := env.bundleOfPrice(l.PriceID); b != nil {
			target = b.priceForInterval(interval)
			if target == "" {
				return nil, fmt.Errorf("%s is not offered with %s billing", b.Name, intervalAdjective(interval))
			}
		} else {
			gid := env.groupOfPrice(l.PriceID)
			if gid == 0 {
				return nil, fmt.Errorf("One of the items on your subscription can't change billing period. Please contact support.")
			}
			pid, err := env.tierPriceForInterval(gid, interval, "")
			if err != nil {
				return nil, fmt.Errorf("%s isn't offered with %s billing. Switch to one of the current plans first, then change your billing period.", env.groupName(gid), intervalAdjective(interval))
			}
			target = pid
		}
		ch.Items = append(ch.Items, &stripe.SubscriptionItemsParams{
			ID:       stripe.String(l.ID),
			Price:    stripe.String(target),
			Quantity: stripe.Int64(l.Quantity),
		})
	}
	return ch, nil
}

func (env bundleEnv) bundleOfPrice(priceId string) *SubscriptionBundle {
	for i := range env.bundles {
		if env.bundles[i].isBundlePrice(priceId) {
			return &env.bundles[i]
		}
	}
	return nil
}

// intervalSwitchInfo tells the account page whether the subscription can
// switch billing period, and to which, or why not.
func (api *Api) intervalSwitchInfo(lines []subLine, trialing bool) map[string]interface{} {
	if len(lines) == 0 {
		return nil
	}
	current := lines[0].Interval
	to := otherInterval(current)
	info := map[string]interface{}{"current": current, "to": to, "available": false}
	if to == "" {
		return info
	}
	if trialing {
		info["reason"] = "You can change your billing period after your free trial ends."
		return info
	}
	if _, err := api.newBundleEnv().planIntervalChange(lines, to); err != nil {
		info["reason"] = err.Error()
		return info
	}
	info["available"] = true
	return info
}

// SubscriptionIntervalHandler handles POST /api/subscription/interval:
// {interval: "month"|"year", preview: bool}. A preview returns what the switch
// charges now and at the next renewal without changing anything.
func (api *Api) SubscriptionIntervalHandler(w http.ResponseWriter, r *http.Request) {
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
		Interval string `json:"interval"`
		Preview  bool   `json:"preview"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		api.exitWithJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	if primary := api.Controller.UserGroups.Get(user.UserGroupId); primary != nil && primary.BillingMode == "group_admin" {
		api.exitWithJSONError(w, http.StatusBadRequest, "Your billing is managed by a group admin")
		return
	}
	sub := api.activeSubscription(user)
	if sub == nil {
		api.exitWithJSONError(w, http.StatusBadRequest, "You don't have an active subscription to change")
		return
	}
	if sub.Status == stripe.SubscriptionStatusTrialing {
		api.exitWithJSONError(w, http.StatusBadRequest, "You can change your billing period after your free trial ends")
		return
	}
	ch, err := api.newBundleEnv().planIntervalChange(subLinesFrom(sub), request.Interval)
	if err != nil {
		api.exitWithJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if request.Preview {
		p, err := api.previewPlanChange(sub, ch, true)
		if err != nil {
			msg, status := planChangeError("Could not preview the change", err)
			api.exitWithJSONError(w, status, msg)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"preview": p})
		return
	}
	if _, err := api.applyBundleChange(user, sub, ch); err != nil {
		msg, status := planChangeError("Failed to change your billing period", err)
		api.exitWithJSONError(w, status, msg)
		return
	}
	log.Printf("Subscription %s for %s switched to %s billing", sub.ID, user.Email, request.Interval)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"updated": true, "interval": request.Interval})
}
