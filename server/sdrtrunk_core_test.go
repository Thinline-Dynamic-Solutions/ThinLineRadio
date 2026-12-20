package main

import (
	"testing"
	"time"
)

func TestCoreRadiosSplit(t *testing.T) {
	if coreRadiosSplit(0, 5) || coreRadiosSplit(5, 0) || coreRadiosSplit(5, 5) {
		t.Fatal("missing or equal radio ids stay in one call")
	}
	if !coreRadiosSplit(5, 6) {
		t.Fatal("different radio ids are separate calls")
	}
}

func TestCoreLonger(t *testing.T) {
	if coreLonger(7000, 12000) {
		t.Fatal("shorter recording must not win")
	}
	if coreLonger(12300, 12000) {
		t.Fatal("a few hundred milliseconds is the same length")
	}
	if !coreLonger(12000, 7000) {
		t.Fatal("the 12 second recording wins")
	}
}

func TestCoreIntervalsOverlap(t *testing.T) {
	if !coreIntervalsOverlap(0, 0, 5, 5) {
		t.Fatal("unknown start still matches an open call")
	}
	if !coreIntervalsOverlap(1_000, 7_000, 1_200, 12_000) {
		t.Fatal("overlapping spans match")
	}
	if coreIntervalsOverlap(1_000, 2_000, 20_000, 2_000) {
		t.Fatal("a later key-up is a new call")
	}
}

func TestCoreTalkgroupsOverlap(t *testing.T) {
	left := patchSet(100, []int{200})
	right := patchSet(200, nil)
	if !coreTalkgroupsOverlap(left, right) {
		t.Fatal("a patched talkgroup matches the patch")
	}
	if coreTalkgroupsOverlap(patchSet(1, nil), patchSet(2, nil)) {
		t.Fatal("different talkgroups do not match")
	}
}

func member(radio int, start int64, duration int64) *coreMember {
	return &coreMember{
		system:     78,
		talkgroup:  46024,
		radioId:    radio,
		patches:    patchSet(46024, nil),
		startMs:    start,
		durationMs: duration,
		ready:      duration > 0,
	}
}

func TestOverlappingRadiosAreOneTransmission(t *testing.T) {
	// 78 FD SE: two sites, 158ms apart, different radio ids, same length.
	first := member(7890442, 36_428, 720)
	if !transmissionMatch(first, 78, 46024, 7891310, patchSet(46024, nil), 36_586, 720) {
		t.Fatal("overlapping audio is one transmission even when the radio ids differ")
	}
}

func TestBackToBackRadiosStaySeparate(t *testing.T) {
	// Earlier 2.3s call ended about 0.8s before the next unit keyed up.
	first := member(7891310, 29_060, 2340)
	if transmissionMatch(first, 78, 46024, 7890442, patchSet(46024, nil), 32_211, 720) {
		t.Fatal("a later unit is a new call")
	}
}

func TestOpenCallDoesNotSwallowTheNextKeyup(t *testing.T) {
	opening := member(7891310, 29_060, 0)
	opening.ready = false
	if transmissionMatch(opening, 78, 46024, 7890442, patchSet(46024, nil), 32_211, 0) {
		t.Fatal("a key-up a few seconds later must not join a call that is still opening")
	}
	if !transmissionMatch(opening, 78, 46024, 7890442, patchSet(46024, nil), 29_218, 0) {
		t.Fatal("the other site's copy of the same key-up still joins")
	}
}

func TestAbsorbKeepsOneGroupForOverlappingSites(t *testing.T) {
	core := &coreCoordinator{}
	first := &coreGroup{updated: time.Now(), members: []*coreMember{member(7891310, 34_478, 1260)}}
	second := &coreGroup{updated: time.Now(), members: []*coreMember{member(7891310, 34_586, 1260)}}
	core.groups = []*coreGroup{first, second}
	kept := core.absorbLocked(second)
	if len(core.groups) != 1 {
		t.Fatalf("sites of one transmission should be one group, got %d", len(core.groups))
	}
	if len(kept.members) != 2 {
		t.Fatalf("both recordings should remain candidates, got %d", len(kept.members))
	}
}

func TestSplitBackToBackUnits(t *testing.T) {
	core := &coreCoordinator{}
	group := &coreGroup{updated: time.Now(), members: []*coreMember{
		member(7891310, 29_060, 2340),
		member(7890442, 32_211, 720),
	}}
	core.groups = []*coreGroup{group}
	next := core.splitBackToBackLocked(group)
	if next == nil || len(group.members) != 1 || len(next.members) != 1 {
		t.Fatal("back-to-back units should be split before a winner is chosen")
	}
}

