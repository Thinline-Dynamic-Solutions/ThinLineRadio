// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var (
	// Statements that reach outside the database (server files, shell, other
	// servers) or change who can log in to Postgres. Everything else is allowed.
	copilotSQLBlocked = regexp.MustCompile(`(?i)\b(pg_read_file|pg_read_binary_file|pg_ls_dir|pg_stat_file|lo_import|lo_export|dblink\w*|pg_terminate_backend|pg_cancel_backend|pg_reload_conf|pg_rotate_logfile)\b|\bcopy\b[\s\S]*\b(program|to\s+'|from\s+')|\balter\s+system\b|\b(create|alter|drop)\s+(role|user|database|extension|server|subscription|publication)\b|\bdrop\s+schema\b|\bset\s+role\b|\bset\s+session\s+authorization\b`)
	copilotSQLComment = regexp.MustCompile(`(?s)/\*.*?\*/|--[^\n]*`)
	copilotSQLWhere   = regexp.MustCompile(`(?i)\bwhere\b`)
)

type copilotSQLArgs struct {
	SQL       string `json:"sql"`
	Confirmed bool   `json:"confirmed"`
	Limit     int    `json:"limit"`
}

func (admin *Admin) copilotToolDBQuery(argsJSON string) (string, error) {
	var args copilotSQLArgs
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", err
	}
	sqlText := strings.TrimSpace(args.SQL)
	if sqlText == "" {
		return "", fmt.Errorf("sql is required")
	}

	cleaned, err := copilotPrepareSQL(sqlText)
	if err != nil {
		admin.logCopilotSQL(sqlText, false, err.Error())
		b, _ := json.Marshal(map[string]any{"ok": false, "denied": true, "error": err.Error()})
		return string(b), nil
	}

	kind := copilotSQLKind(cleaned)
	if kind != "select" && !args.Confirmed {
		b, _ := json.Marshal(map[string]any{
			"ok":           false,
			"applied":      false,
			"needsConfirm": true,
			"error":        "this statement changes data and needs the admin's approval",
			"sql":          cleaned,
		})
		return string(b), nil
	}

	limit := args.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 1000 {
		limit = 1000
	}

	db := admin.Controller.Database.Sql
	if db == nil {
		return "", fmt.Errorf("database unavailable")
	}

	timeout := 30 * time.Second
	if kind != "select" {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	tables := copilotSQLExtractTables(cleaned, kind)

	if kind == "select" {
		rows, err := db.QueryContext(ctx, cleaned)
		if err != nil {
			admin.logCopilotSQL(cleaned, false, err.Error())
			b, _ := json.Marshal(copilotSQLFailure(db, tables, err, nil))
			return string(b), nil
		}
		defer rows.Close()
		cols, results, more, err := copilotScanRows(rows, limit, copilotSQLTouchesKeyTable(tables))
		if err != nil {
			b, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
			return string(b), nil
		}
		admin.logCopilotSQL(cleaned, true, fmt.Sprintf("%d rows", len(results)))
		b, _ := json.Marshal(map[string]any{
			"ok":      true,
			"columns": cols,
			"rows":    results,
			"count":   len(results),
			"hasMore": more,
		})
		return string(b), nil
	}

	// Statements with RETURNING hand back rows; others report rows affected.
	if regexp.MustCompile(`(?i)\breturning\b`).MatchString(cleaned) {
		rows, err := db.QueryContext(ctx, cleaned)
		if err != nil {
			admin.logCopilotSQL(cleaned, false, err.Error())
			b, _ := json.Marshal(copilotSQLFailure(db, tables, err, map[string]any{"applied": false}))
			return string(b), nil
		}
		cols, results, more, scanErr := copilotScanRows(rows, limit, copilotSQLTouchesKeyTable(tables))
		rows.Close()
		if scanErr != nil {
			b, _ := json.Marshal(map[string]any{"ok": false, "error": scanErr.Error()})
			return string(b), nil
		}
		admin.logCopilotSQL(cleaned, true, fmt.Sprintf("%d rows returned", len(results)))
		reloaded := admin.copilotReloadTables(tables)
		b, _ := json.Marshal(map[string]any{"ok": true, "applied": true, "columns": cols, "rows": results, "hasMore": more, "reloaded": reloaded})
		return string(b), nil
	}

	res, err := db.ExecContext(ctx, cleaned)
	if err != nil {
		admin.logCopilotSQL(cleaned, false, err.Error())
		b, _ := json.Marshal(copilotSQLFailure(db, tables, err, map[string]any{"applied": false}))
		return string(b), nil
	}
	affected, _ := res.RowsAffected()
	admin.logCopilotSQL(cleaned, true, fmt.Sprintf("%d affected", affected))
	reloaded := admin.copilotReloadTables(tables)
	b, _ := json.Marshal(map[string]any{
		"ok":           true,
		"applied":      true,
		"rowsAffected": affected,
		"reloaded":     reloaded,
	})
	return string(b), nil
}

