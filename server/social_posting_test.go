// Copyright (C) 2026 Thinline Dynamic Solutions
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
	"context"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSocialCaptionFillsAndTidies(t *testing.T) {
	full := map[string]string{
		"title": "STRUCTURE FIRE", "address": "1200 W Jackson St", "units": "Engine 7, Ladder 3",
		"system": "Delaware County", "time": "1:43 PM", "link": "https://scanner.example/?incident=6",
	}
	got := socialCaption(defaultSocialCaptionTemplate, full)
	want := "STRUCTURE FIRE · 1200 W Jackson St\nEngine 7, Ladder 3\nDelaware County · 1:43 PM\n\nListen to the radio traffic: https://scanner.example/?incident=6"
	if got != want {
		t.Fatalf("full caption:\n%q\nwant\n%q", got, want)
	}

	sparse := map[string]string{"title": "FALL", "system": "Jay County", "time": "9:05 AM"}
	got = socialCaption(defaultSocialCaptionTemplate, sparse)
	want = "FALL\nJay County · 9:05 AM"
	if got != want {
		t.Fatalf("sparse caption:\n%q\nwant\n%q", got, want)
	}

	// Unknown placeholders stay as typed; plain lines are kept.
	got = socialCaption("Heads up\n{title} {nope}", map[string]string{"title": "CRASH"})
	if got != "Heads up\nCRASH {nope}" {
		t.Fatalf("custom caption: %q", got)
	}
}

func TestSocialIncidentLink(t *testing.T) {
	if got := socialIncidentLink("https://scanner.example/", 42); got != "https://scanner.example/?incident=42" {
		t.Fatalf("link: %q", got)
	}
	if socialIncidentLink("  ", 42) != "" {
		t.Fatal("no base URL should give no link")
	}
}

func TestSocialAutoDue(t *testing.T) {
	start := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	row := &incidentGroupRow{Id: 1, SystemId: 7, Severity: "high", StartedAt: start.UnixMilli()}
	dest := SocialDestination{Enabled: true, AutoPost: true, SystemIds: []uint64{7}, AutoMinSeverity: "moderate",
		AutoDelayMinutes: 5, AutoSince: start.Add(-time.Hour).UnixMilli()}

	cases := []struct {
		name  string
		edit  func(d *SocialDestination, r *incidentGroupRow)
		delay uint
		at    time.Duration
		want  bool
	}{
		{"due after delay", nil, 0, 6 * time.Minute, true},
		{"too soon", nil, 0, 4 * time.Minute, false},
		{"system delay holds it", nil, 10, 6 * time.Minute, false},
		{"system delay passed", nil, 10, 11 * time.Minute, true},
		{"below severity", func(d *SocialDestination, r *incidentGroupRow) { r.Severity = "low" }, 0, time.Hour, false},
		{"other system", func(d *SocialDestination, r *incidentGroupRow) { r.SystemId = 8 }, 0, time.Hour, false},
		{"auto off", func(d *SocialDestination, r *incidentGroupRow) { d.AutoPost = false }, 0, time.Hour, false},
		{"destination off", func(d *SocialDestination, r *incidentGroupRow) { d.Enabled = false }, 0, time.Hour, false},
		{"started before auto-post was on", func(d *SocialDestination, r *incidentGroupRow) {
			d.AutoSince = start.Add(time.Minute).UnixMilli()
		}, 0, time.Hour, false},
	}
	for _, c := range cases {
		d, r := dest, *row
		d.SystemIds = append([]uint64{}, dest.SystemIds...)
		if c.edit != nil {
			c.edit(&d, &r)
		}
		if got := socialAutoDue(d, &r, c.delay, start.Add(c.at)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestFacebookPublishUploadsPhoto(t *testing.T) {
	var gotCaption, gotToken, gotPath string
	var gotImage []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			t.Errorf("multipart: %v", err)
		}
		gotCaption, gotToken = r.FormValue("caption"), r.FormValue("access_token")
		if f, _, err := r.FormFile("source"); err == nil {
			gotImage, _ = io.ReadAll(f)
		}
		_, _ = w.Write([]byte(`{"id":"555","post_id":"123_555"}`))
	}))
	defer srv.Close()
	old := facebookGraphBase
	facebookGraphBase = srv.URL
	defer func() { facebookGraphBase = old }()

	dest := &SocialDestination{ExternalId: "123", Token: "page-token"}
	res, err := facebookPublisher{}.Publish(context.Background(), dest, socialPostContent{
		Caption: "STRUCTURE FIRE", Image: []byte("png-bytes"), ImageName: "incident-1.png"})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/123/photos" || gotCaption != "STRUCTURE FIRE" || gotToken != "page-token" || string(gotImage) != "png-bytes" {
		t.Fatalf("request: path=%q caption=%q token=%q image=%q", gotPath, gotCaption, gotToken, gotImage)
	}
	if res.ExternalId != "123_555" || res.Permalink != "https://www.facebook.com/123_555" {
		t.Fatalf("result: %+v", res)
	}
}

