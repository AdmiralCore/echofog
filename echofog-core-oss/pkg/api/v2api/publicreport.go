package v2api

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/echofog/echofog-core/pkg/logging"
)

// A report for publication goes to a page anybody reads. Versions, reasons, error codes, times and counters
// stay in it; whatever points at a person or a place is taken out. An ID becomes a label that is the same
// wherever the ID stands in the report, whole or shortened, so that the lines still tell one peer from another.

var (
	pubLink  = regexp.MustCompile(`(?i)\b(?:echofog|fog[a-z]*\d*|https?|wss?|socks5h?):\S+`)
	pubEmail = regexp.MustCompile(`[\p{L}\p{N}._%+-]+@[\p{L}\p{N}.-]+\.\p{L}{2,}`)
	// where a path of the file system begins: a drive, a share, a variable or the home folder, a root of Unix or any
	// two parts after a separator, and the folders of the app when written without what is above them
	pubPathStart = regexp.MustCompile(`(?i)(?:\b[a-z]:[\\/]|\\\\|(?:%[a-z0-9_()]+%|\$\{?[a-z_]+\}?|~|\.{1,2})[\\/]|\.echofog[\\/]|(?:^|[\s=("'\[,;:])(?:[\\/](?:(?:home|users|root|tmp|var|etc|opt|mnt|media|data|storage|sdcard|volumes|private|srv|usr|run|proc)\b|[^\\/\s"]+[\\/][^\\/\s"])))`)
	// where it ends. A name may hold spaces, so only what no name holds ends it, or the next attribute of a log line:
	// taking more than the path is the lesser fault
	pubPathEnd = regexp.MustCompile(`[\r\n\t"<>|]|: | [a-z_]+=`)
	// files of the app and of its sources: their names say what broke and name nobody
	pubAppFile = regexp.MustCompile(`^(?:(?:node|crash|app)\.log|(?:config|settings|node)\.json|MANIFEST|KEYREGISTRY|\d+\.(?:sst|vlog|mem)|(?:EchoFog|echofog-node)\.exe|[a-z0-9_]+\.go)(?::\d+)?`)
	pubUUID    = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	// attributes whose value is an ID, however short: the short form of a device may be digits only
	pubIDAttr = regexp.MustCompile(`\b(peer|peer_id|peerid|node|device|account|contact|from|to|with|space|group|conv|id|msg_id|relay|guard|exit|anchor)=([0-9a-fA-F]{6,})\b`)
	pubHex    = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
	pubName   = regexp.MustCompile(`\b(name|alias|profile|title|user|username|hostname|ssid|bssid)=("(?:[^"\\]|\\.)*"|\S+)`)
	// keys and secrets in base32 or base64
	pubToken = regexp.MustCompile(`[A-Za-z0-9+/_-]{24,}={0,2}`)
	pubHost  = regexp.MustCompile(`\b(?:[a-zA-Z0-9-]+\.)+[a-zA-Z]{2,}\b`)
	pubPort  = regexp.MustCompile(`(\[(?:ip|host)\](?:%\w+)?\]?):\d{1,5}\b`)
	pubBare  = regexp.MustCompile(`(\bport=|[\s=]:)\d{2,5}\b`)
)

type reportLabels struct {
	byID  map[string]string
	count map[string]int
}

// of is the label of an ID; the first eight characters tell IDs apart, as the short form has no more.
func (l *reportLabels) of(kind, id string) string {
	k := strings.ToLower(id)
	if len(k) > 8 {
		k = k[:8]
	}
	if s, ok := l.byID[k]; ok {
		return s
	}
	l.count[kind]++
	s := fmt.Sprintf("%s%d", kind, l.count[kind])
	l.byID[k] = s
	return s
}

func kindOfAttr(key string) string {
	switch key {
	case "account", "contact", "from", "to":
		return "A"
	case "space", "group", "conv":
		return "G"
	case "id", "msg_id":
		return "M"
	}
	return "N"
}

// publicPaths puts a label in the place of every path, whole.
func publicPaths(text string) string {
	var out strings.Builder
	for {
		at := pubPathStart.FindStringIndex(text)
		if at == nil {
			out.WriteString(text)
			return out.String()
		}
		start := at[0]
		if strings.IndexByte(" \t\r\n=(\"'[,;:", text[start]) >= 0 {
			start++ // what stood before the path stays
		}
		end := len(text)
		if e := pubPathEnd.FindStringIndex(text[at[1]:]); e != nil {
			end = at[1] + e[0]
		}
		path := text[start:end]
		out.WriteString(text[:start])
		out.WriteString("[path]")
		if name := pubAppFile.FindString(path[strings.LastIndexAny(path, `\/`)+1:]); name != "" {
			out.WriteString("/" + name)
		}
		text = text[end:]
	}
}

// PublicReport is the text of a report with everything that points at a person or a place taken out; names
// are the names the node knows: of the contacts and the groups.
func PublicReport(text string, names []string) string {
	text = pubLink.ReplaceAllString(text, "[link]")
	text = publicPaths(text)
	text = pubEmail.ReplaceAllString(text, "[email]")
	text = pubName.ReplaceAllString(text, "$1=[name]")
	sorted := append([]string(nil), names...)
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) }) // a longer name may hold a shorter one
	for _, n := range sorted {
		if len([]rune(strings.TrimSpace(n))) < 2 {
			continue
		}
		text = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(n)).ReplaceAllString(text, "[name]")
	}
	l := &reportLabels{byID: map[string]string{}, count: map[string]int{}}
	text = pubUUID.ReplaceAllStringFunc(text, func(s string) string { return l.of("N", s) })
	text = pubIDAttr.ReplaceAllStringFunc(text, func(s string) string {
		m := pubIDAttr.FindStringSubmatch(s)
		return m[1] + "=" + l.of(kindOfAttr(m[1]), m[2])
	})
	text = pubHex.ReplaceAllStringFunc(text, func(s string) string {
		if len(s) < 16 && strings.Trim(s, "0123456789") == "" {
			return s // a counter
		}
		return l.of("N", s)
	})
	text = pubToken.ReplaceAllStringFunc(text, func(s string) string {
		if !strings.ContainsAny(s, "0123456789+/=") {
			return s // words joined by dashes
		}
		return "[key]"
	})
	text = pubHost.ReplaceAllStringFunc(text, func(h string) string {
		if pubAppFile.FindString(h) == h {
			return h // a file of the app
		}
		return "[host]"
	})
	text = logging.MaskIPs(text)
	text = pubPort.ReplaceAllString(text, "$1")
	return pubBare.ReplaceAllString(text, "${1}[port]")
}