// copilotSQLFailure builds a failed-query result with what the model needs to
// fix it: the column types of the tables involved and a hint for common type
// mistakes.
func copilotSQLFailure(db *sql.DB, tables []string, err error, extra map[string]any) map[string]any {
	out := map[string]any{"ok": false, "error": err.Error()}
	for k, v := range extra {
		out[k] = v
	}
	if cols := copilotSQLColumnTypes(db, tables); len(cols) > 0 {
		out["columns"] = cols
	}
	if hint := copilotSQLErrorHint(err.Error()); hint != "" {
		out["hint"] = hint
	}
	return out
}

func copilotSQLColumnTypes(db *sql.DB, tables []string) map[string][]string {
	out := map[string][]string{}
	if db == nil {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for i, t := range tables {
		if i >= 4 || t == "*" {
			break
		}
		rows, err := db.QueryContext(ctx, `SELECT column_name, data_type FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 ORDER BY ordinal_position`, t)
		if err != nil {
			continue
		}
		var cols []string
		for rows.Next() {
			var name, typ string
			if rows.Scan(&name, &typ) == nil && typ != "bytea" {
				cols = append(cols, name+" "+typ)
			}
		}
		rows.Close()
		if len(cols) > 0 {
			out[t] = cols
		}
	}
	return out
}

func copilotSQLErrorHint(errText string) string {
	e := strings.ToLower(errText)
	switch {
	case strings.Contains(e, "bigint") && (strings.Contains(e, "timestamp") || strings.Contains(e, "interval") || strings.Contains(e, "date")):
		return `Time columns here are bigint Unix epochs, not timestamps. "calls"."timestamp" and "logs" times are milliseconds: compare with (EXTRACT(EPOCH FROM NOW() - INTERVAL '30 days') * 1000)::bigint, or convert with to_timestamp("timestamp" / 1000.0). Other ...At columns are often seconds (10 digits instead of 13): check a sample value first.`
	case strings.Contains(e, "column") && strings.Contains(e, "does not exist"):
		return `Use the exact camelCase column names listed in "columns", double-quoted, e.g. "talkgroupId".`
	case strings.Contains(e, "relation") && strings.Contains(e, "does not exist"):
		return `Table names are camelCase and must be double-quoted, e.g. "talkgroups". Run db_schema with no table to list them.`
	}
	return ""
}

// copilotScanRows returns rows as arrays (one per row, in column order) so
// generic key-name redaction cannot hide columns such as options."key".
func copilotScanRows(rows *sql.Rows, limit int, keyTable bool) ([]string, [][]any, bool, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, false, err
	}
	secretCol := make([]bool, len(cols))
	keyCol, valueCol := -1, -1
	for i, c := range cols {
		lc := strings.ToLower(c)
		secretCol[i] = copilotIsSecretField(c) && lc != "key"
		if lc == "key" {
			keyCol = i
			if keyTable {
				secretCol[i] = true
			}
		}
		if lc == "value" {
			valueCol = i
		}
	}
	results := make([][]any, 0)
	more := false
	for rows.Next() {
		if len(results) >= limit {
			more = true
			break
		}
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			continue
		}
		row := make([]any, len(cols))
		for i := range cols {
			if secretCol[i] && vals[i] != nil {
				row[i] = "[redacted]"
				continue
			}
			row[i] = copilotSQLValue(vals[i])
		}
		if keyCol >= 0 && valueCol >= 0 && !keyTable {
			if k, ok := row[keyCol].(string); ok && copilotIsSecretField(k) && row[valueCol] != nil && row[valueCol] != "" {
				row[valueCol] = "[redacted]"
			}
		}
		results = append(results, row)
	}
	return cols, results, more, rows.Err()
}

