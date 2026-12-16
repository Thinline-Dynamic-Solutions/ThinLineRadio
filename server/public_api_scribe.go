// Copyright (C) 2026 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

// Read-only reference endpoints for agents that turn transcripts into posts:
// tone sets, unit labels, and a single-call lookup that works with or without
// a transcript.

// callToneSetIdsColumn selects the tone set ids that fired alerts on call c.
const callToneSetIdsColumn = `COALESCE((SELECT array_agg(DISTINCT a."toneSetId" ORDER BY a."toneSetId") FROM "alerts" AS a WHERE a."callId" = c."callId" AND a."toneSetId" <> ''), '{}')`

// parseRefList reads a comma-separated list of positive integers, e.g. "4076,21019".
func parseRefList(raw string) []int64 {
	out := []int64{}
	for _, part := range strings.Split(raw, ",") {
		if v, err := strconv.ParseUint(strings.TrimSpace(part), 10, 32); err == nil && v > 0 {
			out = append(out, int64(v))
		}
	}
	return out
}

// systemRefFilter returns the requested system refs from systemRef / systemRefs.
func systemRefFilter(r *http.Request) map[uint]bool {
	q := r.URL.Query()
	refs := parseRefList(q.Get("systemRefs"))
	refs = append(refs, parseRefList(q.Get("systemRef"))...)
	if len(refs) == 0 {
		return nil
	}
	m := map[uint]bool{}
	for _, v := range refs {
		m[uint(v)] = true
	}
	return m
}

type publicToneSet struct {
	SystemRef       uint           `json:"systemRef"`
	SystemLabel     string         `json:"systemLabel"`
	TalkgroupRef    uint           `json:"talkgroupRef"`
	TalkgroupLabel  string         `json:"talkgroupLabel"`
	TalkgroupName   string         `json:"talkgroupName"`
	Id              string         `json:"id"`
	Label           string         `json:"label"`
	ATone           *ToneSpec      `json:"aTone,omitempty"`
	BTone           *ToneSpec      `json:"bTone,omitempty"`
	LongTone        *ToneSpec      `json:"longTone,omitempty"`
	AlertTone       *AlertToneSpec `json:"alertTone,omitempty"`
	Patterns        []TonePattern  `json:"patterns,omitempty"`
	Tolerance       float64        `json:"tolerance"`
	Keywords        []string       `json:"keywords,omitempty"`
	GeoCity         string         `json:"geoCity,omitempty"`
	LocationContext string         `json:"locationContext,omitempty"`
}

// handleToneSets serves GET /tonesets[?systemRefs=a,b]. Downstream URLs and
// API keys are never returned.
func (svc *PublicApiService) handleToneSets(w http.ResponseWriter, r *http.Request) {
	ctx := svc.requireAuth(w, r, "transcripts")
	if ctx == nil {
		return
	}
	filter := systemRefFilter(r)

	out := []publicToneSet{}
	for _, sys := range svc.controller.Systems.List {
		if sys == nil || sys.Talkgroups == nil {
			continue
		}
		if filter != nil && !filter[sys.SystemRef] {
			continue
		}
		if !ctx.User.SystemAdmin && !svc.controller.userHasSystemScopeAccess(ctx.User, sys.SystemRef) {
			continue
		}
		for _, tg := range sys.Talkgroups.List {
			if tg == nil || tg.Hidden || len(tg.ToneSets) == 0 {
				continue
			}
			if !ctx.User.SystemAdmin && !svc.controller.userHasAccess(ctx.User, &Call{System: sys, Talkgroup: tg, SystemId: sys.SystemRef}) {
				continue
			}
			for _, ts := range tg.ToneSets {
				out = append(out, publicToneSet{
					SystemRef:       sys.SystemRef,
					SystemLabel:     sys.Label,
					TalkgroupRef:    tg.TalkgroupRef,
					TalkgroupLabel:  tg.Label,
					TalkgroupName:   tg.Name,
					Id:              ts.Id,
					Label:           ts.Label,
					ATone:           ts.ATone,
					BTone:           ts.BTone,
					LongTone:        ts.LongTone,
					AlertTone:       ts.AlertTone,
					Patterns:        ts.Patterns,
					Tolerance:       ts.Tolerance,
					Keywords:        ts.Keywords,
					GeoCity:         ts.GeoCity,
					LocationContext: ts.LocationContext,
				})
			}
		}
	}

	svc.recordUsage(ctx.Key, r.URL.Path, http.StatusOK)
	svc.writeJSON(w, http.StatusOK, map[string]any{"toneSets": out, "count": len(out)})
}

