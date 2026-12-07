// Copyright (C) 2026 Thinline Dynamic Solutions
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"
	"time"
)

func testPass(key, token string, exp int64) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(token + "." + strconv.FormatInt(exp, 10)))
	return strconv.FormatInt(exp, 10) + "." + hex.EncodeToString(mac.Sum(nil))
}

func TestListenLinkAppOnlyPass(t *testing.T) {
	link := &ListenLink{Token: "PZQt99kq66", Enabled: true, AppOnly: true, AppKey: "k3y"}
	links := NewListenLinks()
	links.byToken[link.Token] = link
	soon := time.Now().Add(10 * time.Minute).Unix()

	if links.Lookup(link.Token, "") != nil {
		t.Fatal("app-only link must not open without a pass")
	}
	if links.Lookup(link.Token, testPass("k3y", link.Token, soon)) == nil {
		t.Fatal("a valid pass should open the link")
	}
	for name, pass := range map[string]string{
		"wrong key":     testPass("other", link.Token, soon),
		"wrong token":   testPass("k3y", "abc", soon),
		"expired":       testPass("k3y", link.Token, time.Now().Add(-time.Minute).Unix()),
		"too long":      testPass("k3y", link.Token, time.Now().Add(48*time.Hour).Unix()),
		"garbage":       "nope",
		"bad signature": strconv.FormatInt(soon, 10) + ".zz",
	} {
		if links.Lookup(link.Token, pass) != nil {
			t.Errorf("%s: pass should be refused", name)
		}
	}

	link.AppOnly = false
	if links.Lookup(link.Token, "") == nil {
		t.Fatal("a normal link works without a pass")
	}
}
