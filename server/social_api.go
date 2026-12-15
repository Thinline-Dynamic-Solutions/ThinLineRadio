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

// Social posting HTTP API.
//
// /api/social/...        posting: the admin console (admin token) and scanner
//                        users with the social.post permission
// /api/admin/social/...  setup: system admins only (app keys, pages, routing,
//                        auto-post, history)

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func requestBaseUrl(r *http.Request) string {
	scheme, host := getSchemeAndHost(r)
	if host == "" {
		return ""
	}
	return scheme + "://" + host
}

// socialBaseUrl is the server's public URL, or the one this request came in on.
func (sp *SocialPosting) socialBaseUrl(r *http.Request) string {
	if b := sp.baseUrl(); b != "" {
		return strings.TrimRight(b, "/")
	}
	return requestBaseUrl(r)
}

// ---------------------------------------------------------------------------
// Posting (admin console and permitted scanner users)

// socialClient resolves who is posting, or writes an error.
func (api *Api) socialClient(w http.ResponseWriter, r *http.Request) (*Client, string) {
	client := api.getClient(r)
	if client == nil || (client.User == nil && !client.IsAdmin) {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return nil, ""
	}
	if api.Controller.SocialPosting == nil || api.Controller.IncidentGroups == nil {
		api.exitWithError(w, http.StatusNotFound, "social posting is not available")
		return nil, ""
	}
	if api.isAdmin(client) {
		return client, "admin"
	}
	if !(client.User.SystemAdmin || api.Controller.AdminRoles.UserCan(client.User.Id, socialPermission)) {
		api.exitWithError(w, http.StatusForbidden, "you don't have permission to post incidents")
		return nil, ""
	}
	return client, client.User.Email
}

// socialIncident loads an incident the poster may see.
func (api *Api) socialIncident(w http.ResponseWriter, client *Client, raw string) *incidentGroupRow {
	id, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil || id == 0 {
		api.exitWithError(w, http.StatusBadRequest, "invalid incident id")
		return nil
	}
	row, err := api.Controller.IncidentGroups.loadGroupRow(id)
	if err != nil || row == nil {
		api.exitWithError(w, http.StatusNotFound, "incident not found")
		return nil
	}
	if !api.isAdmin(client) && !api.incidentRowVisible(client.User, row) {
		api.exitWithError(w, http.StatusNotFound, "incident not found")
		return nil
	}
	return row
}

func writeSocialJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// SocialHandler serves /api/social/...
func (api *Api) SocialHandler(w http.ResponseWriter, r *http.Request) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/social"), "/")
	if path == "facebook/callback" {
		api.facebookCallback(w, r)
		return
	}
	client, actor := api.socialClient(w, r)
	if client == nil {
		return
	}
	sp := api.Controller.SocialPosting
	switch {
	case path == "destinations" && r.Method == http.MethodGet:
		row := api.socialIncident(w, client, r.URL.Query().Get("incident"))
		if row == nil {
			return
		}
		posts, _ := sp.PostsForIncident(row.Id)
		var list []map[string]any
		for _, d := range sp.Destinations() {
			if !d.Enabled {
				continue
			}
			caption, link := sp.Preview(row, d, requestBaseUrl(r))
			var last *SocialPostRecord
			for _, p := range posts {
				if p.DestinationId == d.Id {
					last = p
					break
				}
			}
			list = append(list, map[string]any{
				"id": d.Id, "platform": d.Platform, "label": d.Label, "picture": d.Picture,
				"routed": d.routes(row.SystemId), "caption": caption, "link": link, "lastPost": last,
			})
		}
		if list == nil {
			list = []map[string]any{}
		}
		writeSocialJSON(w, http.StatusOK, map[string]any{"destinations": list, "posts": posts})

	case strings.HasPrefix(path, "graphic/") && r.Method == http.MethodGet:
		row := api.socialIncident(w, client, strings.TrimSuffix(strings.TrimPrefix(path, "graphic/"), ".png"))
		if row == nil {
			return
		}
		png, err := api.Controller.renderIncidentGraphic(row)
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, "could not draw the graphic")
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(png)

	case path == "post" && r.Method == http.MethodPost:
		var body struct {
			IncidentId     uint64            `json:"incidentId"`
			DestinationIds []uint64          `json:"destinationIds"`
			Captions       map[string]string `json:"captions"`
			Force          bool              `json:"force"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body); err != nil {
			api.exitWithError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		row := api.socialIncident(w, client, strconv.FormatUint(body.IncidentId, 10))
		if row == nil {
			return
		}
		if len(body.DestinationIds) == 0 {
			api.exitWithError(w, http.StatusBadRequest, "choose at least one page")
			return
		}
		captions := map[uint64]string{}
		for k, v := range body.Captions {
			if id, err := strconv.ParseUint(k, 10, 64); err == nil {
				captions[id] = v
			}
		}
		outcomes, err := sp.Post(SocialPostRequest{
			IncidentId: row.Id, DestinationIds: body.DestinationIds, Captions: captions,
			Force: body.Force, Actor: actor, BaseUrl: requestBaseUrl(r),
		})
		if err != nil {
			api.exitWithError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeSocialJSON(w, http.StatusOK, map[string]any{"results": outcomes})

	default:
		http.NotFound(w, r)
	}
}

// facebookCallback is where Facebook sends the admin's browser back after
// Connect with Facebook. The one-time state ties it to the admin who started.
func (api *Api) facebookCallback(w http.ResponseWriter, r *http.Request) {
	sp := api.Controller.SocialPosting
	q := r.URL.Query()
	back := func(params string) {
		http.Redirect(w, r, "/admin?social="+params, http.StatusFound)
	}
	if e := q.Get("error"); e != "" {
		// The admin pressed Cancel; drop the state.
		sp.oauth.take(q.Get("state"))
		back("cancelled")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	added, updated, err := sp.FacebookCallback(ctx, q.Get("state"), q.Get("code"))
	if err != nil {
		api.Controller.Logs.LogEvent(LogLevelWarn, "social: Connect with Facebook failed: "+err.Error())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `<!DOCTYPE html><meta charset="utf-8"><title>Connect with Facebook</title>
<body style="font:16px system-ui;padding:40px;max-width:640px"><h2>Could not connect Facebook</h2><p>%s</p>
<p><a href="/admin">Back to admin</a></p></body>`, html.EscapeString(err.Error()))
		return
	}
	api.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("social: Facebook connected, %d page(s) added, %d refreshed", added, updated))
	back(fmt.Sprintf("connected&added=%d&updated=%d", added, updated))
}

// ---------------------------------------------------------------------------
// Setup (system admins)

type socialDestinationJSON struct {
	SocialDestination
	Connected bool `json:"connected"`
}

func (admin *Admin) SocialAdminHandler(w http.ResponseWriter, r *http.Request) {
	if !admin.requireFullAdmin(w, r) {
		return
	}
	sp := admin.Controller.SocialPosting
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/social"), "/")
	switch {
	case path == "settings" && r.Method == http.MethodGet:
		writeAdminJSON(w, http.StatusOK, admin.socialSettingsJSON(r))

	case path == "settings" && r.Method == http.MethodPut:
		var body struct {
			FacebookAppId     *string `json:"facebookAppId"`
			FacebookAppSecret *string `json:"facebookAppSecret"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
			return
		}
		if body.FacebookAppId != nil {
			_ = sp.setSetting(socialSettingFacebookAppId, strings.TrimSpace(*body.FacebookAppId))
		}
		// A blank secret keeps the stored one; the form never sees it.
		if body.FacebookAppSecret != nil && strings.TrimSpace(*body.FacebookAppSecret) != "" {
			_ = sp.setSetting(socialSettingFacebookAppSecret, strings.TrimSpace(*body.FacebookAppSecret))
		}
		writeAdminJSON(w, http.StatusOK, admin.socialSettingsJSON(r))

	case path == "destinations" && r.Method == http.MethodGet:
		list := []socialDestinationJSON{}
		for _, d := range sp.Destinations() {
			list = append(list, socialDestinationJSON{SocialDestination: d, Connected: d.Token != ""})
		}
		writeAdminJSON(w, http.StatusOK, map[string]any{"destinations": list, "defaultCaption": defaultSocialCaptionTemplate})

	case strings.HasPrefix(path, "destinations/"):
		id, err := strconv.ParseUint(strings.TrimPrefix(path, "destinations/"), 10, 64)
		if err != nil {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid id"})
			return
		}
		switch r.Method {
		case http.MethodPut:
			var d SocialDestination
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&d); err != nil {
				writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
				return
			}
			d.Id = id
			saved, err := sp.UpdateDestination(d)
			if err != nil {
				writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			writeAdminJSON(w, http.StatusOK, socialDestinationJSON{SocialDestination: saved, Connected: saved.Token != ""})
		case http.MethodDelete:
			if err := sp.DeleteDestination(id); err != nil {
				writeAdminJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			writeAdminJSON(w, http.StatusOK, map[string]bool{"ok": true})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}

	case path == "facebook/connect" && r.Method == http.MethodPost:
		u, err := sp.FacebookConnectURL(sp.socialBaseUrl(r))
		if err != nil {
			writeAdminJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeAdminJSON(w, http.StatusOK, map[string]string{"url": u})

	case path == "incidents" && r.Method == http.MethodGet:
		// Recent incidents to post from the admin console, newest first.
		since := time.Now().Add(-48 * time.Hour).UnixMilli()
		rows, err := admin.Controller.Database.Sql.Query(incidentGroupRowSelect+
			` WHERE g."startedAt" >= $1 ORDER BY g."startedAt" DESC LIMIT 100`, since)
		if err != nil {
			writeAdminJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		posted := map[uint64]int{}
		if pr, err := admin.Controller.Database.Sql.Query(`SELECT "incidentGroupId", COUNT(*) FROM "socialPosts"
			WHERE "status" = 'posted' AND "createdAt" >= $1 GROUP BY "incidentGroupId"`, since); err == nil {
			for pr.Next() {
				var id uint64
				var n int
				if pr.Scan(&id, &n) == nil {
					posted[id] = n
				}
			}
			pr.Close()
		}
		out := []map[string]any{}
		for rows.Next() {
			row, err := scanIncidentGroupRow(rows)
			if err != nil {
				break
			}
			out = append(out, map[string]any{"id": row.Id, "number": row.Number, "title": row.Title,
				"address": row.Address, "system": row.SystemLabel, "systemId": row.SystemId, "severity": row.Severity,
				"kind": row.Kind, "units": row.Units, "startedAt": row.StartedAt, "postedCount": posted[row.Id]})
		}
		writeAdminJSON(w, http.StatusOK, map[string]any{"incidents": out})

	case path == "posts" && r.Method == http.MethodGet:
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 200 {
			limit = 50
		}
		posts, err := sp.RecentPosts(limit)
		if err != nil {
			writeAdminJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		out := []map[string]any{}
		for _, p := range posts {
			item := map[string]any{"post": p}
			if row, _ := admin.Controller.IncidentGroups.loadGroupRow(p.IncidentGroupId); row != nil {
				item["incident"] = map[string]any{"id": row.Id, "number": row.Number, "title": row.Title,
					"address": row.Address, "system": row.SystemLabel, "severity": row.Severity}
			}
			if d, ok := sp.Destination(p.DestinationId); ok {
				item["destination"] = map[string]any{"id": d.Id, "label": d.Label, "platform": d.Platform}
			}
			out = append(out, item)
		}
		writeAdminJSON(w, http.StatusOK, map[string]any{"posts": out})

	default:
		http.NotFound(w, r)
	}
}

func (admin *Admin) socialSettingsJSON(r *http.Request) map[string]any {
	sp := admin.Controller.SocialPosting
	base := sp.socialBaseUrl(r)
	return map[string]any{
		"facebookAppId":        sp.setting(socialSettingFacebookAppId),
		"facebookAppSecretSet": strings.TrimSpace(sp.setting(socialSettingFacebookAppSecret)) != "",
		"facebookRedirectUri":  facebookRedirectUri(base),
		"baseUrl":              sp.baseUrl(),
		"baseUrlFromRequest":   sp.baseUrl() == "",
		"incidentLinkExample":  socialIncidentLink(base, 123),
		"groupingEnabled":      admin.Controller.IncidentGroups != nil && admin.Controller.IncidentGroups.settings().Enabled,
	}
}