// handleUnits serves GET /units[?systemRefs=a,b]: the unit labels set on each system.
func (svc *PublicApiService) handleUnits(w http.ResponseWriter, r *http.Request) {
	ctx := svc.requireAuth(w, r, "transcripts")
	if ctx == nil {
		return
	}
	filter := systemRefFilter(r)

	type unitOut struct {
		SystemRef   uint   `json:"systemRef"`
		SystemLabel string `json:"systemLabel"`
		UnitRef     uint   `json:"unitRef"`
		UnitFrom    uint   `json:"unitFrom,omitempty"`
		UnitTo      uint   `json:"unitTo,omitempty"`
		Label       string `json:"label"`
	}

	out := []unitOut{}
	for _, sys := range svc.controller.Systems.List {
		if sys == nil || sys.Units == nil {
			continue
		}
		if filter != nil && !filter[sys.SystemRef] {
			continue
		}
		if !ctx.User.SystemAdmin && !svc.controller.userHasSystemScopeAccess(ctx.User, sys.SystemRef) {
			continue
		}
		for _, u := range sys.Units.List {
			if u == nil || strings.TrimSpace(u.Label) == "" {
				continue
			}
			out = append(out, unitOut{
				SystemRef:   sys.SystemRef,
				SystemLabel: sys.Label,
				UnitRef:     u.UnitRef,
				UnitFrom:    u.UnitFrom,
				UnitTo:      u.UnitTo,
				Label:       u.Label,
			})
		}
	}

	svc.recordUsage(ctx.Key, r.URL.Path, http.StatusOK)
	svc.writeJSON(w, http.StatusOK, map[string]any{"units": out, "count": len(out)})
}

// handleCall serves GET /calls/{id}: call metadata, transcript (may be empty)
// and the tone sets that fired. No audio.
func (svc *PublicApiService) handleCall(w http.ResponseWriter, r *http.Request, callId uint64) {
	ctx := svc.requireAuth(w, r, "transcripts")
	if ctx == nil {
		return
	}
	if !ctx.User.SystemAdmin && !svc.controller.featuresForUser(ctx.User).Transcripts {
		svc.recordUsage(ctx.Key, r.URL.Path, http.StatusForbidden)
		svc.writeJSON(w, http.StatusForbidden, map[string]string{"error": "transcripts are not included in your plan"})
		return
	}
	notFound := func() {
		svc.recordUsage(ctx.Key, r.URL.Path, http.StatusNotFound)
		svc.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
	if callId == 0 {
		notFound()
		return
	}

	var (
		sysId, tgId                  uint64
		ts                           int64
		transcript, status, sum, seq string
		hasTones, hasAudio           bool
		duration                     float64
		units                        pq.Int64Array
		toneSetIds                   pq.StringArray
	)
	err := svc.controller.Database.Sql.QueryRow(
		fmt.Sprintf(`SELECT c."systemId", c."talkgroupId", c."timestamp", COALESCE(c."transcript",''), COALESCE(c."transcriptionStatus",''), COALESCE(c."alertSummary",''), COALESCE(c."hasTones", false), COALESCE(c."toneSequence",'{}'), %s, %s, COALESCE(c."audioDuration", 0), (COALESCE(c."audioPath",'') <> '' OR COALESCE(octet_length(c."audio"), 0) > 0) FROM "calls" AS c WHERE c."callId" = $1`, callUnitRefsColumn, callToneSetIdsColumn),
		callId,
	).Scan(&sysId, &tgId, &ts, &transcript, &status, &sum, &hasTones, &seq, &units, &toneSetIds, &duration, &hasAudio)
	if err != nil {
		notFound()
		return
	}

	sys, _ := svc.controller.Systems.GetSystemById(sysId)
	var tg *Talkgroup
	if sys != nil && sys.Talkgroups != nil {
		tg, _ = sys.Talkgroups.GetTalkgroupById(tgId)
	}
	if (sys == nil || tg == nil) && !ctx.User.SystemAdmin {
		notFound()
		return
	}
	if !svc.controller.userHasAccess(ctx.User, &Call{System: sys, Talkgroup: tg, Id: callId}) {
		svc.recordUsage(ctx.Key, r.URL.Path, http.StatusForbidden)
		svc.writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	if time.Since(time.UnixMilli(ts)) < svc.transcriptDelay(ctx.User, sys, tg) {
		notFound()
		return
	}

	type toneSetRef struct {
		Id    string `json:"id"`
		Label string `json:"label"`
	}
	toneSets := []toneSetRef{}
	for _, id := range toneSetIds {
		label := ""
		if tg != nil {
			for _, t := range tg.ToneSets {
				if t.Id == id {
					label = t.Label
					break
				}
			}
		}
		toneSets = append(toneSets, toneSetRef{Id: id, Label: label})
	}

	out := map[string]any{
		"callId":              callId,
		"systemId":            sysId,
		"talkgroupId":         tgId,
		"timestamp":           ts,
		"transcript":          transcript,
		"transcriptionStatus": status,
		"alertSummary":        sum,
		"units":               []int64(units),
		"hasTones":            hasTones,
		"hasAudio":            hasAudio,
		"duration":            duration,
		"toneSets":            toneSets,
	}
	if seq = strings.TrimSpace(seq); seq != "" && seq != "{}" && json.Valid([]byte(seq)) {
		out["toneSequence"] = json.RawMessage(seq)
	}
	if sys != nil {
		out["systemRef"] = sys.SystemRef
		out["systemLabel"] = sys.Label
	}
	if tg != nil {
		out["talkgroupRef"] = tg.TalkgroupRef
		out["talkgroupLabel"] = tg.Label
		out["talkgroupName"] = tg.Name
	}
	svc.recordUsage(ctx.Key, r.URL.Path, http.StatusOK)
	svc.writeJSON(w, http.StatusOK, out)
}
