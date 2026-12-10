// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	incidentGroupsDefaultLimit = 200
	incidentGroupsMaxLimit     = 1000
	incidentNearbyWindowMs     = int64(6 * 60 * 60 * 1000)
	incidentNearbyLimit        = 8
	incidentHistoryLimit       = 25
)

// incidentGroupsClient resolves the listener for an incident request: signed
// in, with the map feature, and with incident grouping switched on.
func (api *Api) incidentGroupsClient(w http.ResponseWriter, r *http.Request) *Client {
	if r.Method != http.MethodGet {
		api.exitWithError(w, http.StatusMethodNotAllowed, "GET only")
		return nil
	}
	client := api.getClient(r)
	if client == nil || client.User == nil {
		api.exitWithError(w, http.StatusUnauthorized, "unauthorized")
		return nil
	}
	if !api.Controller.clientHasFeature(client, "map") {
		api.exitWithError(w, http.StatusForbidden, "map not available for your group")
		return nil
	}
	if api.Controller.IncidentGroups == nil || !api.Controller.IncidentGroups.settings().Enabled {
		api.exitWithError(w, http.StatusNotFound, "incident grouping is off")
		return nil
	}
	return client
}

// incidentCallVisible reports whether user may see a call of systemId /
// talkgroupId heard at timestampMs, including its transcript.
func (api *Api) incidentCallVisible(user *User, systemId, talkgroupId uint64, timestampMs int64) bool {
	system, ok := api.Controller.Systems.GetSystemById(systemId)
	if !ok {
		return false
	}
	talkgroup, ok := system.Talkgroups.GetTalkgroupById(talkgroupId)
	if !ok {
		return false
	}
	call := &Call{System: system, Talkgroup: talkgroup, Timestamp: time.UnixMilli(timestampMs)}
	return api.Controller.userHasAccess(user, call) && api.transcriptReleasedForUser(user, call)
}

func (api *Api) incidentRowVisible(user *User, row *incidentGroupRow) bool {
	if row == nil || row.DispatchTalkgroupId == 0 {
		return false
	}
	return api.incidentCallVisible(user, row.SystemId, row.DispatchTalkgroupId, row.DispatchTimestamp)
}