func TestBackToBackSplitDoesNotMergeStraightBack(t *testing.T) {
	// A site with no radio id overlaps both units, so the second unit only
	// matches the first through it. Splitting the second unit off looped
	// forever, because absorbLocked merged it straight back.
	core := &coreCoordinator{}
	group := &coreGroup{updated: time.Now(), members: []*coreMember{
		siteMember(1, 7891310, 10_000, 400),
		siteMember(2, 0, 10_100, 1500),
		siteMember(3, 7890442, 10_990, 900),
	}}
	core.groups = []*coreGroup{group}
	if next := core.splitBackToBackLocked(group); next != nil {
		if groupsMatch(group, next) || groupsMatch(next, group) {
			t.Fatal("a split-off call must not merge straight back")
		}
	}
	if got := core.absorbLocked(group); got != group || len(core.groups) == 0 {
		t.Fatal("the group should still be there")
	}
}

func TestClosedCallDiscardsALateCopy(t *testing.T) {
	core := &coreCoordinator{}
	group := &coreGroup{members: []*coreMember{member(7891310, 34_478, 1260)}}
	core.rememberLocked(group)
	if !core.suppressedLocked(0, 78, 46024, 7891310, patchSet(46024, nil), 34_586, 1260) {
		t.Fatal("a late copy of a call that already uploaded should be discarded")
	}
	if core.suppressedLocked(0, 78, 46024, 7890442, patchSet(46024, nil), 38_000, 720) {
		t.Fatal("the next key-up is not a duplicate of the closed call")
	}
}

func TestSameSiteTailAfterStoredCopyPlays(t *testing.T) {
	// Call 77191137: Portage alone, 1.8s stored, the rest started 250ms after it ended.
	core := &coreCoordinator{}
	core.rememberLocked(&coreGroup{members: []*coreMember{siteMember(2, 7891192, 52_471, 1800)}})
	if core.suppressedLocked(2, 78, 46024, 0, patchSet(46024, nil), 54_521, 0) {
		t.Fatal("the same site's piece after its stored copy is the rest of the call")
	}
	if core.suppressedLocked(1, 78, 46024, 0, patchSet(46024, nil), 54_521, 0) {
		t.Fatal("another site's start after the stored copy ended is not a copy of it")
	}
	if !core.suppressedLocked(1, 78, 46024, 0, patchSet(46024, nil), 54_200, 0) {
		t.Fatal("another site's copy that starts before the end is still a duplicate")
	}
	if !core.suppressedLocked(2, 78, 46024, 7891192, patchSet(46024, nil), 53_000, 0) {
		t.Fatal("the same site's overlapping copy is a duplicate")
	}
}

func TestStoredCopyKeepsItsSitesLaterPiece(t *testing.T) {
	core := &coreCoordinator{}
	stored := siteMember(2, 7891192, 52_471, 1800)
	stored.recordingId = "stored"
	tail := siteMember(2, 0, 54_521, 0)
	tail.ready = false
	other := siteMember(1, 7891192, 52_500, 1700)
	group := &coreGroup{deciding: true, members: []*coreMember{stored, tail, other}}
	core.groups = []*coreGroup{group}
	next := core.splitContinuationLocked(group, "stored")
	if next == nil || len(next.members) != 1 || next.members[0] != tail {
		t.Fatal("the site's later piece becomes its own call")
	}
	if len(group.members) != 2 {
		t.Fatal("other copies of the stored call stay to be discarded")
	}
}

func siteMember(key uint64, radio int, start int64, duration int64) *coreMember {
	m := member(radio, start, duration)
	m.keyId = key
	return m
}

func TestLateSiteJoinsWhileAnotherIsReceiving(t *testing.T) {
	core := &coreCoordinator{}
	open := siteMember(1, 7891310, 10_000, 0)
	group := &coreGroup{members: []*coreMember{open}}
	core.groups = []*coreGroup{group}
	// The second site's repeater came up 2.2 seconds later.
	if got := core.groupForLocked("site2", 78, 46024, 7890442, nil, 12_200, 0); got != group {
		t.Fatal("a site that starts while another is still receiving joins that call")
	}
}

func TestQuickRekeyIsItsOwnCall(t *testing.T) {
	// 78 FD DISP 14:49: every site finished by 25.770, the dispatcher keyed
	// again at 26.285 and Trumbull held that one 1.5 seconds longer.
	core := &coreCoordinator{}
	finished := &coreGroup{deciding: true, members: []*coreMember{
		siteMember(1, 7890442, 16_196, 9360),
		siteMember(2, 7890442, 16_241, 6480),
		siteMember(2, 7890442, 22_890, 2880),
	}}
	core.groups = []*coreGroup{finished}
	if got := core.groupForLocked("trumbull-next", 78, 46024, 7890442, nil, 26_285, 0); got == finished {
		t.Fatal("a re-key after every site finished is a new call")
	}
	if got := core.groupForLocked("portage-tail", 78, 46024, 7890442, nil, 25_400, 0); got != finished {
		t.Fatal("a copy that starts inside the finished call still joins it")
	}
}

