package names

import "strings"

const (
	minName = 3
	maxName = 32
)

func nameByte(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' }

func nameChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if !nameByte(s[i]) {
			return false
		}
	}
	return true
}

// Valid reports whether a name, already lowercased, may be claimed (names.md §2).
func Valid(name string) bool {
	return len(name) >= minName && len(name) <= maxName && nameChars(name) &&
		name[0] >= 'a' && name[0] <= 'z' && name[len(name)-1] != '_' && !strings.Contains(name, "__")
}

var lookAlikes = strings.NewReplacer("0", "o", "1", "l", "i", "l")

// Skeleton is the form two look-alike names share. It is used only to keep one holder for them.
func Skeleton(name string) string {
	s := lookAlikes.Replace(strings.ReplaceAll(name, "_", ""))
	return strings.ReplaceAll(strings.ReplaceAll(s, "rn", "m"), "vv", "w")
}

var reservedNames = []string{"echofog", "admin", "administrator", "root", "system", "support", "help", "security",
	"official", "moderator", "team", "staff", "abuse", "info", "server", "names", "null"}

// Reserved reports a name nobody may take: of the list or of what the operator added, compared by
// skeleton, and every name that starts like "echofog".
func Reserved(name string, extra []string) bool {
	s := Skeleton(name)
	if strings.HasPrefix(s, Skeleton("echofog")) {
		return true
	}
	for _, list := range [][]string{reservedNames, extra} {
		for _, r := range list {
			if Skeleton(r) == s {
				return true
			}
		}
	}
	return false
}
