package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stripe/stripe-go/v76"
)

// fakeStripe is a small in-memory stand-in for the Stripe endpoints the tier
// and bundle handlers use. It enforces Stripe's rules that a subscription
// can't hold the same price twice and that every item shares one interval.
type fakeStripe struct {
	mu               sync.Mutex
	prices           map[string]map[string]any
	subs             map[string]*fakeSub
	updates          int
	lastCheckout     url.Values
	lastUpdate       url.Values
	declineCharges   bool // reject immediately-billed changes like a declined card
	lastPreview      url.Values
	upcomingOverride map[string]any
	noTaxLocation    bool // refuse automatic tax like a customer with no address
	failCustomers    bool // refuse to create customers
	customersCreated int
	nextItem         int
}

type fakeSub struct {
	id                string
	status            string
	cancelAtPeriodEnd bool
	items             []*fakeItem
}

type fakeItem struct {
	id       string
	price    string
	qty      int64
	taxRates []string
}

func newFakeStripe() *fakeStripe {
	return &fakeStripe{prices: map[string]map[string]any{}, subs: map[string]*fakeSub{}}
}

func (f *fakeStripe) addPrice(id, interval string, unitAmount int64, tiers []map[string]any) {
	p := map[string]any{
		"id": id, "object": "price", "currency": "usd", "active": true,
		"billing_scheme": "per_unit", "unit_amount": unitAmount,
		"recurring": map[string]any{"interval": interval, "interval_count": 1},
	}
	if tiers != nil {
		p["billing_scheme"] = "tiered"
		p["tiers_mode"] = "graduated"
		p["unit_amount"] = nil
		p["tiers"] = tiers
	}
	f.prices[id] = p
}

func (f *fakeStripe) addSub(id string, items ...[2]any) {
	s := &fakeSub{id: id, status: "active"}
	for _, it := range items {
		f.nextItem++
		s.items = append(s.items, &fakeItem{id: fmt.Sprintf("si_%d", f.nextItem), price: it[0].(string), qty: int64(it[1].(int))})
	}
	f.subs[id] = s
}

func (f *fakeStripe) subJSON(s *fakeSub) map[string]any {
	data := []any{}
	for _, it := range s.items {
		rates := []any{}
		for _, r := range it.taxRates {
			rates = append(rates, map[string]any{"id": r, "object": "tax_rate"})
		}
		data = append(data, map[string]any{
			"id": it.id, "object": "subscription_item", "quantity": it.qty, "price": f.prices[it.price], "tax_rates": rates,
		})
	}
	now := time.Now().Unix()
	return map[string]any{
		"id": s.id, "object": "subscription", "status": s.status, "customer": "cus_1",
		"current_period_start": now, "current_period_end": now + 30*86400,
		"cancel_at_period_end": s.cancelAtPeriodEnd,
		"items":                map[string]any{"object": "list", "data": data, "has_more": false},
	}
}

func (f *fakeStripe) priceSummary(subId string) map[string]int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int64{}
	for _, it := range f.subs[subId].items {
		out[it.price] = it.qty
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func stripeErr(w http.ResponseWriter, msg string) {
	writeJSON(w, 400, map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": msg}})
}

func (f *fakeStripe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r.ParseForm()
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	parts := strings.Split(path, "/")
	switch {
	case parts[0] == "prices" && len(parts) == 2 && r.Method == http.MethodGet:
		if p, ok := f.prices[parts[1]]; ok {
			writeJSON(w, 200, p)
			return
		}
		writeJSON(w, 404, map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": "No such price"}})
	case parts[0] == "customers" && len(parts) == 1 && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"object": "list", "data": []any{}, "has_more": false})
	case parts[0] == "subscriptions" && len(parts) == 1 && r.Method == http.MethodGet:
		// Every fake subscription belongs to cus_1.
		data := []any{}
		if r.Form.Get("customer") == "cus_1" {
			for _, s := range f.subs {
				data = append(data, f.subJSON(s))
			}
		}
		writeJSON(w, 200, map[string]any{"object": "list", "data": data, "has_more": false})
	case parts[0] == "subscriptions" && len(parts) == 2:
		s, ok := f.subs[parts[1]]
		if !ok {
			writeJSON(w, 404, map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": "No such subscription"}})
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, 200, f.subJSON(s))
		case http.MethodDelete:
			s.status = "canceled"
			writeJSON(w, 200, f.subJSON(s))
		case http.MethodPost:
			f.lastUpdate = r.Form
			if f.noTaxLocation && r.Form.Get("automatic_tax[enabled]") == "true" {
				writeJSON(w, 400, map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "customer_tax_location_invalid", "message": "The customer's location isn't recognized."}})
				return
			}
			if f.declineCharges && r.Form.Get("proration_behavior") == "always_invoice" && r.Form.Get("payment_behavior") == "error_if_incomplete" {
				writeJSON(w, 402, map[string]any{"error": map[string]any{"type": "card_error", "code": "card_declined", "decline_code": "generic_decline", "message": "Your card was declined."}})
				return
			}
			if v := r.Form.Get("cancel_at_period_end"); v != "" {
				s.cancelAtPeriodEnd = v == "true"
			}
			if err := f.applyItems(s, r.Form); err != "" {
				stripeErr(w, err)
				return
			}
			f.updates++
			writeJSON(w, 200, f.subJSON(s))
		}
	case parts[0] == "invoiceitems" && len(parts) == 1 && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"object": "list", "has_more": false, "data": []any{
			map[string]any{"id": "ii_pending", "object": "invoiceitem", "amount": 300, "proration": true},
		}})
	case parts[0] == "invoices" && len(parts) == 2 && parts[1] == "upcoming" && r.Method == http.MethodGet:
		// A prorated upgrade line, an item already pending, and the next
		// renewal line, with tax on the first.
		f.lastPreview = r.Form
		if f.upcomingOverride != nil {
			writeJSON(w, 200, f.upcomingOverride)
			return
		}
		writeJSON(w, 200, map[string]any{"object": "invoice", "currency": "usd", "lines": map[string]any{"object": "list", "has_more": false, "data": []any{
			map[string]any{"object": "line_item", "type": "subscription", "amount": 1000, "proration": true, "description": "Remaining time", "tax_amounts": []any{map[string]any{"amount": 60, "inclusive": false}}},
			map[string]any{"object": "line_item", "type": "invoiceitem", "amount": 300, "proration": true, "invoice_item": "ii_pending", "description": "Pending from an earlier change"},
			map[string]any{"object": "line_item", "type": "subscription", "amount": 2000, "proration": false, "description": "Next period"},
		}}})
	case parts[0] == "customers" && len(parts) == 1 && r.Method == http.MethodPost:
		if f.failCustomers {
			writeJSON(w, 500, map[string]any{"error": map[string]any{"type": "api_error", "message": "customer creation failed"}})
			return
		}
		f.customersCreated++
		writeJSON(w, 200, map[string]any{"id": fmt.Sprintf("cus_new%d", f.customersCreated), "object": "customer", "email": r.Form.Get("email")})
	case parts[0] == "checkout" && len(parts) == 2 && parts[1] == "sessions" && r.Method == http.MethodPost:
		if r.Form.Get("customer_update[address]") != "" && r.Form.Get("customer") == "" {
			// Stripe only accepts customer_update together with a customer.
			writeJSON(w, 400, map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": "`customer_update` can only be used with `customer`."}})
			return
		}
		f.lastCheckout = r.Form
		writeJSON(w, 200, map[string]any{"id": "cs_test_1", "object": "checkout.session", "url": "https://checkout.test/cs_test_1"})
	default:
		writeJSON(w, 404, map[string]any{"error": map[string]any{"type": "invalid_request_error", "message": "unhandled " + r.Method + " " + r.URL.Path}})
	}
}