func TestRejectsEverySite(t *testing.T) {
	for _, reason := range []string{"no matching system/talkgroup", "hidden channel", "blacklisted (patched talkgroup)", "duplicate (radio timestamp)"} {
		if !coreRejectsEverySite(reason) {
			t.Fatalf("%q would reject every site's copy", reason)
		}
	}
	if coreRejectsEverySite("not stored") {
		t.Fatal("a failed write is retried with another site")
	}
}

func TestLoneSitePiecesBothPlay(t *testing.T) {
	core := &coreCoordinator{}
	first := siteMember(1, 7891310, 20_000, 1500)
	second := siteMember(1, 7891310, 21_600, 1400)
	group := &coreGroup{members: []*coreMember{first, second}}
	core.groups = []*coreGroup{group}
	next := core.splitPiecesLocked(group)
	if next == nil || len(group.members) != 1 || len(next.members) != 1 {
		t.Fatal("each piece of a dropped call with no other copy uploads")
	}
	if core.mergeCandidateLocked(group) != nil {
		t.Fatal("the pieces must not merge back together")
	}
}

func TestOtherSiteCoversTheDrop(t *testing.T) {
	core := &coreCoordinator{}
	group := &coreGroup{members: []*coreMember{
		siteMember(2, 7891310, 20_000, 3000),
		siteMember(1, 7891310, 20_050, 1500),
		siteMember(1, 7891310, 21_700, 1300),
	}}
	core.groups = []*coreGroup{group}
	if core.splitPiecesLocked(group) != nil {
		t.Fatal("the unbroken copy covers both pieces, so the pieces are discarded")
	}
	if winner := core.winnerLocked(group); winner == nil || winner.keyId != 2 {
		t.Fatal("the unbroken copy wins")
	}
}

func TestStaleOpenRecordingIsReleased(t *testing.T) {
	core := &coreCoordinator{}
	stuck := siteMember(1, 7891310, 10_000, 0)
	stuck.ready = false
	stuck.opened = time.Now().Add(-3 * time.Minute)
	fresh := siteMember(2, 7891310, 10_100, 0)
	fresh.ready = false
	fresh.opened = time.Now()
	group := &coreGroup{members: []*coreMember{stuck, fresh}}
	core.groups = []*coreGroup{group}
	pending := core.expireOpenLocked(time.Now())
	if len(pending) != 1 || !stuck.cancelled || fresh.cancelled {
		t.Fatal("only a recording open past the limit is released")
	}
}

func TestNewRecordingOnSameFrequencyReleasesLostOne(t *testing.T) {
	// 78 FD DISP 14:52: the 853.0875 recording from 52.781 never reported ready
	// or cancelled, and the same receiver started again on 853.0875 at 54.025.
	// The tones waited two minutes for coreOpenLimit.
	core := &coreCoordinator{}
	done := siteMember(1, 7890442, 52_421, 2880)
	done.frequency = 852_175_000
	done.recordingId = "852.175"
	lost := siteMember(1, 7890442, 52_781, 0)
	lost.ready = false
	lost.frequency = 853_087_500
	lost.recordingId = "853.0875-lost"
	otherSite := siteMember(2, 7890442, 52_800, 0)
	otherSite.ready = false
	otherSite.frequency = 853_087_500
	otherSite.recordingId = "other-site"
	group := &coreGroup{members: []*coreMember{done, lost, otherSite}}
	core.groups = []*coreGroup{group}

	if pending := core.supersedeLocked(1, "853.0875-twin", 853_087_500, 52_900); len(pending) != 0 || lost.cancelled {
		t.Fatal("a recording starting with the open one is a second stream, not a replacement")
	}
	if pending := core.supersedeLocked(1, "852.1125", 852_112_500, 54_025); len(pending) != 0 || lost.cancelled {
		t.Fatal("a recording on another frequency does not replace it")
	}
	pending := core.supersedeLocked(1, "853.0875-next", 853_087_500, 54_025)
	if len(pending) != 1 || pending[0] != group || !lost.cancelled {
		t.Fatal("a new recording on the same frequency releases the lost one")
	}
	if otherSite.cancelled || done.cancelled {
		t.Fatal("only the same site's open recording on that frequency is released")
	}
}

func TestNextTransmissionAfterStoredCopyPlays(t *testing.T) {
	// 78 FD CENT 17:31: Portage's stored span ended at 03.829 and Trumbull's
	// next transmission started at 04.040.
	core := &coreCoordinator{}
	stored := *siteMember(2, 7891145, 3_109, 720)
	stored.talkgroup, stored.patches = 46028, patchSet(46028, nil)
	core.recent = []coreSpan{{at: time.Now(), members: []coreMember{stored}}}
	if core.suppressedLocked(1, 78, 46028, 7890442, patchSet(46028, nil), 4_040, 0) {
		t.Fatal("a start after the stored copy ended is a new call")
	}
	if core.suppressedLocked(1, 78, 46028, 7890442, patchSet(46028, nil), 4_040, 4680) {
		t.Fatal("a ready after the stored copy ended is a new call")
	}
	if !core.suppressedLocked(1, 78, 46028, 7891145, patchSet(46028, nil), 3_200, 0) {
		t.Fatal("another site's copy inside the stored call is still discarded")
	}
}

