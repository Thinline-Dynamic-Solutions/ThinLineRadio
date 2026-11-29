package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func testAudioStore(t *testing.T, cfg AudioStorageConfig) *AudioStore {
	t.Helper()
	return &AudioStore{
		baseDir: t.TempDir(),
		options: func() AudioStorageConfig { return cfg },
		logf:    func(string, string) {},
	}
}

func TestAudioObjectKeyMatchesSweepPattern(t *testing.T) {
	ts := time.Date(2026, 11, 28, 23, 30, 0, 0, time.FixedZone("EST", -5*3600))
	key := audioObjectKey("", ts, "call.m4a", "audio/mp4")
	if !strings.HasPrefix(key, "2026/11/29/") || !strings.HasSuffix(key, ".m4a") {
		t.Fatalf("key %q should be dated in UTC with the file extension", key)
	}
	if !audioSweepFilePattern.MatchString(key) {
		t.Fatalf("sweep pattern must match keys this store writes: %q", key)
	}
	prefixed := audioObjectKey("/radio/audio/", ts, "", "audio/mpeg")
	if !strings.HasPrefix(prefixed, "radio/audio/2026/11/29/") || !strings.HasSuffix(prefixed, ".mp3") {
		t.Fatalf("unexpected prefixed key %q", prefixed)
	}
	for _, tc := range []struct{ filename, mime, want string }{
		{"x.WAV", "", ".wav"},
		{"noext", "audio/aac", ".m4a"},
		{"weird.toolongext", "", ".bin"},
		{"", "", ".bin"},
	} {
		if got := audioFileExtension(tc.filename, tc.mime); got != tc.want {
			t.Errorf("audioFileExtension(%q, %q) = %q, want %q", tc.filename, tc.mime, got, tc.want)
		}
	}
}

func TestAudioStoreFilesystemRoundTrip(t *testing.T) {
	store := testAudioStore(t, AudioStorageConfig{Mode: AudioStorageFilesystem})
	audio := []byte("fake m4a payload")

	stored, err := store.Save(context.Background(), audio, time.Now(), "call.m4a", "audio/mp4")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "fs:") {
		t.Fatalf("stored path %q should be filesystem", stored)
	}
	got, err := store.Load(context.Background(), stored, nil)
	if err != nil || !bytes.Equal(got, audio) {
		t.Fatalf("Load = %q, %v", got, err)
	}

	root := store.FilesystemRoot(store.config())
	if n, err := store.Delete(context.Background(), []string{stored, ""}); err != nil || n != 1 {
		t.Fatalf("Delete = %d, %v", n, err)
	}
	if _, err := store.Load(context.Background(), stored, nil); !errors.Is(err, errAudioNotFound) {
		t.Fatalf("Load after delete err = %v, want not found", err)
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatalf("empty dated folders should be removed, found %d entries", len(entries))
	}
}

func TestAudioStoreDatabaseModeKeepsAudioInRow(t *testing.T) {
	store := testAudioStore(t, AudioStorageConfig{Mode: AudioStorageDatabase})
	stored, err := store.Save(context.Background(), []byte("x"), time.Now(), "a.m4a", "")
	if err != nil || stored != "" {
		t.Fatalf("database mode Save = %q, %v; want empty path", stored, err)
	}
	got, err := store.Load(context.Background(), "", []byte("row bytes"))
	if err != nil || string(got) != "row bytes" {
		t.Fatalf("Load with empty path = %q, %v", got, err)
	}
	var nilStore *AudioStore
	if got := nilStore.LoadOrLog("fs:2026/01/01/x.m4a", nil); got != nil {
		t.Fatal("nil store must not panic and returns no audio")
	}
}

func TestFilesystemBackendRejectsEscapingKeys(t *testing.T) {
	b := &fsAudioBackend{root: t.TempDir()}
	for _, key := range []string{"../etc/passwd", "2026/../../x", "", "a\\b"} {
		if err := b.Put(context.Background(), key, []byte("x"), ""); err == nil {
			t.Errorf("Put(%q) should be rejected", key)
		}
	}
}

func TestAudioStoreRelativePathUsesBaseDir(t *testing.T) {
	store := testAudioStore(t, AudioStorageConfig{})
	if got := store.FilesystemRoot(AudioStorageConfig{}); got != filepath.Join(store.baseDir, "audio") {
		t.Fatalf("default root = %q", got)
	}
	if got := store.FilesystemRoot(AudioStorageConfig{Path: "media"}); got != filepath.Join(store.baseDir, "media") {
		t.Fatalf("relative root = %q", got)
	}
}

// AWS documentation example: GET Object with a Range header.
func TestS3SignV4MatchesAWSExample(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	now := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	s3SignV4(req, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		"AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", "us-east-1", now)
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization:\n got %s\nwant %s", got, want)
	}
}

