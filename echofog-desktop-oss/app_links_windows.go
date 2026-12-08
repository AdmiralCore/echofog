//go:build windows

package main

import (
	"log/slog"
	"os"

	"golang.org/x/sys/windows/registry"
)

// registerLinkScheme makes echofog:// links open this program, for the current user only (no
// administrator rights): HKCU\Software\Classes\echofog. A build or a test run does not write it at all
// (shouldRegisterLinkScheme), and a handler that points to a program which exists outside a temp folder is
// kept (mayReplaceLinkOwner): the first installed copy owns the links.
func registerLinkScheme() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	temps := registerTempDirs()
	installs := registerInstallDirs()
	if ok, why := shouldRegisterLinkScheme(exe, os.Getenv, temps, processProfileDir()); !ok {
		slog.Info("echofog:// handler not registered", "reason", why)
		return
	}
	command := `"` + exe + `" "%1"`
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\echofog\shell\open\command`, registry.QUERY_VALUE); err == nil {
		cur, _, _ := k.GetStringValue("")
		k.Close()
		if cur == command {
			return
		}
		if !mayReplaceLinkOwner(cur, command, fileExists, temps, installs) {
			slog.Info("echofog:// handler kept: another installed copy owns it", "owner", commandProgram(cur))
			return
		}
	}
	root, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\echofog`, registry.SET_VALUE)
	if err != nil {
		return
	}
	_ = root.SetStringValue("", "URL:EchoFog link")
	_ = root.SetStringValue("URL Protocol", "")
	root.Close()
	cmd, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\Classes\echofog\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return
	}
	_ = cmd.SetStringValue("", command)
	cmd.Close()
}
