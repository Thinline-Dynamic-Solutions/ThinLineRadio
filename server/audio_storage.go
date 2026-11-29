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
	"errors"
	"fmt"
	"mime"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	AudioStorageDatabase   = "database"
	AudioStorageFilesystem = "filesystem"
	AudioStorageS3         = "s3"

	audioPathPrefixFilesystem = "fs:"
	audioPathPrefixS3         = "s3:"

	audioStorageOpTimeout = 30 * time.Second
)

// AudioStorageConfig selects where new call audio is written. Calls record
// their own location in calls."audioPath", so changing the mode never breaks
// audio that was already written elsewhere.
type AudioStorageConfig struct {
	Mode        string `json:"mode"`
	Path        string `json:"path"`
	S3Endpoint  string `json:"s3Endpoint"`
	S3Region    string `json:"s3Region"`
	S3Bucket    string `json:"s3Bucket"`
	S3Prefix    string `json:"s3Prefix"`
	S3AccessKey string `json:"s3AccessKey"`
	S3SecretKey string `json:"s3SecretKey"`
	S3PathStyle bool   `json:"s3PathStyle"`
	S3CacheMB   uint   `json:"s3CacheMB"`
}

func defaultAudioStorageConfig() AudioStorageConfig {
	return AudioStorageConfig{Mode: AudioStorageDatabase, S3CacheMB: 64}
}

func normalizeAudioStorageMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case AudioStorageFilesystem:
		return AudioStorageFilesystem
	case AudioStorageS3:
		return AudioStorageS3
	default:
		return AudioStorageDatabase
	}
}

func applyAudioStorageFromMap(cfg *AudioStorageConfig, m map[string]any) {
	str := func(key string, dst *string) {
		if v, ok := m[key].(string); ok {
			*dst = strings.TrimSpace(v)
		}
	}
	if v, ok := m["mode"].(string); ok {
		cfg.Mode = normalizeAudioStorageMode(v)
	}
	str("path", &cfg.Path)
	str("s3Endpoint", &cfg.S3Endpoint)
	str("s3Region", &cfg.S3Region)
	str("s3Bucket", &cfg.S3Bucket)
	str("s3Prefix", &cfg.S3Prefix)
	str("s3AccessKey", &cfg.S3AccessKey)
	str("s3SecretKey", &cfg.S3SecretKey)
	if v, ok := anyToBool(m["s3PathStyle"]); ok {
		cfg.S3PathStyle = v
	}
	if v, ok := m["s3CacheMB"].(float64); ok && v >= 0 {
		cfg.S3CacheMB = uint(v)
	}
}

// audioBackend stores blobs under a backend-relative key ("2026/11/28/<id>.m4a").
type audioBackend interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

var errAudioNotFound = errors.New("audio not found")

// AudioStore routes call audio to the database, a local folder or S3.
type AudioStore struct {
	baseDir string
	options func() AudioStorageConfig
	logf    func(level string, msg string)

	mu      sync.Mutex
	s3      *s3Client
	s3Sig   string
	s3Cache *audioCache

	lastWarn  time.Time
	lastSweep time.Time
}

func NewAudioStore(controller *Controller) *AudioStore {
	store := &AudioStore{}
	if controller.Config != nil {
		store.baseDir = controller.Config.BaseDir
	}
	store.options = func() AudioStorageConfig {
		if controller.Options == nil {
			return defaultAudioStorageConfig()
		}
		controller.Options.mutex.Lock()
		defer controller.Options.mutex.Unlock()
		return controller.Options.AudioStorage
	}
	store.logf = func(level string, msg string) {
		if controller.Logs != nil {
			controller.Logs.LogEvent(level, msg)
		}
	}
	return store
}

func (store *AudioStore) config() AudioStorageConfig {
	if store == nil || store.options == nil {
		return defaultAudioStorageConfig()
	}
	cfg := store.options()
	cfg.Mode = normalizeAudioStorageMode(cfg.Mode)
	return cfg
}

// Mode reports where new audio is written.
func (store *AudioStore) Mode() string {
	return store.config().Mode
}

// FilesystemRoot resolves the folder used for filesystem storage.
func (store *AudioStore) FilesystemRoot(cfg AudioStorageConfig) string {
	root := strings.TrimSpace(cfg.Path)
	if root == "" {
		return filepath.Join(store.baseDir, "audio")
	}
	if !filepath.IsAbs(root) {
		return filepath.Join(store.baseDir, root)
	}
	return filepath.Clean(root)
}

