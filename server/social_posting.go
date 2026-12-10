// Copyright (C) 2026 Thinline Dynamic Solutions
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

// Social posting: incidents posted to outside platforms. A destination is one
// account on one platform (a Facebook page today) with the systems routed to
// it. Each platform is a socialPublisher (social_facebook.go); Instagram, X,
// Discord or Pushover plug in the same way. Posts are made by an admin (admin
// console or a scanner user with the social.post permission) or automatically
// for destinations with auto-post on.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	socialPermission = "social.post"

	socialPostPending = "pending"
	socialPostPosted  = "posted"
	socialPostFailed  = "failed"

	socialPublishTimeout   = 90 * time.Second
	socialAutoScanInterval = 30 * time.Second
	// Auto-post looks back this far for incidents it has not posted yet.
	socialAutoLookback = 12 * time.Hour
	socialCaptionMax   = 5000

	defaultSocialCaptionTemplate = "{title} · {address}\n{units}\n{system} · {time}\n\nListen to the radio traffic: {link}"
)

// SocialDestination is one account on one platform that incidents post to.
type SocialDestination struct {
	Id         uint64   `json:"id"`
	Platform   string   `json:"platform"`
	Label      string   `json:"label"`
	ExternalId string   `json:"externalId"`
	Picture    string   `json:"picture"`
	Token      string   `json:"-"`
	SystemIds  []uint64 `json:"systemIds"`
	Enabled    bool     `json:"enabled"`
	// AutoPost posts incidents on the routed systems at or above
	// AutoMinSeverity, AutoDelayMinutes after they start.
	AutoPost         bool   `json:"autoPost"`
	AutoMinSeverity  string `json:"autoMinSeverity"`
	AutoDelayMinutes uint   `json:"autoDelayMinutes"`
	// AutoSince keeps a newly enabled auto-post from posting older incidents.
	AutoSince       int64  `json:"autoSince"`
	CaptionTemplate string `json:"captionTemplate"`
	CreatedAt       int64  `json:"createdAt"`
}

func (d *SocialDestination) routes(systemId uint64) bool {
	for _, id := range d.SystemIds {
		if id == systemId {
			return true
		}
	}
	return false
}

func (d *SocialDestination) template() string {
	if strings.TrimSpace(d.CaptionTemplate) == "" {
		return defaultSocialCaptionTemplate
	}
	return d.CaptionTemplate
}

// SocialPostRecord is one attempt to post an incident to a destination.
type SocialPostRecord struct {
	Id              uint64 `json:"id"`
	IncidentGroupId uint64 `json:"incidentGroupId"`
	DestinationId   uint64 `json:"destinationId"`
	Status          string `json:"status"`
	Auto            bool   `json:"auto"`
	Caption         string `json:"caption"`
	ExternalPostId  string `json:"externalPostId"`
	Permalink       string `json:"permalink"`
	Error           string `json:"error"`
	PostedBy        string `json:"postedBy"`
	CreatedAt       int64  `json:"createdAt"`
	PostedAt        int64  `json:"postedAt"`
}

// socialPostContent is what a publisher sends.
type socialPostContent struct {
	Caption   string
	Link      string
	Image     []byte // PNG
	ImageName string
}

type socialPublishResult struct {
	ExternalId string
	Permalink  string
}

// socialPublisher posts to one platform.
type socialPublisher interface {
	Platform() string
	Publish(ctx context.Context, dest *SocialDestination, content socialPostContent) (socialPublishResult, error)
}

var socialPublishers = map[string]socialPublisher{}

func registerSocialPublisher(p socialPublisher) {
	socialPublishers[p.Platform()] = p
}

