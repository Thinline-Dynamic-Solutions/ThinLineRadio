// Copyright (C) 2025 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT EVEN THE IMPLIED WARRANTY OF MERCHANTABILITY or FITNESS
// FOR A PARTICULAR PURPOSE.  See the GNU General Public License for
// more details.
//
// You should have received a copy of the GNU General Public License
// along with this program.  If not, see <http://www.gnu.org/licenses/>

package main

import (
	"reflect"
	"testing"
)

func TestToneDownstreamTargets(t *testing.T) {
	got := toneDownstreamTargets("https://thinline911.com/api/tone-alert")
	want := []string{
		"https://thinline911.com/api/tone-alert",
		"https://api1.thinline911.net/api/tone-alert",
		"https://api2.thinline911.net/api/tone-alert",
		"https://api3.thinline911.net/api/tone-alert",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("thinline911.com targets = %v", got)
	}

	other := "https://tones.example.org/api/tone-alert"
	if got := toneDownstreamTargets(other); !reflect.DeepEqual(got, []string{other}) {
		t.Fatalf("other host targets = %v", got)
	}
}