func (f *fakeStripe) applyItems(s *fakeSub, form url.Values) string {
	next := append([]*fakeItem(nil), s.items...)
	for i := 0; ; i++ {
		key := func(k string) string { return form.Get(fmt.Sprintf("items[%d][%s]", i, k)) }
		id, price, qtyStr, deleted := key("id"), key("price"), key("quantity"), key("deleted")
		if id == "" && price == "" {
			break
		}
		qty := int64(1)
		if qtyStr != "" {
			qty, _ = strconv.ParseInt(qtyStr, 10, 64)
		}
		if id != "" {
			idx := -1
			for j, it := range next {
				if it.id == id {
					idx = j
				}
			}
			if idx < 0 {
				return "no such item " + id
			}
			if deleted == "true" {
				next = append(next[:idx], next[idx+1:]...)
			} else if qtyStr != "" || price != "" {
				cp := *next[idx]
				if qtyStr != "" {
					cp.qty = qty
				}
				if price != "" {
					if _, ok := f.prices[price]; !ok {
						return "No such price: " + price
					}
					cp.price = price
				}
				next[idx] = &cp
			}
			continue
		}
		if _, ok := f.prices[price]; !ok {
			return "No such price: " + price
		}
		f.nextItem++
		item := &fakeItem{id: fmt.Sprintf("si_%d", f.nextItem), price: price, qty: qty}
		if tr := form.Get(fmt.Sprintf("items[%d][tax_rates][0]", i)); tr != "" {
			item.taxRates = []string{tr}
		}
		next = append(next, item)
	}
	seen := map[string]bool{}
	interval := ""
	for _, it := range next {
		if seen[it.price] {
			return "Cannot add multiple subscription items with the same price"
		}
		seen[it.price] = true
		iv := f.prices[it.price]["recurring"].(map[string]any)["interval"].(string)
		if interval != "" && iv != interval {
			return "All prices on a subscription must have the same recurring interval"
		}
		interval = iv
	}
	if len(next) == 0 {
		return "A subscription must have at least one active plan"
	}
	s.items = next
	return ""
}

type bundleE2E struct {
	api  *Api
	fake *fakeStripe
	user *User
}

func graduatedTiers() []map[string]any {
	return []map[string]any{
		{"up_to": 5, "flat_amount": 500, "unit_amount": 0},
		{"up_to": nil, "flat_amount": 0, "unit_amount": 100},
	}
}

func setupBundleE2E(t *testing.T) *bundleE2E {
	t.Helper()
	fake := newFakeStripe()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	orig := stripe.GetBackend(stripe.APIBackend)
	stripe.SetBackend(stripe.APIBackend, stripe.GetBackendWithConfig(stripe.APIBackend, &stripe.BackendConfig{
		URL:               stripe.String(srv.URL),
		MaxNetworkRetries: stripe.Int64(0),
		LeveledLogger:     &stripe.LeveledLogger{Level: stripe.LevelNull},
	}))
	t.Cleanup(func() { stripe.SetBackend(stripe.APIBackend, orig) })
	stripePriceCache.Lock()
	stripePriceCache.m = map[string]stripePriceCacheEntry{}
	stripePriceCache.Unlock()
	bundleIssueLog.Lock()
	bundleIssueLog.m = map[uint64]bundleIssueEntry{}
	bundleIssueLog.Unlock()

	fake.addPrice("price_bundle_m", "month", 0, graduatedTiers())
	fake.addPrice("price_bundle_y", "year", 0, graduatedTiers())
	fake.addPrice("price_all_m", "month", 2000, nil)
	fake.addPrice("price_all_y", "year", 20000, nil)
	fake.addPrice("price_other_m", "month", 400, nil)
	fake.addPrice("price_c1_legacy", "month", 300, nil)

	groups := &UserGroups{groups: map[uint64]*UserGroup{}}
	mk := func(id uint64, name string, opts []PricingOption) {
		raw, _ := json.Marshal(opts)
		g := &UserGroup{Id: id, Name: name, BillingEnabled: true, BillingMode: "all_users", IsPublicRegistration: true, PricingOptions: string(raw)}
		g.loadPricingOptions()
		groups.groups[id] = g
	}
	for id := uint64(1); id <= 7; id++ {
		m, y := fmt.Sprintf("price_c%d_m", id), fmt.Sprintf("price_c%d_y", id)
		fake.addPrice(m, "month", 0, nil)
		fake.addPrice(y, "year", 0, nil)
		opts := []PricingOption{
			{PriceId: m, Label: "Monthly", Amount: "Included"},
			{PriceId: y, Label: "Annual", Amount: "Included"},
		}
		if id == 1 {
			opts = append(opts, PricingOption{PriceId: "price_c1_legacy", Label: "Old", Amount: "$3/mo", Hidden: true})
		}
		mk(id, fmt.Sprintf("County %d", id), opts)
	}
	mk(100, "All Access", []PricingOption{{PriceId: "price_all_m", Label: "Monthly", Amount: "$20/mo"}, {PriceId: "price_all_y", Label: "Annual", Amount: "$200/yr"}})
	mk(200, "Statewide", []PricingOption{{PriceId: "price_other_m", Label: "Monthly", Amount: "$4/mo"}})

	controller := &Controller{
		Options: &Options{
			StripeSecretKey: "sk_test_fake",
			SubscriptionBundles: []SubscriptionBundle{{
				Id: "counties", Name: "County Bundle",
				MonthlyPriceId: "price_bundle_m", AnnualPriceId: "price_bundle_y",
				MemberGroupIds: []uint64{1, 2, 3, 4, 5, 6, 7}, CeilingGroupId: 100,
				MaxMembers: 6, TaxMode: "fixed", StripeTaxRateId: "txr_ohio", TrialDays: 7,
			}},
		},
		Users:      NewUsers(),
		UserGroups: groups,
		Clients:    NewClients(),
		Logs:       NewLogs(),
	}
	api := &Api{Controller: controller}

	user := &User{Id: 1, Email: "listener@example.com", Verified: true, Pin: "1234", UserGroupId: 200,
		StripeCustomerId: "cus_1", StripeSubscriptionId: "sub_1", SubscriptionStatus: "active"}
	user.SetGroupIds([]uint64{200, 1, 2})
	controller.Users.Add(user)
	fake.addSub("sub_1", [2]any{"price_other_m", 1}, [2]any{"price_c1_m", 1}, [2]any{"price_c2_m", 1}, [2]any{"price_bundle_m", 2})
	return &bundleE2E{api: api, fake: fake, user: user}
}

func (e *bundleE2E) post(t *testing.T, h http.HandlerFunc, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer 1234")
	rec := httptest.NewRecorder()
	h(rec, req)
	out := map[string]any{}
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		out["error"] = strings.TrimSpace(rec.Body.String())
	}
	return rec.Code, out
}