// 78 FD DISP 19:08: a 3.6s call with no radio id on every copy. Trumbull's
// late receiver ended at 52.416 and dispatch keyed up again at 52.405.
func dispatchHandoffGroup() *coreGroup {
	portage := siteMember(2, 0, 48_740, 3600)
	first := siteMember(1, 0, 48_654, 3600)
	late := siteMember(1, 0, 50_616, 1800)
	return &coreGroup{members: []*coreMember{portage, first, late}}
}

func TestNextKeyupAfterFinishedCallIsNewCall(t *testing.T) {
	core := &coreCoordinator{}
	earlier := dispatchHandoffGroup()
	core.groups = []*coreGroup{earlier}
	if got := core.groupForLocked("dispatch", 78, 46024, 7890442, nil, 52_405, 0); got == earlier {
		t.Fatal("a key-up as the finished call ends is a new call")
	}
	if got := core.groupForLocked("tail", 78, 46024, 0, nil, 51_000, 0); got != earlier {
		t.Fatal("a copy that starts inside the finished call still joins it")
	}
}

func TestFinishedCallDoesNotAbsorbNextKeyup(t *testing.T) {
	core := &coreCoordinator{}
	earlier := dispatchHandoffGroup()
	next := &coreGroup{members: []*coreMember{siteMember(1, 7890442, 52_405, 0)}}
	next.members[0].ready = false
	core.groups = []*coreGroup{earlier, next}
	if got := core.absorbLocked(next); got != next || len(earlier.members) != 3 {
		t.Fatal("the next key-up must not merge into the finished call")
	}
}

func TestNextKeyupSplitsOffBeforeTheEarlierCallDecides(t *testing.T) {
	core := &coreCoordinator{}
	group := dispatchHandoffGroup()
	open := siteMember(1, 7890442, 52_405, 0)
	open.ready = false
	group.members = append(group.members, open)
	core.groups = []*coreGroup{group}
	next := core.splitLaterKeyupLocked(group)
	if next == nil || len(next.members) != 1 || next.members[0] != open {
		t.Fatal("the next key-up becomes its own call")
	}
	if !core.readyLocked(group) {
		t.Fatal("the earlier call can decide right away")
	}
	// A site still holding the earlier TG must not block splitting the next
	// key-up, or a 1–2s site skew keeps the next unit glued until expire.
	stillRecording := siteMember(2, 0, 48_740, 0)
	stillRecording.ready = false
	openAgain := siteMember(1, 7890442, 52_405, 0)
	openAgain.ready = false
	group.members = append(group.members, stillRecording, openAgain)
	split := core.splitLaterKeyupLocked(group)
	if split == nil || len(split.members) != 1 || split.members[0] != openAgain {
		t.Fatal("the next key-up still splits while a same-TX holder is open")
	}
	if stillRecording.cancelled || !containsMember(group.members, stillRecording) {
		t.Fatal("the still-recording same-TX copy stays with the earlier call")
	}
}

func containsMember(members []*coreMember, want *coreMember) bool {
	for _, m := range members {
		if m == want {
			return true
		}
	}
	return false
}

func TestNextUnitStartingEarlyPlays(t *testing.T) {
	// 78 FD SE 18:25: 7891344 stored 08.526 +540ms, dispatch's 2.52s key-up
	// started on two receivers at 09.026, 40ms before that call ended.
	core := &coreCoordinator{}
	core.rememberLocked(&coreGroup{members: []*coreMember{siteMember(1, 7891344, 8_526, 540)}})
	if core.suppressedLocked(1, 78, 46024, 7890442, patchSet(46024, nil), 9_026, 2520) {
		t.Fatal("a longer recording from the next unit is a new call")
	}
	if !core.suppressedLocked(1, 78, 46024, 7891344, patchSet(46024, nil), 8_600, 540) {
		t.Fatal("the same unit's copy is still discarded")
	}
	if !core.suppressedLocked(1, 78, 46024, 7890442, patchSet(46024, nil), 8_600, 500) {
		t.Fatal("a copy that ends with the stored call is still discarded")
	}
}

func TestTimestampSpansOverlap(t *testing.T) {
	// 78 FD CENT 17:28: a 0.18s blip, then a 2.88s call 0.7s later.
	if timestampSpansOverlap(32_545, 180, 33_244, 2880) {
		t.Fatal("the next transmission is not a copy of the blip")
	}
	if !timestampSpansOverlap(33_244, 2880, 33_344, 2880) {
		t.Fatal("two copies of one transmission overlap")
	}
}

