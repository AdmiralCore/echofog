package servernode

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// statusField is one labelled value of the operator panel. A whole field is never wrapped: the link
// is copied as one string, so it goes outside the box instead of being broken by the border.
type statusField struct {
	label, value string
	whole        bool
}

// statusFields builds the values of the panel in display order.
func statusFields(st StatusInfo, upd *UpdateInfo, updateErr error, lang string) []statusField {
	version := st.Version
	if version == "" {
		version = BuildVersion
	}
	fields := []statusField{{label: Message(lang, "panel.version"), value: version}}
	fields = append(fields, statusField{label: Message(lang, "panel.visibility"), value: visibilityText(st.Visibility, lang)})
	roles := strings.Join(st.Roles, ", ")
	if roles == "" {
		roles = Message(lang, "panel.none")
	}
	fields = append(fields, statusField{label: Message(lang, "panel.roles"), value: roles})

	carriers := strings.Join(st.Listen, ", ")
	if carriers == "" {
		carriers = Message(lang, "panel.none")
	}
	fields = append(fields, statusField{label: Message(lang, "panel.carriers"), value: carriers})

	sessions := strconv.Itoa(st.Sessions)
	if st.Limits.Sessions > 0 {
		sessions += " / " + strconv.Itoa(st.Limits.Sessions)
	}
	fields = append(fields, statusField{label: Message(lang, "panel.sessions"), value: sessions})

	fields = append(fields, statusField{label: Message(lang, "panel.traffic"),
		value: Message(lang, "panel.traffic-value", humanBytes(st.TrafficDayIn), humanBytes(st.TrafficDayOut),
			humanBytes(st.TrafficIn), humanBytes(st.TrafficOut))})

	cover := Message(lang, "panel.no-cover")
	if st.PublicCard || st.CoverCertNotAfter > 0 {
		if st.CoverCertNotAfter > 0 {
			days := int(timeUntilDays(st.CoverCertNotAfter))
			cover = Message(lang, "panel.cert", days)
		} else {
			cover = Message(lang, "panel.cover")
		}
	}
	fields = append(fields, statusField{label: Message(lang, "panel.cover"), value: cover})

	if st.Invites > 0 {
		fields = append(fields, statusField{label: Message(lang, "panel.invites"), value: strconv.Itoa(st.Invites)})
	}
	if st.InviteListen != "" {
		fields = append(fields, statusField{label: Message(lang, "panel.invite-listen"), value: st.InviteListen})
	}
	if st.PublicLink != "" {
		fields = append(fields, statusField{label: Message(lang, "panel.link"), value: st.PublicLink, whole: true})
	}

	switch {
	case upd != nil:
		line := Message(lang, "panel.update.available", upd.Version)
		if upd.MinVersion != "" {
			line += Message(lang, "panel.update.min", upd.MinVersion)
		}
		fields = append(fields, statusField{label: Message(lang, "panel.update"), value: line})
	case updateErr != nil:
		fields = append(fields, statusField{label: Message(lang, "panel.update"), value: Message(lang, "panel.update.error", updateErr.Error())})
	default:
		fields = append(fields, statusField{label: Message(lang, "panel.update"), value: Message(lang, "panel.update.check")})
	}

	warnings := append([]string(nil), st.Warnings...)
	sort.Strings(warnings)
	for _, w := range warnings {
		fields = append(fields, statusField{label: Message(lang, "panel.warning"), value: w})
	}
	return fields
}

// RenderStatusPanel is the operator panel of `v2 status`: one screen, no secrets, no traffic to
// outside services unless the caller already asked for an update check. A whole field (the link) is
// printed after the box, never wrapped into it: the frame characters must not end up inside a link
// the operator copies.
func RenderStatusPanel(st StatusInfo, upd *UpdateInfo, updateErr error, lang string, width int, color bool) string {
	if width < 40 {
		width = 40
	}
	label := func(l string) string { return padRight(l, 11) }
	row := func(name, value string) string {
		w := width - 13
		if w < 10 {
			w = 10
		}
		lines := strings.Split(wrapText(value, w), "\n")
		out := " " + label(name) + lines[0]
		for _, rest := range lines[1:] {
			out += "\n " + label("") + rest
		}
		return out
	}

	var rows []string
	var whole []statusField
	for _, f := range statusFields(st, upd, updateErr, lang) {
		if f.whole {
			whole = append(whole, f)
			continue
		}
		rows = append(rows, row(f.label, f.value))
	}

	title := " EchoFog v2 · " + Message(lang, "panel.title") + " "
	body := strings.Join(rows, "\n")
	var out string
	if !color {
		out = title + "\n" + strings.Repeat("─", width) + "\n" + body
	} else {
		box := lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.AdaptiveColor{Light: "25", Dark: "39"}).
			Width(width).
			Padding(0, 1)
		out = box.Render(lipgloss.NewStyle().Bold(true).Render(strings.TrimSpace(title)) + "\n" + body)
	}
	for _, f := range whole {
		out += "\n" + f.label + ": " + f.value
	}
	return out
}

// RenderStatusPlain is `v2 status --plain`: one field per line, no frame and no wrapping, so a link
// is one contiguous string and can be copied or piped as it is.
func RenderStatusPlain(st StatusInfo, upd *UpdateInfo, updateErr error, lang string) string {
	var b strings.Builder
	for _, f := range statusFields(st, upd, updateErr, lang) {
		fmt.Fprintf(&b, "%s: %s\n", f.label, f.value)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func visibilityText(v, lang string) string {
	if v == "hidden" {
		return Message(lang, "panel.visibility.hidden")
	}
	return Message(lang, "panel.visibility.visible")
}

// timeUntilDays is the whole days left before a Unix time; zero or negative means expired.
func timeUntilDays(unix int64) int64 {
	return (unix - nowUnix()) / 86400
}

// nowUnix is a seam for the panel and the setup tests.
var nowUnix = func() int64 { return time.Now().Unix() }

func padRight(s string, n int) string {
	if len([]rune(s)) >= n {
		return s + " "
	}
	return s + strings.Repeat(" ", n-len([]rune(s)))
}

// humanBytes is a short decimal size for the panel.
func humanBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit && exp < 3; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
