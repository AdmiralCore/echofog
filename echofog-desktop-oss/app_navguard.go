package main

import (
	"context"
	"net"
	"net/url"
	"strconv"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// SEC-WV-1. The window belongs to the app's own pages. Links open in the system browser (lib/navguard.js), but a page
// that went astray (a script that set location, a link nobody caught) must not stay in the window looking like the
// app. Wails runs OnDomReady after every navigation of the window; there Go checks where the window is and sends it
// back home. A foreign page gets no bindings anyway (Wails checks the origin of each call), so this guards against a
// look-alike page, not against calls.

// execJS runs a script in the window; a package variable so a test can stand in for it.
var execJS = runtime.WindowExecJS

// wailsStartURL is where Wails v2 serves the app on Windows (its internal startURL).
const wailsStartURL = "http://wails.localhost"

// appOrigin is the origin of the app's own pages for this run. It follows the rules of Wails' own start URL
// (frontend.go of each platform): a "starturl" in the context wins, else the built-in asset server, on the port of
// `wails dev` ("assetserverport") when there is one.
func appOrigin(ctx context.Context) string {
	if u, _ := ctx.Value("starturl").(*url.URL); u != nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	if port, _ := ctx.Value("assetserverport").(string); port != "" {
		if _, err := strconv.Atoi(port); err == nil {
			u, _ := url.Parse(wailsStartURL)
			return u.Scheme + "://" + net.JoinHostPort(u.Host, port)
		}
	}
	return wailsStartURL
}

// navGuardJS sends the window home when it is on another origin. The origin is quoted as a JS string literal.
func navGuardJS(origin string) string {
	return "if (location.origin !== " + strconv.Quote(origin) + ") location.replace(" + strconv.Quote(origin+"/") + ");"
}

// domReady runs after every navigation of the window (options.App.OnDomReady).
func (a *App) domReady(ctx context.Context) {
	execJS(ctx, navGuardJS(appOrigin(ctx)))
	a.applyCaptureGuard() // the window exists now (SEC-REST-1)
}
