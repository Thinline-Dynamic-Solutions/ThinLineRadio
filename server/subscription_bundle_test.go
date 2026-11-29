package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stripe/stripe-go/v76"
)

// Example from the request: $5/mo covers 5 counties, +$1 each after, max 15,
// or All Access for $20/mo.
func testBundleEnv() (bundleEnv, *SubscriptionBundle) {
	b := SubscriptionBundle{
		Id: "counties", Name: "County Bundle",
		MonthlyPriceId: "price_bundle_m", AnnualPriceId: "price_bundle_y",
		MemberGroupIds: []uint64{1, 2, 3, 4, 5, 6, 7},
		CeilingGroupId: 100, MaxMembers: 6,
	}
	intervals := map[string]string{
		"price_bundle_m": "month", "price_bundle_y": "year",
		"price_all_m": "month", "price_all_y": "year",
		"price_other_m": "month",
	}
	groupOf := map[string]uint64{"price_all_m": 100, "price_all_y": 100, "price_other_m": 200}
	for gid := uint64(1); gid <= 7; gid++ {
		m, y := fmt.Sprintf("price_c%d_m", gid), fmt.Sprintf("price_c%d_y", gid)
		intervals[m], intervals[y] = "month", "year"
		groupOf[m], groupOf[y] = gid, gid
	}
	env := bundleEnv{
		bundles:      []SubscriptionBundle{b},
		groupOfPrice: func(p string) uint64 { return groupOf[p] },
		groupPrices: func(gid uint64) []PricingOption {
			switch gid {
			case 100:
				return []PricingOption{{PriceId: "price_all_m"}, {PriceId: "price_all_y"}}
			case 200:
				return []PricingOption{{PriceId: "price_other_m"}}
			}
			return []PricingOption{{PriceId: fmt.Sprintf("price_c%d_m", gid)}, {PriceId: fmt.Sprintf("price_c%d_y", gid)}}
		},
		groupName: func(gid uint64) string { return fmt.Sprintf("G%d", gid) },
		priceInterval: func(p string) (string, error) {
			if iv, ok := intervals[p]; ok {
				return iv, nil
			}
			return "", fmt.Errorf("unknown price %s", p)
		},
	}
	return env, &env.bundles[0]
}

func line(id, price string, qty int64) subLine {
	iv := "month"
	if strings.HasSuffix(price, "_y") {
		iv = "year"
	}
	return subLine{ID: id, PriceID: price, Quantity: qty, Interval: iv}
}

type itemView struct {
	id, price string
	qty       int64
	deleted   bool
}

func viewItems(items []*stripe.SubscriptionItemsParams) []itemView {
	out := []itemView{}
	for _, it := range items {
		v := itemView{}
		if it.ID != nil {
			v.id = *it.ID
		}
		if it.Price != nil {
			v.price = *it.Price
		}
		if it.Quantity != nil {
			v.qty = *it.Quantity
		}
		v.deleted = it.Deleted != nil && *it.Deleted
		out = append(out, v)
	}
	return out
}

func TestBundleTotalGraduated(t *testing.T) {
	p := &stripePriceInfo{Scheme: "tiered", TiersMode: "graduated", Tiers: []bundlePriceTier{
		{UpTo: 5, FlatAmount: 500},
		{UpTo: 0, UnitAmount: 100},
	}}
	cases := map[int64]int64{0: 0, 1: 500, 5: 500, 6: 600, 15: 1500}
	for qty, want := range cases {
		if got := p.TotalCents(qty); got != want {
			t.Errorf("qty %d: got %d want %d", qty, got, want)
		}
	}
}

func TestBundleTotalVolumeAndPerUnit(t *testing.T) {
	v := &stripePriceInfo{Scheme: "tiered", TiersMode: "volume", Tiers: []bundlePriceTier{
		{UpTo: 5, UnitAmount: 200},
		{UpTo: 0, UnitAmount: 150},
	}}
	if got := v.TotalCents(5); got != 1000 {
		t.Errorf("volume 5: got %d", got)
	}
	if got := v.TotalCents(6); got != 900 {
		t.Errorf("volume 6: got %d", got)
	}
	u := &stripePriceInfo{Scheme: "per_unit", UnitAmount: 300}
	if got := u.TotalCents(4); got != 1200 {
		t.Errorf("per unit: got %d", got)
	}
}

