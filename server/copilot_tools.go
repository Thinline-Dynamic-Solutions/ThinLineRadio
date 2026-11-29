// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func copilotToolDefinitions(shellEnabled bool) []openAIToolDef {
	stringProp := func(desc string) map[string]any {
		return map[string]any{"type": "string", "description": desc}
	}
	intProp := func(desc string) map[string]any {
		return map[string]any{"type": "integer", "description": desc}
	}
	objectProp := func(desc string) map[string]any {
		return map[string]any{"type": "object", "description": desc}
	}
	def := func(name, description string, props map[string]any, required []string) openAIToolDef {
		var d openAIToolDef
		d.Type = "function"
		d.Function.Name = name
		d.Function.Description = description
		d.Function.Parameters = map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			d.Function.Parameters["required"] = required
		}
		return d
	}

	tools := []openAIToolDef{
		def("call_api",
			"Call any TLR API route as the signed-in admin, exactly like the admin UI does. This is the main way to read and change anything. Changes (non-GET) are queued for the admin's approval automatically; just call it with the final request.",
			map[string]any{
				"method": stringProp("GET, POST, PUT, PATCH or DELETE"),
				"path":   stringProp("Route path, e.g. /api/admin/users or /api/admin/systems/save; include IDs in the path where the route expects them"),
				"query":  objectProp("Query string parameters"),
				"body":   map[string]any{"description": "JSON request body for POST/PUT/PATCH (object or array)"},
			},
			[]string{"method", "path"},
		),
		def("find_api",
			"Search the server's API routes by keyword (path or handler name). Returns method, handler and source location.",
			map[string]any{
				"query": stringProp("Keywords, e.g. 'tone set', 'user group', 'retention'"),
				"limit": intProp("Max routes (default 60)"),
			},
			nil,
		),
		def("search_code",
			"Search the TLR server source code (Go) with a regex. Use it to learn how a feature works, which option controls something, or what fields a request takes.",
			map[string]any{
				"pattern": stringProp("Regex or text, e.g. 'func \\(admin \\*Admin\\) UsersHandler' or 'noAudioThreshold'"),
				"file":    stringProp("Limit to files whose name contains this"),
				"limit":   intProp("Max matches (default 60)"),
			},
			[]string{"pattern"},
		),
		def("read_code",
			"Read TLR server source. Give file+line (from find_api/search_code) or symbol (function name). No file lists all files.",
			map[string]any{
				"file":   stringProp("File name, e.g. admin.go"),
				"line":   intProp("Line to start at"),
				"before": intProp("Lines of context before line"),
				"lines":  intProp("How many lines (default 150, max 500)"),
				"symbol": stringProp("Function/method name to jump to"),
			},
			nil,
		),
		def("db_schema",
			"Describe the Postgres database. No table: every table with row estimates and size. With table: columns, types, indexes, keys.",
			map[string]any{"table": stringProp("Table name, e.g. talkgroups")},
			nil,
		),
		def("db_query",
			`Run one SQL statement on the TLR Postgres database. Reads run immediately; INSERT/UPDATE/DELETE/DDL are queued for the admin's approval. Identifiers are camelCase, so double-quote them ("talkgroupRef"). In-memory caches for changed tables reload automatically. Prefer call_api when an API route does the same job, since it also runs the server's side effects.`,
			map[string]any{
				"sql":   stringProp("Single SQL statement"),
				"limit": intProp("Max rows returned (default 100, max 1000)"),
			},
			[]string{"sql"},
		),
		def("reload_data",
			"Reload in-memory data from the database (systems/talkgroups, tags, groups, users, options, api keys, etc.) and push the new config to connected clients.",
			map[string]any{"tables": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Tables to reload; omit for everything"}},
			nil,
		),
		def("get_admin_config",
			"Read TLR config quickly. section=find with query resolves systems/talkgroups by name. Other sections: summary, options, systems, system, talkgroup, tone_sets, tags, users, calls, capabilities.",
			map[string]any{
				"section":        stringProp("find, summary, options, systems, system, talkgroup, tone_sets, tags, users, calls, capabilities"),
				"query":          stringProp("Free-text search, e.g. 'trumbull 78 fd dispatch'"),
				"systemId":       intProp("Database system id"),
				"systemRef":      intProp("Radio system number"),
				"systemLabel":    stringProp("System name fragment"),
				"talkgroupId":    intProp("Database talkgroup id"),
				"talkgroupRef":   intProp("Radio talkgroup id (TGID)"),
				"talkgroupLabel": stringProp("Talkgroup name fragment"),
				"params":         objectProp("Filters for section=calls"),
			},
			nil,
		),
		def("apply_admin_change",
			"Built-in change helpers that handle the fiddly parts (tone sets, talkgroup tags, users, keyword lists, billing groups, options patches, Radio Reference import). Queued for approval automatically. Actions: "+strings.Join(copilotAdminWriteActionNames(), ", ")+". Read actions: "+strings.Join(copilotAdminReadActionNames(), ", ")+".",
			map[string]any{
				"action":  stringProp("Action name"),
				"payload": objectProp("Action-specific body"),
			},
			[]string{"action"},
		),
		def("search_logs",
			"Search server logs by text, level and category.",
			map[string]any{
				"search":     stringProp("Text to match"),
				"level":      stringProp("info, warn or error"),
				"categories": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Category IDs, e.g. auth, billing, email, calls, transcription"},
				"limit":      intProp("Max rows (default 25, max 50)"),
				"hours":      intProp("Look back this many hours (default 24)"),
			},
			nil,
		),
		def("get_server_status",
			"Server version, connected listeners and which integrations are enabled.",
			map[string]any{},
			nil,
		),
		def("get_system_health_alerts",
			"Active system health alerts (no audio, transcription failures, tone detection issues).",
			map[string]any{"limit": intProp("Max alerts (default 20)")},
			nil,
		),
		def("audit_talkgroup_tags",
			"Find talkgroups whose tag looks wrong for their name (fire, law, EMS, ...).",
			map[string]any{"systemId": intProp("Limit to one system")},
			nil,
		),
		def("search_admin_help",
			"Search TLR's built-in admin documentation.",
			map[string]any{
				"query": stringProp("Search terms"),
				"limit": intProp("Max articles (default 5)"),
			},
			[]string{"query"},
		),
	}
	if shellEnabled {
		tools = append(tools, def("server_command",
			"Run a shell command on the TLR host (working directory is the TLR base folder). Every command is shown to the admin for approval first. Use it for things no API covers: disk space, service status, files, network checks, restarting services.",
			map[string]any{
				"command":        stringProp("Shell command"),
				"timeoutSeconds": intProp("Default 120, max 900"),
			},
			[]string{"command"},
		))
	}
	return tools
}

