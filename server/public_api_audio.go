// Copyright (C) 2026 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Audio downloads are much heavier than JSON calls, so they get their own,
// tighter per-key budget on top of the general one.
const (
	publicApiAudioRateLimit  = 30
	publicApiAudioRateWindow = time.Minute
	publicApiWavTimeout      = 30 * time.Second
)

// allowAudioRate counts one audio download against the key's audio budget.
func (svc *PublicApiService) allowAudioRate(keyId uint64) bool {
	now := time.Now()
	svc.rateMu.Lock()
	defer svc.rateMu.Unlock()
	if svc.audioRates == nil {
		svc.audioRates = make(map[uint64]*publicApiRateBucket)
	}
	b := svc.audioRates[keyId]
	if b == nil || now.Sub(b.windowStart) >= publicApiAudioRateWindow {
		svc.audioRates[keyId] = &publicApiRateBucket{windowStart: now, count: 1}
		return true
	}
	if b.count >= publicApiAudioRateLimit {
		return false
	}
	b.count++
	return true
}

// publicCallVisible applies the same rules as /transcripts to one call: the
// key's user must have access to the system and talkgroup, and the call must
// be past the listener delay. (Calls still in the delay queue are refused by
// Calls.GetCall, which the audio handler turns into a 404 too.)
func (svc *PublicApiService) publicCallVisible(user *User, sys *System, tg *Talkgroup, callId uint64, timestamp int64) bool {
	if user == nil {
		return false
	}
	if (sys == nil || tg == nil) && !user.SystemAdmin {
		return false
	}
	if !svc.controller.userHasAccess(user, &Call{System: sys, Talkgroup: tg, Id: callId}) {
		return false
	}
	return time.Since(time.UnixMilli(timestamp)) >= svc.transcriptDelay(user, sys, tg)
}

// publicAudioType returns the Content-Type and download name for a call's
// stored audio.
func publicAudioType(callId uint64, mime, filename string) (contentType, name string) {
	contentType = strings.TrimSpace(mime)
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filename)))
	byExt := map[string]string{".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".wav": "audio/wav", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".flac": "audio/flac", ".webm": "audio/webm"}
	byMime := map[string]string{"audio/mpeg": ".mp3", "audio/mp3": ".mp3", "audio/mp4": ".m4a", "audio/x-m4a": ".m4a", "audio/aac": ".aac", "audio/wav": ".wav", "audio/x-wav": ".wav", "audio/wave": ".wav", "audio/ogg": ".ogg", "audio/flac": ".flac", "audio/webm": ".webm"}
	if contentType == "" {
		contentType = byExt[ext]
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if _, ok := byExt[ext]; !ok {
		ext = byMime[strings.ToLower(contentType)]
	}
	if ext == "" {
		ext = ".bin"
	}
	return contentType, fmt.Sprintf("call-%d%s", callId, ext)
}

// convertAudioToWav turns any audio ffmpeg reads into 16-bit mono PCM WAV,
// keeping the sample rate. It goes through a temp file rather than a pipe so
// the WAV header carries real lengths.
func convertAudioToWav(ctx context.Context, audio []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "tlr-public-audio-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in := filepath.Join(dir, "in")
	out := filepath.Join(dir, "out.wav")
	if err := os.WriteFile(in, audio, 0o600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, publicApiWavTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-loglevel", "error", "-y", "-i", in, "-ac", "1", "-c:a", "pcm_s16le", "-f", "wav", out)
	if msg, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(string(msg)))
	}
	return os.ReadFile(out)
}

// handleCallAudio serves GET /calls/{id}/audio[?format=wav]: the call's stored
// audio as-is, or converted to 16-bit mono WAV. A call the key can't see, or
// one still inside the delay, is a 404 like a call that doesn't exist.
func (svc *PublicApiService) handleCallAudio(w http.ResponseWriter, r *http.Request, callId uint64) {
	ctx := svc.requireAuth(w, r, "audio")
	if ctx == nil {
		return
	}
	notFound := func() {
		svc.recordUsage(ctx.Key, r.URL.Path, http.StatusNotFound)
		svc.writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format != "" && format != "wav" && format != "original" {
		svc.recordUsage(ctx.Key, r.URL.Path, http.StatusBadRequest)
		svc.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "format must be wav or original"})
		return
	}
	if !svc.allowAudioRate(ctx.Key.Id) {
		svc.recordUsage(ctx.Key, r.URL.Path, http.StatusTooManyRequests)
		w.Header().Set("Retry-After", strconv.Itoa(int(publicApiAudioRateWindow.Seconds())))
		svc.writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "audio rate limit exceeded"})
		return
	}
	if callId == 0 {
		notFound()
		return
	}

	var (
		sysId, tgId uint64
		ts          int64
	)
	if err := svc.controller.Database.Sql.QueryRow(
		`SELECT c."systemId", c."talkgroupId", c."timestamp" FROM "calls" AS c WHERE c."callId" = $1`, callId,
	).Scan(&sysId, &tgId, &ts); err != nil {
		notFound()
		return
	}
	sys, _ := svc.controller.Systems.GetSystemById(sysId)
	var tg *Talkgroup
	if sys != nil && sys.Talkgroups != nil {
		tg, _ = sys.Talkgroups.GetTalkgroupById(tgId)
	}
	if !svc.publicCallVisible(ctx.User, sys, tg, callId, ts) {
		notFound()
		return
	}

	call, err := svc.controller.Calls.GetCall(callId)
	if err != nil || call == nil || len(call.Audio) == 0 {
		notFound()
		return
	}

	contentType, name := publicAudioType(callId, call.AudioMime, call.AudioFilename)
	body := call.Audio
	if format == "wav" {
		wav, err := convertAudioToWav(r.Context(), call.Audio)
		if err != nil {
			svc.controller.Logs.LogEvent(LogLevelWarn, fmt.Sprintf("public api: wav conversion of call %d failed: %v", callId, err))
			svc.recordUsage(ctx.Key, r.URL.Path, http.StatusInternalServerError)
			svc.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not convert the audio to wav"})
			return
		}
		body, contentType, name = wav, "audio/wav", fmt.Sprintf("call-%d.wav", callId)
	}

	if format == "" {
		format = "original"
	}
	svc.controller.Logs.LogEvent(LogLevelInfo, fmt.Sprintf("public api: audio for call %d (%s, %d bytes) fetched with key %s (id %d) of user %s", callId, format, len(body), ctx.Key.KeyPrefix, ctx.Key.Id, ctx.User.Email))
	svc.recordUsage(ctx.Key, r.URL.Path, http.StatusOK)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