func expectPrices(t *testing.T, got map[string]int64, want map[string]int64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("subscription items %v, want %v", got, want)
	}
	for p, q := range want {
		if got[p] != q {
			t.Fatalf("subscription items %v, want %v", got, want)
		}
	}
}

func expectMembers(t *testing.T, u *User, want ...uint64) {
	t.Helper()
	got := map[uint64]bool{}
	for _, id := range u.GroupIds() {
		got[id] = true
	}
	if len(got) != len(want) {
		t.Fatalf("memberships %v, want %v", u.GroupIds(), want)
	}
	for _, id := range want {
		if !got[id] {
			t.Fatalf("memberships %v, want %v", u.GroupIds(), want)
		}
	}
}

func TestBundleE2EAddAndRemoveCounty(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionGroupAddHandler, "/api/subscription/groups/add", map[string]any{"groupId": 3, "priceId": "price_c3_m"})
	if code != 200 || res["added"] != true {
		t.Fatalf("add: %d %v", code, res)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_other_m": 1, "price_c1_m": 1, "price_c2_m": 1, "price_c3_m": 1, "price_bundle_m": 3})
	expectMembers(t, e.user, 200, 1, 2, 3)
	if e.fake.updates != 1 {
		t.Fatalf("expected one atomic update, got %d", e.fake.updates)
	}

	code, res = e.post(t, e.api.SubscriptionGroupRemoveHandler, "/api/subscription/groups/remove", map[string]any{"groupId": 1})
	if code != 200 || res["removed"] != true {
		t.Fatalf("remove: %d %v", code, res)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_other_m": 1, "price_c2_m": 1, "price_c3_m": 1, "price_bundle_m": 2})
	expectMembers(t, e.user, 200, 2, 3)
}

func TestBundleE2EAddMonthlyMemberWithAnnualPricePicked(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionGroupAddHandler, "/api/subscription/groups/add", map[string]any{"groupId": 4, "priceId": "price_c4_y"})
	if code != 200 {
		t.Fatalf("add: %d %v", code, res)
	}
	if got := e.fake.priceSummary("sub_1"); got["price_c4_m"] != 1 || got["price_c4_y"] != 0 {
		t.Fatalf("member should be billed on the subscription's monthly price: %v", got)
	}
}

func TestBundleE2ECeilingSwapAndBack(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true})
	if code != 200 || res["updated"] != true {
		t.Fatalf("ceiling: %d %v", code, res)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_other_m": 1, "price_all_m": 1})
	expectMembers(t, e.user, 200, 100)

	code, res = e.post(t, e.api.SubscriptionGroupAddHandler, "/api/subscription/groups/add", map[string]any{"groupId": 5, "priceId": "price_c5_m"})
	if code != 400 || !strings.Contains(fmt.Sprint(res["error"]), "All Access") {
		t.Fatalf("adding a county while holding All Access should be refused: %d %v", code, res)
	}

	code, res = e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{4, 5}})
	if code != 200 {
		t.Fatalf("back to counties: %d %v", code, res)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_other_m": 1, "price_c4_m": 1, "price_c5_m": 1, "price_bundle_m": 2})
	expectMembers(t, e.user, 200, 4, 5)
}

func TestBundleE2ECapAndNonMember(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{1, 2, 3, 4, 5, 6, 7}})
	if code != 400 || !strings.Contains(fmt.Sprint(res["error"]), "up to 6") {
		t.Fatalf("cap: %d %v", code, res)
	}
	code, _ = e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{200}})
	if code != 400 {
		t.Fatalf("non-member should be refused, got %d", code)
	}
	if e.fake.updates != 0 {
		t.Fatal("refused changes must not touch Stripe")
	}
}

func TestBundleE2EClearKeepsOtherTiers(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{}})
	if code != 200 || res["canceled"] == true {
		t.Fatalf("clear: %d %v", code, res)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_other_m": 1})
	expectMembers(t, e.user, 200)
}

