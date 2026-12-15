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

// Facebook pages: "Connect with Facebook" (OAuth with the server owner's own
// Meta app) lists the pages the admin manages and stores a page token for
// each; posting uploads the incident graphic as a page photo with the caption.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	socialPlatformFacebook = "facebook"

	facebookGraphVersion = "v21.0"
	// Scopes to list the admin's pages and post to them.
	facebookScopes = "pages_show_list,pages_read_engagement,pages_manage_posts"

	socialSettingFacebookAppId     = "facebookAppId"
	socialSettingFacebookAppSecret = "facebookAppSecret"

	socialOAuthStateTTL  = 15 * time.Minute
	facebookCallbackPath = "/api/social/facebook/callback"
)

// facebookGraphBase and facebookDialogBase can be pointed at a stand-in Graph
// API for testing (TLR_FACEBOOK_GRAPH_BASE / TLR_FACEBOOK_DIALOG_BASE).
var (
	facebookGraphBase  = envOr("TLR_FACEBOOK_GRAPH_BASE", "https://graph.facebook.com/"+facebookGraphVersion)
	facebookDialogBase = envOr("TLR_FACEBOOK_DIALOG_BASE", "https://www.facebook.com/"+facebookGraphVersion)
	facebookHTTPClient = &http.Client{Timeout: 60 * time.Second}
)

func envOr(name, fallback string) string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv(name)), "/"); v != "" {
		return v
	}
	return fallback
}

func init() {
	registerSocialPublisher(facebookPublisher{})
}

// ---------------------------------------------------------------------------
// Publishing

type facebookPublisher struct{}

func (facebookPublisher) Platform() string { return socialPlatformFacebook }

// Publish posts the graphic as a page photo; the caption carries the link.
func (facebookPublisher) Publish(ctx context.Context, dest *SocialDestination, content socialPostContent) (socialPublishResult, error) {
	if dest.Token == "" || dest.ExternalId == "" {
		return socialPublishResult{}, errors.New("page is not connected; connect with Facebook again")
	}
	body := &bytes.Buffer{}
	form := multipart.NewWriter(body)
	_ = form.WriteField("caption", content.Caption)
	_ = form.WriteField("published", "true")
	_ = form.WriteField("access_token", dest.Token)
	part, err := form.CreateFormFile("source", content.ImageName)
	if err != nil {
		return socialPublishResult{}, err
	}
	if _, err := part.Write(content.Image); err != nil {
		return socialPublishResult{}, err
	}
	if err := form.Close(); err != nil {
		return socialPublishResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		facebookGraphBase+"/"+url.PathEscape(dest.ExternalId)+"/photos", body)
	if err != nil {
		return socialPublishResult{}, err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	var out struct {
		Id     string `json:"id"`
		PostId string `json:"post_id"`
	}
	if err := facebookDo(req, &out); err != nil {
		return socialPublishResult{}, err
	}
	id := out.PostId
	if id == "" {
		id = out.Id
	}
	return socialPublishResult{ExternalId: id, Permalink: "https://www.facebook.com/" + id}, nil
}

type facebookError struct {
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    int    `json:"code"`
	} `json:"error"`
}

