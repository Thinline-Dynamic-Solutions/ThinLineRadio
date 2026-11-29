// Copyright (C) 2025 Thinline Dynamic Solutions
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

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lib/pq"
	"github.com/shirou/gopsutil/v4/disk"
)

const (
	audioMigrationBatch = 50
	audioOrphanMinAge   = time.Hour
	audioSweepBatch     = 500
)

// AudioMigrationStatus is reported to the admin UI while existing audio is moved.
type AudioMigrationStatus struct {
	Running    bool   `json:"running"`
	Phase      string `json:"phase"` // counting, moving, vacuum, done, cancelled, failed
	Target     string `json:"target"`
	Total      int64  `json:"total"`
	Moved      int64  `json:"moved"`
	Failed     int64  `json:"failed"`
	LastError  string `json:"lastError,omitempty"`
	StartedAt  int64  `json:"startedAt,omitempty"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
}

// AudioMigration moves existing call audio into the currently selected storage.
type AudioMigration struct {
	controller *Controller
	mu         sync.Mutex
	status     AudioMigrationStatus
	cancel     context.CancelFunc
}

func NewAudioMigration(controller *Controller) *AudioMigration {
	return &AudioMigration{controller: controller}
}

func (m *AudioMigration) Status() AudioMigrationStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

func (m *AudioMigration) update(fn func(*AudioMigrationStatus)) {
	m.mu.Lock()
	fn(&m.status)
	m.mu.Unlock()
}

func (m *AudioMigration) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status.Running {
		return errors.New("a move is already running")
	}
	store := m.controller.AudioStore
	cfg := store.config()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.status = AudioMigrationStatus{Running: true, Phase: "counting", Target: cfg.Mode, StartedAt: time.Now().UnixMilli()}
	go m.run(ctx, cfg)
	return nil
}

func (m *AudioMigration) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
	}
}

// audioMigrationFilter selects calls whose audio is not yet in the target storage.
func audioMigrationFilter(target string) string {
	switch target {
	case AudioStorageFilesystem:
		return `(("audioPath" = '' AND length("audio") > 0) OR ("audioPath" <> '' AND "audioPath" NOT LIKE 'fs:%'))`
	case AudioStorageS3:
		return `(("audioPath" = '' AND length("audio") > 0) OR ("audioPath" <> '' AND "audioPath" NOT LIKE 's3:%'))`
	}
	return `("audioPath" <> '')`
}

func (m *AudioMigration) run(ctx context.Context, cfg AudioStorageConfig) {
	db := m.controller.Database
	store := m.controller.AudioStore
	logs := m.controller.Logs
	filter := audioMigrationFilter(cfg.Mode)

	finish := func(phase string, err error) {
		m.update(func(s *AudioMigrationStatus) {
			s.Running = false
			s.Phase = phase
			s.FinishedAt = time.Now().UnixMilli()
			if err != nil {
				s.LastError = err.Error()
			}
		})
		st := m.Status()
		logs.LogEvent(LogLevelInfo, fmt.Sprintf("audio storage: move to %s %s (%d moved, %d failed)", cfg.Mode, phase, st.Moved, st.Failed))
	}

	var total int64
	if err := db.Sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM "calls" WHERE `+filter).Scan(&total); err != nil {
		finish(phaseFor(ctx, "failed"), err)
		return
	}
	m.update(func(s *AudioMigrationStatus) { s.Total = total; s.Phase = "moving" })
	logs.LogEvent(LogLevelInfo, fmt.Sprintf("audio storage: moving %d call(s) to %s", total, cfg.Mode))

	query := `SELECT "callId", "audio", "audioPath", "audioFilename", "audioMime", "timestamp" FROM "calls" WHERE "callId" > $1 AND ` + filter + ` ORDER BY "callId" LIMIT ` + fmt.Sprint(audioMigrationBatch)
	type row struct {
		id        uint64
		audio     []byte
		audioPath string
		filename  string
		mime      string
		timestamp int64
	}
	var lastId uint64
	for {
		if ctx.Err() != nil {
			finish("cancelled", nil)
			return
		}
		rows, err := db.Sql.QueryContext(ctx, query, lastId)
		if err != nil {
			finish(phaseFor(ctx, "failed"), err)
			return
		}
		var batch []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.audio, &r.audioPath, &r.filename, &r.mime, &r.timestamp); err != nil {
				rows.Close()
				finish("failed", err)
				return
			}
			batch = append(batch, r)
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		for _, r := range batch {
			lastId = r.id
			if err := m.moveOne(ctx, store, cfg, r.id, r.audio, r.audioPath, r.filename, r.mime, time.UnixMilli(r.timestamp)); err != nil {
				if ctx.Err() != nil {
					finish("cancelled", nil)
					return
				}
				m.update(func(s *AudioMigrationStatus) { s.Failed++; s.LastError = fmt.Sprintf("call %d: %v", r.id, err) })
				continue
			}
			m.update(func(s *AudioMigrationStatus) { s.Moved++ })
		}
	}

	if cfg.Mode != AudioStorageDatabase && m.Status().Moved > 0 {
		// Plain VACUUM makes the freed audio space reusable without locking the table.
		m.update(func(s *AudioMigrationStatus) { s.Phase = "vacuum" })
		if _, err := db.Sql.ExecContext(ctx, `VACUUM (ANALYZE) "calls"`); err != nil && ctx.Err() == nil {
			logs.LogEvent(LogLevelWarn, fmt.Sprintf("audio storage: VACUUM after move failed: %v", err))
		}
	}
	finish(phaseFor(ctx, "done"), nil)
}

