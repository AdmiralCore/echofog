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

// A name is cut to fit before it is judged, and the cut keeps its extension: it makes no new one.
func TestShorteningAName(t *testing.T) {
	a := func(n int) string { return strings.Repeat("a", n) }
	x := strings.Repeat("x", 20)
	for in, want := range map[string]string{
		// a long name with a double extension: the program stays seen as one
		a(300) + ".jpg.exe": a(196) + ".exe",
		// a cut at the 200th byte would end right after ".jpg.exe"
		a(192) + ".jpg.exe" + x: a(176) + ".exe" + x,
		// a name that runs nothing must not become a program
		a(196) + ".exe" + x: a(176) + ".exe" + x,
		// the cut of the stem brings ".jpg" right before the extension of a program
		a(192) + ".jpg" + strings.Repeat("y", 30) + ".apk": a(192) + "_jpg.apk",
		// an extension no name has room for is cut, and stays far longer than that of any program
		"b.exe" + strings.Repeat("x", 300):       "b.exe" + strings.Repeat("x", 61),
		"b.exe" + strings.Repeat(" ", 300) + "x": "b.exe_",
	} {
		if got := filerisk.CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
	for _, tail := range []string{".jpg.exe", ".jpg.exe" + x, ".exe" + x, ".exe." + x, ".jpg" + x + ".apk", ".jpg.cmd" + x, " .exe" + x,
		".exe " + x, ".exe.cmd" + x, ".photo.png.scr", "ы.jpg.exe" + x, ".exe" + strings.Repeat("ы", 90), ".exe" + strings.Repeat(" ", 70) + "x"} {
		for n := 1; n <= 260; n++ {
			in := a(n) + tail
			got := filerisk.CleanName(in)
			if len(got) > 200 || !utf8.ValidString(got) {
				t.Fatalf("CleanName(%d a + %q) became %d bytes: %q", n, tail, len(got), got)
			}
			if again := filerisk.CleanName(got); again != got {
				t.Fatalf("CleanName(%d a + %q) is not stable: %q then %q", n, tail, got, again)
			}
			if filerisk.IsRisky(got) != filerisk.IsRisky(in) {
				t.Fatalf("CleanName(%d a + %q) changed whether it runs a program: %q", n, tail, got)
			}
			if filerisk.IsRisky(got) && strings.Contains(got, ".jpg.") {
				t.Fatalf("CleanName(%d a + %q) leaves a program dressed up: %q", n, tail, got)
			}
		}
	}
}
