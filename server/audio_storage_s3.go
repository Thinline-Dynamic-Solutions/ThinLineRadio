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
	"bytes"
	"container/list"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// s3Client speaks the S3 REST API with Signature V4. It works with AWS S3 and
// S3-compatible services (Cloudflare R2, Backblaze B2, MinIO, Wasabi).
type s3Client struct {
	endpoint  *url.URL
	region    string
	bucket    string
	accessKey string
	secretKey string
	pathStyle bool
	http      *http.Client
	now       func() time.Time
}

func newS3Client(cfg AudioStorageConfig) (*s3Client, error) {
	region := strings.TrimSpace(cfg.S3Region)
	if region == "" {
		region = "us-east-1"
	}
	bucket := strings.TrimSpace(cfg.S3Bucket)
	if bucket == "" {
		return nil, fmt.Errorf("S3 bucket is not set")
	}
	if strings.TrimSpace(cfg.S3AccessKey) == "" || strings.TrimSpace(cfg.S3SecretKey) == "" {
		return nil, fmt.Errorf("S3 access key and secret key are required")
	}
	raw := strings.TrimSpace(cfg.S3Endpoint)
	if raw == "" {
		raw = fmt.Sprintf("https://s3.%s.amazonaws.com", region)
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	endpoint, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || endpoint.Host == "" {
		return nil, fmt.Errorf("invalid S3 endpoint %q", cfg.S3Endpoint)
	}
	return &s3Client{
		endpoint:  endpoint,
		region:    region,
		bucket:    bucket,
		accessKey: strings.TrimSpace(cfg.S3AccessKey),
		secretKey: strings.TrimSpace(cfg.S3SecretKey),
		pathStyle: cfg.S3PathStyle,
		http:      &http.Client{Timeout: 60 * time.Second},
		now:       time.Now,
	}, nil
}

func (c *s3Client) objectURL(key string, query url.Values) *url.URL {
	u := *c.endpoint
	escapedKey := s3EscapePath(key)
	basePath := strings.TrimRight(u.Path, "/")
	if c.pathStyle {
		u.Path = basePath + "/" + c.bucket
		u.RawPath = basePath + "/" + s3EscapePath(c.bucket)
		if key != "" {
			u.Path += "/" + key
			u.RawPath += "/" + escapedKey
		}
	} else {
		u.Host = c.bucket + "." + u.Host
		u.Path = basePath + "/" + key
		u.RawPath = basePath + "/" + escapedKey
	}
	u.RawQuery = s3CanonicalQuery(query)
	return &u
}

func (c *s3Client) do(ctx context.Context, method, key string, query url.Values, body []byte, contentType string) (*http.Response, error) {
	u := c.objectURL(key, query)
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(len(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	sum := sha256.Sum256(body)
	s3SignV4(req, hex.EncodeToString(sum[:]), c.accessKey, c.secretKey, c.region, c.now())
	return c.http.Do(req)
}

func s3ResponseError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var parsed struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	if xml.Unmarshal(body, &parsed) == nil && parsed.Code != "" {
		return fmt.Errorf("S3 %s: %s (%s)", resp.Status, parsed.Message, parsed.Code)
	}
	return fmt.Errorf("S3 %s", resp.Status)
}

func (c *s3Client) Put(ctx context.Context, key string, data []byte, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	resp, err := c.do(ctx, http.MethodPut, key, nil, data, contentType)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return s3ResponseError(resp)
	}
	io.Copy(io.Discard, resp.Body)
	return nil
}

func (c *s3Client) Get(ctx context.Context, key string) ([]byte, error) {
	resp, err := c.do(ctx, http.MethodGet, key, nil, nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errAudioNotFound
	}
	if resp.StatusCode/100 != 2 {
		return nil, s3ResponseError(resp)
	}
	return io.ReadAll(resp.Body)
}

func (c *s3Client) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, http.MethodDelete, key, nil, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errAudioNotFound
	}
	if resp.StatusCode/100 != 2 {
		return s3ResponseError(resp)
	}
	io.Copy(io.Discard, resp.Body)
	return nil
}

type s3Object struct {
	Key          string    `xml:"Key"`
	LastModified time.Time `xml:"LastModified"`
	Size         int64     `xml:"Size"`
}