func TestFacebookErrorsAreReadable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"Error validating access token","type":"OAuthException","code":190}}`))
	}))
	defer srv.Close()
	old := facebookGraphBase
	facebookGraphBase = srv.URL
	defer func() { facebookGraphBase = old }()

	_, err := facebookPublisher{}.Publish(context.Background(), &SocialDestination{ExternalId: "1", Token: "secret-token"},
		socialPostContent{Image: []byte("x"), ImageName: "a.png"})
	if err == nil || !strings.Contains(err.Error(), "connect with Facebook again") {
		t.Fatalf("want expired-token message, got %v", err)
	}
	if strings.Contains(err.Error(), "secret-token") {
		t.Fatal("token leaked into the error")
	}
	if _, err := (facebookPublisher{}).Publish(context.Background(), &SocialDestination{ExternalId: "1"}, socialPostContent{}); err == nil {
		t.Fatal("a page with no token should not post")
	}
}

func TestSocialOAuthStateIsOneTime(t *testing.T) {
	s := newSocialOAuthStates()
	st := s.open("https://scanner.example/api/social/facebook/callback")
	if _, ok := s.take(st); !ok {
		t.Fatal("fresh state rejected")
	}
	if _, ok := s.take(st); ok {
		t.Fatal("state accepted twice")
	}
	if _, ok := s.take("made-up"); ok {
		t.Fatal("unknown state accepted")
	}
}

func TestRenderSocialGraphic(t *testing.T) {
	tile := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := 0; y < 256; y++ {
		for x := 0; x < 256; x++ {
			tile.SetRGBA(x, y, color.RGBA{0xe8, 0xe4, 0xdc, 0xff})
		}
	}
	in := socialGraphicInput{
		Title:   "Structure fire with a very long title that has to wrap onto a second line and then some more words",
		Address: "1200 W Jackson St", System: "Delaware County", Number: "DEL-261208-006",
		Branding: "ThinLine Radio", Footer: "Listen live at scanner.example", Severity: "high", Kind: "fire",
		Units:   []string{"Engine 7", "Ladder 3", "Medic 12", "Battalion 1", "Engine 4", "Tanker 2"},
		Started: time.Date(2026, 12, 8, 13, 43, 0, 0, time.UTC), Lat: 40.1934, Lon: -85.3864, HasPin: true,
		Attribution: "© OpenStreetMap contributors",
		Tiles:       func(z, x, y int) (image.Image, error) { return tile, nil },
	}
	data, err := renderSocialGraphic(in)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != socialGraphicW || b.Dy() != socialGraphicH {
		t.Fatalf("size %v", b)
	}
	// The pin sits in the middle of the map panel.
	if r, _, _, _ := img.At(socialMapX+(socialGraphicW-socialMapX)/2, socialGraphicH/2).RGBA(); r>>8 != 0xe5 {
		t.Fatalf("pin colour missing at map centre")
	}
	if path := os.Getenv("TLR_SOCIAL_SAMPLE"); path != "" {
		_ = os.WriteFile(path, data, 0o644)
	}

	// No pin, unknown severity: still draws.
	in.HasPin, in.Severity, in.Units = false, "", nil
	if _, err := renderSocialGraphic(in); err != nil {
		t.Fatal(err)
	}
}
