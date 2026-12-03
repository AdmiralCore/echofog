package mobile

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
)

// shownID is how much of an ID a question shows: the same eight digits the screens show.
const shownID = 8

// spacePrefix is what a space ID of protocol 2 starts with (internal/services/groups).
const spacePrefix = "fog_grp2_"

type callDescription struct {
	// Kind is "address" or "link" for an entry node, "contact" or "invitation" for a contact, "space" for an
	// invitation into a space.
	Kind string `json:"kind"`
	// Address is the first "host:port" the entry names; "" when it names none.
	Address string `json:"address,omitempty"`
	// Node is the beginning of the ID: the device's for an entry node, the account's for a contact, the space's
	// after its prefix.
	Node string `json:"node"`
	// Replaces is kept for the page: the entry nodes are a list now, and adding one forgets none.
	Replaces bool `json:"replaces,omitempty"`
}

// DescribeCall says what a call of the page would do with its one string, for the question the host
// asks the user first. It is an exported function for native code, on no allow list. The line or link
// is read by the parser that will act on it, nothing is dialed, and a string the core would refuse is
// refused here with the same text.
func DescribeCall(method, value string) (string, error) {
	inst, release, err := use()
	if err != nil {
		return "", err
	}
	defer release()
	var d callDescription
	switch method {
	case "AddBootstrapNode":
		d, err = inst.describeEntry(value)
	case "AddContactByKey", "JoinInvite":
		d, err = inst.describeContact(value)
	case "JoinGroup":
		d, err = inst.describeSpace(value)
	default:
		return "", errors.New("mobile: nothing to describe")
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(d)
	return string(b), err
}

func hostPort(host string, port uint32) string {
	return net.JoinHostPort(host, strconv.Itoa(int(port)))
}

func (i *instance) describeEntry(line string) (callDescription, error) {
	e, dev, err := i.oneEntry(line)
	if err != nil {
		return callDescription{}, err
	}
	d := callDescription{Kind: "link", Node: hex.EncodeToString(dev[:])[:shownID]}
	if e.Kind == bootstrap.KindDevice {
		d.Kind = "address"
		if e.Addr != nil {
			d.Address = hostPort(e.Addr.GetHost(), e.Addr.GetPort())
		}
	} else if addrs := e.Card.Body.GetAddrs(); len(addrs) > 0 {
		d.Address = hostPort(addrs[0].GetHost(), addrs[0].GetPort())
	}
	return d, nil
}

func (i *instance) describeContact(link string) (callDescription, error) {
	info, err := i.app.Preview(strings.TrimSpace(link))
	if err != nil {
		return callDescription{}, userError(err)
	}
	return callDescription{Kind: info.Kind, Node: info.Node[:min(shownID, len(info.Node))]}, nil
}

// describeSpace names the space of an invitation by its ID; its title is the inviter's text and is not shown.
func (i *instance) describeSpace(link string) (callDescription, error) {
	p, err := i.app.InspectGroupInvite(strings.TrimSpace(link))
	if err != nil {
		return callDescription{}, userError(err)
	}
	id := strings.TrimPrefix(p.GroupID, spacePrefix) // every space ID starts with it: it tells nothing
	return callDescription{Kind: "space", Node: id[:min(shownID, len(id))]}, nil
}
