package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Set TLR_TEST_PG_DSN (e.g. "host=127.0.0.1 port=5433 dbname=tlrtest sslmode=disable")
// to run these against a scratch Postgres database. The test owns its own table.
func audioStoragePgController(t *testing.T) (*Controller, *fakeS3, func()) {
	t.Helper()
	dsn := os.Getenv("TLR_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("TLR_TEST_PG_DSN not set")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`DROP TABLE IF EXISTS "calls"`,
		`CREATE TABLE "calls" ("callId" bigserial PRIMARY KEY, "audio" bytea NOT NULL, "audioFilename" text NOT NULL DEFAULT '', "audioMime" text NOT NULL DEFAULT '', "timestamp" bigint NOT NULL DEFAULT 0, "isDuplicate" boolean NOT NULL DEFAULT false)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	controller := &Controller{Options: NewOptions(), Logs: NewLogs(), Config: &Config{BaseDir: t.TempDir()}}
	controller.Database = &Database{Sql: db, Config: &Config{DbType: DbTypePostgresql}}
	if err := migrateCallsAudioPath(controller.Database); err != nil {
		t.Fatal(err)
	}
	controller.Calls = NewCalls(controller)
	controller.AudioStore = NewAudioStore(controller)
	controller.AudioMigration = NewAudioMigration(controller)

	fake := &fakeS3{objects: map[string][]byte{}, bucket: "calls"}
	srv := httptest.NewServer(fake)
	controller.Options.AudioStorage = AudioStorageConfig{Mode: AudioStorageDatabase, S3Endpoint: srv.URL, S3Bucket: "calls",
		S3AccessKey: "key", S3SecretKey: "secret", S3PathStyle: true, S3CacheMB: 1}
	return controller, fake, func() {
		srv.Close()
		db.Exec(`DROP TABLE IF EXISTS "calls"`)
		db.Close()
	}
}

func setAudioMode(c *Controller, mode string) {
	c.Options.mutex.Lock()
	c.Options.AudioStorage.Mode = mode
	c.Options.mutex.Unlock()
}

func insertTestCall(t *testing.T, c *Controller, audio []byte) uint64 {
	t.Helper()
	call := &Call{Audio: audio, AudioFilename: "c.m4a", AudioMime: "audio/mp4", Timestamp: time.Now()}
	if store := c.AudioStore; store != nil {
		p, err := store.Save(context.Background(), audio, call.Timestamp, call.AudioFilename, call.AudioMime)
		if err != nil {
			t.Fatal(err)
		}
		call.AudioPath = p
	}
	dbAudio := audio
	if call.AudioPath != "" {
		dbAudio = []byte{}
	}
	var id uint64
	if err := c.Database.Sql.QueryRow(`INSERT INTO "calls" ("audio", "audioPath", "audioFilename", "audioMime", "timestamp") VALUES ($1, $2, $3, $4, $5) RETURNING "callId"`,
		dbAudio, call.AudioPath, call.AudioFilename, call.AudioMime, call.Timestamp.UnixMilli()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func callAudio(t *testing.T, c *Controller, id uint64) ([]byte, string) {
	t.Helper()
	var audio []byte
	var path string
	if err := c.Database.Sql.QueryRow(`SELECT "audio", "audioPath" FROM "calls" WHERE "callId" = $1`, id).Scan(&audio, &path); err != nil {
		t.Fatal(err)
	}
	return c.Calls.loadAudio(path, audio), path
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func countFiles(root string) int {
	n := 0
	filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func TestAudioStoragePgDeleteRemovesFiles(t *testing.T) {
	c, _, done := audioStoragePgController(t)
	defer done()
	setAudioMode(c, AudioStorageFilesystem)
	root := c.AudioStore.FilesystemRoot(c.AudioStore.config())

	keep := insertTestCall(t, c, []byte("keep"))
	drop := insertTestCall(t, c, []byte("drop"))
	if countFiles(root) != 2 {
		t.Fatalf("expected 2 files, got %d", countFiles(root))
	}
	if err := c.Calls.DeleteByIDs(c.Database, []uint64{drop}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "deleted call's file to be removed", func() bool { return countFiles(root) == 1 })
	if got, _ := callAudio(t, c, keep); string(got) != "keep" {
		t.Fatalf("remaining call audio = %q", got)
	}
	if err := c.Calls.PurgeAll(c.Database); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "purge to remove files", func() bool { return countFiles(root) == 0 })
}

func runMigration(t *testing.T, c *Controller, mode string) AudioMigrationStatus {
	t.Helper()
	setAudioMode(c, mode)
	if err := c.AudioMigration.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "migration to "+mode, func() bool { return !c.AudioMigration.Status().Running })
	st := c.AudioMigration.Status()
	if st.Phase != "done" || st.Failed != 0 {
		t.Fatalf("migration to %s: %+v", mode, st)
	}
	return st
}

func TestAudioStoragePgMigrationAcrossBackends(t *testing.T) {
	c, fake, done := audioStoragePgController(t)
	defer done()
	root := c.AudioStore.FilesystemRoot(c.AudioStore.config())

	payloads := map[uint64][]byte{}
	for i := 0; i < 120; i++ {
		data := []byte(fmt.Sprintf("audio-%03d", i))
		payloads[insertTestCall(t, c, data)] = data
	}
	empty := insertTestCall(t, c, []byte{})

	check := func(stage, wantPrefix string) {
		t.Helper()
		for id, want := range payloads {
			got, path := callAudio(t, c, id)
			if !bytes.Equal(got, want) {
				t.Fatalf("%s: call %d audio = %q, want %q", stage, id, got, want)
			}
			if !strings.HasPrefix(path, wantPrefix) || (wantPrefix == "" && path != "") {
				t.Fatalf("%s: call %d path = %q, want prefix %q", stage, id, path, wantPrefix)
			}
		}
	}

	if st := runMigration(t, c, AudioStorageFilesystem); st.Total != 120 || st.Moved != 120 {
		t.Fatalf("db->fs moved %+v", st)
	}
	check("filesystem", "fs:")
	var dbBytes int64
	c.Database.Sql.QueryRow(`SELECT COALESCE(SUM(length("audio")), 0) FROM "calls"`).Scan(&dbBytes)
	if dbBytes != 0 {
		t.Fatalf("database still holds %d audio bytes after move", dbBytes)
	}
	if countFiles(root) != 120 {
		t.Fatalf("expected 120 files, got %d", countFiles(root))
	}

	runMigration(t, c, AudioStorageS3)
	check("s3", "s3:")
	waitFor(t, "old files removed", func() bool { return countFiles(root) == 0 })
	if len(fake.objects) != 120 {
		t.Fatalf("expected 120 objects, got %d", len(fake.objects))
	}

	runMigration(t, c, AudioStorageDatabase)
	check("database", "")
	if len(fake.objects) != 0 {
		t.Fatalf("expected bucket empty after moving back, got %d", len(fake.objects))
	}
	if got, path := callAudio(t, c, empty); len(got) != 0 || path != "" {
		t.Fatal("calls without audio are left alone")
	}

	// Nothing left to move.
	if st := runMigration(t, c, AudioStorageDatabase); st.Total != 0 {
		t.Fatalf("second run should find nothing, got %+v", st)
	}
}

func TestAudioStoragePgSweepRemovesOnlyOrphans(t *testing.T) {
	c, fake, done := audioStoragePgController(t)
	defer done()
	setAudioMode(c, AudioStorageFilesystem)
	root := c.AudioStore.FilesystemRoot(c.AudioStore.config())

	kept := insertTestCall(t, c, []byte("kept"))
	orphan := insertTestCall(t, c, []byte("orphan"))
	_, orphanPath := callAudio(t, c, orphan)
	// Simulate a cascade delete that bypasses the store.
	c.Database.Sql.Exec(`DELETE FROM "calls" WHERE "callId" = $1`, orphan)

	unrelated := filepath.Join(root, "notes.txt")
	os.WriteFile(unrelated, []byte("operator file"), 0o640)
	fresh := insertTestCall(t, c, []byte("fresh"))
	_, freshPath := callAudio(t, c, fresh)
	c.Database.Sql.Exec(`DELETE FROM "calls" WHERE "callId" = $1`, fresh)

	old := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{orphanPath, unrelated} {
		_, key, _ := splitAudioPath(p)
		name := filepath.Join(root, filepath.FromSlash(key))
		if p == unrelated {
			name = unrelated
		}
		os.Chtimes(name, old, old)
	}
	_, keptPath := callAudio(t, c, kept)
	_, keptKey, _ := splitAudioPath(keptPath)
	os.Chtimes(filepath.Join(root, filepath.FromSlash(keptKey)), old, old)

	// An orphaned S3 object as well.
	fake.objects["2026/01/01/00000000-0000-0000-0000-000000000000.m4a"] = []byte("x")
	fake.objects["unrelated/object"] = []byte("x")

	removed, err := c.AudioStore.SweepOrphans(context.Background(), c.Database)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("removed %d, want the old orphan file and the orphan object", removed)
	}
	if got, _ := callAudio(t, c, kept); string(got) != "kept" {
		t.Fatal("referenced audio must survive the sweep")
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatal("files not written by the store must survive the sweep")
	}
	_, freshKey, _ := splitAudioPath(freshPath)
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(freshKey))); err != nil {
		t.Fatal("files newer than an hour must survive the sweep")
	}
	if _, ok := fake.objects["unrelated/object"]; !ok {
		t.Fatal("unrelated bucket objects must survive the sweep")
	}
}