// IncidentGroupsHandler: GET /api/incident-groups?since=&until=&limit=&systemId=
// lists incidents, newest first.
func (api *Api) IncidentGroupsHandler(w http.ResponseWriter, r *http.Request) {
	client := api.incidentGroupsClient(w, r)
	if client == nil {
		return
	}
	q := r.URL.Query()
	nowMs := time.Now().UnixMilli()
	since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
	until, _ := strconv.ParseInt(q.Get("until"), 10, 64)
	if since <= 0 {
		since = nowMs - 24*60*60*1000
	}
	limit := incidentGroupsDefaultLimit
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 {
		limit = n
	}
	if limit > incidentGroupsMaxLimit {
		limit = incidentGroupsMaxLimit
	}
	where := `WHERE g."lastActivityAt" >= $1`
	args := []any{since}
	if until > 0 {
		args = append(args, until)
		where += fmt.Sprintf(` AND g."startedAt" <= $%d`, len(args))
	}
	if n, err := strconv.ParseUint(q.Get("systemId"), 10, 64); err == nil && n > 0 {
		args = append(args, n)
		where += fmt.Sprintf(` AND g."systemId" = $%d`, len(args))
	}
	rows, err := api.Controller.Database.Sql.Query(incidentGroupRowSelect+" "+where+
		fmt.Sprintf(` ORDER BY g."startedAt" DESC LIMIT %d`, limit), args...)
	if err != nil {
		api.exitWithErrorContext(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	activeMs := api.Controller.IncidentGroups.settings().Windows.ActiveMs
	visible := []*incidentGroupRow{}
	for rows.Next() {
		row, err := scanIncidentGroupRow(rows)
		if err != nil {
			continue
		}
		if !api.incidentRowVisible(client.User, row) {
			continue
		}
		visible = append(visible, row)
	}
	if err := rows.Err(); err != nil {
		api.exitWithErrorContext(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	prior := api.priorIncidentCounts(client.User, visible)
	out := make([]map[string]any, 0, len(visible))
	for _, row := range visible {
		j := row.toJSON(activeMs, nowMs)
		j["priorCount"] = prior[row.Id]
		out = append(out, j)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"incidents": out,
		"meta":      map[string]any{"activeMinutes": activeMs / 60000, "now": nowMs},
	})
}

// priorIncidentCounts counts, for each row, the earlier incidents the user can
// see at the same address on the same system.
func (api *Api) priorIncidentCounts(user *User, rows []*incidentGroupRow) map[uint64]int {
	counts := map[uint64]int{}
	keys := map[string]bool{}
	args := []any{}
	marks := []string{}
	for _, row := range rows {
		if row.AddressKey == "" || keys[row.AddressKey] {
			continue
		}
		keys[row.AddressKey] = true
		args = append(args, row.AddressKey)
		marks = append(marks, fmt.Sprintf("$%d", len(args)))
	}
	if len(marks) == 0 {
		return counts
	}
	q, err := api.Controller.Database.Sql.Query(incidentGroupRowSelect+
		` WHERE g."addressKey" IN (`+strings.Join(marks, ",")+`)`, args...)
	if err != nil {
		return counts
	}
	defer q.Close()
	type seen struct {
		systemId  uint64
		startedAt int64
	}
	byKey := map[string][]seen{}
	for q.Next() {
		p, err := scanIncidentGroupRow(q)
		if err != nil || !api.incidentRowVisible(user, p) {
			continue
		}
		byKey[p.AddressKey] = append(byKey[p.AddressKey], seen{p.SystemId, p.StartedAt})
	}
	for _, row := range rows {
		for _, p := range byKey[row.AddressKey] {
			if p.systemId == row.SystemId && p.startedAt < row.StartedAt {
				counts[row.Id]++
			}
		}
	}
	return counts
}

// incidentHistory lists the other incidents the user can see at the same
// address on the same system, newest first.
func (api *Api) incidentHistory(user *User, row *incidentGroupRow) []*incidentGroupRow {
	out := []*incidentGroupRow{}
	if row.AddressKey == "" {
		return out
	}
	q, err := api.Controller.Database.Sql.Query(incidentGroupRowSelect+`
		WHERE g."systemId" = $1 AND g."addressKey" = $2 AND g."incidentGroupId" <> $3
		ORDER BY g."startedAt" DESC LIMIT 200`, row.SystemId, row.AddressKey, row.Id)
	if err != nil {
		return out
	}
	defer q.Close()
	for q.Next() {
		h, err := scanIncidentGroupRow(q)
		if err != nil || !api.incidentRowVisible(user, h) {
			continue
		}
		out = append(out, h)
		if len(out) >= incidentHistoryLimit {
			break
		}
	}
	return out
}

// incidentGroupByCall: GET /api/incident-groups/by-call/{callId} returns the id
// of the incident a call belongs to, so a map pin can open its incident.
func (api *Api) incidentGroupByCall(w http.ResponseWriter, r *http.Request, client *Client, raw string) {
	callId, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || callId == 0 {
		api.exitWithError(w, http.StatusBadRequest, "invalid call id")
		return
	}
	var groupId uint64
	err = api.Controller.Database.Sql.QueryRow(`SELECT "incidentGroupId" FROM "incidentGroupCalls" WHERE "callId" = $1`, callId).Scan(&groupId)
	if err != nil {
		api.exitWithError(w, http.StatusNotFound, "call is not in an incident")
		return
	}
	row, err := api.Controller.IncidentGroups.loadGroupRow(groupId)
	if err != nil || row == nil || !api.incidentRowVisible(client.User, row) {
		api.exitWithError(w, http.StatusNotFound, "call is not in an incident")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"id": groupId})
}

// IncidentGroupHandler: GET /api/incident-groups/{id} returns one incident
// with its radio updates (oldest first), nearby incidents and the history at
// its address.
func (api *Api) IncidentGroupHandler(w http.ResponseWriter, r *http.Request) {
	client := api.incidentGroupsClient(w, r)
	if client == nil {
		return
	}
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/incident-groups/"), "/")
	if strings.HasPrefix(rest, "by-call/") {
		api.incidentGroupByCall(w, r, client, strings.TrimPrefix(rest, "by-call/"))
		return
	}
	id, err := strconv.ParseUint(rest, 10, 64)
	if err != nil || id == 0 {
		api.exitWithError(w, http.StatusBadRequest, "invalid id")
		return
	}
	engine := api.Controller.IncidentGroups
	cfg := engine.settings()
	row, err := engine.loadGroupRow(id)
	if err != nil {
		api.exitWithErrorContext(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	if row == nil || !api.incidentRowVisible(client.User, row) {
		api.exitWithError(w, http.StatusNotFound, "incident not found")
		return
	}
	nowMs := time.Now().UnixMilli()

	calls, err := engine.loadIncidentCalls(id, cfg.UnitWords)
	if err != nil {
		api.exitWithErrorContext(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	joinedBy := map[uint64]string{}
	if jrows, err := api.Controller.Database.Sql.Query(`SELECT "callId", "joinedBy" FROM "incidentGroupCalls" WHERE "incidentGroupId" = $1`, id); err == nil {
		for jrows.Next() {
			var callId uint64
			var by string
			if jrows.Scan(&callId, &by) == nil {
				joinedBy[callId] = by
			}
		}
		jrows.Close()
	}
	timeline := []map[string]any{}
	for _, c := range calls {
		if !api.incidentCallVisible(client.User, c.SystemId, c.TalkgroupId, c.Timestamp) {
			continue
		}
		units := c.Units
		if units == nil {
			units = []string{}
		}
		timeline = append(timeline, map[string]any{
			"callId":         c.CallId,
			"timestamp":      c.Timestamp,
			"talkgroupId":    c.TalkgroupId,
			"talkgroupLabel": c.TalkgroupLabel,
			"hasTones":       c.HasTones,
			"transcript":     c.Transcript,
			"nature":         c.Nature,
			"address":        c.Address,
			"units":          units,
			"joinedBy":       joinedBy[c.CallId],
			"isDispatch":     c.CallId == row.DispatchCallId,
		})
	}

	historyRows := api.incidentHistory(client.User, row)
	inHistory := map[uint64]bool{}
	history := make([]map[string]any, 0, len(historyRows))
	for _, h := range historyRows {
		inHistory[h.Id] = true
		history = append(history, h.toJSON(cfg.Windows.ActiveMs, nowMs))
	}

	nearby := []map[string]any{}
	nrows, err := api.Controller.Database.Sql.Query(incidentGroupRowSelect+`
		WHERE g."systemId" = $1 AND g."incidentGroupId" <> $2 AND g."startedAt" BETWEEN $3 AND $4
		ORDER BY g."startedAt" DESC LIMIT 100`,
		row.SystemId, row.Id, row.StartedAt-incidentNearbyWindowMs, row.StartedAt+incidentNearbyWindowMs)
	if err == nil {
		type near struct {
			row   *incidentGroupRow
			miles float64
		}
		var list []near
		for nrows.Next() {
			n, err := scanIncidentGroupRow(nrows)
			if err != nil || inHistory[n.Id] || !api.incidentRowVisible(client.User, n) {
				continue
			}
			miles := math.Inf(1)
			if (row.Lat != 0 || row.Lon != 0) && (n.Lat != 0 || n.Lon != 0) {
				miles = milesBetween(row.Lat, row.Lon, n.Lat, n.Lon)
			}
			list = append(list, near{n, miles})
		}
		nrows.Close()
		sort.SliceStable(list, func(i, j int) bool { return list[i].miles < list[j].miles })
		for i, n := range list {
			if i >= incidentNearbyLimit {
				break
			}
			j := n.row.toJSON(cfg.Windows.ActiveMs, nowMs)
			if !math.IsInf(n.miles, 1) {
				j["distanceMiles"] = math.Round(n.miles*10) / 10
			}
			nearby = append(nearby, j)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"incident": row.toJSON(cfg.Windows.ActiveMs, nowMs),
		"calls":    timeline,
		"nearby":   nearby,
		"history":  history,
		"meta":     map[string]any{"activeMinutes": cfg.Windows.ActiveMs / 60000, "now": nowMs},
	})
}