func phaseFor(ctx context.Context, phase string) string {
	if ctx.Err() != nil {
		return "cancelled"
	}
	return phase
}

func (m *AudioMigration) moveOne(ctx context.Context, store *AudioStore, cfg AudioStorageConfig, callId uint64, dbAudio []byte, oldPath, filename, mimeType string, timestamp time.Time) error {
	data, err := store.Load(ctx, oldPath, dbAudio)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("no audio")
	}
	newPath, err := store.saveTo(ctx, cfg, cfg.Mode, data, timestamp, filename, mimeType)
	if err != nil {
		return err
	}
	newDbAudio := []byte{}
	if newPath == "" {
		newDbAudio = data
	}
	res, err := m.controller.Database.Sql.ExecContext(ctx, `UPDATE "calls" SET "audio" = $1, "audioPath" = $2 WHERE "callId" = $3 AND "audioPath" = $4`, newDbAudio, newPath, callId, oldPath)
	if err != nil {
		if newPath != "" {
			store.Delete(context.Background(), []string{newPath})
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Call was deleted or changed while copying.
		if newPath != "" {
			store.Delete(context.Background(), []string{newPath})
		}
		return nil
	}
	if oldPath != "" {
		if _, err := store.Delete(ctx, []string{oldPath}); err != nil {
			store.warn(fmt.Sprintf("audio storage: moved call %d but could not remove old copy %s: %v", callId, oldPath, err))
		}
	}
	return nil
}

var (
	audioSweepDirPattern  = regexp.MustCompile(`^\d{4}(/\d{2}(/\d{2})?)?$`)
	audioSweepFilePattern = regexp.MustCompile(`^\d{4}/\d{2}/\d{2}/(?:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\.[a-z0-9]{1,5}|\.tmp-\d+)$`)
)

// SweepOrphansIfDue runs SweepOrphans at most once a day.
func (store *AudioStore) SweepOrphansIfDue(ctx context.Context, db *Database) (int, error) {
	store.mu.Lock()
	if time.Since(store.lastSweep) < 20*time.Hour {
		store.mu.Unlock()
		return 0, nil
	}
	store.lastSweep = time.Now()
	store.mu.Unlock()
	return store.SweepOrphans(ctx, db)
}