func TestCancelWithoutTalkgroupReleasesTheCall(t *testing.T) {
	// 78 FD SW 16:19: Portage's second receiver cancelled with only the recording id.
	core := &coreCoordinator{}
	done := siteMember(2, 7891498, 31_565, 2340)
	done.recordingId = "portage-855"
	extra := siteMember(2, 7891498, 31_609, 0)
	extra.recordingId = "portage-853"
	group := &coreGroup{members: []*coreMember{done, extra}}
	core.groups = []*coreGroup{group}
	if got, _ := core.cancelLocked(1, "portage-853"); got != nil || extra.cancelled {
		t.Fatal("another site cannot cancel this recording")
	}
	if got, _ := core.cancelLocked(2, "portage-853"); got != group || !extra.cancelled {
		t.Fatal("the cancel finds its call by recording id")
	}
	if !core.readyLocked(group) {
		t.Fatal("with the extra copy cancelled the call is ready to decide")
	}
}

func TestFailedUploadIsMatchedToTheAskedCopy(t *testing.T) {
	// 78 FD DISP 09:01:41: Portage's asked copy failed and the tones waited 45s for the timeout.
	core := &coreCoordinator{}
	asked := siteMember(2, 7890442, 41_242, 5400)
	asked.recordingId = "portage-853"
	asked.asked = true
	other := siteMember(2, 7890442, 41_262, 5400)
	other.recordingId = "portage-852"
	group := &coreGroup{members: []*coreMember{asked, other}}
	core.groups = []*coreGroup{group}
	if got, _ := core.askedLocked(1, "portage-853"); got != nil {
		t.Fatal("another site cannot fail this upload")
	}
	if got, _ := core.askedLocked(2, "portage-852"); got != nil {
		t.Fatal("a copy that was not asked has no upload to fail")
	}
	if got, member := core.askedLocked(2, "portage-853"); got != group || member != asked {
		t.Fatal("the failure finds the asked copy by recording id")
	}
	group.closed = true
	if got, _ := core.askedLocked(2, "portage-853"); got != nil {
		t.Fatal("a stored call ignores a late failure")
	}
}

func TestLaterCallWaitsBrieflyForEarlierUpload(t *testing.T) {
	core := &coreCoordinator{}
	earlier := &coreGroup{deciding: true, members: []*coreMember{member(7891310, 29_060, 2340)}}
	later := &coreGroup{members: []*coreMember{member(7890442, 32_211, 720)}}
	other := &coreGroup{members: []*coreMember{{system: 78, talkgroup: 46036, patches: patchSet(46036, nil), startMs: 33_000, durationMs: 900, ready: true}}}
	core.groups = []*coreGroup{earlier, later, other}
	if !core.earlierUploadPendingLocked(later) {
		t.Fatal("a reply waits for the earlier call on its talkgroup")
	}
	if core.earlierUploadPendingLocked(other) {
		t.Fatal("another talkgroup does not wait")
	}
}

func TestStoredFragmentDoesNotDiscardTheRealCall(t *testing.T) {
	// 77 tg 62958 22:34:19: Wadsworth's 180ms radio-0 fragment was stored first,
	// then Summit's 3.6s copy starting 1ms later was discarded as a duplicate.
	core := &coreCoordinator{}
	core.rememberLocked(&coreGroup{members: []*coreMember{siteMember(16, 0, 19_539, 180)}})
	if core.suppressedLocked(17, 78, 46024, 7760024, patchSet(46024, nil), 19_540, 0) {
		t.Fatal("a start after a stored fragment may be the real call")
	}
	if core.suppressedLocked(17, 78, 46024, 7760024, patchSet(46024, nil), 19_540, 3600) {
		t.Fatal("a much longer copy than the stored fragment plays")
	}
	if !core.suppressedLocked(17, 78, 46024, 0, patchSet(46024, nil), 19_545, 200) {
		t.Fatal("another copy of the same fragment is still a duplicate")
	}
}

func TestFallbackUploadInsideStoredCallIsDuplicate(t *testing.T) {
	// 77 tg 62721 03:50: Wadsworth's 6.1s copy from 16.459 was stored, then
	// Summit's held 2.9s tail from 19.888 arrived 26s later after an outage.
	if !coveredByStoredCall(16_459, 6100, 19_888, 2900) {
		t.Fatal("a late partial copy inside a stored call is a duplicate")
	}
	if coveredByStoredCall(16_459, 6100, 22_300, 2400) {
		t.Fatal("audio that mostly runs past the stored call is kept")
	}
	if coveredByStoredCall(16_459, 6100, 30_000, 2000) {
		t.Fatal("a call nobody else stored is kept")
	}
}