func TestPlanAddFirstMemberCreatesBundleLine(t *testing.T) {
	env, b := testBundleEnv()
	lines := []subLine{line("si_other", "price_other_m", 1)}
	ch, err := env.planBundleChange(b, lines, []uint64{3}, false, "txr_1")
	if err != nil {
		t.Fatal(err)
	}
	got := viewItems(ch.Items)
	if len(got) != 2 || got[0].price != "price_c3_m" || got[1].price != "price_bundle_m" || got[1].qty != 1 {
		t.Fatalf("unexpected items %+v", got)
	}
	if ch.Items[1].TaxRates == nil || *ch.Items[1].TaxRates[0] != "txr_1" {
		t.Fatal("fixed tax rate not set on new bundle line")
	}
	if ch.Remaining != 3 {
		t.Fatalf("remaining %d", ch.Remaining)
	}
}

func TestPlanAddMemberBumpsQuantityOnSameInterval(t *testing.T) {
	env, b := testBundleEnv()
	lines := []subLine{line("si1", "price_c1_y", 1), line("si2", "price_c2_y", 1), line("sib", "price_bundle_y", 2)}
	ch, err := env.planBundleChange(b, lines, []uint64{1, 2, 4}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	got := viewItems(ch.Items)
	if len(got) != 2 || got[0].price != "price_c4_y" || got[1].id != "sib" || got[1].qty != 3 {
		t.Fatalf("unexpected items %+v", got)
	}
}

func TestPlanRemoveLastMemberDropsBundleAndCancels(t *testing.T) {
	env, b := testBundleEnv()
	lines := []subLine{line("si1", "price_c1_m", 1), line("sib", "price_bundle_m", 1)}
	ch, err := env.planBundleChange(b, lines, nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Remaining != 0 {
		t.Fatalf("expected nothing left, remaining %d", ch.Remaining)
	}
	for _, it := range viewItems(ch.Items) {
		if !it.deleted {
			t.Fatalf("expected only deletions, got %+v", it)
		}
	}
}

func TestPlanEnforcesCap(t *testing.T) {
	env, b := testBundleEnv()
	lines := []subLine{line("sib", "price_bundle_m", 0), line("si_other", "price_other_m", 1)}
	_, err := env.planBundleChange(b, lines, []uint64{1, 2, 3, 4, 5, 6, 7}, false, "")
	if err == nil || !strings.Contains(err.Error(), "up to 6") || !strings.Contains(err.Error(), "G100") {
		t.Fatalf("expected cap error naming the ceiling, got %v", err)
	}
}

func TestPlanCeilingSwapsOutMembers(t *testing.T) {
	env, b := testBundleEnv()
	lines := []subLine{
		line("si1", "price_c1_m", 1), line("si2", "price_c2_m", 1),
		line("sib", "price_bundle_m", 2), line("si_other", "price_other_m", 1),
	}
	ch, err := env.planBundleChange(b, lines, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	got := viewItems(ch.Items)
	if got[0].price != "price_all_m" {
		t.Fatalf("ceiling not added first: %+v", got)
	}
	deleted := map[string]bool{}
	for _, it := range got[1:] {
		if it.deleted {
			deleted[it.id] = true
		}
	}
	if !deleted["si1"] || !deleted["si2"] || !deleted["sib"] || deleted["si_other"] {
		t.Fatalf("wrong deletions %+v", deleted)
	}
	if ch.Remaining != 2 {
		t.Fatalf("remaining %d", ch.Remaining)
	}
	if _, err := env.planBundleChange(b, []subLine{line("sia", "price_all_m", 1)}, nil, true, ""); err == nil {
		t.Fatal("expected error when ceiling already held")
	}
}

func TestPlanCountiesReplaceCeiling(t *testing.T) {
	env, b := testBundleEnv()
	lines := []subLine{line("sia", "price_all_y", 1)}
	ch, err := env.planBundleChange(b, lines, []uint64{2}, false, "")
	if err != nil {
		t.Fatal(err)
	}
	got := viewItems(ch.Items)
	if len(got) != 3 || got[0].id != "sia" || !got[0].deleted || got[1].price != "price_c2_y" || got[2].price != "price_bundle_y" {
		t.Fatalf("unexpected items %+v", got)
	}
}

func TestPlanRejectsNonMemberAndNoop(t *testing.T) {
	env, b := testBundleEnv()
	lines := []subLine{line("si1", "price_c1_m", 1), line("sib", "price_bundle_m", 1)}
	if _, err := env.planBundleChange(b, lines, []uint64{200}, false, ""); err == nil {
		t.Fatal("expected non-member error")
	}
	if _, err := env.planBundleChange(b, lines, []uint64{1}, false, ""); err == nil {
		t.Fatal("expected no-change error")
	}
}

func TestPlanBundleMissingForInterval(t *testing.T) {
	env, b := testBundleEnv()
	b.AnnualPriceId = ""
	lines := []subLine{line("si_y", "price_c1_y", 1)}
	if _, err := env.planBundleChange(b, lines, []uint64{1, 2}, false, ""); err == nil || !strings.Contains(err.Error(), "annual") {
		t.Fatalf("expected annual billing error, got %v", err)
	}
}

func TestCheckoutAddsBundleLineAndFixesIntervals(t *testing.T) {
	env, _ := testBundleEnv()
	picks := []checkoutPick{{GroupId: 1, PriceId: "price_c1_y"}, {GroupId: 2, PriceId: "price_c2_m"}, {GroupId: 3, PriceId: "price_c3_y"}}
	out, extra, err := env.planBundleCheckout(picks)
	if err != nil {
		t.Fatal(err)
	}
	if out[1].PriceId != "price_c2_y" {
		t.Fatalf("member not moved to annual price: %+v", out)
	}
	if picks[1].PriceId != "price_c2_m" {
		t.Fatal("input picks were mutated")
	}
	if len(extra) != 1 || extra[0].PriceId != "price_bundle_y" || extra[0].Quantity != 3 {
		t.Fatalf("unexpected bundle lines %+v", extra)
	}
}

func TestCheckoutRejectsCeilingWithMembersAndCap(t *testing.T) {
	env, _ := testBundleEnv()
	if _, _, err := env.planBundleCheckout([]checkoutPick{{1, "price_c1_m"}, {100, "price_all_m"}}); err == nil {
		t.Fatal("expected exclusivity error")
	}
	many := []checkoutPick{}
	for gid := uint64(1); gid <= 7; gid++ {
		many = append(many, checkoutPick{gid, fmt.Sprintf("price_c%d_m", gid)})
	}
	if _, _, err := env.planBundleCheckout(many); err == nil {
		t.Fatal("expected cap error")
	}
}

func TestCheckoutWithoutMembersIsUntouched(t *testing.T) {
	env, _ := testBundleEnv()
	picks := []checkoutPick{{100, "price_all_m"}, {200, "price_other_m"}}
	out, extra, err := env.planBundleCheckout(picks)
	if err != nil || len(extra) != 0 || out[0] != picks[0] || out[1] != picks[1] {
		t.Fatalf("unexpected change: %+v %+v %v", out, extra, err)
	}
}

func TestBundleIssues(t *testing.T) {
	env, _ := testBundleEnv()
	ok := []subLine{line("si1", "price_c1_m", 1), line("sib", "price_bundle_m", 1)}
	if issues := env.bundleIssues(ok); len(issues) != 0 {
		t.Fatalf("unexpected issues %v", issues)
	}
	bad := []subLine{line("si1", "price_c1_m", 1), line("si2", "price_c2_m", 1), line("sib", "price_bundle_m", 1), line("sia", "price_all_m", 1)}
	issues := env.bundleIssues(bad)
	if len(issues) != 2 {
		t.Fatalf("expected quantity and ceiling issues, got %v", issues)
	}
}

func TestNonBundleLineCount(t *testing.T) {
	env, _ := testBundleEnv()
	lines := []subLine{line("si1", "price_c1_m", 1), line("sib", "price_bundle_m", 1)}
	if n := env.nonBundleLineCount(lines); n != 1 {
		t.Fatalf("got %d", n)
	}
}

func TestPricingOptionCounts(t *testing.T) {
	opts := []PricingOption{{PriceId: "a"}, {PriceId: "b"}, {PriceId: "c"}, {PriceId: "d", Hidden: true}}
	if msg := validatePricingOptionCounts(opts); msg != "" {
		t.Fatalf("3 visible + 1 hidden should pass: %s", msg)
	}
	opts = append(opts, PricingOption{PriceId: "e"})
	if msg := validatePricingOptionCounts(opts); msg == "" {
		t.Fatal("4 visible should fail")
	}
	g := &UserGroup{pricingOptionsData: []PricingOption{{PriceId: "a"}, {PriceId: "old", Hidden: true}}}
	if v := g.GetVisiblePricingOptions(); len(v) != 1 || v[0].PriceId != "a" {
		t.Fatalf("visible options %+v", v)
	}
}
