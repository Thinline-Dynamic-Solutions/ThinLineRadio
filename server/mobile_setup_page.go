// Copyright (C) 2025 Thinline Dynamic Solutions
//
// Page behind the emailed mobile setup link. It never launches the app on its own: phones block
// or show an error for that when the app is missing or an email app's built-in browser is used.

package main

import (
	"html/template"
	"net/url"
)

type mobileSetupPageData struct {
	Branding   string
	Valid      bool         // false when the link was already used or replaced
	AppURL     template.URL // thinlineradio:// link (iPhone, iPad, and the no-script fallback)
	AndroidURL template.URL // intent:// link: opens the app, or Google Play when it is missing
	IOSStore   string
	PlayStore  string
}

func newMobileSetupPageData(branding, token, base, iosStore, playStore string, valid bool) mobileSetupPageData {
	query := "token=" + url.QueryEscape(token) + "&baseUrl=" + url.QueryEscape(base)
	return mobileSetupPageData{
		Branding: branding,
		Valid:    valid,
		AppURL:   template.URL("thinlineradio://scanner-setup?" + query),
		AndroidURL: template.URL("intent://scanner-setup?" + query +
			"#Intent;scheme=thinlineradio;S.browser_fallback_url=" + url.QueryEscape(playStore) + ";end"),
		IOSStore:  iosStore,
		PlayStore: playStore,
	}
}

var mobileSetupPage = template.Must(template.New("mobile-setup").Parse(`<!DOCTYPE html>
<html lang="en"><head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex">
<title>{{.Branding}}</title>
<style>
body{margin:0;padding:24px 16px;background:#f4f5f7;color:#1f2329;font:16px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}
main{max-width:460px;margin:0 auto;padding:24px;background:#fff;border-radius:12px;box-shadow:0 1px 4px rgba(0,0,0,.12)}
h1{margin:0 0 16px;font-size:21px;line-height:1.3}
h2{margin:0 0 6px;font-size:16px}
section{padding:16px 0;border-top:1px solid #e4e6ea}
p{margin:0 0 10px}
.btn{display:block;box-sizing:border-box;width:100%;margin:10px 0 0;padding:13px 16px;border:1px solid #b9bec7;border-radius:8px;background:#fff;color:#1f2329;font:inherit;font-weight:600;text-align:center;text-decoration:none;cursor:pointer}
.btn.main{border-color:#1659b7;background:#1659b7;color:#fff}
.note{color:#565d68;font-size:14px}
.ios .android,.ios .desktop,.android .iosonly,.android .desktop,.desktop-device .phone{display:none}
html:not(.desktop-device) .desktop{display:none}
</style>
<script>
(function(){
  var ua=navigator.userAgent,c="desktop-device";
  if(/android/i.test(ua))c="android";
  else if(/iphone|ipad|ipod/i.test(ua)||(/macintosh/i.test(ua)&&navigator.maxTouchPoints>1))c="ios";
  document.documentElement.className=c;
})();
</script>
</head><body><main>
{{if .Valid}}
<h1>Add {{.Branding}} to the app</h1>
<section class="desktop">
<h2>Open this link on your phone</h2>
<p>The app runs on iPhone, iPad, and Android. Open the email on that device and tap the link there, or copy the link and send it to yourself.</p>
</section>
<section class="phone">
<h2>1. Install the app</h2>
<p class="note">Skip this if ThinLine Radio is already on your phone.</p>
<a class="btn iosonly" href="{{.IOSStore}}">Get it on the App Store</a>
<a class="btn android" href="{{.PlayStore}}">Get it on Google Play</a>
</section>
<section class="phone">
<h2>2. Add the scanner</h2>
<p>Come back to this page after installing, then tap the button.</p>
<a class="btn main" id="open" href="{{.AppURL}}" data-android="{{.AndroidURL}}">Open the app</a>
</section>
<section class="phone">
<h2>3. Enter your password</h2>
<p>Use the password for your {{.Branding}} account. A new install asks you to accept the terms first.</p>
</section>
<section>
<h2 class="phone">App didn't open?</h2>
<p class="phone">Some email apps block it. Copy this link and paste it into Safari or Chrome on your phone.</p>
<button class="btn" id="copy" type="button">Copy link</button>
</section>
{{else}}
<h1>This link has already been used or replaced</h1>
<p>If the scanner is already in your app, there is nothing else to do.</p>
<section>
<h2>Install the app</h2>
<a class="btn iosonly" href="{{.IOSStore}}">Get it on the App Store</a>
<a class="btn android" href="{{.PlayStore}}">Get it on Google Play</a>
</section>
{{end}}
<section>
<h2>Add it {{if .Valid}}without the link{{else}}with your account{{end}}</h2>
<p>In the app, go to App Settings, Scanner Management, Add Server By Email Address. Sign in with your {{.Branding}} email and password.</p>
</section>
</main>
<script>
(function(){
  var open=document.getElementById("open"),copy=document.getElementById("copy");
  if(open&&document.documentElement.className==="android")open.href=open.getAttribute("data-android");
  if(!copy)return;
  function manual(){window.prompt("Copy this link:",location.href);}
  copy.onclick=function(){
    if(!navigator.clipboard)return manual();
    navigator.clipboard.writeText(location.href).then(function(){copy.textContent="Link copied";},manual);
  };
})();
</script>
</body></html>
`))