func migrateSocialPosting(db *Database) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS "socialDestinations" (
			"socialDestinationId" bigserial NOT NULL PRIMARY KEY,
			"platform" text NOT NULL,
			"label" text NOT NULL DEFAULT '',
			"externalId" text NOT NULL,
			"picture" text NOT NULL DEFAULT '',
			"token" text NOT NULL DEFAULT '',
			"systemIds" text NOT NULL DEFAULT '[]',
			"enabled" boolean NOT NULL DEFAULT true,
			"autoPost" boolean NOT NULL DEFAULT false,
			"autoMinSeverity" text NOT NULL DEFAULT 'high',
			"autoDelayMinutes" integer NOT NULL DEFAULT 5,
			"autoSince" bigint NOT NULL DEFAULT 0,
			"captionTemplate" text NOT NULL DEFAULT '',
			"createdAt" bigint NOT NULL DEFAULT 0,
			UNIQUE ("platform", "externalId")
		)`,
		`CREATE TABLE IF NOT EXISTS "socialPosts" (
			"socialPostId" bigserial NOT NULL PRIMARY KEY,
			"incidentGroupId" bigint NOT NULL REFERENCES "incidentGroups" ("incidentGroupId") ON DELETE CASCADE,
			"socialDestinationId" bigint NOT NULL REFERENCES "socialDestinations" ("socialDestinationId") ON DELETE CASCADE,
			"status" text NOT NULL,
			"auto" boolean NOT NULL DEFAULT false,
			"caption" text NOT NULL DEFAULT '',
			"externalPostId" text NOT NULL DEFAULT '',
			"permalink" text NOT NULL DEFAULT '',
			"error" text NOT NULL DEFAULT '',
			"postedBy" text NOT NULL DEFAULT '',
			"createdAt" bigint NOT NULL,
			"postedAt" bigint NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS "socialPosts_incident_idx" ON "socialPosts" ("incidentGroupId")`,
		`CREATE INDEX IF NOT EXISTS "socialPosts_created_idx" ON "socialPosts" ("createdAt")`,
		`CREATE TABLE IF NOT EXISTS "socialSettings" (
			"key" text NOT NULL PRIMARY KEY,
			"value" text NOT NULL DEFAULT ''
		)`,
	}
	for _, q := range queries {
		if _, err := db.Sql.Exec(q); err != nil {
			return fmt.Errorf("migrateSocialPosting: %w", err)
		}
	}
	return nil
}

// SocialPosting holds the destinations and posts incidents to them.
type SocialPosting struct {
	controller   *Controller
	mutex        sync.Mutex
	destinations []*SocialDestination
	// posting serializes publishes so one incident is never posted twice
	// to a destination by a manual and an auto post racing.
	posting sync.Mutex
	oauth   *socialOAuthStates
}

func NewSocialPosting(controller *Controller) *SocialPosting {
	return &SocialPosting{controller: controller, oauth: newSocialOAuthStates()}
}

const socialDestinationSelect = `SELECT "socialDestinationId", "platform", "label", "externalId", "picture", "token",
	"systemIds", "enabled", "autoPost", "autoMinSeverity", "autoDelayMinutes", "autoSince", "captionTemplate", "createdAt"
	FROM "socialDestinations"`

func (sp *SocialPosting) Read() error {
	rows, err := sp.controller.Database.Sql.Query(socialDestinationSelect + ` ORDER BY "label", "socialDestinationId"`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var list []*SocialDestination
	for rows.Next() {
		d := &SocialDestination{}
		var systems string
		if err := rows.Scan(&d.Id, &d.Platform, &d.Label, &d.ExternalId, &d.Picture, &d.Token, &systems,
			&d.Enabled, &d.AutoPost, &d.AutoMinSeverity, &d.AutoDelayMinutes, &d.AutoSince, &d.CaptionTemplate, &d.CreatedAt); err != nil {
			return err
		}
		_ = json.Unmarshal([]byte(systems), &d.SystemIds)
		list = append(list, d)
	}
	sp.mutex.Lock()
	sp.destinations = list
	sp.mutex.Unlock()
	return rows.Err()
}

// Destinations returns copies, safe to change.
func (sp *SocialPosting) Destinations() []SocialDestination {
	sp.mutex.Lock()
	defer sp.mutex.Unlock()
	out := make([]SocialDestination, 0, len(sp.destinations))
	for _, d := range sp.destinations {
		c := *d
		c.SystemIds = append([]uint64{}, d.SystemIds...)
		out = append(out, c)
	}
	return out
}

func (sp *SocialPosting) Destination(id uint64) (SocialDestination, bool) {
	for _, d := range sp.Destinations() {
		if d.Id == id {
			return d, true
		}
	}
	return SocialDestination{}, false
}

func (sp *SocialPosting) hasEnabledDestination() bool {
	for _, d := range sp.Destinations() {
		if d.Enabled {
			return true
		}
	}
	return false
}

// CanPost reports whether a scanner user may post incidents: system admins and
// roles with the social.post permission, once a destination is connected.
func (sp *SocialPosting) CanPost(user *User) bool {
	if sp == nil || user == nil || !sp.hasEnabledDestination() {
		return false
	}
	return user.SystemAdmin || sp.controller.AdminRoles.UserCan(user.Id, socialPermission)
}

// UpdateDestination saves the editable settings of a destination.
func (sp *SocialPosting) UpdateDestination(d SocialDestination) (SocialDestination, error) {
	cur, ok := sp.Destination(d.Id)
	if !ok {
		return SocialDestination{}, errors.New("destination not found")
	}
	d.AutoMinSeverity = normalizeSocialSeverity(d.AutoMinSeverity)
	if d.AutoDelayMinutes > 24*60 {
		d.AutoDelayMinutes = 24 * 60
	}
	if len(d.CaptionTemplate) > socialCaptionMax {
		d.CaptionTemplate = d.CaptionTemplate[:socialCaptionMax]
	}
	d.Label = strings.TrimSpace(d.Label)
	if d.Label == "" {
		d.Label = cur.Label
	}
	d.AutoSince = cur.AutoSince
	if d.AutoPost && !cur.AutoPost {
		d.AutoSince = time.Now().UnixMilli()
	}
	systems, _ := json.Marshal(nonNilUint64s(d.SystemIds))
	_, err := sp.controller.Database.Sql.Exec(`UPDATE "socialDestinations" SET "label" = $2, "systemIds" = $3,
		"enabled" = $4, "autoPost" = $5, "autoMinSeverity" = $6, "autoDelayMinutes" = $7, "autoSince" = $8,
		"captionTemplate" = $9 WHERE "socialDestinationId" = $1`,
		d.Id, d.Label, string(systems), d.Enabled, d.AutoPost, d.AutoMinSeverity, d.AutoDelayMinutes, d.AutoSince, d.CaptionTemplate)
	if err != nil {
		return SocialDestination{}, err
	}
	if err := sp.Read(); err != nil {
		return SocialDestination{}, err
	}
	saved, _ := sp.Destination(d.Id)
	return saved, nil
}

// upsertConnected adds an account returned by a platform sign-in, or refreshes
// the name, picture and token of one already connected. Routing is kept.
func (sp *SocialPosting) upsertConnected(platform, externalId, label, picture, token string) (bool, error) {
	var existing uint64
	err := sp.controller.Database.Sql.QueryRow(`SELECT "socialDestinationId" FROM "socialDestinations"
		WHERE "platform" = $1 AND "externalId" = $2`, platform, externalId).Scan(&existing)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if existing > 0 {
		_, err = sp.controller.Database.Sql.Exec(`UPDATE "socialDestinations" SET "label" = $2, "picture" = $3, "token" = $4
			WHERE "socialDestinationId" = $1`, existing, label, picture, token)
		return false, err
	}
	_, err = sp.controller.Database.Sql.Exec(`INSERT INTO "socialDestinations"
		("platform", "externalId", "label", "picture", "token", "createdAt") VALUES ($1, $2, $3, $4, $5, $6)`,
		platform, externalId, label, picture, token, time.Now().UnixMilli())
	return err == nil, err
}

func (sp *SocialPosting) DeleteDestination(id uint64) error {
	if _, err := sp.controller.Database.Sql.Exec(`DELETE FROM "socialDestinations" WHERE "socialDestinationId" = $1`, id); err != nil {
		return err
	}
	return sp.Read()
}

// ---------------------------------------------------------------------------
// Settings (platform app credentials)

func (sp *SocialPosting) setting(key string) string {
	var v string
	_ = sp.controller.Database.Sql.QueryRow(`SELECT "value" FROM "socialSettings" WHERE "key" = $1`, key).Scan(&v)
	return v
}

func (sp *SocialPosting) setSetting(key, value string) error {
	_, err := sp.controller.Database.Sql.Exec(`INSERT INTO "socialSettings" ("key", "value") VALUES ($1, $2)
		ON CONFLICT ("key") DO UPDATE SET "value" = EXCLUDED."value"`, key, value)
	return err
}

// ---------------------------------------------------------------------------
// Captions and links

var socialPlaceholderRe = regexp.MustCompile(`\{([a-zA-Z]+)\}`)

// socialCaptionKeys are the placeholders a caption template may use; any
// other {word} is left as typed.
var socialCaptionKeys = map[string]bool{
	"title": true, "address": true, "units": true, "system": true, "time": true,
	"date": true, "number": true, "severity": true, "updates": true, "link": true,
}

// socialCaption fills a caption template. A line whose placeholders are all
// empty is dropped, and separators left dangling by an empty value are trimmed.
func socialCaption(tmpl string, values map[string]string) string {
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(tmpl, "\r\n", "\n"), "\n") {
		names := socialPlaceholderRe.FindAllStringSubmatch(line, -1)
		if len(names) > 0 {
			filled := 0
			for _, m := range names {
				key := strings.ToLower(m[1])
				if !socialCaptionKeys[key] || strings.TrimSpace(values[key]) != "" {
					filled++
				}
			}
			if filled == 0 {
				continue
			}
		}
		line = socialPlaceholderRe.ReplaceAllStringFunc(line, func(m string) string {
			key := strings.ToLower(m[1 : len(m)-1])
			if !socialCaptionKeys[key] {
				return m
			}
			return values[key]
		})
		out = append(out, tidySocialLine(line))
	}
	text := strings.TrimSpace(strings.Join(out, "\n"))
	for strings.Contains(text, "\n\n\n") {
		text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
	}
	if len(text) > socialCaptionMax {
		text = text[:socialCaptionMax]
	}
	return text
}

var socialSeparators = []string{" · ", " - ", " — ", " | ", ", "}

func tidySocialLine(line string) string {
	line = strings.TrimRight(line, " ")
	for changed := true; changed; {
		changed = false
		for _, sep := range socialSeparators {
			for strings.Contains(line, sep+strings.TrimSpace(sep)+" ") || strings.Contains(line, sep+sep) {
				line = strings.ReplaceAll(line, sep+sep, sep)
				line = strings.ReplaceAll(line, sep+strings.TrimSpace(sep)+" ", sep)
				changed = true
			}
			trimmed := strings.TrimSpace(sep)
			if strings.HasSuffix(line, trimmed) && len(line) > len(trimmed) {
				line = strings.TrimRight(strings.TrimSuffix(line, trimmed), " ")
				changed = true
			}
			if strings.HasPrefix(line, sep) {
				line = strings.TrimPrefix(line, sep)
				changed = true
			}
		}
	}
	return line
}

// socialIncidentLink opens the scanner on the incident.
func socialIncidentLink(baseUrl string, incidentId uint64) string {
	baseUrl = strings.TrimRight(strings.TrimSpace(baseUrl), "/")
	if baseUrl == "" {
		return ""
	}
	return fmt.Sprintf("%s/?incident=%d", baseUrl, incidentId)
}

func (sp *SocialPosting) baseUrl() string {
	opts := sp.controller.Options
	opts.mutex.Lock()
	defer opts.mutex.Unlock()
	return strings.TrimSpace(opts.BaseUrl)
}

func (sp *SocialPosting) captionValues(row *incidentGroupRow, link string) map[string]string {
	loc := sp.controller.Options.Location()
	started := time.UnixMilli(row.StartedAt).In(loc)
	return map[string]string{
		"title":    row.Title,
		"address":  row.Address,
		"units":    strings.Join(row.Units, ", "),
		"system":   row.SystemLabel,
		"time":     started.Format("3:04 PM"),
		"date":     started.Format("Jan 2"),
		"number":   row.Number,
		"severity": strings.ToUpper(row.Severity),
		"updates":  fmt.Sprintf("%d", maxInt(row.CallCount-1, 0)),
		"link":     link,
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func nonNilUint64s(v []uint64) []uint64 {
	if v == nil {
		return []uint64{}
	}
	return v
}

// ---------------------------------------------------------------------------
// Severity

var socialSeverityRank = map[string]int{"low": 1, "moderate": 2, "high": 3}

func normalizeSocialSeverity(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if _, ok := socialSeverityRank[s]; ok {
		return s
	}
	return "high"
}

func socialSeverityMeets(severity, min string) bool {
	return socialSeverityRank[strings.ToLower(severity)] >= socialSeverityRank[normalizeSocialSeverity(min)]
}

// ---------------------------------------------------------------------------
// Posting

// SocialPostRequest is one post of an incident to some destinations.
type SocialPostRequest struct {
	IncidentId     uint64
	DestinationIds []uint64
	// Captions overrides the template per destination id.
	Captions map[uint64]string
	// Force posts again to a destination the incident was already posted to.
	Force bool
	Auto  bool
	Actor string
	// BaseUrl is used for the link when the server has none configured.
	BaseUrl string
}

type SocialPostOutcome struct {
	DestinationId uint64            `json:"destinationId"`
	Label         string            `json:"label"`
	Status        string            `json:"status"`
	Error         string            `json:"error,omitempty"`
	Post          *SocialPostRecord `json:"post,omitempty"`
}

func (sp *SocialPosting) linkFor(row *incidentGroupRow, fallbackBase string) string {
	base := sp.baseUrl()
	if base == "" {
		base = fallbackBase
	}
	return socialIncidentLink(base, row.Id)
}

// Preview builds the caption and link one destination would post.
func (sp *SocialPosting) Preview(row *incidentGroupRow, dest SocialDestination, fallbackBase string) (caption, link string) {
	link = sp.linkFor(row, fallbackBase)
	return socialCaption(dest.template(), sp.captionValues(row, link)), link
}

func (sp *SocialPosting) Post(req SocialPostRequest) ([]SocialPostOutcome, error) {
	row, err := sp.controller.IncidentGroups.loadGroupRow(req.IncidentId)
	if err != nil || row == nil {
		return nil, errors.New("incident not found")
	}
	sp.posting.Lock()
	defer sp.posting.Unlock()

	var image []byte
	var outcomes []SocialPostOutcome
	for _, id := range req.DestinationIds {
		dest, ok := sp.Destination(id)
		out := SocialPostOutcome{DestinationId: id, Label: dest.Label}
		switch {
		case !ok:
			out.Status, out.Error = socialPostFailed, "destination not found"
		case !dest.Enabled:
			out.Status, out.Error = socialPostFailed, "destination is turned off"
		case socialPublishers[dest.Platform] == nil:
			out.Status, out.Error = socialPostFailed, "platform not supported: "+dest.Platform
		case !req.Force && sp.alreadyPosted(row.Id, dest.Id):
			out.Status, out.Error = "skipped", "already posted"
		}
		if out.Status != "" {
			outcomes = append(outcomes, out)
			continue
		}
		if image == nil {
			image, err = sp.controller.renderIncidentGraphic(row)
			if err != nil {
				return nil, fmt.Errorf("graphic: %w", err)
			}
		}
		caption, link := sp.Preview(row, dest, req.BaseUrl)
		if c, ok := req.Captions[dest.Id]; ok && strings.TrimSpace(c) != "" {
			caption = strings.TrimSpace(c)
			if len(caption) > socialCaptionMax {
				caption = caption[:socialCaptionMax]
			}
		}
		rec := sp.publishOne(row, dest, socialPostContent{
			Caption: caption, Link: link, Image: image, ImageName: fmt.Sprintf("incident-%d.png", row.Id),
		}, req.Auto, req.Actor)
		out.Status, out.Error, out.Post = rec.Status, rec.Error, rec
		outcomes = append(outcomes, out)
	}
	return outcomes, nil
}

func (sp *SocialPosting) publishOne(row *incidentGroupRow, dest SocialDestination, content socialPostContent, auto bool, actor string) *SocialPostRecord {
	now := time.Now().UnixMilli()
	rec := &SocialPostRecord{IncidentGroupId: row.Id, DestinationId: dest.Id, Status: socialPostPending,
		Auto: auto, Caption: content.Caption, PostedBy: actor, CreatedAt: now}
	db := sp.controller.Database.Sql
	if err := db.QueryRow(`INSERT INTO "socialPosts" ("incidentGroupId", "socialDestinationId", "status", "auto",
		"caption", "postedBy", "createdAt") VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING "socialPostId"`,
		rec.IncidentGroupId, rec.DestinationId, rec.Status, rec.Auto, rec.Caption, rec.PostedBy, rec.CreatedAt).Scan(&rec.Id); err != nil {
		rec.Status, rec.Error = socialPostFailed, "could not record the post"
		return rec
	}

	ctx, cancel := context.WithTimeout(context.Background(), socialPublishTimeout)
	res, err := socialPublishers[dest.Platform].Publish(ctx, &dest, content)
	cancel()
	if err != nil {
		rec.Status, rec.Error = socialPostFailed, err.Error()
	} else {
		rec.Status, rec.ExternalPostId, rec.Permalink, rec.PostedAt = socialPostPosted, res.ExternalId, res.Permalink, time.Now().UnixMilli()
	}
	_, _ = db.Exec(`UPDATE "socialPosts" SET "status" = $2, "externalPostId" = $3, "permalink" = $4, "error" = $5, "postedAt" = $6
		WHERE "socialPostId" = $1`, rec.Id, rec.Status, rec.ExternalPostId, rec.Permalink, rec.Error, rec.PostedAt)

	how := "posted"
	if auto {
		how = "auto-posted"
	}
	if err != nil {
		sp.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("social: %s incident %s to %s %q failed: %v", actorOr(actor), row.Number, dest.Platform, dest.Label, err))
	} else {
		sp.controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("social: %s %s incident %s to %s %q", actorOr(actor), how, row.Number, dest.Platform, dest.Label))
	}
	return rec
}

func actorOr(actor string) string {
	if actor == "" {
		return "auto"
	}
	return actor
}

func (sp *SocialPosting) alreadyPosted(incidentId, destId uint64) bool {
	var n int
	_ = sp.controller.Database.Sql.QueryRow(`SELECT COUNT(*) FROM "socialPosts" WHERE "incidentGroupId" = $1
		AND "socialDestinationId" = $2 AND "status" IN ('posted', 'pending')`, incidentId, destId).Scan(&n)
	return n > 0
}

const socialPostSelect = `SELECT "socialPostId", "incidentGroupId", "socialDestinationId", "status", "auto", "caption",
	"externalPostId", "permalink", "error", "postedBy", "createdAt", "postedAt" FROM "socialPosts"`

func scanSocialPost(rows interface{ Scan(...any) error }) (*SocialPostRecord, error) {
	p := &SocialPostRecord{}
	err := rows.Scan(&p.Id, &p.IncidentGroupId, &p.DestinationId, &p.Status, &p.Auto, &p.Caption,
		&p.ExternalPostId, &p.Permalink, &p.Error, &p.PostedBy, &p.CreatedAt, &p.PostedAt)
	return p, err
}

func (sp *SocialPosting) postsWhere(where string, args ...any) ([]*SocialPostRecord, error) {
	rows, err := sp.controller.Database.Sql.Query(socialPostSelect+" "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*SocialPostRecord
	for rows.Next() {
		p, err := scanSocialPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (sp *SocialPosting) PostsForIncident(id uint64) ([]*SocialPostRecord, error) {
	return sp.postsWhere(`WHERE "incidentGroupId" = $1 ORDER BY "createdAt" DESC`, id)
}

func (sp *SocialPosting) RecentPosts(limit int) ([]*SocialPostRecord, error) {
	return sp.postsWhere(`ORDER BY "createdAt" DESC LIMIT $1`, limit)
}

// ---------------------------------------------------------------------------
// Auto-post

// RunAuto posts incidents to destinations with auto-post on, forever.
func (sp *SocialPosting) RunAuto() {
	if sp == nil {
		return
	}
	ticker := time.NewTicker(socialAutoScanInterval)
	defer ticker.Stop()
	for range ticker.C {
		sp.autoPostDue(time.Now())
	}
}

// autoCandidate is an incident due for auto-post to one destination.
type autoCandidate struct {
	incidentId uint64
	destId     uint64
}

// socialAutoDue reports whether an incident is ready to auto-post to dest at
// now: routed system, severity, the destination's delay and the system's
// listening delay both passed, and it started after auto-post was turned on.
func socialAutoDue(dest SocialDestination, row *incidentGroupRow, systemDelayMinutes uint, now time.Time) bool {
	if !dest.Enabled || !dest.AutoPost || !dest.routes(row.SystemId) {
		return false
	}
	if row.StartedAt < dest.AutoSince || !socialSeverityMeets(row.Severity, dest.AutoMinSeverity) {
		return false
	}
	wait := dest.AutoDelayMinutes
	if systemDelayMinutes > wait {
		wait = systemDelayMinutes
	}
	return now.UnixMilli() >= row.StartedAt+int64(wait)*60000
}

func (sp *SocialPosting) autoPostDue(now time.Time) {
	var auto []SocialDestination
	for _, d := range sp.Destinations() {
		if d.Enabled && d.AutoPost && len(d.SystemIds) > 0 {
			auto = append(auto, d)
		}
	}
	if len(auto) == 0 || sp.controller.IncidentGroups == nil || !sp.controller.IncidentGroups.settings().Enabled {
		return
	}
	since := now.Add(-socialAutoLookback).UnixMilli()
	// Any earlier attempt (manual or auto, posted or failed) settles an
	// incident for a destination: auto-post never retries or doubles up.
	tried := map[autoCandidate]bool{}
	prior, err := sp.controller.Database.Sql.Query(`SELECT p."incidentGroupId", p."socialDestinationId" FROM "socialPosts" p
		JOIN "incidentGroups" g ON g."incidentGroupId" = p."incidentGroupId" WHERE g."startedAt" >= $1`, since)
	if err != nil {
		sp.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("social auto-post: %v", err))
		return
	}
	for prior.Next() {
		var c autoCandidate
		if prior.Scan(&c.incidentId, &c.destId) == nil {
			tried[c] = true
		}
	}
	prior.Close()

	rows, err := sp.controller.Database.Sql.Query(incidentGroupRowSelect+` WHERE g."startedAt" >= $1 ORDER BY g."startedAt"`, since)
	if err != nil {
		sp.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("social auto-post: %v", err))
		return
	}
	var due []autoCandidate
	for rows.Next() {
		row, err := scanIncidentGroupRow(rows)
		if err != nil {
			break
		}
		delay := sp.systemDelay(row)
		for _, d := range auto {
			c := autoCandidate{incidentId: row.Id, destId: d.Id}
			if !tried[c] && socialAutoDue(d, row, delay, now) {
				due = append(due, c)
			}
		}
	}
	rows.Close()

	byIncident := map[uint64][]uint64{}
	var order []uint64
	for _, c := range due {
		if _, ok := byIncident[c.incidentId]; !ok {
			order = append(order, c.incidentId)
		}
		byIncident[c.incidentId] = append(byIncident[c.incidentId], c.destId)
	}
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	for _, id := range order {
		if _, err := sp.Post(SocialPostRequest{IncidentId: id, DestinationIds: byIncident[id], Auto: true}); err != nil {
			sp.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("social auto-post incident %d: %v", id, err))
		}
	}
}

// systemDelay is the listening delay on the incident's dispatch call, so an
// auto-post never gets ahead of what delayed listeners can hear.
func (sp *SocialPosting) systemDelay(row *incidentGroupRow) uint {
	system, ok := sp.controller.Systems.GetSystemById(row.SystemId)
	if !ok {
		return 0
	}
	call := &Call{System: system, Timestamp: time.UnixMilli(row.DispatchTimestamp)}
	if tg, ok := system.Talkgroups.GetTalkgroupById(row.DispatchTalkgroupId); ok {
		call.Talkgroup = tg
	}
	return sp.controller.Delayer.getSystemDelay(call)
}