func TestCleanerCopyWinsWhenEquallyLong(t *testing.T) {
	// 77 tg 62962 21:28:27: both sites held 2.88 seconds, Summit decoded 99%
	// and Wadsworth 94%, and Wadsworth was kept because it reported first.
	core := &coreCoordinator{}
	wadsworth := siteMember(16, 7728335, 27_310, 2880)
	wadsworth.quality, wadsworth.frames = 94, 144
	summit := siteMember(17, 7728335, 27_300, 2880)
	summit.quality, summit.frames = 99, 144
	group := &coreGroup{members: []*coreMember{wadsworth, summit}}
	if winner := core.winnerLocked(group); winner != summit {
		t.Fatal("the cleaner copy wins when both are the same length")
	}

	longer := siteMember(16, 7728335, 27_310, 3600)
	longer.quality, longer.frames = 80, 180
	group = &coreGroup{members: []*coreMember{summit, longer}}
	if winner := core.winnerLocked(group); winner != longer {
		t.Fatal("a clearly longer copy still wins over a cleaner shorter one")
	}

	unscored := siteMember(16, 7728335, 27_310, 2880)
	unscored.quality, unscored.frames = -1, 0
	group = &coreGroup{members: []*coreMember{unscored, summit}}
	if winner := core.winnerLocked(group); winner != unscored {
		t.Fatal("without a score on both copies the first copy is kept")
	}
}

// 78 FD DISP 15:57 Dec 15: Weathersfield 41/42 tones, then the dispatch from
// 57:20.2 was ready at two sites by 57:28. A third recording on 770.0562 never
// reported ready. Same-TX open copies are no longer killed on a short timer
// (that chopped live traffic); a truly stuck copy clears at coreOpenLimit.
func stuckDispatchGroup(readyAgo time.Duration) (*coreGroup, *coreMember, *coreMember) {
	readyAt := time.Now().Add(-readyAgo)
	first := siteMember(1, 7890442, 20_203, 8460)
	first.recordingId, first.readyAt = "852.5875", readyAt
	first.quality, first.frames = 98, 423
	second := siteMember(2, 7890442, 20_250, 8400)
	second.recordingId, second.readyAt = "772.0312", readyAt
	second.quality, second.frames = 97, 420
	stuck := siteMember(1, 7890442, 20_300, 0)
	stuck.recordingId, stuck.frequency = "15c83ae7", 770_056_200
	stuck.opened = time.Now().Add(-readyAgo)
	return &coreGroup{members: []*coreMember{first, second, stuck}}, first, stuck
}

func TestOpenSiblingIsNotKilledAfterAnotherCopyReady(t *testing.T) {
	core := &coreCoordinator{}
	group, _, stuck := stuckDispatchGroup(30 * time.Second)
	core.groups = []*coreGroup{group}
	if core.readyLocked(group) {
		t.Fatal("the open copy holds the call until it finishes or expires")
	}
	released, wait := core.releaseOpenLocked(group, time.Now())
	if len(released) != 0 || wait != 0 || stuck.cancelled {
		t.Fatal("an open same-TG copy must not be cancelled because another freq finished")
	}
}

func TestStuckCopyExpiresAtOpenLimit(t *testing.T) {
	core := &coreCoordinator{}
	group, _, stuck := stuckDispatchGroup(time.Second)
	stuck.opened = time.Now().Add(-coreOpenLimit - time.Second)
	core.groups = []*coreGroup{group}
	pending := core.expireOpenLocked(time.Now())
	if len(pending) != 1 || !stuck.cancelled {
		t.Fatal("a recording open past coreOpenLimit is released")
	}
	if !core.readyLocked(group) {
		t.Fatal("the ready copies upload once the stuck one expires")
	}
}

func TestNextKeyupSplitsWhileSiblingStillOpen(t *testing.T) {
	core := &coreCoordinator{}
	group, _, stuck := stuckDispatchGroup(30 * time.Second)
	next := siteMember(2, 7890442, 30_000, 0)
	next.recordingId = "next-keyup"
	group.members = append(group.members, next)
	core.groups = []*coreGroup{group}
	released, _ := core.releaseOpenLocked(group, time.Now())
	if len(released) != 0 || stuck.cancelled || next.cancelled {
		t.Fatal("open copies stay until ready, cancel, supersede, or expire")
	}
	if split := core.splitLaterKeyupLocked(group); split == nil || split.members[0] != next {
		t.Fatal("the next key-up becomes its own call")
	}
}

func TestStuckOrdinaryUploadExpiresAtOpenLimit(t *testing.T) {
	core := &coreCoordinator{}
	stuck := siteMember(1, 7890442, 20_300, 0)
	stuck.opened = time.Now().Add(-coreOpenLimit - time.Second)
	group := &coreGroup{
		members:    []*coreMember{stuck},
		ordinary:   &Call{Timestamp: time.UnixMilli(20_200)},
		ordinaryMs: 8000,
		ordinaryAt: time.Now().Add(-time.Minute),
	}
	core.groups = []*coreGroup{group}
	if released, _ := core.releaseOpenLocked(group, time.Now()); len(released) != 0 || stuck.cancelled {
		t.Fatal("releaseOpen must not cancel an open copy for an ordinary upload")
	}
	if pending := core.expireOpenLocked(time.Now()); len(pending) != 1 || !stuck.cancelled {
		t.Fatal("a hung copy still clears at coreOpenLimit")
	}
	if !core.readyLocked(group) {
		t.Fatal("the ordinary upload is stored once the stuck copy expires")
	}
}