func copilotSQLTouchesKeyTable(tables []string) bool {
	for _, t := range tables {
		switch strings.ToLower(strings.Trim(t, `"`)) {
		case "apikeys", "publicapikeys", "serveralertkeys", "devicetokens":
			return true
		}
	}
	return false
}

// copilotIsSecretField reports whether a field or option name holds a credential.
func copilotIsSecretField(name string) bool {
	if copilotSecretKeyNames[name] {
		return true
	}
	l := strings.ToLower(name)
	return strings.Contains(l, "password") || strings.HasSuffix(l, "apikey") || strings.HasSuffix(l, "secret") ||
		strings.HasSuffix(l, "secretkey") || strings.HasSuffix(l, "token") || strings.HasSuffix(l, "accesskey")
}

func (admin *Admin) logCopilotSQL(sqlText string, ok bool, detail string) {
	preview := sqlText
	if len(preview) > 200 {
		preview = preview[:200] + "…"
	}
	level := LogLevelInfo
	if !ok {
		level = LogLevelWarn
	}
	admin.Controller.Logs.LogEvent(level, fmt.Sprintf("assistant db_query ok=%v detail=%s sql=%q", ok, detail, preview))
}

func copilotPrepareSQL(sqlText string) (string, error) {
	cleaned := copilotSQLComment.ReplaceAllString(sqlText, " ")
	cleaned = strings.TrimSpace(cleaned)
	cleaned = strings.TrimRight(cleaned, "; \n\t")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "", fmt.Errorf("empty sql")
	}
	if copilotSQLHasStatementSeparator(cleaned) {
		return "", fmt.Errorf("send one statement per db_query call")
	}
	if copilotSQLBlocked.MatchString(cleaned) {
		return "", fmt.Errorf("statement reaches outside the TLR database (server files, shell, roles or other databases), which is not allowed")
	}
	if copilotSQLKind(cleaned) == "" {
		return "", fmt.Errorf("unsupported statement")
	}
	return cleaned, nil
}

// copilotSQLHasStatementSeparator finds a semicolon outside quotes.
func copilotSQLHasStatementSeparator(s string) bool {
	inSingle, inDouble := false, false
	for _, r := range s {
		switch {
		case r == '\'' && !inDouble:
			inSingle = !inSingle
		case r == '"' && !inSingle:
			inDouble = !inDouble
		case r == ';' && !inSingle && !inDouble:
			return true
		}
	}
	return false
}

// copilotSQLKind classifies a statement: select (read-only), write (row
// changes) or ddl (schema and maintenance).
func copilotSQLKind(sqlText string) string {
	up := strings.ToUpper(strings.TrimSpace(sqlText))
	first := up
	if i := strings.IndexFunc(up, unicode.IsSpace); i > 0 {
		first = up[:i]
	}
	switch first {
	case "SELECT", "SHOW", "EXPLAIN", "VALUES", "TABLE":
		if first == "EXPLAIN" && strings.Contains(up, "ANALYZE") && regexp.MustCompile(`\b(INSERT|UPDATE|DELETE)\b`).MatchString(up) {
			return "write"
		}
		return "select"
	case "WITH":
		if regexp.MustCompile(`\b(INSERT|UPDATE|DELETE)\b`).MatchString(up) {
			return "write"
		}
		return "select"
	case "INSERT", "UPDATE", "DELETE", "MERGE":
		return "write"
	case "CREATE", "ALTER", "DROP", "TRUNCATE", "VACUUM", "ANALYZE", "REINDEX", "CLUSTER", "COMMENT", "REFRESH", "GRANT", "REVOKE":
		return "ddl"
	default:
		return ""
	}
}

