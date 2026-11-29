package main

// Fallback ("replaced by paid") tiers.
//
// A group marked ReplacedByPaid is a fallback tier, typically the free or
// delayed tier listeners land in at signup. While a listener holds any paid
// membership they are taken out of every fallback tier, so the paid tiers
// alone decide which systems and features they get (memberships otherwise
// stack: a user in several groups gets the union of systems and features).
// When their last paid membership ends they are put back into the fallback
// tiers so they do not lose access entirely.
//
// Only free (non-billing) groups can act as fallback tiers; the flag is
// ignored on billing-enabled groups so a paid tier can never remove another.

// fallbackGroupIds returns the ids of every free group marked ReplacedByPaid.
func fallbackGroupIds(groups []*UserGroup) []uint64 {
	ids := []uint64{}
	for _, g := range groups {
		if g != nil && g.ReplacedByPaid && !g.BillingEnabled {
			ids = append(ids, g.Id)
		}
	}
	return ids
}

// isFallbackGroup reports whether the group acts as a fallback tier.
func isFallbackGroup(g *UserGroup) bool {
	return g != nil && g.ReplacedByPaid && !g.BillingEnabled
}

// userHasPaidMembership reports whether the user belongs to any
// billing-enabled group (self-billed or admin-billed).
func userHasPaidMembership(user *User, lookup func(uint64) *UserGroup) bool {
	if user == nil {
		return false
	}
	for _, gid := range user.GroupIds() {
		if g := lookup(gid); g != nil && g.BillingEnabled {
			return true
		}
	}
	return false
}

// applyFallbackGroups removes fallback tiers from a user who holds a paid
// membership, and restores them to a user who holds none. It returns true when
// the membership set changed. It does not persist the user.
func applyFallbackGroups(user *User, groups []*UserGroup, lookup func(uint64) *UserGroup) bool {
	if user == nil {
		return false
	}
	fallback := fallbackGroupIds(groups)
	if len(fallback) == 0 {
		return false
	}
	changed := false
	if userHasPaidMembership(user, lookup) {
		for _, gid := range fallback {
			if user.IsMemberOf(gid) {
				user.RemoveGroup(gid)
				changed = true
			}
		}
		return changed
	}
	for _, gid := range fallback {
		if !user.IsMemberOf(gid) {
			user.AddGroup(gid)
			changed = true
		}
	}
	// Fallback tiers are free, so they carry no PIN expiration (matching how
	// non-billing groups are assigned in admin). Without this, the canceled
	// subscription's expiry would lock the user out of the tier they were
	// just returned to.
	if user.PinExpiresAt != 0 {
		user.PinExpiresAt = 0
		changed = true
	}
	return changed
}

// applyFallbackGroups runs the fallback-tier swap against the live group list.
// Call it after any billing-driven membership change, before persisting.
func (api *Api) applyFallbackGroups(user *User) bool {
	if api == nil || api.Controller == nil || api.Controller.UserGroups == nil {
		return false
	}
	return applyFallbackGroups(user, api.Controller.UserGroups.GetAll(), api.Controller.UserGroups.Get)
}
