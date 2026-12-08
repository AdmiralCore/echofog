package servernode

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/names"
	"github.com/echofog/echofog-core/internal/v2/node"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/service"
)

const (
	roleNames = "names"
	// The names key is made on this server at the first start of the role and is nowhere else: it is
	// not derived from the recovery phrase, so a restored server needs a new line in the signed list.
	namesKeyFile = "names-key.json"
	// namesLineFile holds the public line of the signed list, for the operator to copy.
	namesLineFile = "names-line.txt"
)

// namesRejoin is the pause between the joins of a name server: it is asked through relays only, so
// a lost session with a relay must come back without a restart.
var namesRejoin = 30 * time.Second

type namesKey struct {
	Version int    `json:"version"`
	Seed    string `json:"seed"`
}

// loadNamesKey reads the names key, and makes one when there is none. A file that cannot be read as
// a key is an error: a new key would silently change what the list has to name.
func loadNamesKey(dataDir string) (*keys.Signer, error) {
	path := filepath.Join(dataDir, namesKeyFile)
	raw, err := readLimited(path, 4<<10)
	if errors.Is(err, os.ErrNotExist) {
		seed := make([]byte, 32)
		if _, err := rand.Read(seed); err != nil {
			return nil, err
		}
		raw, err = json.Marshal(namesKey{Version: 1, Seed: hex.EncodeToString(seed)})
		if err != nil {
			return nil, err
		}
		if err := writePrivate(path, raw); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	var f namesKey
	if err := json.Unmarshal(raw, &f); err != nil || f.Version != 1 {
		return nil, fmt.Errorf("%s is not a names key", namesKeyFile)
	}
	seed, err := decodeKey(f.Seed, "names key seed")
	if err != nil {
		return nil, err
	}
	return keys.NewEd25519Signer(seed)
}

// openNames prepares the name server role: its key, its line of the signed list and what of the
// list of this build a contact link may name.
func (s *Server) openNames() (*node.NamesRole, error) {
	key, err := loadNamesKey(s.dir)
	if err != nil {
		return nil, fmt.Errorf("names key: %w", err)
	}
	device, nodeID := s.device.ID(), s.account.NodeID()
	s.namesLine = fmt.Sprintf("#names v=1 key=%s device=%s node=%s role=primary",
		base64.RawURLEncoding.EncodeToString(key.Public()), base64.RawURLEncoding.EncodeToString(device[:]),
		base64.RawURLEncoding.EncodeToString(nodeID[:]))
	if err := writePrivate(filepath.Join(s.dir, namesLineFile), []byte(s.namesLine+"\n")); err != nil {
		return nil, err
	}
	s.log.Info("names: the line for the signed list", "line", s.namesLine)

	lines := map[string]bool{}
	if raw := bootstrap.BuiltinRaw(); len(raw) > 0 {
		list, err := bootstrap.OpenList(raw, bootstrap.ReleaseKeys, time.Now())
		if err != nil {
			s.log.Warn("names: the built-in entry list is not usable; contact links with n= are refused", "err", err)
		} else {
			for _, e := range list.Entries {
				lines[e.Line] = true
			}
		}
	}
	return &node.NamesRole{Key: key, EntryLine: func(line string) bool { return lines[line] }}, nil
}

// NamesLine is the line of the signed list that names this server as the name server (names.md §1),
// empty without the role.
func (s *Server) NamesLine() string { return s.namesLine }

// namesOffer is what the card of a name server says it serves.
func namesOffer() *pb.ServiceOffer {
	return &pb.ServiceOffer{Id: uint32(service.Names), Versions: []uint32{uint32(names.Version)}}
}

// rejoin joins again every entry that has no session, until ctx ends. An entry that names no device
// is a bare address: it never gives a session, so it is not tried again.
func (s *Server) rejoin(ctx context.Context, entries []bootstrap.Entry, join func(context.Context, []bootstrap.Entry) bootstrap.Report) {
	tick := time.NewTicker(namesRejoin)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		var lost []bootstrap.Entry
		for _, e := range entries {
			dev := e.Device
			if e.Kind == bootstrap.KindCard {
				dev = e.Card.DeviceID
			}
			if e.Kind == bootstrap.KindAddr {
				continue
			}
			if _, up := s.rt.SessionEnd(node.DeviceID(dev)); !up {
				lost = append(lost, e)
			}
		}
		if len(lost) > 0 {
			join(ctx, lost)
		}
	}
}

var namesVerbs = []string{"remove", "reserve", "unreserve"}

var errNotNameServer = errors.New("servernode: not a name server")

// NamesCommand is the operator's hand on the directory (names.md §2, §7).
func (s *Server) NamesCommand(verb, name string) error {
	dir := s.rt.NameServer()
	if dir == nil {
		return errNotNameServer
	}
	switch verb {
	case "remove":
		return dir.Remove(name)
	case "reserve":
		return dir.Reserve(name)
	case "unreserve":
		return dir.Unreserve(name)
	}
	return errors.New("servernode: unknown names command")
}
