package main

import "testing"

// the environment of a run, as a function; no real registry or process is touched
func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

var (
	testTemp      = []string{`C:\Users\dev\AppData\Local\Temp`}
	testInstall   = []string{`C:\Program Files`, `C:\Users\dev\AppData\Local\Programs`}
	testProfile   = `C:\Users\dev`
	testInstalled = `C:\Program Files\EchoFog\EchoFog.exe`
)

func TestURLHandlerInstalledRunRegisters(t *testing.T) {
	ok, why := shouldRegisterLinkScheme(testInstalled, envOf(map[string]string{
		"USERPROFILE": testProfile, "APPDATA": `C:\Users\dev\AppData\Roaming`,
	}), testTemp, testProfile)
	if !ok {
		t.Fatalf("an installed run must register, got refusal: %s", why)
	}
}

func TestURLHandlerRunThatCannotOwnDoesNotRegister(t *testing.T) {
	cases := []struct {
		name    string
		exe     string
		env     map[string]string
		profile string
	}{
		{"the flag", testInstalled, map[string]string{"ECHOFOG_NO_URL_REGISTER": "1", "USERPROFILE": testProfile}, testProfile},
		{"wails bindings variable", testInstalled, map[string]string{"tsoutputtype": "ts", "USERPROFILE": testProfile}, testProfile},
		{"wails bindings program", `C:\Users\dev\proj\build\wailsbindings.exe`, map[string]string{"USERPROFILE": testProfile}, testProfile},
		{"a temp folder program", `C:\Users\dev\AppData\Local\Temp\go-build\EchoFog.exe`, map[string]string{"USERPROFILE": testProfile}, testProfile},
		{"a temp profile", testInstalled, map[string]string{"USERPROFILE": `C:\Users\dev\AppData\Local\Temp\T1184\profile`}, testProfile},
		{"a temp appdata", testInstalled, map[string]string{"USERPROFILE": testProfile, "APPDATA": `c:/users/dev/appdata/local/temp/t/roaming`}, testProfile},
		{"an isolated root outside temp", testInstalled, map[string]string{"USERPROFILE": `D:\echofog-matrix3\profile`}, testProfile},
		{"USERPROFILE unset", testInstalled, map[string]string{}, testProfile},
		{"unknown process profile", testInstalled, map[string]string{"USERPROFILE": testProfile}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if ok, _ := shouldRegisterLinkScheme(c.exe, envOf(c.env), testTemp, c.profile); ok {
				t.Fatal("a run of this kind must not register the handler")
			}
		})
	}
}

func TestURLHandlerOwnerRules(t *testing.T) {
	portable := `"D:\Portable\EchoFog.exe" "%1"`
	installedCmd := `"C:\Program Files\EchoFog\EchoFog.exe" "%1"`
	otherPortable := `"D:\Other\EchoFog.exe" "%1"`
	exists := func(p string) bool {
		return p == `C:\Program Files\EchoFog\EchoFog.exe` || p == `C:\Program Files\Old\EchoFog.exe` ||
			p == `D:\Other\EchoFog.exe` || p == `D:\Portable\EchoFog.exe`
	}
	cases := []struct {
		name    string
		current string
		ours    string
		want    bool
	}{
		{"no handler yet", "", portable, true},
		{"already ours", portable, portable, false},
		{"temp copy owns it", `"C:\Users\dev\AppData\Local\Temp\x\EchoFog.exe" "%1"`, portable, true},
		{"program is gone", `"D:\Gone\EchoFog.exe" "%1"`, portable, true},
		{"installed owner, portable run keeps it", installedCmd, portable, false},
		{"installed owner, installed run overwrites", `"C:\Program Files\Old\EchoFog.exe" "%1"`, installedCmd, true},
		{"portable owner, portable run overwrites (last started owns)", otherPortable, portable, true},
		{"portable owner, installed run overwrites", otherPortable, installedCmd, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := mayReplaceLinkOwner(c.current, c.ours, exists, testTemp, testInstall); got != c.want {
				t.Fatalf("mayReplaceLinkOwner(%q, %q) = %v, want %v", c.current, c.ours, got, c.want)
			}
		})
	}
}

func TestURLHandlerCommandProgramCases(t *testing.T) {
	cases := []struct {
		cmd  string
		want string
	}{
		{`"D:\Other Dir\EchoFog.exe" "%1"`, `D:\Other Dir\EchoFog.exe`},
		{`D:\x.exe %1`, `D:\x.exe`},
		{`D:\x.exe`, `D:\x.exe`},
		{`"C:\unclosed`, `C:\unclosed`},
		{`"" x`, ``},
		{``, ``},
		{`   `, ``},
		{`   "D:\p.exe"   x `, `D:\p.exe`},
	}
	for _, c := range cases {
		if got := commandProgram(c.cmd); got != c.want {
			t.Errorf("commandProgram(%q) = %q, want %q", c.cmd, got, c.want)
		}
	}
}
