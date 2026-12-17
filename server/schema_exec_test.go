package main

import "testing"

func TestSchemaChangeParsing(t *testing.T) {
	table, column, ok := matchTableColumn(addColumnIfNotExists, `ALTER TABLE "talkgroups" ADD COLUMN IF NOT EXISTS "toneDetectionEnabled" boolean NOT NULL DEFAULT false`)
	if !ok || table != "talkgroups" || column != "toneDetectionEnabled" {
		t.Fatalf("add column: table=%q column=%q ok=%v", table, column, ok)
	}

	table, column, ok = matchTableColumn(dropColumnIfExists, `ALTER TABLE "talkgroups" DROP COLUMN IF EXISTS "alert"`)
	if !ok || table != "talkgroups" || column != "alert" {
		t.Fatalf("drop column: table=%q column=%q ok=%v", table, column, ok)
	}

	name, ok := matchName(createIndexIfNotExists, `CREATE INDEX IF NOT EXISTS "calls_system_timestamp_idx" ON "calls" ("systemId", "timestamp")`)
	if !ok || name != "calls_system_timestamp_idx" {
		t.Fatalf("index: name=%q ok=%v", name, ok)
	}

	name, ok = matchName(createIndexIfNotExists, `CREATE UNIQUE INDEX IF NOT EXISTS "alerts_keyword_call_uidx" ON "alerts" ("callId") WHERE "alertType" = 'keyword'`)
	if !ok || name != "alerts_keyword_call_uidx" {
		t.Fatalf("unique index: name=%q ok=%v", name, ok)
	}

	name, ok = matchName(createTableIfNotExists, "CREATE TABLE IF NOT EXISTS \"listenLinks\" (\n\t\"listenLinkId\" bigserial NOT NULL PRIMARY KEY\n)")
	if !ok || name != "listenLinks" {
		t.Fatalf("table: name=%q ok=%v", name, ok)
	}

	if _, _, ok := matchTableColumn(addColumnIfNotExists, `ALTER TABLE "calls" ADD COLUMN "toneSequence" text`); ok {
		t.Fatal("an add without IF NOT EXISTS must still run")
	}
	if _, ok := matchName(createIndexIfNotExists, `CREATE INDEX "calls_idx" ON "calls" ("systemId")`); ok {
		t.Fatal("an index create without IF NOT EXISTS must still run")
	}
}