func TestBundleE2ERemovingLastCountyCancelsAtPeriodEnd(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.addSub("sub_2", [2]any{"price_c1_m", 1}, [2]any{"price_bundle_m", 1})
	u := &User{Id: 2, Email: "solo@example.com", Verified: true, Pin: "5678", UserGroupId: 1,
		StripeCustomerId: "cus_2", StripeSubscriptionId: "sub_2", SubscriptionStatus: "active"}
	u.SetGroupIds([]uint64{1})
	e.api.Controller.Users.Add(u)
	raw, _ := json.Marshal(map[string]any{"bundleId": "counties", "groupIds": []int{}})
	req := httptest.NewRequest(http.MethodPost, "/api/subscription/bundle", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer 5678")
	rec := httptest.NewRecorder()
	e.api.SubscriptionBundleSetHandler(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"canceled":true`) {
		t.Fatalf("expected cancel: %d %s", rec.Code, rec.Body.String())
	}
	s := e.fake.subs["sub_2"]
	if s.status != "active" || !s.cancelAtPeriodEnd {
		t.Fatalf("paid subscription should be scheduled to cancel at period end: status=%s cancelAtPeriodEnd=%v", s.status, s.cancelAtPeriodEnd)
	}
	if u.StripeSubscriptionId != "sub_2" || !u.IsMemberOf(1) {
		t.Fatalf("user should keep the subscription and tier until period end: sub=%q groups=%v", u.StripeSubscriptionId, u.GroupIds())
	}

	// Picking a county again before the period ends resumes the subscription.
	raw, _ = json.Marshal(map[string]any{"bundleId": "counties", "groupIds": []int{2}})
	req = httptest.NewRequest(http.MethodPost, "/api/subscription/bundle", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer 5678")
	rec = httptest.NewRecorder()
	e.api.SubscriptionBundleSetHandler(rec, req)
	if rec.Code != 200 || e.fake.subs["sub_2"].cancelAtPeriodEnd {
		t.Fatalf("plan change should clear the scheduled cancellation: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBundleE2ERemovingLastCountyDuringTrialCancelsNow(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.addSub("sub_2", [2]any{"price_c1_m", 1}, [2]any{"price_bundle_m", 1})
	e.fake.subs["sub_2"].status = "trialing"
	u := &User{Id: 2, Email: "solo@example.com", Verified: true, Pin: "5678", UserGroupId: 1,
		StripeCustomerId: "cus_2", StripeSubscriptionId: "sub_2", SubscriptionStatus: "trialing"}
	u.SetGroupIds([]uint64{1})
	e.api.Controller.Users.Add(u)
	raw, _ := json.Marshal(map[string]any{"bundleId": "counties", "groupIds": []int{}})
	req := httptest.NewRequest(http.MethodPost, "/api/subscription/bundle", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer 5678")
	rec := httptest.NewRecorder()
	e.api.SubscriptionBundleSetHandler(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"canceled":true`) {
		t.Fatalf("expected cancel: %d %s", rec.Code, rec.Body.String())
	}
	if e.fake.subs["sub_2"].status != "canceled" || u.SubscriptionStatus != "canceled" || u.StripeSubscriptionId != "" {
		t.Fatalf("trial should cancel immediately: stripe=%s user=%s", e.fake.subs["sub_2"].status, u.SubscriptionStatus)
	}
}

func TestBundleE2ECheckoutAddsBundleLine(t *testing.T) {
	e := setupBundleE2E(t)
	u := &User{Id: 3, Email: "new@example.com", Verified: true, Pin: "9999", UserGroupId: 1, StripeCustomerId: "cus_3"}
	u.SetGroupIds([]uint64{1})
	e.api.Controller.Users.Add(u)
	code, res := e.post(t, e.api.CreateCheckoutSessionHandler, "/api/stripe/create-checkout-session", map[string]any{
		"email": "new@example.com", "successUrl": "https://x/ok", "cancelUrl": "https://x/cancel",
		"items": []map[string]any{{"groupId": 1, "priceId": "price_c1_y"}, {"groupId": 2, "priceId": "price_c2_m"}},
	})
	if code != 200 || res["checkoutUrl"] != "https://checkout.test/cs_test_1" {
		t.Fatalf("checkout: %d %v", code, res)
	}
	f := e.fake.lastCheckout
	lines := map[string]string{}
	for i := 0; f.Get(fmt.Sprintf("line_items[%d][price]", i)) != ""; i++ {
		lines[f.Get(fmt.Sprintf("line_items[%d][price]", i))] = f.Get(fmt.Sprintf("line_items[%d][quantity]", i))
		if f.Get(fmt.Sprintf("line_items[%d][price]", i)) == "price_bundle_y" && f.Get(fmt.Sprintf("line_items[%d][tax_rates][0]", i)) != "txr_ohio" {
			t.Fatal("bundle line is missing its fixed tax rate")
		}
	}
	if len(lines) != 3 || lines["price_c1_y"] != "1" || lines["price_c2_y"] != "1" || lines["price_bundle_y"] != "2" {
		t.Fatalf("checkout lines %v", lines)
	}
	if f.Get("subscription_data[trial_period_days]") != "7" {
		t.Fatalf("bundle trial not applied: %q", f.Get("subscription_data[trial_period_days]"))
	}
}

func TestBundleE2ECheckoutRefusals(t *testing.T) {
	e := setupBundleE2E(t)
	u := &User{Id: 3, Email: "new@example.com", Verified: true, Pin: "9999", UserGroupId: 1, StripeCustomerId: "cus_3"}
	u.SetGroupIds([]uint64{1})
	e.api.Controller.Users.Add(u)
	body := func(items ...map[string]any) map[string]any {
		return map[string]any{"email": "new@example.com", "successUrl": "https://x/ok", "cancelUrl": "https://x/c", "items": items}
	}
	if code, res := e.post(t, e.api.CreateCheckoutSessionHandler, "/x", body(
		map[string]any{"groupId": 1, "priceId": "price_c1_m"}, map[string]any{"groupId": 100, "priceId": "price_all_m"})); code != 400 {
		t.Fatalf("ceiling + member should be refused: %d %v", code, res)
	}
	if code, res := e.post(t, e.api.CreateCheckoutSessionHandler, "/x", body(
		map[string]any{"groupId": 1, "priceId": "price_c1_legacy"})); code != 400 {
		t.Fatalf("hidden legacy price should not be sold: %d %v", code, res)
	}
}

func TestBundleE2ELegacyPriceKeepsAccessAndMismatchIsLogged(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.addSub("sub_legacy", [2]any{"price_c1_legacy", 1}, [2]any{"price_c2_m", 1}, [2]any{"price_bundle_m", 3})
	u := &User{Id: 4, Email: "old@example.com", UserGroupId: 1, StripeSubscriptionId: "sub_legacy", SubscriptionStatus: "active"}
	u.SetGroupIds([]uint64{1})
	e.api.Controller.Users.Add(u)
	sub := e.api.activeSubscription(u)
	if sub == nil {
		t.Fatal("could not load subscription")
	}
	e.api.reconcilePaidMembershipsFromSubscription(u, sub)
	expectMembers(t, u, 1, 2)
	bundleIssueLog.Lock()
	entry, ok := bundleIssueLog.m[u.Id]
	bundleIssueLog.Unlock()
	if !ok || len(entry.Issues) == 0 {
		t.Fatal("bundle quantity mismatch was not recorded")
	}
}

func TestBundleE2EAccountInfo(t *testing.T) {
	e := setupBundleE2E(t)
	info := e.api.bundleAccountInfo(e.user, subLinesFrom(e.api.activeSubscription(e.user)))
	if len(info) != 1 {
		t.Fatalf("bundles %v", info)
	}
	b := info[0]
	prices := b["prices"].([]*stripePriceInfo)
	if len(prices) != 2 || prices[0].TotalCents(7) != 700 {
		t.Fatalf("prices %+v", prices)
	}
	if fmt.Sprint(b["selectedGroupIds"]) != "[1 2]" || fmt.Sprint(b["paidGroupIds"]) != "[1 2]" || b["interval"] != "month" {
		t.Fatalf("selection %v %v %v", b["selectedGroupIds"], b["paidGroupIds"], b["interval"])
	}
	ceiling := b["ceiling"].(map[string]interface{})
	if len(ceiling["prices"].([]*stripePriceInfo)) != 2 {
		t.Fatal("ceiling prices missing")
	}
}

func TestBundleE2ETierErrorsAreJSON(t *testing.T) {
	e := setupBundleE2E(t)
	raw, _ := json.Marshal(map[string]any{"groupId": 3, "priceId": "price_nope"})
	req := httptest.NewRequest(http.MethodPost, "/api/subscription/groups/add", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer 1234")
	rec := httptest.NewRecorder()
	e.api.SubscriptionGroupAddHandler(rec, req)
	var body map[string]string
	if rec.Code != 400 || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body["error"] == "" {
		t.Fatalf("mobile clients need a JSON error body: %d %q", rec.Code, rec.Body.String())
	}
}

func TestBundleE2ETierOptionLabels(t *testing.T) {
	e := setupBundleE2E(t)
	env := e.api.newBundleEnv()
	label := func(gid uint64, lines []subLine, i int) string {
		g := e.api.Controller.UserGroups.Get(gid)
		return e.api.bundleTierOptions(env, gid, lines, g.GetVisiblePricingOptions())[i].Amount
	}
	lines := subLinesFrom(e.api.activeSubscription(e.user))
	cases := []struct {
		got, want string
	}{
		{label(3, nil, 0), "$5.00/month with County Bundle"},
		{label(3, nil, 1), "$5.00/year with County Bundle"},
		{label(3, lines, 0), "Included in County Bundle"},
		{label(1, lines, 0), "Included in County Bundle"},
		{label(100, lines, 0), "$20/mo"},
		{label(200, lines, 0), "$4/mo"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Fatalf("label %q, want %q", c.got, c.want)
		}
	}

	if code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{1, 2, 3, 4, 5}}); code != 200 {
		t.Fatalf("set five: %d %v", code, res)
	}
	lines = subLinesFrom(e.api.activeSubscription(e.user))
	if got := label(6, lines, 0); got != "+$1.00/month with County Bundle" {
		t.Fatalf("sixth county label %q", got)
	}
}

