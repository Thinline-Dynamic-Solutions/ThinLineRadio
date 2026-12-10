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

// The incident graphic posted with each social post: 1200×630 (the size
// Facebook, X and Discord previews use), text on the left and a map of the
// pin on the right, drawn from the server's own tile cache.

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	socialGraphicW    = 1200
	socialGraphicH    = 630
	socialMapX        = 680
	socialMapZoom     = 16
	socialTextLeft    = 64
	socialTextRight   = socialMapX - 40
	socialTileTimeout = 8 * time.Second
)

var (
	socialBg      = color.RGBA{0x10, 0x13, 0x1a, 0xff}
	socialFg      = color.RGBA{0xf3, 0xf4, 0xf6, 0xff}
	socialMuted   = color.RGBA{0x9c, 0xa3, 0xaf, 0xff}
	socialPanel   = color.RGBA{0x1b, 0x20, 0x2b, 0xff}
	socialSevFill = map[string]color.RGBA{
		"high":     {0xe5, 0x48, 0x4d, 0xff},
		"moderate": {0xf5, 0xa5, 0x24, 0xff},
		"low":      {0x64, 0x74, 0x8b, 0xff},
	}
	socialKindLabel = map[string]string{
		"shots": "SHOTS FIRED", "fire": "FIRE", "crash": "CRASH", "ems": "EMS", "police": "POLICE",
	}
)

type socialFonts struct {
	regular, bold *opentype.Font
}

var (
	socialFontsOnce sync.Once
	socialFontSet   socialFonts
	socialFontErr   error
)

func loadSocialFonts() (socialFonts, error) {
	socialFontsOnce.Do(func() {
		socialFontSet.regular, socialFontErr = opentype.Parse(goregular.TTF)
		if socialFontErr == nil {
			socialFontSet.bold, socialFontErr = opentype.Parse(gobold.TTF)
		}
	})
	return socialFontSet, socialFontErr
}

func socialFace(f *opentype.Font, size float64) font.Face {
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil
	}
	return face
}

// socialTileFetcher returns one map tile image, or an error.
type socialTileFetcher func(z, x, y int) (image.Image, error)

// socialGraphicInput is everything drawn, so tests need no database or network.
type socialGraphicInput struct {
	Title, Address, System, Number, Branding, Footer string
	Severity, Kind                                   string
	Units                                            []string
	Started                                          time.Time
	Lat, Lon                                         float64
	HasPin                                           bool
	Attribution                                      string
	Tiles                                            socialTileFetcher
}

func (controller *Controller) renderIncidentGraphic(row *incidentGroupRow) ([]byte, error) {
	opts := controller.Options
	opts.mutex.Lock()
	branding := strings.TrimSpace(opts.Branding)
	baseUrl := strings.TrimSpace(opts.BaseUrl)
	opts.mutex.Unlock()
	if branding == "" {
		branding = "ThinLine Radio"
	}
	footer := "Listen live"
	if host := hostOf(baseUrl); host != "" {
		footer = "Listen live at " + host
	}
	in := socialGraphicInput{
		Title: row.Title, Address: row.Address, System: row.SystemLabel, Number: row.Number,
		Branding: branding, Footer: footer, Severity: row.Severity, Kind: row.Kind, Units: row.Units,
		Started: time.UnixMilli(row.StartedAt).In(opts.Location()),
		Lat:     row.Lat, Lon: row.Lon, HasPin: (row.Lat != 0 || row.Lon != 0) && row.PinQuality != "",
		Attribution: "© OpenStreetMap contributors",
		Tiles:       cachedMapTileFetcher(),
	}
	return renderSocialGraphic(in)
}

func hostOf(rawUrl string) string {
	s := strings.TrimSpace(rawUrl)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	return s
}

