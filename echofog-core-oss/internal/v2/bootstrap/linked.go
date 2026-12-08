package bootstrap

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// Limits of the nodes that came with links (bootstrap-list.md section 5).
const (
	LinkLineMax = 512
	LinkedMax   = 8
)

// notPublic are the ranges a line of a link may not name, beside what netip already calls private,
// loopback, link-local or multicast: reserved space, and IPv6 forms that carry an IPv4 address.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),     // this network
	netip.MustParsePrefix("100.64.0.0/10"), // carrier NAT
	netip.MustParsePrefix("192.0.0.0/24"),  // protocol assignments
	netip.MustParsePrefix("198.18.0.0/15"), // benchmarking
	netip.MustParsePrefix("240.0.0.0/4"),   // reserved, and broadcast
	netip.MustParsePrefix("::/96"),         // IPv4-compatible
	netip.MustParsePrefix("64:ff9b::/96"),  // NAT64
	netip.MustParsePrefix("2002::/16"),     // 6to4
	netip.MustParsePrefix("fec0::/10"),     // site-local
}

// localNames are the endings of names that mean something only inside a local network.
var localNames = []string{".local", ".localhost", ".internal", ".lan", ".home.arpa"}

// LinkLine checks the entry line of a join link: nobody signed it, so only a short device entry of
// a public host passes.
func LinkLine(line string) (Entry, error) {
	if len(line) == 0 || len(line) > LinkLineMax || line[0] == '#' {
		return Entry{}, fmt.Errorf("%w: not an entry line", ErrList)
	}
	for i := range len(line) {
		if line[i] <= 0x20 || line[i] > 0x7e {
			return Entry{}, fmt.Errorf("%w: not printable", ErrList)
		}
	}
	e, err := parseAddress(line)
	if err != nil {
		return Entry{}, fmt.Errorf("%w: %v", ErrList, err)
	}
	if e.Kind != KindDevice {
		return Entry{}, fmt.Errorf("%w: a device ID is required", ErrList)
	}
	if !publicHost(e.Addr.GetHost()) {
		return Entry{}, fmt.Errorf("%w: not a public host", ErrList)
	}
	e.Line, e.FromLink = line, true
	return e, nil
}

// publicHost accepts a public unicast literal or a dotted name that is not a local one. A name is
// not resolved here.
func publicHost(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		if a.Zone() != "" {
			return false
		}
		a = a.Unmap()
		return a.IsGlobalUnicast() && !a.IsPrivate() &&
			!slices.ContainsFunc(notPublic, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	dot := strings.LastIndexByte(h, '.')
	if dot <= 0 || h == "home.arpa" || strings.HasPrefix(h, "localhost.") ||
		slices.ContainsFunc(localNames, func(end string) bool { return strings.HasSuffix(h, end) }) {
		return false
	}
	for _, c := range h {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	// "127.1" and "0x7f.1" are addresses to a resolver, not names: the last label starts with a letter
	last := h[dot+1:]
	return last != "" && last[0] >= 'a' && last[0] <= 'z'
}

// loadLinked reads the stored nodes from links; a record that no longer passes is left out.
func (m *Manager) loadLinked() {
	if m.cfg.KV == nil {
		return
	}
	raw, err := m.cfg.KV.Get(linkKey)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			m.warn("bootstrap: reading the nodes from links", "err", err)
		}
		return
	}
	var lines []string
	if json.Unmarshal(raw, &lines) != nil {
		return
	}
	var agreed []string
	if raw, err := m.cfg.KV.Get(consentKey); err == nil {
		_ = json.Unmarshal(raw, &agreed)
	}
	for _, l := range lines {
		if e, err := LinkLine(l); err == nil && len(m.linked) < LinkedMax {
			e.Consented = slices.Contains(agreed, e.Line)
			m.linked = append(m.linked, e)
		}
	}
}

