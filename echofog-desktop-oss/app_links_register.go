package main

import "strings"

// Whether this run may write the echofog:// handler (order 1184). A copy that the build or a test run
// starts must not take the links from the installed program; the decision is kept apart from the registry
// so that it can be tested without touching it.

// envNoURLRegister turns the registration off for a run: a test copy sets it.
const envNoURLRegister = "ECHOFOG_NO_URL_REGISTER"

// wailsBindingsEnv are the variables wails sets while it runs its bindings generator
// (wails v2.11 pkg/commands/bindings: tsprefix, tssuffix, tsoutputtype).
var wailsBindingsEnv = []string{"tsprefix", "tssuffix", "tsoutputtype"}

// profileRootEnv are the variables that point a run at its user profile; a test profile puts them in a temp folder.
var profileRootEnv = []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA"}

// shouldRegisterLinkScheme says whether a run started from exe may write the handler, and why not when it may not.
// profileDir is the user profile from the process token: a run whose USERPROFILE is another folder (an isolated
// test root, on any drive) does not write the handler; an unknown profile does not either.
func shouldRegisterLinkScheme(exe string, env func(string) string, tempDirs []string, profileDir string) (bool, string) {
	if env(envNoURLRegister) == "1" {
		return false, envNoURLRegister + "=1"
	}
	for _, k := range wailsBindingsEnv {
		if env(k) != "" {
			return false, "wails bindings run (" + k + " is set)"
		}
	}
	if strings.HasPrefix(strings.ToLower(baseName(exe)), "wailsbindings") {
		return false, "wails bindings program"
	}
	if inAnyDir(exe, tempDirs) {
		return false, "program runs from a temporary folder"
	}
	for _, k := range profileRootEnv {
		if v := env(k); v != "" && inAnyDir(v, tempDirs) {
			return false, k + " points into a temporary folder"
		}
	}
	if normPath(profileDir) == "" {
		return false, "the user profile of the process is unknown"
	}
	if normPath(env("USERPROFILE")) != normPath(profileDir) {
		return false, "USERPROFILE is not the user's profile (isolated run)"
	}
	return true, ""
}

// mayReplaceLinkOwner says whether a run may rewrite the current handler command. Rules: no handler, or a
// handler whose program is gone or sits in a temporary folder, is written; a handler from an installed copy is
// kept by a portable copy; an installed copy always writes; portable copies: the last one started owns the links.
func mayReplaceLinkOwner(current, ours string, exists func(string) bool, tempDirs, installDirs []string) bool {
	if current == "" {
		return true
	}
	if current == ours {
		return false
	}
	target := commandProgram(current)
	if target == "" || !exists(target) || inAnyDir(target, tempDirs) {
		return true
	}
	if inAnyDir(target, installDirs) && !inAnyDir(commandProgram(ours), installDirs) {
		return false
	}
	return true
}

// commandProgram is the program a registry or Run command line starts: the first token, quotes removed.
func commandProgram(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if rest, ok := strings.CutPrefix(cmd, `"`); ok {
		prog, _, _ := strings.Cut(rest, `"`)
		return prog
	}
	prog, _, _ := strings.Cut(cmd, " ")
	return prog
}

func inAnyDir(p string, dirs []string) bool {
	for _, d := range dirs {
		if underDir(p, d) {
			return true
		}
	}
	return false
}

// underDir reports whether path p is dir or lies under it; the comparison ignores case and both separators.
func underDir(p, dir string) bool {
	d := normPath(dir)
	if d == "" {
		return false
	}
	n := normPath(p)
	return n == d || strings.HasPrefix(n, d+`\`)
}

func normPath(p string) string {
	return strings.TrimSuffix(strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p), "/", `\`)), `\`)
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	return p[strings.LastIndex(p, `\`)+1:]
}