func TestNoReadyCopyMeansNothingToRelease(t *testing.T) {
	core := &coreCoordinator{}
	open := siteMember(1, 7890442, 20_300, 0)
	open.opened = time.Now().Add(-time.Minute)
	group := &coreGroup{members: []*coreMember{open}}
	if released, wait := core.releaseOpenLocked(group, time.Now()); len(released) != 0 || wait != 0 || open.cancelled {
		t.Fatal("a long transmission nobody has finished is still waited on")
	}
}

// 78 FD DISP 15:44 Dec 17: weak 852.0500 finished first; better freqs were still
// open and would have reported ready ~12s later. Cancelling them shipped garbage.
func TestWeakEarlyReadyDoesNotKillOpenBetterFreqs(t *testing.T) {
	core := &coreCoordinator{}
	weak := siteMember(1, 7890442, 11_470, 2340)
	weak.recordingId, weak.frequency = "852.0500", 852_050_000
	weak.quality, weak.frames, weak.readyAt = 32, 117, time.Now().Add(-11*time.Second)
	openA := siteMember(1, 7890442, 11_497, 0)
	openA.recordingId, openA.frequency = "853.0875", 853_087_500
	openB := siteMember(1, 7890442, 11_588, 0)
	openB.recordingId, openB.frequency = "852.1750", 852_175_000
	openC := siteMember(1, 7890442, 11_611, 0)
	openC.recordingId, openC.frequency = "855.5375", 855_537_500
	group := &coreGroup{members: []*coreMember{weak, openA, openB, openC}}
	core.groups = []*coreGroup{group}

	released, _ := core.releaseOpenLocked(group, time.Now())
	if len(released) != 0 || openA.cancelled || openB.cancelled || openC.cancelled {
		t.Fatal("better freqs still open must not be cancelled after a weak early ready")
	}

	for _, m := range []*coreMember{openA, openB, openC} {
		m.ready = true
		m.durationMs = 5400
		m.quality, m.frames = 93, 270
		m.readyAt = time.Now()
	}
	winner := core.winnerLocked(group)
	if winner == nil || winner.recordingId == "852.0500" || winner.quality < 90 {
		t.Fatal("once the open freqs finish, a high-quality copy must win")
	}
}

// One site ends early while others still hold the TG through a late "copy".
func TestEarlyEndDoesNotKillHoldersStillRecording(t *testing.T) {
	core := &coreCoordinator{}
	early := siteMember(1, 7890442, 10_000, 5000)
	early.recordingId, early.frequency = "early", 852_175_000
	early.quality, early.frames, early.readyAt = 95, 250, time.Now().Add(-45*time.Second)
	holder := siteMember(1, 7890442, 10_050, 0)
	holder.recordingId, holder.frequency = "holder", 853_087_500
	holder.opened = time.Now().Add(-45 * time.Second)
	group := &coreGroup{members: []*coreMember{early, holder}}
	core.groups = []*coreGroup{group}

	if released, _ := core.releaseOpenLocked(group, time.Now()); len(released) != 0 || holder.cancelled {
		t.Fatal("a holder still open 45s after another freq ended must keep recording")
	}

	holder.ready = true
	holder.durationMs = 50_000
	holder.quality, holder.frames = 96, 2500
	holder.readyAt = time.Now()
	if winner := core.winnerLocked(group); winner == nil || winner.recordingId != "holder" {
		t.Fatal("the longer holder copy that caught the rest of the air wins")
	}
}

func TestPendingAfterSeesTheVoiceStillCollecting(t *testing.T) {
	core := &coreCoordinator{}
	group, first, _ := stuckDispatchGroup(time.Second)
	core.groups = []*coreGroup{group}
	if !core.pendingAfter(78, 46024, 18_000) {
		t.Fatal("a call that started after the tones is still on its way")
	}
	if core.pendingAfter(78, 46024, 25_000) {
		t.Fatal("a call that started before the tones does not hold their alert")
	}
	if core.pendingAfter(78, 46036, 18_000) || core.pendingAfter(77, 46024, 18_000) {
		t.Fatal("other talkgroups and systems do not hold the alert")
	}
	first.patches = patchSet(46024, []int{46036})
	if !core.pendingAfter(78, 46036, 18_000) {
		t.Fatal("a patched talkgroup holds the alert too")
	}
	group.closed = true
	if core.pendingAfter(78, 46024, 18_000) {
		t.Fatal("a stored call no longer holds the alert")
	}
}