func (store *AudioStore) backendFor(cfg AudioStorageConfig, mode string) (audioBackend, string, error) {
	switch mode {
	case AudioStorageFilesystem:
		return &fsAudioBackend{root: store.FilesystemRoot(cfg)}, audioPathPrefixFilesystem, nil
	case AudioStorageS3:
		client, err := store.s3Client(cfg)
		if err != nil {
			return nil, "", err
		}
		return client, audioPathPrefixS3, nil
	}
	return nil, "", fmt.Errorf("audio storage mode %q has no backend", mode)
}

// s3Client returns a client for the current S3 settings, rebuilding it when they change.
func (store *AudioStore) s3Client(cfg AudioStorageConfig) (*s3Client, error) {
	sig := strings.Join([]string{cfg.S3Endpoint, cfg.S3Region, cfg.S3Bucket, cfg.S3AccessKey, cfg.S3SecretKey, fmt.Sprint(cfg.S3PathStyle)}, "\x00")
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.s3 != nil && store.s3Sig == sig {
		store.s3Cache.resize(int64(cfg.S3CacheMB) << 20)
		return store.s3, nil
	}
	client, err := newS3Client(cfg)
	if err != nil {
		return nil, err
	}
	store.s3 = client
	store.s3Sig = sig
	store.s3Cache = newAudioCache(int64(cfg.S3CacheMB) << 20)
	return client, nil
}

func (store *AudioStore) cache() *audioCache {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.s3Cache
}

// audioObjectKey builds a backend key for a call: dated folders keep any one
// directory small, and a random name means two writers can never collide.
func audioObjectKey(prefix string, timestamp time.Time, filename, mimeType string) string {
	if timestamp.IsZero() {
		timestamp = time.Now()
	}
	rel := path.Join(timestamp.UTC().Format("2006/01/02"), uuid.NewString()+audioFileExtension(filename, mimeType))
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return rel
	}
	return prefix + "/" + rel
}

var audioExtPattern = regexp.MustCompile(`^\.[a-z0-9]{1,5}$`)

func audioFileExtension(filename, mimeType string) string {
	if ext := strings.ToLower(filepath.Ext(filename)); audioExtPattern.MatchString(ext) {
		return ext
	}
	switch strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0])) {
	case "audio/mp4", "audio/m4a", "audio/x-m4a", "audio/aac":
		return ".m4a"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "audio/ogg", "audio/opus":
		return ".ogg"
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 && audioExtPattern.MatchString(exts[0]) {
		return exts[0]
	}
	return ".bin"
}

// splitAudioPath splits a stored calls."audioPath" into backend mode and key.
func splitAudioPath(stored string) (string, string, bool) {
	switch {
	case strings.HasPrefix(stored, audioPathPrefixFilesystem):
		return AudioStorageFilesystem, strings.TrimPrefix(stored, audioPathPrefixFilesystem), true
	case strings.HasPrefix(stored, audioPathPrefixS3):
		return AudioStorageS3, strings.TrimPrefix(stored, audioPathPrefixS3), true
	}
	return "", "", false
}

// Save writes audio to the active external backend and returns the value for
// calls."audioPath". It returns "" when audio belongs in the database.
func (store *AudioStore) Save(ctx context.Context, data []byte, timestamp time.Time, filename, mimeType string) (string, error) {
	if store == nil || len(data) == 0 {
		return "", nil
	}
	cfg := store.config()
	return store.saveTo(ctx, cfg, cfg.Mode, data, timestamp, filename, mimeType)
}

func (store *AudioStore) saveTo(ctx context.Context, cfg AudioStorageConfig, mode string, data []byte, timestamp time.Time, filename, mimeType string) (string, error) {
	if mode == AudioStorageDatabase {
		return "", nil
	}
	backend, prefix, err := store.backendFor(cfg, mode)
	if err != nil {
		return "", err
	}
	keyPrefix := ""
	if mode == AudioStorageS3 {
		keyPrefix = cfg.S3Prefix
	}
	key := audioObjectKey(keyPrefix, timestamp, filename, mimeType)
	ctx, cancel := context.WithTimeout(ctx, audioStorageOpTimeout)
	defer cancel()
	if err := backend.Put(ctx, key, data, mimeType); err != nil {
		return "", err
	}
	if mode == AudioStorageS3 {
		store.cache().put(prefix+key, data)
	}
	return prefix + key, nil
}

