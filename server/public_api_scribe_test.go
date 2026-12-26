package main

import (
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestParseRefList(t *testing.T) {
	got := parseRefList(" 4076, 21019,,abc,0,-3,21019 ")
	want := []int64{4076, 21019, 21019}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseRefList = %v, want %v", got, want)
	}
	if len(parseRefList("")) != 0 {
		t.Fatal("empty input should give no refs")
	}
}

func TestSystemRefFilterMergesBothParams(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/public/v1/units?systemRef=1&systemRefs=2,3", nil)
	f := systemRefFilter(r)
	if len(f) != 3 || !f[1] || !f[2] || !f[3] {
		t.Fatalf("filter = %v, want {1,2,3}", f)
	}
	if systemRefFilter(httptest.NewRequest("GET", "/api/public/v1/units", nil)) != nil {
		t.Fatal("no params should mean no filter")
	}
}