func TestAllowSiteUploadPastWhenRecentOrDisconnected(t *testing.T) {
	// No controller → treated as disconnected, so unknown ids are fallback too.
	core := &coreCoordinator{reserved: map[string]uint64{}}
	ok, fallback := core.allowSiteUpload(1, "late-1")
	if !ok || !fallback {
		t.Fatalf("disconnected unknown recording should allow past intake, got allowed=%v fallback=%v", ok, fallback)
	}

	controller := &Controller{}
	hub := controller.sdrtrunkHub()
	hub.sessions[1] = &sdrtrunkSession{}
	core = &coreCoordinator{
		controller: controller,
		reserved:   map[string]uint64{},
		recent: []coreSpan{{
			at:      time.Now(),
			members: []coreMember{{keyId: 1, recordingId: "late-2", ready: true}},
		}},
	}
	ok, fallback = core.allowSiteUpload(1, "late-2")
	if !ok || !fallback {
		t.Fatalf("finished Core recording should allow past intake, got allowed=%v fallback=%v", ok, fallback)
	}

	ok, fallback = core.allowSiteUpload(1, "never-reported")
	if ok || fallback {
		t.Fatalf("connected unknown recording must use call.ready, got allowed=%v fallback=%v", ok, fallback)
	}
}

func TestAllowSiteUploadDeniesOpenGroupWhenConnected(t *testing.T) {
	controller := &Controller{}
	hub := controller.sdrtrunkHub()
	hub.sessions[9] = &sdrtrunkSession{}
	core := &coreCoordinator{
		controller: controller,
		reserved:   map[string]uint64{},
		groups: []*coreGroup{{
			members: []*coreMember{{keyId: 9, recordingId: "open-1", ready: true}},
		}},
	}
	ok, fallback := core.allowSiteUpload(9, "open-1")
	if ok || fallback {
		t.Fatalf("open group while connected must wait for ask, got allowed=%v fallback=%v", ok, fallback)
	}
}

func TestAllowSiteUploadHonorsReservation(t *testing.T) {
	core := &coreCoordinator{reserved: map[string]uint64{"ask-1": 3}}
	ok, fallback := core.allowSiteUpload(3, "ask-1")
	if !ok || fallback {
		t.Fatalf("asked site should upload normally, got allowed=%v fallback=%v", ok, fallback)
	}
	ok, fallback = core.allowSiteUpload(4, "ask-1")
	if ok || fallback {
		t.Fatalf("other site must not steal a reserved ask, got allowed=%v fallback=%v", ok, fallback)
	}
}

// 78 FD DISP 11:50:59 Dec 20: one receiver broke an 11.2s dispatch into three
// pieces while four others recorded all of it. The pieces were split off as
// new key-ups, the 1.4s tail was asked first and stored, and the full copies
// were discarded.
func TestBrokenUpReceiverIsNotANewKeyup(t *testing.T) {
	piece := func(start, duration int64, quality int) *coreMember {
		m := siteMember(1, 7890440, start, duration)
		m.frequency, m.quality, m.frames = 852_175_000, quality, int(duration/20)
		return m
	}
	full := func(start int64, freq uint) *coreMember {
		m := siteMember(1, 7890440, start, 0)
		m.frequency = freq
		return m
	}
	core := &coreCoordinator{}
	first := piece(59_540, 2340, 83)
	fulls := []*coreMember{full(59_581, 852_775_000), full(59_586, 771_568_800), full(59_590, 861_912_500), full(59_611, 853_612_500)}
	second := piece(61_909, 0, 0)
	second.ready = false
	group := &coreGroup{members: append([]*coreMember{first, second}, fulls...)}
	core.groups = []*coreGroup{group}
	if next := core.splitLaterKeyupLocked(group); next != nil {
		t.Fatal("a piece from one receiver while four still record is the same transmission")
	}
	second.durationMs, second.ready, second.quality, second.frames = 5580, true, 92, 279
	third := piece(69_491, 0, 0)
	third.ready = false
	group.members = append(group.members, third)
	if next := core.splitLaterKeyupLocked(group); next != nil {
		t.Fatal("the third piece stays too")
	}
	third.durationMs, third.ready, third.quality, third.frames = 1440, true, 86, 72
	if core.readyLocked(group) {
		t.Fatal("the full copies are still recording")
	}
	for i, m := range fulls {
		m.durationMs, m.ready, m.frames = 11160, true, 558
		m.quality = []int{88, 94, 99, 88}[i]
	}
	if w := core.winnerLocked(group); w != fulls[2] {
		t.Fatalf("the best full copy wins, got %+v", w)
	}
}

func TestSplitKeyupIsNotAbsorbedBack(t *testing.T) {
	core := &coreCoordinator{}
	group := dispatchHandoffGroup()
	holder := siteMember(2, 0, 48_740, 0)
	holder.ready = false
	next := siteMember(1, 7890442, 52_405, 0)
	next.ready = false
	group.members = append(group.members, holder, next)
	core.groups = []*coreGroup{group}
	split := core.splitLaterKeyupLocked(group)
	if split == nil {
		t.Fatal("the next key-up splits off")
	}
	if core.absorbLocked(split); len(core.groups) != 2 {
		t.Fatal("the split key-up must stay its own call, or schedule loops")
	}
}