// Load returns a call's audio: the database bytes when audioPath is empty,
// otherwise the blob from the backend named in audioPath.
func (store *AudioStore) Load(ctx context.Context, audioPath string, dbAudio []byte) ([]byte, error) {
	if audioPath == "" {
		return dbAudio, nil
	}
	if store == nil {
		return nil, fmt.Errorf("audio %s: no audio store", audioPath)
	}
	mode, key, ok := splitAudioPath(audioPath)
	if !ok {
		return nil, fmt.Errorf("audio %s: unknown storage location", audioPath)
	}
	cfg := store.config()
	if mode == AudioStorageS3 {
		if data, ok := store.cacheFor(cfg).get(audioPath); ok {
			return data, nil
		}
	}
	backend, _, err := store.backendFor(cfg, mode)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, audioStorageOpTimeout)
	defer cancel()
	data, err := backend.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("audio %s: %w", audioPath, err)
	}
	if mode == AudioStorageS3 {
		store.cache().put(audioPath, data)
	}
	return data, nil
}

func (store *AudioStore) cacheFor(cfg AudioStorageConfig) *audioCache {
	if _, err := store.s3Client(cfg); err != nil {
		return nil
	}
	return store.cache()
}

// LoadOrLog is Load for callers that treat missing audio as "no audio".
func (store *AudioStore) LoadOrLog(audioPath string, dbAudio []byte) []byte {
	data, err := store.Load(context.Background(), audioPath, dbAudio)
	if err != nil {
		store.warn(fmt.Sprintf("audio storage: %v", err))
		return nil
	}
	return data
}

// Delete removes external blobs. Database-stored audio (empty path) is skipped.
func (store *AudioStore) Delete(ctx context.Context, audioPaths []string) (deleted int, firstErr error) {
	if store == nil || len(audioPaths) == 0 {
		return 0, nil
	}
	cfg := store.config()
	sem := make(chan struct{}, 8)
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, stored := range audioPaths {
		mode, key, ok := splitAudioPath(stored)
		if !ok {
			continue
		}
		backend, _, err := store.backendFor(cfg, mode)
		if err != nil {
			mu.Lock()
			if firstErr == nil {
				firstErr = err
			}
			mu.Unlock()
			continue
		}
		if mode == AudioStorageS3 {
			store.cache().remove(stored)
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(backend audioBackend, key string) {
			defer wg.Done()
			defer func() { <-sem }()
			opCtx, cancel := context.WithTimeout(ctx, audioStorageOpTimeout)
			err := backend.Delete(opCtx, key)
			cancel()
			mu.Lock()
			defer mu.Unlock()
			if err != nil && !errors.Is(err, errAudioNotFound) {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			deleted++
		}(backend, key)
	}
	wg.Wait()
	return deleted, firstErr
}

// DeleteAsync removes blobs in the background after their call rows are gone.
func (store *AudioStore) DeleteAsync(audioPaths []string) {
	if store == nil || len(audioPaths) == 0 {
		return
	}
	go func() {
		if _, err := store.Delete(context.Background(), audioPaths); err != nil {
			store.warn(fmt.Sprintf("audio storage: deleting %d file(s) after call removal: %v", len(audioPaths), err))
		}
	}()
}

// warn logs at most once a minute so a full disk or an S3 outage cannot flood the log.
func (store *AudioStore) warn(msg string) {
	if store == nil || store.logf == nil {
		return
	}
	store.mu.Lock()
	if time.Since(store.lastWarn) < time.Minute {
		store.mu.Unlock()
		return
	}
	store.lastWarn = time.Now()
	store.mu.Unlock()
	store.logf(LogLevelWarn, msg)
}

// fsAudioBackend stores blobs as files below root.
type fsAudioBackend struct {
	root string
}

func (b *fsAudioBackend) file(key string) (string, error) {
	clean := path.Clean("/" + key)
	if clean == "/" || strings.Contains(key, "..") || strings.Contains(key, "\\") {
		return "", fmt.Errorf("invalid audio key %q", key)
	}
	return filepath.Join(b.root, filepath.FromSlash(strings.TrimPrefix(clean, "/"))), nil
}

func (b *fsAudioBackend) Put(_ context.Context, key string, data []byte, _ string) error {
	name, err := b.file(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmpName, name)
	}
	if err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func (b *fsAudioBackend) Get(_ context.Context, key string) ([]byte, error) {
	name, err := b.file(key)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errAudioNotFound
	}
	return data, err
}

func (b *fsAudioBackend) Delete(_ context.Context, key string) error {
	name, err := b.file(key)
	if err != nil {
		return err
	}
	if err := os.Remove(name); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errAudioNotFound
		}
		return err
	}
	// Drop now-empty day/month/year folders; Remove fails harmlessly on non-empty ones.
	for dir := filepath.Dir(name); dir != b.root && strings.HasPrefix(dir, b.root); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			break
		}
	}
	return nil
}
