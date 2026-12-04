// Package filerisk judges the names of files that came from somewhere else: whether opening one runs a program,
// and what a name must look like before the app keeps a file under it.
package filerisk

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

func set(words string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(words) {
		m[w] = true
	}
	return m
}

var (
	// risky are the extensions of files that run code when opened, on any of the systems, and of what a phone
	// installs: the app asks before opening one.
	risky = set("exe msi bat cmd com scr pif cpl ps1 psm1 vbs vbe js jse wsf wsh hta jar lnk url reg dll sys msc " +
		"appx msix iso img vhd vhdx app sh command desktop dmg pkg deb rpm appimage apk apks xapk apkm")
	// harmless are the extensions a program is disguised with: "photo.jpg.exe"
	harmless = set("jpg jpeg png gif webp bmp heic pdf doc docx xls xlsx ppt pptx odt txt rtf csv mp3 mp4 m4a mkv avi " +
		"mov ogg opus wav flac zip rar 7z")
)

// maxName bounds a cleaned name in bytes: a file system takes 255, and a download adds its own endings.
const (
	maxName = 200
	maxExt  = 16
)

// plain is name without the marks nobody sees and without the dots and blanks a system drops at its end.
func plain(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)
	return strings.TrimRightFunc(name, func(r rune) bool { return r == '.' || unicode.IsSpace(r) })
}

// split cuts a name before the dot of its extension.
func split(name string) (stem, ext string) {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[:i], name[i+1:]
	}
	return name, ""
}

// IsRisky tells whether opening a file of this name runs a program.
func IsRisky(name string) bool {
	_, ext := split(plain(name))
	return risky[strings.ToLower(ext)]
}

// CleanName is the name a file may be kept and offered under: no folders, no marks nobody sees, no leading dot,
// nothing a file system refuses, a program not dressed up as a document, and not too long.
func CleanName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune(`<>:"|?*`, r):
			return '_'
		case unicode.IsSpace(r) && !unicode.IsControl(r):
			return ' '
		}
		return r
	}, plain(name))
	name = plain(strings.TrimLeft(name, ". "))
	if name == "" {
		return "file"
	}
	stem, ext := split(name)
	if IsRisky(name) {
		if _, before := split(stem); harmless[strings.ToLower(strings.TrimSpace(before))] {
			stem = strings.ReplaceAll(stem, ".", "_")
			name = stem + "." + ext
		}
	}
	if len(name) <= maxName {
		return name
	}
	tail := ""
	if ext != "" && len(ext) <= maxExt {
		tail = "." + ext
	} else {
		stem = name
	}
	n := maxName - len(tail)
	for n > 0 && !utf8.RuneStart(stem[n]) {
		n--
	}
	return plain(stem[:n]) + tail
}