// setLinkedLocked replaces the nodes from links, on disk first.
func (m *Manager) setLinkedLocked(next []Entry) error {
	if m.cfg.KV != nil {
		lines := make([]string, 0, len(next))
		agreed := make([]string, 0, len(next))
		for _, e := range next {
			lines = append(lines, e.Line)
			if e.Consented {
				agreed = append(agreed, e.Line)
			}
		}
		raw, _ := json.Marshal(agreed)
		if err := m.cfg.KV.Put(consentKey, raw); err != nil {
			return fmt.Errorf("bootstrap: saving the consents: %w", err)
		}
		raw, _ = json.Marshal(lines)
		if err := m.cfg.KV.Put(linkKey, raw); err != nil {
			return fmt.Errorf("bootstrap: saving the nodes from links: %w", err)
		}
	}
	m.linked = next
	return nil
}

func (m *Manager) dropLinkedLocked(line string) error {
	same := func(e Entry) bool { return strings.EqualFold(e.Line, line) }
	if !slices.ContainsFunc(m.linked, same) {
		return nil
	}
	return m.setLinkedLocked(slices.DeleteFunc(slices.Clone(m.linked), same))
}

// AddFromLink stores the entry line of a redeemed link beside the other entries. It reports whether
// the line is new; a line that is already listed, and any line in anonymous mode, is not added.
func (m *Manager) AddFromLink(line string) (Entry, bool, error) {
	if m.cfg.Anonymous {
		return Entry{}, false, nil
	}
	e, err := LinkLine(line)
	if err != nil {
		return Entry{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	same := func(o Entry) bool { return strings.EqualFold(o.Line, e.Line) }
	if l := m.effective(); l != nil && slices.ContainsFunc(l.Entries, same) {
		return e, false, nil
	}
	if m.hasCustom(e.Line) || slices.ContainsFunc(m.linked, same) {
		return e, false, nil
	}
	next := append(slices.Clone(m.linked), e)
	if len(next) > LinkedMax {
		next = next[len(next)-LinkedMax:]
	}
	if err := m.setLinkedLocked(next); err != nil {
		return Entry{}, false, err
	}
	return e, true, nil
}

// NeedsConsent says that line is a node from a link the user has not agreed to dial directly.
func (m *Manager) NeedsConsent(line string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.cfg.Anonymous && slices.ContainsFunc(m.linked, func(e Entry) bool {
		return strings.EqualFold(e.Line, line) && !e.Consented
	})
}

// Consented says that the user agreed to dial the node of that line.
func (m *Manager) Consented(line string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.linked, func(e Entry) bool { return strings.EqualFold(e.Line, line) && e.Consented })
}

// Consent records that the user agreed to dial the node of a link directly, and returns its entry.
func (m *Manager) Consent(line string) (Entry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.linked, func(e Entry) bool { return strings.EqualFold(e.Line, line) })
	if i < 0 || m.cfg.Anonymous {
		return Entry{}, fmt.Errorf("%w: not a node from a link", ErrList)
	}
	next := slices.Clone(m.linked)
	next[i].Consented = true
	if err := m.setLinkedLocked(next); err != nil {
		return Entry{}, err
	}
	return next[i], nil
}

// Linked returns the nodes that came with links, oldest first; Enabled is false in anonymous mode,
// where they are not dialed.
func (m *Manager) Linked() []Origin {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Origin, 0, len(m.linked))
	for _, e := range m.linked {
		out = append(out, Origin{Entry: e, FromLink: true, Enabled: !m.cfg.Anonymous})
	}
	return out
}

// ShareLine is the entry line a new link of this node carries: the first enabled official entry that
// a reader of the link would accept. Never one of the user's own, never in anonymous mode.
func (m *Manager) ShareLine() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.Anonymous {
		return ""
	}
	if l := m.effective(); l != nil {
		for _, e := range l.Entries {
			if _, err := LinkLine(e.Line); err == nil && !m.off[digest(e.Line)] {
				return e.Line
			}
		}
	}
	return ""
}
