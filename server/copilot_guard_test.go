// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import (
	"strings"
	"testing"
)

func TestCopilotPrepareSQL_SelectAllowed(t *testing.T) {
	sql, err := copilotPrepareSQL("SELECT id, system FROM calls WHERE id > 1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.ToUpper(sql), "SELECT") {
		t.Fatalf("unexpected sql: %s", sql)
	}
}

func TestCopilotPrepareSQL_DDLIsDangerousChange(t *testing.T) {
	sql, err := copilotPrepareSQL("DROP TABLE calls")
	if err != nil {
		t.Fatal(err)
	}
	if copilotSQLKind(sql) != "ddl" || !copilotSQLDangerous(sql) {
		t.Fatalf("DROP should be a dangerous ddl change")
	}
	if copilotSQLDangerous(`UPDATE "talkgroups" SET "label"='x' WHERE "talkgroupId"=1`) {
		t.Fatal("targeted UPDATE should not be dangerous")
	}
	if !copilotSQLDangerous(`DELETE FROM "calls"`) {
		t.Fatal("DELETE without WHERE should be dangerous")
	}
}

func TestCopilotPrepareSQL_BlocksMultiStatement(t *testing.T) {
	if _, err := copilotPrepareSQL("SELECT 1; DELETE FROM calls"); err == nil {
		t.Fatal("expected multi-statement to be denied")
	}
	if _, err := copilotPrepareSQL(`SELECT 'a;b' AS x`); err != nil {
		t.Fatalf("semicolon inside a string should be fine: %v", err)
	}
}

func TestCopilotPrepareSQL_BlocksEscapes(t *testing.T) {
	for _, q := range []string{
		"SELECT pg_read_file('/etc/passwd')",
		"COPY calls TO PROGRAM 'sh -c id'",
		"COPY calls FROM '/etc/passwd'",
		"ALTER SYSTEM SET work_mem = '1GB'",
		"CREATE ROLE evil LOGIN",
		"DROP DATABASE thinline",
	} {
		if _, err := copilotPrepareSQL(q); err == nil {
			t.Fatalf("expected %q to be denied", q)
		}
	}
}

func TestCopilotSQLKind_WriteCTE(t *testing.T) {
	if copilotSQLKind(`WITH d AS (DELETE FROM "calls" WHERE "callId"=1 RETURNING *) SELECT count(*) FROM d`) != "write" {
		t.Fatal("data-modifying CTE must count as a write")
	}
	if copilotSQLKind(`WITH x AS (SELECT 1) SELECT * FROM x`) != "select" {
		t.Fatal("read-only CTE is a select")
	}
}

func TestCopilotSQLExtractTables(t *testing.T) {
	got := copilotSQLExtractTables(`UPDATE "talkgroups" SET "tagId"=2 FROM "tags" WHERE true`, "write")
	if len(got) != 2 || got[0] != "talkgroups" || got[1] != "tags" {
		t.Fatalf("got %v", got)
	}
}

func TestCopilotSanitizeRedactsSecrets(t *testing.T) {
	raw := `{"ok":true,"openaiApiKey":"sk-secret","nested":{"password":"hunter2"}}`
	out := copilotSanitizeToolResult(raw)
	if strings.Contains(out, "sk-secret") || strings.Contains(out, "hunter2") {
		t.Fatalf("secrets leaked: %s", out)
	}
	if !strings.Contains(out, "[redacted]") {
		t.Fatalf("expected redaction markers: %s", out)
	}
}

func TestCopilotRedactStringNestedJSON(t *testing.T) {
	out, _ := copilotRedactString(`{"apiKey":"abc123","model":"gpt"}`).(string)
	if strings.Contains(out, "abc123") || !strings.Contains(out, "gpt") {
		t.Fatalf("got %s", out)
	}
}

func TestCopilotTruncateHistory(t *testing.T) {
	msgs := make([]OpenAIChatMessage, 0, 40)
	for i := 0; i < 40; i++ {
		msgs = append(msgs, OpenAIChatMessage{Role: "user", Content: "x"})
	}
	out := copilotTruncateHistory(msgs)
	if len(out) != copilotMaxHistoryMessages {
		t.Fatalf("got %d want %d", len(out), copilotMaxHistoryMessages)
	}
}