func TestS3ObjectURLStyles(t *testing.T) {
	cfg := AudioStorageConfig{S3Bucket: "calls", S3AccessKey: "a", S3SecretKey: "b", S3Region: "us-west-2"}
	c, err := newS3Client(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.objectURL("2026/01/02/x y.m4a", nil).String(); got != "https://calls.s3.us-west-2.amazonaws.com/2026/01/02/x%20y.m4a" {
		t.Fatalf("virtual-hosted URL = %s", got)
	}
	cfg.S3Endpoint = "http://minio.local:9000"
	cfg.S3PathStyle = true
	c, _ = newS3Client(cfg)
	if got := c.objectURL("k.m4a", nil).String(); got != "http://minio.local:9000/calls/k.m4a" {
		t.Fatalf("path-style URL = %s", got)
	}
	if got := c.objectURL("", nil).String(); got != "http://minio.local:9000/calls" {
		t.Fatalf("path-style bucket URL = %s", got)
	}
	if _, err := newS3Client(AudioStorageConfig{S3Bucket: "x"}); err == nil {
		t.Fatal("missing keys should be rejected")
	}
}

// fakeS3 is a minimal path-style S3 server for exercising the client.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	bucket  string
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key/") {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/"+f.bucket)
	key := strings.TrimPrefix(path, "/")
	switch {
	case r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[key] = body
	case r.Method == http.MethodGet && key == "" && r.URL.Query().Get("list-type") == "2":
		prefix := r.URL.Query().Get("prefix")
		type content struct {
			Key          string
			LastModified string
		}
		var result struct {
			XMLName     xml.Name  `xml:"ListBucketResult"`
			Contents    []content `xml:"Contents"`
			IsTruncated bool
		}
		var keys []string
		for k := range f.objects {
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			result.Contents = append(result.Contents, content{Key: k, LastModified: "2020-01-01T00:00:00.000Z"})
		}
		xml.NewEncoder(w).Encode(result)
	case r.Method == http.MethodGet:
		data, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `<Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
			return
		}
		w.Write(data)
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func TestAudioStoreS3RoundTripAndCache(t *testing.T) {
	fake := &fakeS3{objects: map[string][]byte{}, bucket: "calls"}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	cfg := AudioStorageConfig{Mode: AudioStorageS3, S3Endpoint: srv.URL, S3Bucket: "calls", S3Prefix: "tlr",
		S3AccessKey: "key", S3SecretKey: "secret", S3PathStyle: true, S3CacheMB: 1}
	store := testAudioStore(t, cfg)

	stored, err := store.Save(context.Background(), []byte("s3 audio"), time.Now(), "a.m4a", "audio/mp4")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, "s3:tlr/") {
		t.Fatalf("stored = %q", stored)
	}
	if len(fake.objects) != 1 {
		t.Fatalf("expected one object in bucket, got %d", len(fake.objects))
	}

	// Served from cache even if the bucket copy disappears.
	fake.mu.Lock()
	for k := range fake.objects {
		delete(fake.objects, k)
	}
	fake.mu.Unlock()
	if got, err := store.Load(context.Background(), stored, nil); err != nil || string(got) != "s3 audio" {
		t.Fatalf("cached Load = %q, %v", got, err)
	}
	store.cache().remove(stored)
	if _, err := store.Load(context.Background(), stored, nil); !errors.Is(err, errAudioNotFound) {
		t.Fatalf("uncached Load of missing object err = %v", err)
	}

	result, err := store.testAudioStorage(context.Background(), cfg)
	if err != nil || result["ok"] != true {
		t.Fatalf("testAudioStorage = %v, %v", result, err)
	}
	if len(fake.objects) != 0 {
		t.Fatal("storage test must clean up its object")
	}

	bad := cfg
	bad.S3AccessKey = "wrong"
	if _, err := store.testAudioStorage(context.Background(), bad); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("bad credentials should fail with 403, got %v", err)
	}
}

func TestS3ClientListPages(t *testing.T) {
	fake := &fakeS3{objects: map[string][]byte{"p/2026/01/01/a.m4a": nil, "p/2026/01/01/b.m4a": nil, "other/x": nil}, bucket: "calls"}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	c, _ := newS3Client(AudioStorageConfig{S3Endpoint: srv.URL, S3Bucket: "calls", S3AccessKey: "key", S3SecretKey: "s", S3PathStyle: true})
	var keys []string
	if err := c.List(context.Background(), "p/", func(objs []s3Object) error {
		for _, o := range objs {
			keys = append(keys, o.Key)
			if o.LastModified.Year() != 2020 {
				t.Errorf("LastModified not parsed: %v", o.LastModified)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(keys, ",") != "p/2026/01/01/a.m4a,p/2026/01/01/b.m4a" {
		t.Fatalf("listed %v", keys)
	}
}

func TestAudioCacheEvictsLeastRecent(t *testing.T) {
	c := newAudioCache(40)
	c.put("a", make([]byte, 10))
	c.put("b", make([]byte, 10))
	c.put("c", make([]byte, 10))
	c.get("a")
	c.put("d", make([]byte, 10))
	c.put("e", make([]byte, 10))
	if _, ok := c.get("b"); ok {
		t.Fatal("b was least recently used and should be evicted")
	}
	if _, ok := c.get("a"); !ok {
		t.Fatal("a was used recently and should be kept")
	}
	c.put("huge", make([]byte, 20))
	if _, ok := c.get("huge"); ok {
		t.Fatal("entries over a quarter of the cache are not cached")
	}
	var nilCache *audioCache
	nilCache.put("x", nil)
	if _, ok := nilCache.get("x"); ok {
		t.Fatal("nil cache never hits")
	}
}

func TestApplyAudioStorageFromMapKeepsUnsentSecret(t *testing.T) {
	cfg := AudioStorageConfig{Mode: AudioStorageS3, S3SecretKey: "keep"}
	applyAudioStorageFromMap(&cfg, map[string]any{"mode": "FILESYSTEM", "path": " /data/audio ", "s3PathStyle": true})
	if cfg.Mode != AudioStorageFilesystem || cfg.Path != "/data/audio" || !cfg.S3PathStyle || cfg.S3SecretKey != "keep" {
		t.Fatalf("unexpected cfg %+v", cfg)
	}
	applyAudioStorageFromMap(&cfg, map[string]any{"mode": "nonsense"})
	if cfg.Mode != AudioStorageDatabase {
		t.Fatalf("unknown mode should fall back to database, got %q", cfg.Mode)
	}
}