func (admin *Admin) executeCopilotToolCtx(name string, argsJSON string, authToken string) (string, error) {
	switch name {
	case "call_api", "run_admin_action":
		return admin.copilotToolCallAPI(authToken, argsJSON)
	case "find_api":
		return admin.copilotToolFindAPI(argsJSON)
	case "search_code":
		return admin.copilotToolSearchCode(argsJSON)
	case "read_code":
		return admin.copilotToolReadCode(argsJSON)
	case "db_schema":
		return admin.copilotToolDBSchema(argsJSON)
	case "db_query":
		return admin.copilotToolDBQuery(argsJSON)
	case "reload_data":
		return admin.copilotToolReloadData(argsJSON)
	case "server_command":
		return admin.copilotToolServerCommand(argsJSON)
	case "get_admin_config":
		return admin.copilotToolGetAdminConfig(argsJSON)
	case "apply_admin_change":
		return admin.copilotToolApplyAdminChange(argsJSON)
	case "search_logs":
		return admin.copilotToolSearchLogs(argsJSON)
	case "get_server_status":
		return admin.copilotToolServerStatus()
	case "get_system_health_alerts":
		return admin.copilotToolHealthAlerts(argsJSON)
	case "list_systems_and_tags":
		return admin.copilotToolListSystemsTags()
	case "audit_talkgroup_tags":
		return admin.copilotToolAuditTags(argsJSON)
	case "search_admin_help":
		return admin.copilotToolSearchHelp(argsJSON)
	default:
		return "", fmt.Errorf("unknown tool: %s", name)
	}
}

func (admin *Admin) executeCopilotTool(name string, argsJSON string) (string, error) {
	return admin.executeCopilotToolCtx(name, argsJSON, "")
}

