package v2api

import (
	"sort"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/logging"
)

// The first lines of the two forms of a report.
const (
	PublicReportTitle = "EchoFog connection report — for publication: no addresses, IDs, keys, names or links\n"
	FullReportTitle   = "EchoFog connection report — full, NOT for publication\n"
)

// reportProblems is how many of the latest warnings and errors a report carries.
const reportProblems = 15

// NewConnectionReport puts the report of a protocol 2 node together. Nothing is sent anywhere.
func NewConnectionReport(a interface{ Report() string }, version string) ConnectionReport {
	_, body, _ := strings.Cut(a.Report(), "\n") // the first line is the title
	body += problemLines(logging.Recent(0))
	var names []string
	if c, ok := a.(interface{ Contacts() ([]app.Contact, error) }); ok {
		list, _ := c.Contacts()
		for _, x := range list {
			names = append(names, x.Alias)
		}
	}
	if g, ok := a.(interface {
		Groups() ([]app.GroupInfo, error)
	}); ok {
		list, _ := g.Groups()
		for _, x := range list {
			names = append(names, x.Title)
		}
	}
	return ConnectionReport{
		Text:    PublicReportTitle + PublicReport(body, names),
		Full:    FullReportTitle + body,
		Version: version,
	}
}

// problemLines is the latest warnings and errors of the log, oldest first.
func problemLines(entries []logging.Entry) string {
	var out []string
	for i := len(entries) - 1; i >= 0 && len(out) < reportProblems; i-- {
		e := entries[i]
		if e.Level != "warn" && e.Level != "error" {
			continue
		}
		keys := make([]string, 0, len(e.Attrs))
		for k := range e.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		line := "  " + e.Time.Format("15:04:05") + " " + strings.ToUpper(e.Level) + " " + e.Message
		for _, k := range keys {
			line += " " + k + "=" + strings.ReplaceAll(e.Attrs[k], "\n", " ")
		}
		out = append(out, line+"\n")
	}
	if len(out) == 0 {
		return "recent problems: none\n"
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return "recent problems:\n" + strings.Join(out, "")
}