// cachedMapTileFetcher reads tiles through the same cache as the map tab.
func cachedMapTileFetcher() socialTileFetcher {
	return func(z, x, y int) (image.Image, error) {
		req := mapTileRequest{Style: "voyager", Z: z, X: x, Y: y}
		upstream, ok := mapTileUpstreamURL(req)
		if !ok {
			return nil, fmt.Errorf("no tile source")
		}
		path := mapTileCachePath(req)
		var data []byte
		if mapTileCacheFresh(path, mapTileCacheTTL(req.Style)) {
			data = readFileOrNil(path)
		}
		if data == nil {
			res, err := fetchMapTileDeduped(path, upstream)
			if err != nil {
				return nil, err
			}
			data = res.body
			_ = writeCachedMapTile(path, append([]byte(nil), data...))
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		return img, err
	}
}

func renderSocialGraphic(in socialGraphicInput) ([]byte, error) {
	fonts, err := loadSocialFonts()
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, socialGraphicW, socialGraphicH))
	draw.Draw(img, img.Bounds(), &image.Uniform{socialBg}, image.Point{}, draw.Src)

	sev := strings.ToLower(in.Severity)
	sevColor, ok := socialSevFill[sev]
	if !ok {
		sev, sevColor = "low", socialSevFill["low"]
	}
	fillRect(img, image.Rect(0, 0, 14, socialGraphicH), sevColor)

	drawSocialMap(img, in, fonts)

	// Badge row: severity, kind, system.
	x := socialTextLeft
	chipFace := socialFace(fonts.bold, 22)
	sevText := strings.ToUpper(sev)
	chipFg := color.RGBA{0xff, 0xff, 0xff, 0xff}
	if sev == "moderate" {
		chipFg = color.RGBA{0x1a, 0x14, 0x05, 0xff}
	}
	x = drawChip(img, chipFace, x, 56, sevText, sevColor, chipFg)
	if k := socialKindLabel[in.Kind]; k != "" {
		x = drawChip(img, chipFace, x+12, 56, k, socialPanel, socialFg)
	}
	_ = x

	// Baselines: title lines 64px apart, then the address, then units.
	y := 150
	titleFace := socialFace(fonts.bold, 56)
	for _, line := range wrapText(titleFace, strings.ToUpper(in.Title), socialTextRight-socialTextLeft, 2) {
		drawText(img, titleFace, socialTextLeft, y, line, socialFg)
		y += 64
	}
	y += 2
	if in.Address != "" {
		addrFace := socialFace(fonts.bold, 34)
		for _, line := range wrapText(addrFace, in.Address, socialTextRight-socialTextLeft, 2) {
			drawText(img, addrFace, socialTextLeft, y, line, socialFg)
			y += 44
		}
		y += 8
	}
	if len(in.Units) > 0 {
		unitFace := socialFace(fonts.regular, 28)
		for _, line := range wrapText(unitFace, strings.Join(in.Units, " · "), socialTextRight-socialTextLeft, 2) {
			drawText(img, unitFace, socialTextLeft, y, line, socialMuted)
			y += 38
		}
	}

	// Footer: when, where it was heard, number; then branding.
	metaFace := socialFace(fonts.regular, 22)
	meta := []string{}
	if !in.Started.IsZero() {
		meta = append(meta, in.Started.Format("Jan 2 · 3:04 PM"))
	}
	if in.System != "" {
		meta = append(meta, in.System)
	}
	if in.Number != "" {
		meta = append(meta, "#"+in.Number)
	}
	metaLine := strings.Join(meta, " · ")
	if lines := wrapText(metaFace, metaLine, socialTextRight-socialTextLeft, 1); len(lines) > 0 {
		drawText(img, metaFace, socialTextLeft, 520, lines[0], socialMuted)
	}
	fillRect(img, image.Rect(socialTextLeft, 545, socialTextRight, 546), color.RGBA{0x2c, 0x33, 0x40, 0xff})
	brandFace := socialFace(fonts.bold, 26)
	bx := drawText(img, brandFace, socialTextLeft, 588, in.Branding, socialFg)
	if in.Footer != "" {
		footFace := socialFace(fonts.regular, 24)
		rest := socialTextRight - bx - 16
		if lines := wrapText(footFace, in.Footer, rest, 1); len(lines) > 0 && rest > 80 {
			drawText(img, footFace, bx+16, 588, lines[0], sevColor)
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// drawSocialMap fills the right panel with map tiles centred on the pin, or a
// plain panel when there is no pin or the tiles can't be fetched.
func drawSocialMap(img *image.RGBA, in socialGraphicInput, fonts socialFonts) {
	panel := image.Rect(socialMapX, 0, socialGraphicW, socialGraphicH)
	fillRect(img, panel, socialPanel)
	if !in.HasPin || in.Tiles == nil {
		face := socialFace(fonts.bold, 30)
		label := socialKindLabel[in.Kind]
		if label == "" {
			label = "INCIDENT"
		}
		w := font.MeasureString(face, label).Ceil()
		drawText(img, face, panel.Min.X+(panel.Dx()-w)/2, panel.Dy()/2+10, label, socialMuted)
		return
	}
	z := socialMapZoom
	n := math.Exp2(float64(z))
	cx := (in.Lon + 180) / 360 * n * 256
	latRad := in.Lat * math.Pi / 180
	cy := (1 - math.Log(math.Tan(latRad)+1/math.Cos(latRad))/math.Pi) / 2 * n * 256
	originX := int(math.Round(cx)) - panel.Dx()/2
	originY := int(math.Round(cy)) - panel.Dy()/2

	type tileJob struct{ tx, ty int }
	var jobs []tileJob
	for ty := floorDiv(originY, 256); ty*256 < originY+panel.Dy(); ty++ {
		for tx := floorDiv(originX, 256); tx*256 < originX+panel.Dx(); tx++ {
			jobs = append(jobs, tileJob{tx, ty})
		}
	}
	tiles := make([]image.Image, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		if j.ty < 0 || j.ty >= int(n) {
			continue
		}
		wg.Add(1)
		go func(i int, j tileJob) {
			defer wg.Done()
			tx := ((j.tx % int(n)) + int(n)) % int(n)
			done := make(chan image.Image, 1)
			go func() {
				t, err := in.Tiles(z, tx, j.ty)
				if err != nil {
					t = nil
				}
				done <- t
			}()
			select {
			case t := <-done:
				tiles[i] = t
			case <-time.After(socialTileTimeout):
			}
		}(i, j)
	}
	wg.Wait()
	for i, j := range jobs {
		if tiles[i] == nil {
			continue
		}
		dst := image.Rect(panel.Min.X+j.tx*256-originX, j.ty*256-originY, panel.Min.X+j.tx*256-originX+256, j.ty*256-originY+256)
		draw.Draw(img, dst.Intersect(panel), tiles[i], tiles[i].Bounds().Min.Add(dst.Intersect(panel).Min.Sub(dst.Min)), draw.Src)
	}
	// Pin with a white ring and soft shadow.
	px, py := panel.Min.X+panel.Dx()/2, panel.Dy()/2
	sev := socialSevFill[strings.ToLower(in.Severity)]
	if sev.A == 0 {
		sev = socialSevFill["high"]
	}
	fillCircle(img, px+2, py+3, 22, color.RGBA{0, 0, 0, 0x55}) // premultiplied
	fillCircle(img, px, py, 21, color.RGBA{0xff, 0xff, 0xff, 0xff})
	fillCircle(img, px, py, 15, sev)
	// Attribution, required by the tile providers.
	if in.Attribution != "" {
		face := socialFace(fonts.regular, 16)
		w := font.MeasureString(face, in.Attribution).Ceil()
		box := image.Rect(socialGraphicW-w-20, socialGraphicH-30, socialGraphicW, socialGraphicH)
		blend(img, box, color.NRGBA{0xff, 0xff, 0xff, 0xd9})
		drawText(img, face, box.Min.X+10, socialGraphicH-10, in.Attribution, color.RGBA{0x33, 0x33, 0x33, 0xff})
	}
}

func readFileOrNil(path string) []byte {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return data
}

func floorDiv(a, b int) int {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func drawText(img *image.RGBA, face font.Face, x, y int, s string, c color.Color) int {
	if face == nil {
		return x
	}
	d := &font.Drawer{Dst: img, Src: image.NewUniform(c), Face: face, Dot: fixed.P(x, y)}
	d.DrawString(s)
	return d.Dot.X.Ceil()
}

// drawChip draws a filled label with its top-left at x, y and returns its right edge.
func drawChip(img *image.RGBA, face font.Face, x, y int, s string, bg, fg color.RGBA) int {
	if face == nil {
		return x
	}
	w := font.MeasureString(face, s).Ceil()
	r := image.Rect(x, y, x+w+28, y+40)
	fillRoundRect(img, r, 8, bg)
	drawText(img, face, x+14, y+29, s, fg)
	return r.Max.X
}

// wrapText splits s into at most maxLines lines of width px, ending the last
// with an ellipsis when it doesn't fit.
func wrapText(face font.Face, s string, width, maxLines int) []string {
	if face == nil {
		return nil
	}
	words := strings.Fields(s)
	var lines []string
	cur := ""
	for i := 0; i < len(words); i++ {
		next := strings.TrimSpace(cur + " " + words[i])
		if font.MeasureString(face, next).Ceil() <= width || cur == "" {
			cur = next
			continue
		}
		lines = append(lines, cur)
		cur = words[i]
		if len(lines) == maxLines {
			cur = ""
			lines[maxLines-1] = ellipsize(face, strings.Join(append([]string{lines[maxLines-1]}, words[i:]...), " "), width)
			return lines
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) > 0 {
		last := len(lines) - 1
		if font.MeasureString(face, lines[last]).Ceil() > width {
			lines[last] = ellipsize(face, lines[last], width)
		}
	}
	return lines
}

func ellipsize(face font.Face, s string, width int) string {
	if font.MeasureString(face, s).Ceil() <= width {
		return s
	}
	r := []rune(s)
	for len(r) > 0 && font.MeasureString(face, string(r)+"…").Ceil() > width {
		r = r[:len(r)-1]
	}
	return strings.TrimRight(string(r), " ,·") + "…"
}

func fillRect(img *image.RGBA, r image.Rectangle, c color.Color) {
	draw.Draw(img, r, &image.Uniform{c}, image.Point{}, draw.Src)
}

func blend(img *image.RGBA, r image.Rectangle, c color.Color) {
	draw.Draw(img, r, &image.Uniform{c}, image.Point{}, draw.Over)
}

func fillRoundRect(img *image.RGBA, r image.Rectangle, radius int, c color.RGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			dx, dy := 0, 0
			if x < r.Min.X+radius {
				dx = r.Min.X + radius - x
			} else if x >= r.Max.X-radius {
				dx = x - (r.Max.X - radius - 1)
			}
			if y < r.Min.Y+radius {
				dy = r.Min.Y + radius - y
			} else if y >= r.Max.Y-radius {
				dy = y - (r.Max.Y - radius - 1)
			}
			if dx*dx+dy*dy <= radius*radius {
				img.SetRGBA(x, y, c)
			}
		}
	}
}

func fillCircle(img *image.RGBA, cx, cy, radius int, c color.RGBA) {
	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= radius*radius && image.Pt(x, y).In(img.Bounds()) {
				if c.A == 0xff {
					img.SetRGBA(x, y, c)
				} else {
					draw.Draw(img, image.Rect(x, y, x+1, y+1), &image.Uniform{c}, image.Point{}, draw.Over)
				}
			}
		}
	}
}