// SweepOrphans deletes stored audio that no call references any more, such as
// files left behind when a whole system is deleted (its calls cascade away in
// the database). Only names this store writes are considered, and only once
// they are an hour old, so in-flight writes and unrelated files are never touched.
func (store *AudioStore) SweepOrphans(ctx context.Context, db *Database) (int, error) {
	cfg := store.config()
	removed := 0

	fsBackend := &fsAudioBackend{root: store.FilesystemRoot(cfg)}
	n, err := store.sweepFilesystem(ctx, db, fsBackend)
	removed += n
	if err != nil {
		return removed, err
	}

	if cfg.S3Bucket != "" && cfg.S3AccessKey != "" && cfg.S3SecretKey != "" {
		client, err := store.s3Client(cfg)
		if err != nil {
			return removed, err
		}
		n, err := store.sweepS3(ctx, db, client, strings.Trim(cfg.S3Prefix, "/"))
		removed += n
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (store *AudioStore) sweepFilesystem(ctx context.Context, db *Database, backend *fsAudioBackend) (int, error) {
	if info, err := os.Stat(backend.root); err != nil || !info.IsDir() {
		return 0, nil
	}
	cutoff := time.Now().Add(-audioOrphanMinAge)
	removed := 0
	var batch []string
	flush := func() error {
		n, err := store.deleteUnreferenced(ctx, db, audioPathPrefixFilesystem, batch, func(key string) error {
			return backend.Delete(ctx, key)
		})
		removed += n
		batch = batch[:0]
		return err
	}
	err := filepath.WalkDir(backend.root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, relErr := filepath.Rel(backend.root, name)
		if relErr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if !audioSweepDirPattern.MatchString(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if !audioSweepFilePattern.MatchString(rel) {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			return nil
		}
		if strings.HasPrefix(filepath.Base(rel), ".tmp-") {
			if os.Remove(name) == nil {
				removed++
			}
			return nil
		}
		batch = append(batch, rel)
		if len(batch) >= audioSweepBatch {
			return flush()
		}
		return nil
	})
	if err != nil {
		return removed, err
	}
	return removed, flush()
}

func (store *AudioStore) sweepS3(ctx context.Context, db *Database, client *s3Client, prefix string) (int, error) {
	listPrefix := ""
	if prefix != "" {
		listPrefix = prefix + "/"
	}
	cutoff := time.Now().Add(-audioOrphanMinAge)
	removed := 0
	err := client.List(ctx, listPrefix, func(objects []s3Object) error {
		var batch []string
		for _, obj := range objects {
			if !audioSweepFilePattern.MatchString(strings.TrimPrefix(obj.Key, listPrefix)) || obj.LastModified.After(cutoff) {
				continue
			}
			batch = append(batch, obj.Key)
		}
		n, err := store.deleteUnreferenced(ctx, db, audioPathPrefixS3, batch, func(key string) error {
			store.cache().remove(audioPathPrefixS3 + key)
			return client.Delete(ctx, key)
		})
		removed += n
		return err
	})
	return removed, err
}

func (store *AudioStore) deleteUnreferenced(ctx context.Context, db *Database, prefix string, keys []string, del func(string) error) (int, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	stored := make([]string, len(keys))
	for i, key := range keys {
		stored[i] = prefix + key
	}
	rows, err := db.Sql.QueryContext(ctx, `SELECT "audioPath" FROM "calls" WHERE "audioPath" = ANY($1)`, pq.StringArray(stored))
	if err != nil {
		return 0, err
	}
	referenced := make(map[string]bool, len(stored))
	for rows.Next() {
		var p string
		if rows.Scan(&p) == nil {
			referenced[p] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	removed := 0
	for i, key := range keys {
		if referenced[stored[i]] {
			continue
		}
		if err := del(key); err == nil || errors.Is(err, errAudioNotFound) {
			removed++
		}
	}
	return removed, nil
}

// validateAudioStorageConfig checks settings before they are saved.
func (store *AudioStore) validateAudioStorageConfig(cfg AudioStorageConfig) error {
	switch normalizeAudioStorageMode(cfg.Mode) {
	case AudioStorageFilesystem:
		root := store.FilesystemRoot(cfg)
		if err := os.MkdirAll(root, 0o750); err != nil {
			return fmt.Errorf("cannot create audio folder %s: %v", root, err)
		}
	case AudioStorageS3:
		if _, err := newS3Client(cfg); err != nil {
			return err
		}
	}
	return nil
}

// testAudioStorage writes, reads back and deletes a small object using cfg
// without touching the live store's clients.
func (store *AudioStore) testAudioStorage(ctx context.Context, cfg AudioStorageConfig) (map[string]any, error) {
	mode := normalizeAudioStorageMode(cfg.Mode)
	var (
		backend audioBackend
		prefix  string
	)
	switch mode {
	case AudioStorageFilesystem:
		backend = &fsAudioBackend{root: store.FilesystemRoot(cfg)}
	case AudioStorageS3:
		client, err := newS3Client(cfg)
		if err != nil {
			return nil, err
		}
		backend = client
		prefix = cfg.S3Prefix
	default:
		return map[string]any{"ok": true}, nil
	}
	payload := []byte(fmt.Sprintf("ThinLine Radio storage test %d", time.Now().UnixNano()))
	key := audioObjectKey(prefix, time.Now(), "storage-test.txt", "text/plain")
	ctx, cancel := context.WithTimeout(ctx, audioStorageOpTimeout)
	defer cancel()

	start := time.Now()
	if err := backend.Put(ctx, key, payload, "text/plain"); err != nil {
		return nil, fmt.Errorf("write failed: %v", err)
	}
	writeMs := time.Since(start).Milliseconds()

	start = time.Now()
	got, err := backend.Get(ctx, key)
	readMs := time.Since(start).Milliseconds()
	if delErr := backend.Delete(ctx, key); delErr != nil && err == nil {
		return nil, fmt.Errorf("delete failed: %v", delErr)
	}
	if err != nil {
		return nil, fmt.Errorf("read failed: %v", err)
	}
	if string(got) != string(payload) {
		return nil, errors.New("read back different data than was written")
	}
	return map[string]any{"ok": true, "writeMs": writeMs, "readMs": readMs}, nil
}

// AudioStorageHandler serves the Storage panel:
//
//	GET    /api/admin/audio-storage[?counts=1]  status, disk usage, optional per-backend call counts
//	POST   /api/admin/audio-storage/test        test unsaved settings
//	POST   /api/admin/audio-storage/migrate     move existing audio to the current storage
//	DELETE /api/admin/audio-storage/migrate     stop the move
//	POST   /api/admin/audio-storage/sweep       remove orphaned files now
func (admin *Admin) AudioStorageHandler(w http.ResponseWriter, r *http.Request) {
	if !admin.ValidateToken(admin.GetAuthorization(r)) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	controller := admin.Controller
	store := controller.AudioStore
	action := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/audio-storage"), "/")
	writeErr := func(status int, err error) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
	}

	switch {
	case action == "" && r.Method == http.MethodGet:
		cfg := store.config()
		root := store.FilesystemRoot(cfg)
		resp := map[string]any{
			"mode":           cfg.Mode,
			"filesystemRoot": root,
			"migration":      controller.AudioMigration.Status(),
		}
		if usage := audioStorageDiskUsage(root); usage != nil {
			resp["filesystemFreeBytes"] = usage.Free
			resp["filesystemTotalBytes"] = usage.Total
		}
		var tableBytes int64
		if controller.Database.Sql.QueryRow(`SELECT pg_total_relation_size('"calls"')`).Scan(&tableBytes) == nil {
			resp["callsTableBytes"] = tableBytes
		}
		if r.URL.Query().Get("counts") == "1" {
			var inDb, onDisk, inS3 int64
			err := controller.Database.Sql.QueryRow(`SELECT
				COUNT(*) FILTER (WHERE "audioPath" = '' AND length("audio") > 0),
				COUNT(*) FILTER (WHERE "audioPath" LIKE 'fs:%'),
				COUNT(*) FILTER (WHERE "audioPath" LIKE 's3:%')
				FROM "calls"`).Scan(&inDb, &onDisk, &inS3)
			if err != nil {
				writeErr(http.StatusInternalServerError, err)
				return
			}
			resp["counts"] = map[string]int64{AudioStorageDatabase: inDb, AudioStorageFilesystem: onDisk, AudioStorageS3: inS3}
		}
		json.NewEncoder(w).Encode(resp)

	case action == "test" && r.Method == http.MethodPost:
		raw := map[string]any{}
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			writeErr(http.StatusBadRequest, errors.New("invalid request body"))
			return
		}
		cfg := store.config()
		applyAudioStorageFromMap(&cfg, raw)
		result, err := store.testAudioStorage(r.Context(), cfg)
		if err != nil {
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		json.NewEncoder(w).Encode(result)

	case action == "migrate" && r.Method == http.MethodPost:
		if err := controller.AudioMigration.Start(); err != nil {
			writeErr(http.StatusConflict, err)
			return
		}
		json.NewEncoder(w).Encode(controller.AudioMigration.Status())

	case action == "migrate" && r.Method == http.MethodDelete:
		controller.AudioMigration.Cancel()
		json.NewEncoder(w).Encode(controller.AudioMigration.Status())

	case action == "sweep" && r.Method == http.MethodPost:
		go func() {
			n, err := store.SweepOrphans(context.Background(), controller.Database)
			if err != nil {
				controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("audio storage: orphan cleanup stopped after %d file(s): %v", n, err))
				return
			}
			controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("audio storage: orphan cleanup removed %d file(s)", n))
		}()
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]bool{"started": true})

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// audioStorageDiskUsage reports the disk holding root, or its nearest existing parent.
func audioStorageDiskUsage(root string) *disk.UsageStat {
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(dir); err == nil {
			usage, err := disk.Usage(dir)
			if err != nil {
				return nil
			}
			return usage
		}
		if parent := filepath.Dir(dir); parent == dir {
			return nil
		}
	}
}
