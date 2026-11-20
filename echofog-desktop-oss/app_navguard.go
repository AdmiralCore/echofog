package main

import "context"

// red stubs (SEC-WV-1)

var execJS = func(ctx context.Context, js string) {}

func appOrigin(ctx context.Context) string { return "" }

func navGuardJS(origin string) string { return "" }

func (a *App) domReady(ctx context.Context) {}
