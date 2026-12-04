package filerisk_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/echofog/echofog-core/pkg/filerisk"
)

func TestNamesThatRunAProgramAreRisky(t *testing.T) {
	// the list the desktop had
	for _, ext := range strings.Fields("exe msi bat cmd com scr pif cpl ps1 psm1 vbs vbe js jse wsf wsh hta jar lnk url reg " +
		"dll sys msc appx msix iso img vhd vhdx app sh command desktop dmg pkg deb rpm appimage " +
		// and what a phone installs
		"apk apks xapk apkm") {
		for _, name := range []string{"x." + ext, "X." + strings.ToUpper(ext), "photo.jpg." + ext} {
			if !filerisk.IsRisky(name) {
				t.Errorf("IsRisky(%q) = false", name)
			}
		}
	}
	// what a name hides behind: trailing dots and blanks, marks nobody sees
	for _, name := range []string{"a.apk ", "a.apk.", "a.apk . .", "a.ap​k", "a.apk‮", "a.exe\x00", "a.apk "} {
		if !filerisk.IsRisky(name) {
			t.Errorf("IsRisky(%q) = false", name)
		}
	}
	for _, name := range []string{"", "apk", "readme", "a.jpg", "a.apk.jpg", "notes.txt", "a.pdf"} {
		if filerisk.IsRisky(name) {
			t.Errorf("IsRisky(%q) = true", name)
		}
	}
}

func TestANameIsMadeCleanBeforeItIsKept(t *testing.T) {
	long := strings.Repeat("ы", 300) + ".jpg"
	for in, want := range map[string]string{
		"photo.jpg":          "photo.jpg",
		"итоги 2026.pdf":     "итоги 2026.pdf",
		"../../etc/passwd":   "passwd",
		`..\..\x.txt`:        "x.txt",
		"a\x00b\n.txt":       "ab.txt",
		"abc‮txt.exe":        "abctxt.exe",
		".hidden":            "hidden",
		"name.txt. . ":       "name.txt",
		"":                   "file",
		"..":                 "file",
		" . ":                "file",
		`a:b*c?"<>|.txt`:     "a_b_c_____.txt",
		"photo.jpg.apk":      "photo_jpg.apk",
		"report.pdf.EXE":     "report_pdf.EXE",
		"my.photo.png.scr":   "my_photo_png.scr",
		"app-1.2.3.apk":      "app-1.2.3.apk",
		"backup.2026.tar.gz": "backup.2026.tar.gz",
	} {
		got := filerisk.CleanName(in)
		if got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
		if again := filerisk.CleanName(got); again != got {
			t.Errorf("CleanName is not stable: %q then %q", got, again)
		}
	}
	got := filerisk.CleanName(long)
	if len(got) > 200 || !strings.HasSuffix(got, ".jpg") || !utf8.ValidString(got) || !strings.HasPrefix(got, "ыыы") {
		t.Errorf("a long name became %d bytes: %q", len(got), got)
	}
}