func (admin *Admin) copilotToolSearchLogs(argsJSON string) (string, error) {
	var args struct {
		Search     string   `json:"search"`
		Level      string   `json:"level"`
		Categories []string `json:"categories"`
		Limit      int      `json:"limit"`
		Hours      int      `json:"hours"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)

	hours := args.Hours
	if hours <= 0 {
		hours = 24
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 50 {
		limit = 50
	}

	opts := NewLogSearchOptions()
	opts.Search = args.Search
	if args.Level != "" {
		opts.Level = args.Level
	}
	opts.Categories = args.Categories
	opts.Limit = uint(limit)
	opts.Sort = -1
	opts.Date = time.Now().Add(-time.Duration(hours) * time.Hour)

	results, err := admin.Controller.Logs.Search(opts, admin.Controller.Database)
	if err != nil {
		return "", err
	}

	type row struct {
		Time     string `json:"time"`
		Level    string `json:"level"`
		Category string `json:"category"`
		Message  string `json:"message"`
	}
	out := struct {
		Count int   `json:"count"`
		Logs  []row `json:"logs"`
	}{Logs: []row{}}

	for _, l := range results.Logs {
		out.Logs = append(out.Logs, row{
			Time:     l.DateTime.UTC().Format(time.RFC3339),
			Level:    l.Level,
			Category: l.Category,
			Message:  l.Message,
		})
	}
	out.Count = len(out.Logs)
	b, _ := json.Marshal(out)
	return string(b), nil
}

func (admin *Admin) copilotToolServerStatus() (string, error) {
	ctrl := admin.Controller
	opts := ctrl.Options

	tagByID := map[uint64]string{}
	for _, t := range ctrl.Tags.List {
		tagByID[t.Id] = t.Label
	}

	var talkgroupCount int
	for _, sys := range ctrl.Systems.List {
		talkgroupCount += len(sys.Talkgroups.List)
	}

	status := map[string]any{
		"version":                     Version,
		"listenerCount":               ctrl.Clients.Count(),
		"systemCount":                 len(ctrl.Systems.List),
		"talkgroupCount":              talkgroupCount,
		"tagCount":                    len(ctrl.Tags.List),
		"openaiConfigured":            strings.TrimSpace(opts.OpenAIIntegration.APIKey) != "",
		"openaiModel":                 opts.OpenAIIntegration.resolvedChatModel(),
		"transcriptionEnabled":        opts.TranscriptionConfig.Enabled,
		"transcriptionProvider":       opts.TranscriptionConfig.Provider,
		"transcriptionBackupProvider": opts.TranscriptionConfig.BackupProvider,
		"stripeEnabled":               opts.StripePaywallEnabled,
		"emailEnabled":                opts.EmailServiceEnabled,
		"centralManagement":           opts.CentralManagementEnabled,
		"branding":                    opts.Branding,
	}
	b, _ := json.Marshal(status)
	return string(b), nil
}

func (admin *Admin) copilotToolHealthAlerts(argsJSON string) (string, error) {
	var args struct {
		Limit int `json:"limit"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)
	limit := args.Limit
	if limit <= 0 {
		limit = 20
	}

	alerts, err := admin.Controller.GetSystemAlerts(limit, false)
	if err != nil {
		return "", err
	}

	type alertRow struct {
		ID       uint64 `json:"id"`
		Type     string `json:"type"`
		Severity string `json:"severity"`
		Title    string `json:"title"`
		Message  string `json:"message"`
		Created  string `json:"createdAt"`
	}
	out := struct {
		Count  int        `json:"count"`
		Alerts []alertRow `json:"alerts"`
	}{Alerts: []alertRow{}}

	for _, a := range alerts {
		out.Alerts = append(out.Alerts, alertRow{
			ID:       a.Id,
			Type:     a.AlertType,
			Severity: a.Severity,
			Title:    a.Title,
			Message:  a.Message,
			Created:  time.UnixMilli(a.CreatedAt).UTC().Format(time.RFC3339),
		})
	}
	out.Count = len(out.Alerts)
	b, _ := json.Marshal(out)
	return string(b), nil
}

func (admin *Admin) copilotToolListSystemsTags() (string, error) {
	ctrl := admin.Controller

	tagLabels := map[uint64]string{}
	tags := []map[string]any{}
	for _, t := range ctrl.Tags.List {
		tagLabels[t.Id] = t.Label
		tags = append(tags, map[string]any{"id": t.Id, "label": t.Label})
	}

	systems := []map[string]any{}
	for _, sys := range ctrl.Systems.List {
		perTag := map[string]int{}
		untagged := 0
		for _, tg := range sys.Talkgroups.List {
			if tg.TagId == 0 {
				untagged++
				continue
			}
			label := tagLabels[tg.TagId]
			if label == "" {
				label = fmt.Sprintf("tag:%d", tg.TagId)
			}
			perTag[label]++
		}
		systems = append(systems, map[string]any{
			"id":              sys.Id,
			"label":           sys.Label,
			"systemRef":       sys.SystemRef,
			"talkgroupCount":  len(sys.Talkgroups.List),
			"untaggedCount":   untagged,
			"talkgroupsByTag": perTag,
		})
	}

	out := map[string]any{"tags": tags, "systems": systems}
	b, _ := json.Marshal(out)
	return string(b), nil
}