func TestBundleE2EAdminValidation(t *testing.T) {
	e := setupBundleE2E(t)
	bad := []SubscriptionBundle{{Name: "X", MonthlyPriceId: "price_other_m", MemberGroupIds: []uint64{1}}}
	if msg, _ := e.api.validateBundles(bad, false); !strings.Contains(msg, "must not belong to a group") {
		t.Fatalf("group price as bundle price: %q", msg)
	}
	two := []SubscriptionBundle{
		{Name: "A", MonthlyPriceId: "price_bundle_m", MemberGroupIds: []uint64{1, 2}},
		{Name: "B", MonthlyPriceId: "price_bundle_y", MemberGroupIds: []uint64{2}},
	}
	if msg, _ := e.api.validateBundles(two, false); !strings.Contains(msg, "one bundle") {
		t.Fatalf("shared member: %q", msg)
	}
	good := []SubscriptionBundle{{Name: "Good", MonthlyPriceId: "price_bundle_m", MemberGroupIds: []uint64{1, 1, 2}, CeilingGroupId: 100}}
	msg, warnings := e.api.validateBundles(good, true)
	if msg != "" || good[0].Id == "" || len(good[0].MemberGroupIds) != 2 || good[0].TaxMode != "none" {
		t.Fatalf("good bundle: %q %+v", msg, good[0])
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings %v", warnings)
	}
}

