// Copyright (C) 2026 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package main

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestPublicApiAudioCapabilityIsOffByDefault(t *testing.T) {
	u := &User{PublicApiEnabled: true, PublicApiCapabilities: `{"transcripts":true}`}
	if u.HasPublicApiCapability("audio") {
		t.Fatal("a transcripts-only key must not get audio")
	}
	u.PublicApiCapabilities = `{"transcripts":true,"audio":true}`
	if !u.HasPublicApiCapability("audio") {
		t.Fatal("audio grant not honored")
	}
	u.Suspended = true
	if u.HasPublicApiCapability("audio") {
		t.Fatal("a suspended user must not get audio")
	}
}

func TestPublicApiAudioRateLimitIsPerKey(t *testing.T) {
	svc := NewPublicApiService(&Controller{})
	for i := 0; i < publicApiAudioRateLimit; i++ {
		if !svc.allowAudioRate(1) {
			t.Fatalf("download %d refused inside the limit", i+1)
		}
	}
	if svc.allowAudioRate(1) {
		t.Fatal("download over the limit allowed")
	}
	if !svc.allowAudioRate(2) {
		t.Fatal("another key must have its own budget")
	}
	svc.audioRates[1].windowStart = time.Now().Add(-publicApiAudioRateWindow)
	if !svc.allowAudioRate(1) {
		t.Fatal("the budget should reset after the window")
	}
}

func TestPublicAudioType(t *testing.T) {
	cases := []struct {
		mime, file, wantType, wantName string
	}{
		{"audio/mpeg", "20261212_191830.mp3", "audio/mpeg", "call-7.mp3"},
		{"", "x.m4a", "audio/mp4", "call-7.m4a"},
		{"audio/mp4", "", "audio/mp4", "call-7.m4a"},
		{"audio/wav", "upload", "audio/wav", "call-7.wav"},
		{"", "", "application/octet-stream", "call-7.bin"},
	}
	for _, c := range cases {
		gotType, gotName := publicAudioType(7, c.mime, c.file)
		if gotType != c.wantType || gotName != c.wantName {
			t.Errorf("(%q, %q): got (%q, %q), want (%q, %q)", c.mime, c.file, gotType, gotName, c.wantType, c.wantName)
		}
	}
}

func TestPublicCallVisibleFollowsAccessAndDelay(t *testing.T) {
	svc, user, sys := publicApiTestController(&UserGroup{SystemAccess: "[1]", Delay: 30})
	tg := sys.Talkgroups.List[0]
	old := time.Now().Add(-time.Hour).UnixMilli()
	recent := time.Now().Add(-time.Minute).UnixMilli()

	if !svc.publicCallVisible(user, sys, tg, 1, old) {
		t.Fatal("a call past the delay on an allowed talkgroup should be visible")
	}
	if svc.publicCallVisible(user, sys, tg, 1, recent) {
		t.Fatal("a call inside the listener delay must be hidden")
	}
	other := &System{Id: 8, SystemRef: 2, Talkgroups: &Talkgroups{List: []*Talkgroup{{Id: 200, TalkgroupRef: 20}}}}
	if svc.publicCallVisible(user, other, other.Talkgroups.List[0], 2, old) {
		t.Fatal("a call on a system the user can't access must be hidden")
	}
	if svc.publicCallVisible(user, nil, nil, 3, old) {
		t.Fatal("a call whose system is gone must be hidden from non-admins")
	}
}

func TestConvertAudioToWavIsMono16Bit(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	src := filepath.Join(t.TempDir(), "tone.mp3")
	gen := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "sine=frequency=1000:duration=1:sample_rate=22050", "-ac", "2", src)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("make test audio: %v %s", err, out)
	}
	mp3, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	wav, err := convertAudioToWav(context.Background(), mp3)
	if err != nil {
		t.Fatal(err)
	}
	if len(wav) < 44 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatalf("not a WAV file (%d bytes)", len(wav))
	}
	if riff := binary.LittleEndian.Uint32(wav[4:8]); riff == 0xFFFFFFFF || int(riff) != len(wav)-8 {
		t.Fatalf("RIFF size %d doesn't match the file (%d bytes); a piped WAV header", riff, len(wav))
	}
	// Find the fmt chunk: channels, sample rate, bits per sample.
	for i := 12; i+8 <= len(wav); {
		id, size := string(wav[i:i+4]), int(binary.LittleEndian.Uint32(wav[i+4:i+8]))
		if id == "fmt " {
			channels := binary.LittleEndian.Uint16(wav[i+10 : i+12])
			rate := binary.LittleEndian.Uint32(wav[i+12 : i+16])
			bits := binary.LittleEndian.Uint16(wav[i+22 : i+24])
			if channels != 1 || bits != 16 || rate != 22050 {
				t.Fatalf("got %d ch, %d Hz, %d bit; want mono, 22050 Hz kept, 16-bit", channels, rate, bits)
			}
			return
		}
		i += 8 + size + size%2
	}
	t.Fatal("no fmt chunk")
}

func TestConvertAudioToWavRejectsGarbage(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := convertAudioToWav(context.Background(), []byte("not audio")); err == nil {
		t.Fatal("expected an error for data that isn't audio")
	}
}
