package main

import (
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// Runs against a scratch Postgres database, see TLR_TEST_PG_DSN in
// audio_storage_pg_test.go.
func TestCallPrunePg(t *testing.T) {
	dsn := os.Getenv("TLR_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("TLR_TEST_PG_DSN not set")
	}
	db, err := sql.Open("pgx", dsn) // the driver the server uses
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	drop := `DROP TABLE IF EXISTS "callPatches", "calls", "talkgroups", "systems", "logs" CASCADE`
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%v in %s", err, q)
		}
	}
	exec(drop)
	defer db.Exec(drop)
	exec(`CREATE TABLE "systems" ("systemId" bigint PRIMARY KEY, "retentionDays" integer NOT NULL DEFAULT 0)`)
	exec(`CREATE TABLE "talkgroups" ("talkgroupId" bigint PRIMARY KEY, "systemId" bigint NOT NULL, "retentionDays" integer NOT NULL DEFAULT 0)`)
	exec(`CREATE TABLE "calls" ("callId" bigserial PRIMARY KEY, "systemId" bigint, "talkgroupId" bigint, "timestamp" bigint NOT NULL, "audioPath" text NOT NULL DEFAULT '')`)
	exec(`CREATE INDEX "calls_timestamp_idx" ON "calls" ("timestamp" DESC)`)
	exec(`CREATE TABLE "callPatches" ("callPatchId" bigserial PRIMARY KEY, "callId" bigint NOT NULL REFERENCES "calls" ("callId") ON DELETE CASCADE)`)
	exec(`CREATE TABLE "logs" ("logId" bigserial PRIMARY KEY, "level" text, "category" text, "message" text, "timestamp" bigint NOT NULL)`)
	// System 1 follows the server setting, system 2 keeps 30 days.
	exec(`INSERT INTO "systems" VALUES (1, 0), (2, 30)`)
	// 10: server setting. 11: keeps 1000 days. 20: system's 30 days. 21: 5 days.
	exec(`INSERT INTO "talkgroups" VALUES (10, 1, 0), (11, 1, 1000), (20, 2, 0), (21, 2, 5)`)

	now := time.Now()
	add := func(sys, tg, days, n int) {
		t.Helper()
		// Every call in a group shares one timestamp, so batches split mid-timestamp.
		exec(`INSERT INTO "calls" ("systemId", "talkgroupId", "timestamp") SELECT $1::bigint, $2::bigint, $3::bigint FROM generate_series(1, $4::int)`,
			sys, tg, now.Add(-time.Duration(days)*24*time.Hour).UnixMilli(), n)
	}
	seed := func() {
		exec(`TRUNCATE "calls" CASCADE`)
		add(1, 10, 366, callPruneBatch*2+7)
		add(1, 10, 364, 3)
		add(1, 11, 400, callPruneBatch+50) // kept, and sits in front of the 366-day calls
		add(1, 11, 1001, 4)
		add(2, 20, 31, 5)
		add(2, 20, 29, 6)
		add(2, 21, 6, 7)
		add(2, 21, 4, 8)
		exec(`INSERT INTO "callPatches" ("callId") SELECT "callId" FROM "calls"`)
	}
	left := func(tg int) (n int) {
		t.Helper()
		if err := db.QueryRow(`SELECT count(*) FROM "calls" WHERE "talkgroupId" = $1`, tg).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	check := func(days uint, wantDeleted int64, want map[int]int) {
		t.Helper()
		controller := &Controller{Options: NewOptions(), Logs: NewLogs(), Config: &Config{BaseDir: t.TempDir()}}
		controller.Database = &Database{Sql: db, Config: &Config{DbType: DbTypePostgresql}}
		controller.Calls = NewCalls(controller)
		controller.AudioStore = NewAudioStore(controller)
		seed()
		n, err := controller.Calls.Prune(controller.Database, days)
		if err != nil {
			t.Fatal(err)
		}
		if n != wantDeleted {
			t.Errorf("days=%d deleted %d, want %d", days, n, wantDeleted)
		}
		for tg, w := range want {
			if got := left(tg); got != w {
				t.Errorf("days=%d talkgroup %d has %d calls left, want %d", days, tg, got, w)
			}
		}
		var orphans int
		if err := db.QueryRow(`SELECT count(*) FROM "callPatches" p WHERE NOT EXISTS (SELECT 1 FROM "calls" c WHERE c."callId" = p."callId")`).Scan(&orphans); err != nil || orphans != 0 {
			t.Errorf("orphans=%d err=%v", orphans, err)
		}
	}
	check(365, int64(callPruneBatch*2+7+4+5+7), map[int]int{10: 3, 11: callPruneBatch + 50, 20: 6, 21: 8})
	// 0 keeps calls forever unless a system or talkgroup sets its own retention.
	check(0, 4+5+7, map[int]int{10: callPruneBatch*2 + 10, 11: callPruneBatch + 50, 20: 6, 21: 8})

	old, recent := now.Add(-366*24*time.Hour).UnixMilli(), now.UnixMilli()
	exec(fmt.Sprintf(`INSERT INTO "logs" ("message", "timestamp") SELECT 'old', %d FROM generate_series(1, %d)`, old, logPruneBatch+10))
	exec(`INSERT INTO "logs" ("message", "timestamp") VALUES ('recent', $1)`, recent)
	if err := NewLogs().Prune(&Database{Sql: db}, 365); err != nil {
		t.Fatal(err)
	}
	var logsLeft int
	if err := db.QueryRow(`SELECT count(*) FROM "logs"`).Scan(&logsLeft); err != nil || logsLeft != 1 {
		t.Errorf("logs left = %d, want 1 (err %v)", logsLeft, err)
	}
}

// Every table that cascades from calls needs an index that leads with callId.
func TestCallCascadeTablesAreIndexed(t *testing.T) {
	schema := strings.Join(PostgresqlSchema, "\n")
	for _, table := range []string{"callPatches", "callUnits", "delayed", "transcriptions", "keywordMatches", "alerts"} {
		if !strings.Contains(schema, fmt.Sprintf(`ON "%s" ("callId"`, table)) {
			t.Errorf("no index on %s that leads with callId", table)
		}
	}
}