// facebookDo runs a Graph API request and decodes the JSON reply into out,
// turning Graph errors into readable ones. Tokens never appear in errors.
func facebookDo(req *http.Request, out any) error {
	resp, err := facebookHTTPClient.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("could not reach Facebook: %v", ue.Err)
		}
		return fmt.Errorf("could not reach Facebook: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	var fe facebookError
	if json.Unmarshal(raw, &fe) == nil && fe.Error != nil {
		msg := fe.Error.Message
		if fe.Error.Code == 190 {
			msg = "the page's Facebook token has expired or was revoked; connect with Facebook again"
		}
		return fmt.Errorf("Facebook: %s", msg)
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("Facebook returned HTTP %d", resp.StatusCode)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("unexpected reply from Facebook: %v", err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Connect with Facebook (OAuth)

type socialOAuthState struct {
	redirectUri string
	expires     time.Time
}

type socialOAuthStates struct {
	mutex  sync.Mutex
	states map[string]socialOAuthState
}

func newSocialOAuthStates() *socialOAuthStates {
	return &socialOAuthStates{states: map[string]socialOAuthState{}}
}

func (s *socialOAuthStates) open(redirectUri string) string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	state := hex.EncodeToString(b)
	s.mutex.Lock()
	defer s.mutex.Unlock()
	now := time.Now()
	for k, v := range s.states {
		if now.After(v.expires) {
			delete(s.states, k)
		}
	}
	s.states[state] = socialOAuthState{redirectUri: redirectUri, expires: now.Add(socialOAuthStateTTL)}
	return state
}

// take returns and forgets a state, so each sign-in completes once.
func (s *socialOAuthStates) take(state string) (socialOAuthState, bool) {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	v, ok := s.states[state]
	delete(s.states, state)
	if !ok || time.Now().After(v.expires) {
		return socialOAuthState{}, false
	}
	return v, true
}

// facebookRedirectUri is the callback Facebook returns to. It must be listed
// under "Valid OAuth Redirect URIs" in the Meta app.
func facebookRedirectUri(baseUrl string) string {
	baseUrl = strings.TrimRight(strings.TrimSpace(baseUrl), "/")
	if baseUrl == "" {
		return ""
	}
	return baseUrl + facebookCallbackPath
}

// FacebookConnectURL starts a sign-in: the admin's browser goes to Facebook,
// picks pages, and comes back to the callback.
func (sp *SocialPosting) FacebookConnectURL(baseUrl string) (string, error) {
	appId := strings.TrimSpace(sp.setting(socialSettingFacebookAppId))
	if appId == "" || strings.TrimSpace(sp.setting(socialSettingFacebookAppSecret)) == "" {
		return "", errors.New("enter your Meta app ID and app secret first")
	}
	redirect := facebookRedirectUri(baseUrl)
	if redirect == "" {
		return "", errors.New("set the server's public URL (Options → Base URL) first")
	}
	state := sp.oauth.open(redirect)
	q := url.Values{}
	q.Set("client_id", appId)
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	q.Set("scope", facebookScopes)
	q.Set("response_type", "code")
	return facebookDialogBase + "/dialog/oauth?" + q.Encode(), nil
}

type facebookPage struct {
	Id          string `json:"id"`
	Name        string `json:"name"`
	AccessToken string `json:"access_token"`
	Picture     struct {
		Data struct {
			Url string `json:"url"`
		} `json:"data"`
	} `json:"picture"`
}

// FacebookCallback finishes a sign-in: swaps the code for a long-lived user
// token, lists the pages it manages and stores each page's token. Page tokens
// from a long-lived user token do not expire.
func (sp *SocialPosting) FacebookCallback(ctx context.Context, state, code string) (added, updated int, err error) {
	st, ok := sp.oauth.take(state)
	if !ok {
		return 0, 0, errors.New("this sign-in link expired; start Connect with Facebook again")
	}
	if code == "" {
		return 0, 0, errors.New("Facebook did not return a sign-in code")
	}
	appId := strings.TrimSpace(sp.setting(socialSettingFacebookAppId))
	secret := strings.TrimSpace(sp.setting(socialSettingFacebookAppSecret))

	var short struct {
		AccessToken string `json:"access_token"`
	}
	q := url.Values{"client_id": {appId}, "client_secret": {secret}, "redirect_uri": {st.redirectUri}, "code": {code}}
	if err := facebookGet(ctx, "/oauth/access_token", q, &short); err != nil {
		return 0, 0, err
	}
	var long struct {
		AccessToken string `json:"access_token"`
	}
	q = url.Values{"grant_type": {"fb_exchange_token"}, "client_id": {appId}, "client_secret": {secret}, "fb_exchange_token": {short.AccessToken}}
	if err := facebookGet(ctx, "/oauth/access_token", q, &long); err != nil {
		return 0, 0, err
	}
	var pages struct {
		Data []facebookPage `json:"data"`
	}
	q = url.Values{"fields": {"id,name,access_token,picture{url}"}, "limit": {"100"}, "access_token": {long.AccessToken}}
	if err := facebookGet(ctx, "/me/accounts", q, &pages); err != nil {
		return 0, 0, err
	}
	if len(pages.Data) == 0 {
		return 0, 0, errors.New("no pages were shared; when Facebook asks, choose the pages to post to")
	}
	for _, p := range pages.Data {
		if p.Id == "" || p.AccessToken == "" {
			continue
		}
		isNew, err := sp.upsertConnected(socialPlatformFacebook, p.Id, p.Name, p.Picture.Data.Url, p.AccessToken)
		if err != nil {
			return added, updated, err
		}
		if isNew {
			added++
		} else {
			updated++
		}
	}
	return added, updated, sp.Read()
}

func facebookGet(ctx context.Context, path string, q url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, facebookGraphBase+path+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	return facebookDo(req, out)
}