func TestBundleE2ERemoveTierLeftOnEndedSubscription(t *testing.T) {
	e := setupBundleE2E(t)
	// Subscription already over; the tiers were granted by hand afterwards.
	e.fake.addSub("sub_3", [2]any{"price_bundle_m", 1})
	e.fake.subs["sub_3"].status = "canceled"
	u := &User{Id: 3, Email: "ended@example.com", Verified: true, Pin: "9999", UserGroupId: 1,
		StripeCustomerId: "cus_3", StripeSubscriptionId: "sub_3", SubscriptionStatus: "canceled"}
	u.SetGroupIds([]uint64{1, 2})
	e.api.Controller.Users.Add(u)
	raw, _ := json.Marshal(map[string]any{"groupId": 2})
	req := httptest.NewRequest(http.MethodPost, "/api/subscription/groups/remove?pin=9999", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer 9999")
	rec := httptest.NewRecorder()
	e.api.SubscriptionGroupRemoveHandler(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"removed":true`) {
		t.Fatalf("tier on an ended subscription should be removable: %d %s", rec.Code, rec.Body.String())
	}
	expectMembers(t, u, 1)
}

func TestBundleE2EClearingAllAccessDropsCeiling(t *testing.T) {
	e := setupBundleE2E(t)
	if code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true}); code != 200 {
		t.Fatalf("ceiling: %d %v", code, res)
	}
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{}})
	if code != 200 || res["updated"] != true {
		t.Fatalf("clear: %d %v", code, res)
	}
	// Other tier stays; All Access is gone.
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_other_m": 1})
	expectMembers(t, e.user, 200)
}

func TestBundleE2ECheckoutPromotionCodesAndLineOrder(t *testing.T) {
	checkout := func(allow bool) url.Values {
		e := setupBundleE2E(t)
		e.api.Controller.Options.StripeAllowPromotionCodes = allow
		u := &User{Id: 3, Email: "new@example.com", Verified: true, Pin: "9999", UserGroupId: 1, StripeCustomerId: "cus_3"}
		u.SetGroupIds([]uint64{1})
		e.api.Controller.Users.Add(u)
		code, res := e.post(t, e.api.CreateCheckoutSessionHandler, "/api/stripe/create-checkout-session", map[string]any{
			"email": "new@example.com", "successUrl": "https://x/ok", "cancelUrl": "https://x/cancel",
			"items": []map[string]any{{"groupId": 1, "priceId": "price_c1_m"}, {"groupId": 2, "priceId": "price_c2_m"}},
		})
		if code != 200 {
			t.Fatalf("checkout: %d %v", code, res)
		}
		return e.fake.lastCheckout
	}
	off := checkout(false)
	if off.Get("allow_promotion_codes") != "" {
		t.Fatalf("promotion codes must stay off by default, got %q", off.Get("allow_promotion_codes"))
	}
	if off.Get("line_items[0][price]") != "price_bundle_m" {
		t.Fatalf("bundle line should lead the checkout, first line is %q", off.Get("line_items[0][price]"))
	}
	if on := checkout(true); on.Get("allow_promotion_codes") != "true" {
		t.Fatalf("promotion codes option not applied, got %q", on.Get("allow_promotion_codes"))
	}
}

func TestBundleE2ECheckoutReferralField(t *testing.T) {
	checkout := func(collect bool) url.Values {
		e := setupBundleE2E(t)
		e.api.Controller.Options.StripeCollectReferral = collect
		u := &User{Id: 3, Email: "new@example.com", Verified: true, Pin: "9999", UserGroupId: 1, StripeCustomerId: "cus_3"}
		u.SetGroupIds([]uint64{1})
		e.api.Controller.Users.Add(u)
		code, res := e.post(t, e.api.CreateCheckoutSessionHandler, "/api/stripe/create-checkout-session", map[string]any{
			"email": "new@example.com", "successUrl": "https://x/ok", "cancelUrl": "https://x/cancel",
			"items": []map[string]any{{"groupId": 1, "priceId": "price_c1_m"}},
		})
		if code != 200 {
			t.Fatalf("checkout: %d %v", code, res)
		}
		return e.fake.lastCheckout
	}
	if off := checkout(false); off.Get("custom_fields[0][key]") != "" {
		t.Fatalf("referral field must stay off by default, got %q", off.Get("custom_fields[0][key]"))
	}
	on := checkout(true)
	if on.Get("custom_fields[0][key]") != "referred_by" || on.Get("custom_fields[0][optional]") != "true" || on.Get("custom_fields[0][type]") != "text" {
		t.Fatalf("referral field not applied: %v", on)
	}
}

func TestBundleE2EChangesBillImmediatelyAndAllOrNothing(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{2, 3}})
	if code != 200 {
		t.Fatalf("add county: %d %v", code, res)
	}
	if got := e.fake.lastUpdate.Get("proration_behavior"); got != "always_invoice" {
		t.Fatalf("paid change should bill now, proration_behavior=%q", got)
	}
	if got := e.fake.lastUpdate.Get("payment_behavior"); got != "error_if_incomplete" {
		t.Fatalf("paid change must be all-or-nothing, payment_behavior=%q", got)
	}
}

func TestBundleE2ETrialChangesStayDeferred(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.subs["sub_1"].status = "trialing"
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{2, 3}})
	if code != 200 {
		t.Fatalf("add county: %d %v", code, res)
	}
	if got := e.fake.lastUpdate.Get("proration_behavior"); got != "create_prorations" {
		t.Fatalf("trial change should not invoice, proration_behavior=%q", got)
	}
	if got := e.fake.lastUpdate.Get("payment_behavior"); got != "" {
		t.Fatalf("trial change needs no payment behavior, got %q", got)
	}
}

func TestBundleE2EDeclinedUpgradeChangesNothing(t *testing.T) {
	e := setupBundleE2E(t)
	before := e.fake.priceSummary("sub_1")
	groupsBefore := e.user.GroupIds()
	e.fake.declineCharges = true
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true})
	if code != http.StatusPaymentRequired {
		t.Fatalf("declined upgrade should return 402, got %d %v", code, res)
	}
	if msg, _ := res["error"].(string); !strings.Contains(msg, "nothing was changed") {
		t.Fatalf("listener should be told nothing changed, got %q", msg)
	}
	if after := e.fake.priceSummary("sub_1"); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("subscription changed after a declined charge: %v -> %v", before, after)
	}
	if fmt.Sprint(e.user.GroupIds()) != fmt.Sprint(groupsBefore) {
		t.Fatalf("memberships changed after a declined charge: %v -> %v", groupsBefore, e.user.GroupIds())
	}
}

func TestFailedPlanChangeInvoiceKeepsStanding(t *testing.T) {
	e := setupBundleE2E(t)
	e.user.StripeCustomerId = "cus_1"
	e.user.SubscriptionStatus = "active"
	e.user.PinExpiresAt = 4102444800
	raw := []byte(`{"id":"in_change","object":"invoice","customer":"cus_1","subscription":"sub_1","billing_reason":"subscription_update","status":"open","amount_due":1355}`)
	e.api.handleInvoicePaymentFailed(raw)
	if e.user.SubscriptionStatus != "active" || e.user.PinExpiresAt != 4102444800 {
		t.Fatalf("a failed upgrade charge must not touch standing, got status=%q pinExpiresAt=%d", e.user.SubscriptionStatus, e.user.PinExpiresAt)
	}
}

func TestOneTimeCheckoutForAnotherProductKeepsStanding(t *testing.T) {
	e := setupBundleE2E(t)
	e.user.StripeCustomerId = "cus_1"
	e.user.SubscriptionStatus = "active"
	e.user.PinExpiresAt = 4102444800
	raw := []byte(fmt.Sprintf(`{"id":"cs_t911","object":"checkout.session","mode":"payment","payment_status":"paid","status":"complete",
		"customer_email":%q,"customer_details":{"email":%q},"metadata":{"kind":"t911_sms_credits"}}`, e.user.Email, e.user.Email))
	e.api.handleCheckoutSessionCompleted(stripe.Event{Type: "checkout.session.completed", Data: &stripe.EventData{Raw: raw}})
	if e.user.SubscriptionStatus != "active" || e.user.PinExpiresAt != 4102444800 {
		t.Fatalf("another product's payment changed the scanner account: status=%q pinExpiresAt=%d", e.user.SubscriptionStatus, e.user.PinExpiresAt)
	}
}

func TestBundleE2EPreviewChangesNothing(t *testing.T) {
	e := setupBundleE2E(t)
	before, updates := e.fake.priceSummary("sub_1"), e.fake.updates
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true, "preview": true})
	if code != 200 {
		t.Fatalf("preview: %d %v", code, res)
	}
	p, _ := res["preview"].(map[string]any)
	if p == nil || p["dueNow"] != float64(1060) || p["renewal"] != float64(2300) {
		t.Fatalf("preview should bill this change's prorations (+tax) now and leave earlier pending items for renewal, got %v", res)
	}
	if e.fake.updates != updates || fmt.Sprint(e.fake.priceSummary("sub_1")) != fmt.Sprint(before) {
		t.Fatal("a preview must not change the subscription")
	}
}

func TestBundleE2EReplaceRegularTierInSameUpdate(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true, "replaceGroupIds": []int{200}})
	if code != 200 {
		t.Fatalf("switch with replace: %d %v", code, res)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_all_m": 1})
	expectMembers(t, e.user, 100)
	if e.fake.updates != 1 {
		t.Fatalf("switching and replacing should be one update, got %d", e.fake.updates)
	}
}

func TestBundleE2EReplaceRefusesBundleTiers(t *testing.T) {
	e := setupBundleE2E(t)
	code, _ := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "groupIds": []int{1, 2, 3}, "replaceGroupIds": []int{1}})
	if code != http.StatusBadRequest {
		t.Fatalf("a bundle member is changed through the bundle, not replaced; got %d", code)
	}
}

func TestPreviewUsesInvoiceTaxWhenLinesDontItemizeIt(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.upcomingOverride = map[string]any{"object": "invoice", "currency": "usd", "tax": 90, "lines": map[string]any{"object": "list", "has_more": false, "data": []any{
		map[string]any{"object": "line_item", "type": "subscription", "amount": 1499, "proration": false, "description": "Next period"},
		map[string]any{"object": "line_item", "type": "subscription", "amount": 500, "proration": false, "description": "Discounted", "discount_amounts": []any{map[string]any{"amount": 500}}},
	}}}
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true, "preview": true})
	if code != 200 {
		t.Fatalf("preview: %d %v", code, res)
	}
	p, _ := res["preview"].(map[string]any)
	if p == nil || p["renewal"] != float64(1589) || p["dueNow"] != float64(0) {
		t.Fatalf("renewal should be net of discounts plus the invoice's tax, got %v", res)
	}
}
func TestBundleE2EAutomaticTaxBundleMovesSubscriptionToStripeTax(t *testing.T) {
	e := setupBundleE2E(t)
	e.api.Controller.Options.SubscriptionBundles[0].TaxMode = "automatic"
	e.api.Controller.Options.SubscriptionBundles[0].StripeTaxRateId = ""
	// The regular tier carries a fixed rate from an older checkout.
	for _, it := range e.fake.subs["sub_1"].items {
		if it.price == "price_other_m" {
			it.taxRates = []string{"txr_old"}
		}
	}
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true})
	if code != 200 {
		t.Fatalf("switch: %d %v", code, res)
	}
	f := e.fake.lastUpdate
	if f.Get("automatic_tax[enabled]") != "true" {
		t.Fatalf("adding an automatic-tax bundle should turn on Stripe Tax, form=%v", f)
	}
	if _, ok := f["default_tax_rates"]; !ok {
		t.Fatalf("default tax rates should be cleared, form=%v", f)
	}
	cleared := false
	for i := 0; f.Get(fmt.Sprintf("items[%d][id]", i)) != "" || f.Get(fmt.Sprintf("items[%d][price]", i)) != ""; i++ {
		if _, ok := f[fmt.Sprintf("items[%d][tax_rates]", i)]; ok && f.Get(fmt.Sprintf("items[%d][id]", i)) != "" {
			cleared = true
		}
	}
	if !cleared {
		t.Fatalf("fixed tax rates on remaining items should be cleared, form=%v", f)
	}
}

func TestBundleE2EAutomaticTaxFallsBackWithoutCustomerAddress(t *testing.T) {
	e := setupBundleE2E(t)
	e.api.Controller.Options.SubscriptionBundles[0].TaxMode = "automatic"
	e.api.Controller.Options.SubscriptionBundles[0].StripeTaxRateId = ""
	e.fake.noTaxLocation = true
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true})
	if code != 200 {
		t.Fatalf("a customer without an address should still be able to change plans: %d %v", code, res)
	}
	if e.fake.lastUpdate.Get("automatic_tax[enabled]") != "" {
		t.Fatalf("the retry should keep the existing tax settings, form=%v", e.fake.lastUpdate)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_other_m": 1, "price_all_m": 1})
}

func TestBundleE2EPreviewOffersRestartingTheCycle(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true, "preview": true})
	if code != 200 {
		t.Fatalf("preview: %d %v", code, res)
	}
	keep, _ := res["preview"].(map[string]any)
	restart, _ := res["restartPreview"].(map[string]any)
	if keep == nil || restart == nil {
		t.Fatalf("both options should be previewed, got %v", res)
	}
	if e.fake.lastPreview.Get("subscription_billing_cycle_anchor") != "now" {
		t.Fatalf("the restart preview should ask Stripe to restart the cycle, form=%v", e.fake.lastPreview)
	}
	// Restarting bills everything now (prorations, earlier pending items and
	// the new full period) and renews at the full period amount.
	if restart["dueNow"] != float64(3360) || restart["renewal"] != float64(2000) || restart["restartsCycle"] != true {
		t.Fatalf("restart preview wrong: %v", restart)
	}
	if keep["dueNow"] != float64(1060) || keep["restartsCycle"] == true {
		t.Fatalf("keep-date preview wrong: %v", keep)
	}
}

func TestBundleE2ERestartCycleOnlyOutsideTrials(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.subs["sub_1"].status = "trialing"
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true, "preview": true})
	if code != 200 {
		t.Fatalf("preview: %d %v", code, res)
	}
	if _, ok := res["restartPreview"]; ok {
		t.Fatal("a trial has no billing date to restart")
	}
	code, _ = e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true, "restartCycle": true})
	if code != http.StatusBadRequest {
		t.Fatalf("restarting during a trial should be refused, got %d", code)
	}
}

func TestBundleE2ERestartCycleRestartsBilling(t *testing.T) {
	e := setupBundleE2E(t)
	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{"bundleId": "counties", "ceiling": true, "restartCycle": true, "prorationDate": time.Now().Unix()})
	if code != 200 {
		t.Fatalf("restart: %d %v", code, res)
	}
	f := e.fake.lastUpdate
	if f.Get("billing_cycle_anchor") != "now" || f.Get("proration_behavior") != "always_invoice" {
		t.Fatalf("restart should reset the anchor and bill now, form=%v", f)
	}
	if f.Get("proration_date") != "" {
		t.Fatalf("a restart prorates as of now, not a reviewed date, form=%v", f)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_other_m": 1, "price_all_m": 1})
}

func TestRegularTierAddCanRestartTheCycle(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.addPrice("price_rail_m", "month", 300, nil)
	raw, _ := json.Marshal([]PricingOption{{PriceId: "price_rail_m", Label: "Monthly", Amount: "$3/mo"}})
	g := &UserGroup{Id: 300, Name: "Rail", BillingEnabled: true, BillingMode: "all_users", IsPublicRegistration: true, PricingOptions: string(raw)}
	g.loadPricingOptions()
	e.api.Controller.UserGroups.groups[300] = g
	code, res := e.post(t, e.api.SubscriptionGroupAddHandler, "/api/subscription/groups/add", map[string]any{"groupId": 300, "priceId": "price_rail_m", "restartCycle": true})
	if code != 200 {
		t.Fatalf("add with restart: %d %v", code, res)
	}
	if e.fake.lastUpdate.Get("billing_cycle_anchor") != "now" {
		t.Fatalf("adding with a restart should reset the anchor, form=%v", e.fake.lastUpdate)
	}
	if _, ok := e.fake.priceSummary("sub_1")["price_rail_m"]; !ok {
		t.Fatal("the tier should be on the subscription")
	}
}

// Signup: bundle tiers can be chosen at registration even when the groups are
// not public themselves, and the picks must be ones checkout would accept.
func TestBundleSignupSelectableAndPicks(t *testing.T) {
	e := setupBundleE2E(t)
	env := e.api.newBundleEnv()
	ugs := e.api.Controller.UserGroups
	for _, id := range []uint64{1, 100} {
		g := ugs.Get(id)
		g.IsPublicRegistration = false
		if !env.signupSelectable(g) {
			t.Fatalf("bundle tier %d should be selectable at signup", id)
		}
	}
	if env.signupSelectable(ugs.Get(200)) {
		t.Fatal("a tier outside every bundle must not be selectable through a bundle")
	}
	ugs.Get(2).BillingMode = "group_admin"
	if env.signupSelectable(ugs.Get(2)) {
		t.Fatal("admin-billed tiers can't be sold at signup")
	}
	if err := env.signupBundleError([]uint64{1, 2, 3}); err != nil {
		t.Fatalf("three counties: %v", err)
	}
	if err := env.signupBundleError([]uint64{100, 200}); err != nil {
		t.Fatalf("All Access plus another tier: %v", err)
	}
	if env.signupBundleError([]uint64{1, 100}) == nil {
		t.Fatal("All Access plus a county must be refused")
	}
	if env.signupBundleError([]uint64{1, 2, 3, 4, 5, 6, 7}) == nil {
		t.Fatal("more counties than the cap must be refused")
	}
}

func TestBundleSignupInfoListsBundlesWithMemberPrices(t *testing.T) {
	e := setupBundleE2E(t)
	opts := e.api.Controller.Options
	opts.StripePaywallEnabled = true
	opts.StripePublishableKey = "pk_test_fake"
	e.api.Controller.Systems = NewSystems()
	req := httptest.NewRequest(http.MethodGet, "/api/public-registration-info", nil)
	rec := httptest.NewRecorder()
	e.api.PublicRegistrationInfoHandler(rec, req)
	if rec.Code != 200 {
		t.Fatalf("info: %d %s", rec.Code, rec.Body.String())
	}
	var info struct {
		Bundles []struct {
			Id      string `json:"id"`
			Members []struct {
				GroupId        uint64 `json:"groupId"`
				MonthlyPriceId string `json:"monthlyPriceId"`
				AnnualPriceId  string `json:"annualPriceId"`
			} `json:"members"`
			Ceiling struct {
				GroupId uint64 `json:"groupId"`
			} `json:"ceiling"`
		} `json:"bundles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Bundles) != 1 || info.Bundles[0].Id != "counties" || info.Bundles[0].Ceiling.GroupId != 100 {
		t.Fatalf("bundles %+v", info.Bundles)
	}
	m := info.Bundles[0].Members[0]
	if m.GroupId != 1 || m.MonthlyPriceId != "price_c1_m" || m.AnnualPriceId != "price_c1_y" {
		t.Fatalf("member prices %+v", m)
	}

	opts.StripePaywallEnabled = false
	rec = httptest.NewRecorder()
	e.api.PublicRegistrationInfoHandler(rec, req)
	if strings.Contains(rec.Body.String(), `"counties"`) {
		t.Fatal("bundles must not be offered when checkout is off")
	}
}

// Billing period switch: every item moves to its other-period price in one
// update that restarts the cycle; tiers without such a price block it.
func TestIntervalSwitchMovesEveryItem(t *testing.T) {
	e := setupBundleE2E(t)
	if _, err := e.api.newBundleEnv().planIntervalChange(subLinesFrom(e.api.activeSubscription(e.user)), "year"); err == nil || !strings.Contains(err.Error(), "Statewide") {
		t.Fatalf("a tier with no annual price should block the switch by name: %v", err)
	}
	info := e.api.intervalSwitchInfo(subLinesFrom(e.api.activeSubscription(e.user)), false)
	if info["available"] != false || info["to"] != "year" || info["reason"] == nil {
		t.Fatalf("switch info %v", info)
	}

	// Drop the monthly-only tier: counties + bundle can go annual.
	e.fake.addSub("sub_1", [2]any{"price_c1_m", 1}, [2]any{"price_c2_m", 1}, [2]any{"price_bundle_m", 2})
	e.user.SetGroupIds([]uint64{1, 2})
	if info := e.api.intervalSwitchInfo(subLinesFrom(e.api.activeSubscription(e.user)), false); info["available"] != true {
		t.Fatalf("switch should be available: %v", info)
	}
	if info := e.api.intervalSwitchInfo(subLinesFrom(e.api.activeSubscription(e.user)), true); info["available"] != false {
		t.Fatalf("no switching during a trial: %v", info)
	}
	code, res := e.post(t, e.api.SubscriptionIntervalHandler, "/api/subscription/interval", map[string]any{"interval": "year"})
	if code != 200 {
		t.Fatalf("switch: %d %v", code, res)
	}
	f := e.fake.lastUpdate
	if f.Get("billing_cycle_anchor") != "now" || f.Get("proration_behavior") != "always_invoice" {
		t.Fatalf("switch should restart the cycle and bill now, form=%v", f)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_c1_y": 1, "price_c2_y": 1, "price_bundle_y": 2})
	expectMembers(t, e.user, 1, 2)

	if code, _ := e.post(t, e.api.SubscriptionIntervalHandler, "/api/subscription/interval", map[string]any{"interval": "year"}); code != 400 {
		t.Fatal("switching to the period already billed should be refused")
	}
	if code, res := e.post(t, e.api.SubscriptionIntervalHandler, "/api/subscription/interval", map[string]any{"interval": "month", "preview": true}); code != 200 || res["preview"] == nil {
		t.Fatalf("preview back to monthly: %d %v", code, res)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_c1_y": 1, "price_c2_y": 1, "price_bundle_y": 2})
}

func TestIntervalSwitchAllAccess(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.addSub("sub_1", [2]any{"price_all_m", 1})
	e.user.SetGroupIds([]uint64{100})
	if code, res := e.post(t, e.api.SubscriptionIntervalHandler, "/x", map[string]any{"interval": "year"}); code != 200 {
		t.Fatalf("switch: %d %v", code, res)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), map[string]int64{"price_all_y": 1})
}

// A listener with no Stripe customer (e.g. signed up on a free tier) buying a
// bundle with automatic tax: checkout creates and links a customer first,
// because Stripe only accepts customer_update with a customer.
func TestCheckoutCreatesCustomerForListenerWithoutOne(t *testing.T) {
	e := setupBundleE2E(t)
	e.api.Controller.Options.SubscriptionBundles[0].TaxMode = "automatic"
	for _, id := range []uint64{1, 2} {
		e.api.Controller.UserGroups.Get(id).TaxMode = "automatic"
	}
	u := &User{Id: 4, Email: "free@example.com", FirstName: "Free", LastName: "Listener", Verified: true, Pin: "4444", UserGroupId: 300}
	u.SetGroupIds([]uint64{300})
	e.api.Controller.Users.Add(u)
	checkout := func() (int, map[string]any) {
		return e.post(t, e.api.CreateCheckoutSessionHandler, "/api/stripe/create-checkout-session", map[string]any{
			"email": "free@example.com", "successUrl": "https://x/ok", "cancelUrl": "https://x/cancel",
			"items": []map[string]any{{"groupId": 1, "priceId": "price_c1_m"}, {"groupId": 2, "priceId": "price_c2_m"}},
		})
	}
	code, res := checkout()
	if code != 200 || res["checkoutUrl"] == nil {
		t.Fatalf("checkout: %d %v", code, res)
	}
	f := e.fake.lastCheckout
	if f.Get("customer") != "cus_new1" || f.Get("customer_email") != "" || f.Get("customer_update[address]") != "auto" {
		t.Fatalf("checkout should use the new customer with customer_update: customer=%q email=%q update=%q", f.Get("customer"), f.Get("customer_email"), f.Get("customer_update[address]"))
	}
	if u.StripeCustomerId != "cus_new1" {
		t.Fatalf("new customer should be linked to the user, got %q", u.StripeCustomerId)
	}
	// A second checkout reuses the linked customer.
	if code, res := checkout(); code != 200 || res["checkoutUrl"] == nil || e.fake.customersCreated != 1 || e.fake.lastCheckout.Get("customer") != "cus_new1" {
		t.Fatalf("second checkout should reuse the customer: %d %v created=%d", code, res, e.fake.customersCreated)
	}

	// If Stripe can't create the customer, checkout still works by email and
	// collects the billing address instead of sending customer_update.
	u.StripeCustomerId = ""
	e.fake.failCustomers = true
	if code, res := checkout(); code != 200 || res["checkoutUrl"] == nil {
		t.Fatalf("fallback checkout: %d %v", code, res)
	}
	f = e.fake.lastCheckout
	if f.Get("customer") != "" || f.Get("customer_email") != "free@example.com" || f.Get("customer_update[address]") != "" || f.Get("billing_address_collection") != "required" {
		t.Fatalf("fallback form: customer=%q email=%q update=%q bac=%q", f.Get("customer"), f.Get("customer_email"), f.Get("customer_update[address]"), f.Get("billing_address_collection"))
	}
}

// A past-due subscription can't be changed in place, and the listener must not
// be sent to a checkout for a second subscription either: every plan-change
// path tells them to settle the unpaid invoice instead.
func TestPastDueSubscriptionIsNotSentToCheckout(t *testing.T) {
	e := setupBundleE2E(t)
	e.fake.subs["sub_1"].status = "past_due"
	before := e.fake.priceSummary("sub_1")

	code, res := e.post(t, e.api.SubscriptionBundleSetHandler, "/api/subscription/bundle", map[string]any{
		"bundleId": "counties", "groupIds": []int{1, 2, 3}, "interval": "month",
	})
	if code != http.StatusConflict || res["error"] != paymentProblemMessage || res["needsCheckout"] != nil {
		t.Fatalf("bundle change on a past-due subscription: %d %v", code, res)
	}

	code, res = e.post(t, e.api.SubscriptionGroupAddHandler, "/api/subscription/groups/add", map[string]any{"groupId": 3, "priceId": "price_c3_m"})
	if code != http.StatusConflict || res["error"] != paymentProblemMessage || res["needsCheckout"] != nil {
		t.Fatalf("tier add on a past-due subscription: %d %v", code, res)
	}

	code, res = e.post(t, e.api.CreateCheckoutSessionHandler, "/api/stripe/create-checkout-session", map[string]any{
		"email": "listener@example.com", "successUrl": "https://x/ok", "cancelUrl": "https://x/cancel",
		"items": []map[string]any{{"groupId": 3, "priceId": "price_c3_m"}},
	})
	if res["error"] != paymentProblemMessage || res["checkoutUrl"] != nil {
		t.Fatalf("checkout with a linked past-due subscription: %d %v", code, res)
	}
	if e.fake.lastCheckout != nil {
		t.Fatal("a checkout session was created for a listener whose subscription is past due")
	}
	if e.fake.updates != 0 {
		t.Fatalf("subscription was changed %d time(s)", e.fake.updates)
	}
	expectPrices(t, e.fake.priceSummary("sub_1"), before)
}
