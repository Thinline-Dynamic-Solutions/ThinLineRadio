// Copyright (C) 2025 Thinline Dynamic Solutions

package main

import "testing"

func TestMapTilesEveryBasemapIsOpenStreetMap(t *testing.T) {
	for _, style := range []string{"voyager", "dark", "satellite"} {
		req, ok := parseMapTilePath("/api/map/tiles/" + style + "/12/1100/1500.png")
		if !ok {
			t.Fatalf("%s: path not accepted", style)
		}
		if req.Style != "voyager" {
			t.Errorf("%s: style = %q, want voyager", style, req.Style)
		}
		url, ok := mapTileUpstreamURL(req)
		if !ok || url != "https://tile.openstreetmap.org/12/1100/1500.png" {
			t.Errorf("%s: upstream = %q", style, url)
		}
		if !validMapTileCoords(req.Style, 19, 0, 0) {
			t.Errorf("%s: zoom 19 should be allowed", style)
		}
	}
	if req, ok := parseMapTilePath("/api/map/tiles/radar/frame1/5/1/2.png"); !ok || req.Style != "radar" {
		t.Fatalf("radar path: %+v %v", req, ok)
	}
}