var copilotTagKeywordRules = []struct {
	Tag      string
	Keywords []string
}{
	{"Fire", []string{"fire", "fd ", " fd", "rescue", "battalion", "engine", "ladder", "arson"}},
	{"Law", []string{"police", "sheriff", "law", " pd", "pd ", "deputy", "trooper", "patrol", "detective"}},
	{"EMS", []string{"ems", "medical", "ambulance", "medic", "hospital", "rescue squad"}},
	{"Dispatch", []string{"dispatch", "disp", "ops", "operations", "911"}},
}

func inferTalkgroupTagLabel(label, name string) string {
	hay := strings.ToLower(label + " " + name)
	best := ""
	bestScore := 0
	for _, rule := range copilotTagKeywordRules {
		score := 0
		for _, kw := range rule.Keywords {
			if strings.Contains(hay, kw) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			best = rule.Tag
		}
	}
	return best
}

func (admin *Admin) copilotToolAuditTags(argsJSON string) (string, error) {
	var args struct {
		SystemID uint64 `json:"systemId"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)

	tagLabels := map[uint64]string{}
	for _, t := range admin.Controller.Tags.List {
		tagLabels[t.Id] = t.Label
	}

	type issue struct {
		SystemID     uint64 `json:"systemId"`
		SystemLabel  string `json:"systemLabel"`
		TalkgroupID  uint64 `json:"talkgroupId"`
		TalkgroupRef uint   `json:"talkgroupRef"`
		Label        string `json:"label"`
		Name         string `json:"name"`
		CurrentTag   string `json:"currentTag"`
		SuggestedTag string `json:"suggestedTag"`
		Reason       string `json:"reason"`
	}
	issues := []issue{}

	for _, sys := range admin.Controller.Systems.List {
		if args.SystemID > 0 && sys.Id != args.SystemID {
			continue
		}
		for _, tg := range sys.Talkgroups.List {
			current := tagLabels[tg.TagId]
			if tg.TagId == 0 {
				suggested := inferTalkgroupTagLabel(tg.Label, tg.Name)
				if suggested != "" {
					issues = append(issues, issue{
						SystemID: sys.Id, SystemLabel: sys.Label,
						TalkgroupID: tg.Id, TalkgroupRef: tg.TalkgroupRef,
						Label: tg.Label, Name: tg.Name,
						CurrentTag: "(none)", SuggestedTag: suggested,
						Reason: "talkgroup has no tag assigned",
					})
				}
				continue
			}
			suggested := inferTalkgroupTagLabel(tg.Label, tg.Name)
			if suggested == "" {
				continue
			}
			if !strings.EqualFold(current, suggested) {
				issues = append(issues, issue{
					SystemID: sys.Id, SystemLabel: sys.Label,
					TalkgroupID: tg.Id, TalkgroupRef: tg.TalkgroupRef,
					Label: tg.Label, Name: tg.Name,
					CurrentTag: current, SuggestedTag: suggested,
					Reason: fmt.Sprintf("label/name suggests %s but tagged as %s", suggested, current),
				})
			}
		}
	}

	out := map[string]any{"issueCount": len(issues), "issues": issues}
	b, _ := json.Marshal(out)
	return string(b), nil
}

func (admin *Admin) copilotToolSearchHelp(argsJSON string) (string, error) {
	var args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", err
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 5
	}
	articles := searchCopilotKB(args.Query, limit)
	type articleOut struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	out := struct {
		Version  string       `json:"kbVersion"`
		Articles []articleOut `json:"articles"`
	}{Version: copilotKBData.Version, Articles: []articleOut{}}
	for _, a := range articles {
		out.Articles = append(out.Articles, articleOut{ID: a.ID, Title: a.Title, Body: a.Body})
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

func (admin *Admin) copilotToolApplyTagDefinitionUpdates(argsJSON string) (string, error) {
	var args struct {
		Confirmed bool `json:"confirmed"`
		Updates   []struct {
			TagID        uint64 `json:"tagId"`
			CurrentLabel string `json:"currentLabel"`
			NewLabel     string `json:"newLabel"`
			Color        string `json:"color"`
		} `json:"updates"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", err
	}
	if !args.Confirmed {
		b, _ := json.Marshal(map[string]any{"applied": false, "error": "confirmed must be true"})
		return string(b), nil
	}
	if len(args.Updates) == 0 {
		b, _ := json.Marshal(map[string]any{"applied": false, "error": "no updates provided"})
		return string(b), nil
	}

	currentJSON, err := json.Marshal(admin.Controller.Tags.List)
	if err != nil {
		return "", err
	}
	var list []any
	if err = json.Unmarshal(currentJSON, &list); err != nil {
		return "", err
	}

	applied := []map[string]any{}
	errors := []string{}

	for _, upd := range args.Updates {
		newLabel := strings.TrimSpace(upd.NewLabel)
		if newLabel == "" {
			errors = append(errors, "each update needs newLabel")
			continue
		}

		found := false
		for i, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			var match bool
			if upd.TagID > 0 {
				if id, ok := m["id"].(float64); ok && uint64(id) == upd.TagID {
					match = true
				}
			} else if upd.CurrentLabel != "" {
				if label, ok := m["label"].(string); ok && strings.EqualFold(label, strings.TrimSpace(upd.CurrentLabel)) {
					match = true
				}
			}
			if !match {
				continue
			}

			oldLabel, _ := m["label"].(string)
			duplicate := false
			for j, other := range list {
				if j == i {
					continue
				}
				if om, ok := other.(map[string]any); ok {
					if ol, ok := om["label"].(string); ok && strings.EqualFold(ol, newLabel) {
						errors = append(errors, fmt.Sprintf("tag label %q already exists", newLabel))
						duplicate = true
						break
					}
				}
			}
			if duplicate {
				found = true
				break
			}

			m["label"] = newLabel
			if upd.Color != "" {
				m["color"] = strings.TrimSpace(upd.Color)
			}
			list[i] = m
			applied = append(applied, map[string]any{
				"tagId":    m["id"],
				"oldLabel": oldLabel,
				"newLabel": newLabel,
				"color":    m["color"],
			})
			found = true
			break
		}
		if !found && len(errors) == 0 {
			if upd.TagID > 0 {
				errors = append(errors, fmt.Sprintf("tag id %d not found", upd.TagID))
			} else {
				errors = append(errors, fmt.Sprintf("tag %q not found", upd.CurrentLabel))
			}
		}
	}

	if len(applied) == 0 {
		out := map[string]any{"applied": false, "changes": applied, "errors": errors}
		b, _ := json.Marshal(out)
		return string(b), nil
	}

	admin.mutex.Lock()
	admin.Controller.Tags.FromMap(list)
	err = admin.Controller.Tags.Write(admin.Controller.Database)
	if err == nil {
		err = admin.Controller.Tags.Read(admin.Controller.Database)
	}
	admin.mutex.Unlock()

	if err != nil {
		return "", err
	}

	go admin.Controller.EmitConfig()
	admin.Controller.SyncConfigToFile()
	admin.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("copilot: renamed/updated %d tag definition(s)", len(applied)))

	out := map[string]any{
		"applied": true,
		"changes": applied,
		"errors":  errors,
		"tags":    admin.Controller.Tags.List,
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

func (admin *Admin) copilotToolApplyTalkgroupTagUpdates(argsJSON string) (string, error) {
	var args struct {
		Confirmed bool `json:"confirmed"`
		Updates   []struct {
			SystemID     uint64 `json:"systemId"`
			TalkgroupID  uint64 `json:"talkgroupId"`
			TalkgroupRef uint   `json:"talkgroupRef"`
			TagID        uint64 `json:"tagId"`
			TagLabel     string `json:"tagLabel"`
		} `json:"updates"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", err
	}
	if !args.Confirmed {
		b, _ := json.Marshal(map[string]any{"applied": false, "error": "confirmed must be true"})
		return string(b), nil
	}
	if len(args.Updates) == 0 {
		b, _ := json.Marshal(map[string]any{"applied": false, "error": "no updates provided"})
		return string(b), nil
	}

	tagIDByLabel := map[string]uint64{}
	for _, t := range admin.Controller.Tags.List {
		tagIDByLabel[strings.ToLower(t.Label)] = t.Id
	}

	applied := []map[string]any{}
	errors := []string{}

	updatesBySystem := map[uint64][]struct {
		talkgroupID  uint64
		talkgroupRef uint
		tagID        uint64
	}{}

	for _, u := range args.Updates {
		tagID := u.TagID
		if tagID == 0 && u.TagLabel != "" {
			if id, ok := tagIDByLabel[strings.ToLower(strings.TrimSpace(u.TagLabel))]; ok {
				tagID = id
			} else {
				errors = append(errors, fmt.Sprintf("unknown tag label %q", u.TagLabel))
				continue
			}
		}
		if tagID == 0 {
			errors = append(errors, "each update needs tagId or tagLabel")
			continue
		}
		if u.TalkgroupID == 0 && u.TalkgroupRef == 0 {
			errors = append(errors, "each update needs talkgroupId or talkgroupRef")
			continue
		}
		updatesBySystem[u.SystemID] = append(updatesBySystem[u.SystemID], struct {
			talkgroupID  uint64
			talkgroupRef uint
			tagID        uint64
		}{u.TalkgroupID, u.TalkgroupRef, tagID})
	}

	admin.mutex.Lock()
	defer admin.mutex.Unlock()

	for systemID, sysUpdates := range updatesBySystem {
		system, ok := admin.Controller.Systems.GetSystemById(systemID)
		if !ok {
			errors = append(errors, fmt.Sprintf("system %d not found", systemID))
			continue
		}

		currentJSON, err := json.Marshal(system)
		if err != nil {
			errors = append(errors, fmt.Sprintf("system %d marshal: %v", systemID, err))
			continue
		}
		var incoming map[string]any
		if err = json.Unmarshal(currentJSON, &incoming); err != nil {
			errors = append(errors, fmt.Sprintf("system %d unmarshal: %v", systemID, err))
			continue
		}

		tgList, ok := incoming["talkgroups"].([]any)
		if !ok {
			errors = append(errors, fmt.Sprintf("system %d has no talkgroups array", systemID))
			continue
		}

		for _, upd := range sysUpdates {
			found := false
			for i, item := range tgList {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				var match bool
				if upd.talkgroupID > 0 {
					if id, ok := m["id"].(float64); ok && uint64(id) == upd.talkgroupID {
						match = true
					}
				} else if upd.talkgroupRef > 0 {
					if ref, ok := m["talkgroupRef"].(float64); ok && uint(ref) == upd.talkgroupRef {
						match = true
					}
				}
				if match {
					m["tagId"] = float64(upd.tagID)
					tgList[i] = m
					applied = append(applied, map[string]any{
						"systemId": systemID, "talkgroupId": m["id"], "talkgroupRef": m["talkgroupRef"], "tagId": upd.tagID,
					})
					found = true
					break
				}
			}
			if !found {
				errors = append(errors, fmt.Sprintf("talkgroup not found in system %d", systemID))
			}
		}
		incoming["talkgroups"] = tgList

		currentAllJSON, err := json.Marshal(admin.Controller.Systems.List)
		if err != nil {
			errors = append(errors, fmt.Sprintf("systems list marshal: %v", err))
			continue
		}
		var arr []any
		if err = json.Unmarshal(currentAllJSON, &arr); err != nil {
			errors = append(errors, fmt.Sprintf("systems list unmarshal: %v", err))
			continue
		}
		replaced := false
		for i, r := range arr {
			if m, ok := r.(map[string]any); ok {
				if mid, ok := m["id"].(float64); ok && uint64(mid) == systemID {
					arr[i] = incoming
					replaced = true
					break
				}
			}
		}
		if !replaced {
			errors = append(errors, fmt.Sprintf("system %d not in list", systemID))
			continue
		}

		admin.Controller.Systems.FromMap(arr)
		if err = admin.Controller.Systems.Write(admin.Controller.Database); err != nil {
			_ = admin.Controller.Systems.Read(admin.Controller.Database)
			errors = append(errors, fmt.Sprintf("system %d write: %v", systemID, err))
			continue
		}
		if err = admin.Controller.Systems.Read(admin.Controller.Database); err != nil {
			errors = append(errors, fmt.Sprintf("system %d reload: %v", systemID, err))
			continue
		}
		_ = admin.Controller.IdLookupsCache.Read(admin.Controller.Database)
	}

	if len(applied) > 0 {
		go admin.Controller.EmitConfig()
		admin.Controller.SyncConfigToFile()
		admin.Controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("copilot: applied %d talkgroup tag update(s)", len(applied)))
	}

	out := map[string]any{
		"applied": len(applied) > 0,
		"changes": applied,
		"errors":  errors,
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}