// List pages through every object under prefix (ListObjectsV2).
func (c *s3Client) List(ctx context.Context, prefix string, fn func([]s3Object) error) error {
	token := ""
	for {
		query := url.Values{"list-type": {"2"}, "max-keys": {"1000"}}
		if prefix != "" {
			query.Set("prefix", prefix)
		}
		if token != "" {
			query.Set("continuation-token", token)
		}
		resp, err := c.do(ctx, http.MethodGet, "", query, nil, "")
		if err != nil {
			return err
		}
		if resp.StatusCode/100 != 2 {
			err := s3ResponseError(resp)
			resp.Body.Close()
			return err
		}
		var page struct {
			Contents              []s3Object `xml:"Contents"`
			IsTruncated           bool       `xml:"IsTruncated"`
			NextContinuationToken string     `xml:"NextContinuationToken"`
		}
		err = xml.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return fmt.Errorf("S3 list: %w", err)
		}
		if len(page.Contents) > 0 {
			if err := fn(page.Contents); err != nil {
				return err
			}
		}
		if !page.IsTruncated || page.NextContinuationToken == "" {
			return nil
		}
		token = page.NextContinuationToken
	}
}

// s3SignV4 adds an AWS Signature Version 4 Authorization header, signing the
// host plus every header already set on the request.
func s3SignV4(req *http.Request, payloadHash, accessKey, secretKey, region string, now time.Time) {
	now = now.UTC()
	amzDate := now.Format("20060102T150405Z")
	day := now.Format("20060102")
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	headers := map[string]string{"host": req.URL.Host}
	for name, values := range req.Header {
		headers[strings.ToLower(name)] = strings.TrimSpace(strings.Join(values, ","))
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name + ":" + headers[name] + "\n")
	}
	signedHeaders := strings.Join(names, ";")

	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		s3CanonicalQuery(req.URL.Query()),
		canonicalHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := day + "/" + region + "/s3/aws4_request"
	requestHash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(requestHash[:])

	key := s3HMAC([]byte("AWS4"+secretKey), day)
	key = s3HMAC(key, region)
	key = s3HMAC(key, "s3")
	key = s3HMAC(key, "aws4_request")
	signature := hex.EncodeToString(s3HMAC(key, stringToSign))

	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", accessKey, scope, signedHeaders, signature))
}

func s3HMAC(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// s3Escape percent-encodes everything except RFC 3986 unreserved characters.
func s3Escape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') || ('0' <= c && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func s3EscapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = s3Escape(part)
	}
	return strings.Join(parts, "/")
}

func s3CanonicalQuery(query url.Values) string {
	if len(query) == 0 {
		return ""
	}
	pairs := make([]string, 0, len(query))
	for key, values := range query {
		for _, value := range values {
			pairs = append(pairs, s3Escape(key)+"="+s3Escape(value))
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, "&")
}

// audioCache keeps recently written or played S3 audio in memory, bounded by bytes.
type audioCache struct {
	mu       sync.Mutex
	maxBytes int64
	size     int64
	order    *list.List
	items    map[string]*list.Element
}

type audioCacheEntry struct {
	key  string
	data []byte
}

func newAudioCache(maxBytes int64) *audioCache {
	return &audioCache{maxBytes: maxBytes, order: list.New(), items: map[string]*list.Element{}}
}

func (c *audioCache) get(key string) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*audioCacheEntry).data, true
}

func (c *audioCache) put(key string, data []byte) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if int64(len(data)) > c.maxBytes/4 {
		return
	}
	if el, ok := c.items[key]; ok {
		c.size -= int64(len(el.Value.(*audioCacheEntry).data))
		c.order.Remove(el)
	}
	c.items[key] = c.order.PushFront(&audioCacheEntry{key: key, data: data})
	c.size += int64(len(data))
	c.evict()
}

func (c *audioCache) remove(key string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.size -= int64(len(el.Value.(*audioCacheEntry).data))
		c.order.Remove(el)
		delete(c.items, key)
	}
}

func (c *audioCache) resize(maxBytes int64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.maxBytes = maxBytes
	c.evict()
}

func (c *audioCache) evict() {
	for c.size > c.maxBytes && c.order.Len() > 0 {
		el := c.order.Back()
		entry := el.Value.(*audioCacheEntry)
		c.order.Remove(el)
		delete(c.items, entry.key)
		c.size -= int64(len(entry.data))
	}
}
