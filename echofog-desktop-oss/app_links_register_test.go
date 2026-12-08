package main

import "testing"

// the environment of a run, as a function; no real registry or process is touched
func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

var testTemp = []string{`C:\Users\dev\AppData\Local\Temp`}

func TestURLHandlerInstalledRunRegisters(t *testing.T) {
	ok, why := shouldRegisterLinkScheme(`C:\Program Files\EchoFog\EchoFog.exe`, envOf(map[string]string{
		"USERPROFILE": `C:\Users\dev`, "APPDATA": `C:\Users\dev\AppData\Roaming`,
	}), testTemp)
	if !ok {
		t.Fatalf("an installed run must register, got refusal: %s", why)
	}
}

func TestURLHandlerRunThatCannotOwnDoesNotRegister(t *testing.T) {
	installed := `C:\Program Files\EchoFog\EchoFog.exe`
	cases := []struct {
		name string
		exe  string
		env  map[string]string
	}{
		{"the flag", installed, map[string]string{"ECHOFOG_NO_URL_REGISTER": "1"}},
		{"wails bindings variable", installed, map[string]string{"tsoutputtype": "ts"}},
		{"wails bindings program", `C:\Users\dev\proj\build\wailsbindings.exe`, nil},
		{"a temp folder program", `C:\Users\dev\AppData\Local\Temp\go-build\EchoFog.exe`, nil},
		{"a temp profile", installed, map[string]string{"USERPROFILE": `C:\Users\dev\AppData\Local\Temp\T1184\profile`}},
		{"a temp appdata", installed, map[string]string{"APPDATA": `c:/users/dev/appdata/local/temp/t/roaming`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if ok, _ := shouldRegisterLinkScheme(c.exe, envOf(c.env), testTemp); ok {
				t.Fatal("a run of this kind must not register the handler")
			}
		})
	}
}

func TestURLHandlerFreshStaleReplacedOwnerKept(t *testing.T) {
	ours := `"C:\Program Files\EchoFog\EchoFog.exe" "%1"`
	exists := func(p string) bool { return p == `C:\Program Files\EchoFog\EchoFog.exe` || p == `D:\Other\EchoFog.exe` }
	if !mayReplaceLinkOwner("", ours, exists, testTemp) {
		t.Fatal("no handler yet: it must be written")
	}
	if mayReplaceLinkOwner(ours, ours, exists, testTemp) {
		t.Fatal("the handler is already ours: nothing to write")
	}
	if !mayReplaceLinkOwner(`"C:\Users\dev\AppData\Local\Temp\x\EchoFog.exe" "%1"`, ours, exists, testTemp) {
		t.Fatal("a handler left by a temp copy must be replaced")
	}
	if !mayReplaceLinkOwner(`"D:\Gone\EchoFog.exe" "%1"`, ours, exists, testTemp) {
		t.Fatal("a handler whose program is gone must be replaced")
	}
	if mayReplaceLinkOwner(`"D:\Other\EchoFog.exe" "%1"`, ours, exists, testTemp) {
		t.Fatal("another installed copy owns the links: it must be kept, not overwritten")
	}
}

func TestURLHandlerCommandProgramQuoted(t *testing.T) {
	if got := commandProgram(`"D:\Other Dir\EchoFog.exe" "%1"`); got != `D:\Other Dir\EchoFog.exe` {
		t.Fatalf("quoted path: %q", got)
	}
	if got := commandProgram(`D:\x.exe %1`); got != `D:\x.exe` {
		t.Fatalf("unquoted path: %q", got)
	}
}
