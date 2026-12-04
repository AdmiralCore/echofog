package objects_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// bootstrap-list.md section 5: n= is an optional, unsigned, last parameter of a join link.
func TestLinkEntryNodeParameter(t *testing.T) {
	base, err := objects.EncodeLink([]byte("card-bytes"), nil)
	if err != nil {
		t.Fatal(err)
	}
	line := "noise3://203.0.113.7:443?mask=ab&device=cd"
	with := objects.WithEntryNode(base, line)
	if !strings.HasPrefix(with, base+"&n=") {
		t.Fatalf("n is not appended last: %q", with)
	}
	l, err := objects.ParseLink(with)
	if err != nil || l.Node != line {
		t.Fatalf("node %q, %v", l.Node, err)
	}
	web, err := objects.ParseLink(objects.WebLink("example.org", with))
	if err != nil || web.Node != line {
		t.Fatalf("web form lost the node: %v", err)
	}
	if got := objects.WithEntryNode(base, ""); got != base {
		t.Fatalf("an empty line changed the link: %q", got)
	}

	enc := base64.RawURLEncoding.EncodeToString
	for name, tail := range map[string]string{
		"not base64": "&n=***",
		"empty":      "&n=",
		"too long":   "&n=" + enc([]byte(strings.Repeat("a", 513))),
		"line break": "&n=" + enc([]byte("a\nb")),
		"not ascii":  "&n=" + enc([]byte("узел")),
		"twice":      "&n=" + enc([]byte(line)) + "&n=" + enc([]byte(line)),
	} {
		l, err := objects.ParseLink(base + tail)
		if err != nil {
			t.Fatalf("%s: a bad n broke the link: %v", name, err)
		}
		if l.Node != "" {
			t.Fatalf("%s: kept %q", name, l.Node)
		}
	}
}