// copilotSQLDangerous flags statements that cannot be undone at scale.
func copilotSQLDangerous(sqlText string) bool {
	kind := copilotSQLKind(sqlText)
	if kind == "ddl" {
		up := strings.ToUpper(sqlText)
		return !strings.HasPrefix(up, "VACUUM") && !strings.HasPrefix(up, "ANALYZE") && !strings.HasPrefix(up, "REINDEX") && !strings.HasPrefix(up, "CREATE INDEX")
	}
	if kind == "write" {
		up := strings.ToUpper(strings.TrimSpace(sqlText))
		if (strings.HasPrefix(up, "DELETE") || strings.HasPrefix(up, "UPDATE")) && !copilotSQLWhere.MatchString(sqlText) {
			return true
		}
	}
	return false
}

var (
	copilotSQLFromRe   = regexp.MustCompile(`(?i)\b(?:from|join|into|update|table)\s+(?:only\s+|if\s+exists\s+|if\s+not\s+exists\s+)?((?:"?[a-zA-Z_][a-zA-Z0-9_]*"?\.)?"?[a-zA-Z_][a-zA-Z0-9_]*"?)`)
	copilotSQLKeywords = map[string]bool{"select": true, "lateral": true, "unnest": true, "generate_series": true, "set": true, "values": true}
)

func copilotSQLExtractTables(sqlText, kind string) []string {
	seen := map[string]bool{}
	var tables []string
	for _, m := range copilotSQLFromRe.FindAllStringSubmatch(sqlText, -1) {
		name := m[1]
		if i := strings.LastIndex(name, "."); i >= 0 {
			name = name[i+1:]
		}
		name = strings.Trim(name, `"`)
		if copilotSQLKeywords[strings.ToLower(name)] || seen[name] {
			continue
		}
		seen[name] = true
		tables = append(tables, name)
	}
	return tables
}

func copilotSQLValue(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		if len(t) > 2048 || !copilotLooksText(t) {
			return fmt.Sprintf("[binary %d bytes]", len(t))
		}
		return copilotRedactString(string(t))
	case string:
		return copilotRedactString(t)
	case time.Time:
		return t.UTC().Format(time.RFC3339)
	default:
		return t
	}
}

func copilotLooksText(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return false
		}
	}
	return true
}

// copilotRedactString redacts credential-looking strings and secrets nested
// inside JSON documents stored as text.
func copilotRedactString(s string) any {
	if looksSecretish(s) {
		return "[redacted]"
	}
	trimmed := strings.TrimSpace(s)
	if len(trimmed) > 1 && (trimmed[0] == '{' || trimmed[0] == '[') {
		var parsed any
		if json.Unmarshal([]byte(trimmed), &parsed) == nil {
			if b, err := json.Marshal(copilotRedactSecrets(parsed)); err == nil {
				return string(b)
			}
		}
	}
	if len(s) > 4000 {
		return s[:4000] + "…[truncated]"
	}
	return s
}

func looksSecretish(s string) bool {
	if len(s) < 20 {
		return false
	}
	if strings.HasPrefix(s, "$2a$") || strings.HasPrefix(s, "$2b$") || strings.HasPrefix(s, "sk-") || strings.HasPrefix(s, "sk_live_") || strings.HasPrefix(s, "whsec_") {
		return true
	}
	letters := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			letters++
		}
	}
	return letters > 40 && !strings.ContainsAny(s, " {}[]\":,/.")
}

func (admin *Admin) copilotToolDBSchema(argsJSON string) (string, error) {
	var args struct {
		Table string `json:"table"`
	}
	_ = json.Unmarshal([]byte(argsJSON), &args)
	db := admin.Controller.Database.Sql
	if db == nil {
		return "", fmt.Errorf("database unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if strings.TrimSpace(args.Table) == "" {
		rows, err := db.QueryContext(ctx, `SELECT c.relname, GREATEST(c.reltuples, 0)::bigint, pg_total_relation_size(c.oid)
			FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = 'public' AND c.relkind = 'r' ORDER BY c.relname`)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		tables := []map[string]any{}
		for rows.Next() {
			var name string
			var est, size int64
			if rows.Scan(&name, &est, &size) == nil {
				tables = append(tables, map[string]any{"table": name, "estRows": est, "bytes": size})
			}
		}
		b, _ := json.Marshal(map[string]any{
			"tables": tables,
			"hint":   `Table and column names are camelCase: always double-quote them in SQL, e.g. SELECT "talkgroupRef" FROM "talkgroups".`,
		})
		return string(b), nil
	}

	table := strings.Trim(strings.TrimSpace(args.Table), `"`)
	rows, err := db.QueryContext(ctx, `SELECT column_name, data_type, is_nullable, COALESCE(column_default, '')
		FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 ORDER BY ordinal_position`, table)
	if err != nil {
		return "", err
	}
	cols := []map[string]any{}
	for rows.Next() {
		var name, typ, nullable, def string
		if rows.Scan(&name, &typ, &nullable, &def) == nil {
			cols = append(cols, map[string]any{"column": name, "type": typ, "nullable": nullable == "YES", "default": def})
		}
	}
	rows.Close()
	if len(cols) == 0 {
		return "", fmt.Errorf("table %q not found; call db_schema with no table to list tables", table)
	}

	idx := []string{}
	if irows, err := db.QueryContext(ctx, `SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND tablename = $1`, table); err == nil {
		for irows.Next() {
			var def string
			if irows.Scan(&def) == nil {
				idx = append(idx, def)
			}
		}
		irows.Close()
	}

	fks := []string{}
	if frows, err := db.QueryContext(ctx, `SELECT conname, pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = format('public.%I', $1::text)::regclass AND contype IN ('f','u','p')`, table); err == nil {
		for frows.Next() {
			var name, def string
			if frows.Scan(&name, &def) == nil {
				fks = append(fks, name+": "+def)
			}
		}
		frows.Close()
	}

	b, _ := json.Marshal(map[string]any{"table": table, "columns": cols, "indexes": idx, "constraints": fks})
	return string(b), nil
}

// copilotReloadTables refreshes the in-memory copies of tables changed by SQL
// so the running server sees the change without a restart.
func (admin *Admin) copilotReloadTables(tables []string) []string {
	c := admin.Controller
	db := c.Database
	reloaders := map[string]func() error{
		"systems":              func() error { return c.Systems.Read(db) },
		"tags":                 func() error { return c.Tags.Read(db) },
		"groups":               func() error { return c.Groups.Read(db) },
		"options":              func() error { return c.Options.Read(db) },
		"apikeys":              func() error { return c.Apikeys.Read(db) },
		"dirwatches":           func() error { return c.Dirwatches.Read(db) },
		"downstreams":          func() error { return c.Downstreams.Read(db) },
		"users":                func() error { return c.Users.Read(db) },
		"userGroups":           func() error { return c.UserGroups.Load(db) },
		"listenLinks":          func() error { return c.ListenLinks.Load(db) },
		"registrationCodes":    func() error { return c.RegistrationCodes.Load(db) },
		"transferRequests":     func() error { return c.TransferRequests.Load(db) },
		"deviceTokens":         func() error { return c.DeviceTokens.Load(db) },
		"delayModerators":      func() error { return c.DelayModeration.Read(db) },
		"adminRoles":           func() error { return c.AdminRoles.Read(db) },
		"userAlertPreferences": func() error { return c.PreferencesCache.Read(db) },
		"keywordLists":         func() error { return c.KeywordListsCache.Read(db) },
		"callNatures":          func() error { return c.CallNaturesCache.Read(db) },
	}
	aliases := map[string]string{
		"talkgroups": "systems", "units": "systems", "sites": "systems",
		"talkgroupgroups": "systems", "useradminroles": "adminRoles",
	}
	if len(tables) == 1 && tables[0] == "*" {
		tables = tables[:0]
		for k := range reloaders {
			tables = append(tables, k)
		}
	}
	done := map[string]bool{}
	reloaded := []string{}
	var lowered = map[string]string{}
	for k := range reloaders {
		lowered[strings.ToLower(k)] = k
	}
	for _, t := range tables {
		name := strings.ToLower(strings.Trim(t, `"`))
		if a, ok := aliases[name]; ok {
			name = strings.ToLower(a)
		}
		key, ok := lowered[name]
		if !ok || done[key] {
			continue
		}
		done[key] = true
		if err := reloaders[key](); err != nil {
			c.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("assistant reload %s: %v", key, err))
			continue
		}
		reloaded = append(reloaded, key)
	}
	if len(reloaded) > 0 {
		go c.EmitConfig()
		c.SyncConfigToFile()
	}
	return reloaded
}
