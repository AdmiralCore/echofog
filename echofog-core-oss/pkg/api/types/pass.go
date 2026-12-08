package types

// PassView is a pass as the owner sees it: its link and state, with the secret left out. It lives in this
// leaf package, so that the protocol 2 backends and the v1 node name one type without importing each other.
type PassView struct {
	ID         string       `json:"id"`
	Label      string       `json:"label,omitempty"`
	Link       string       `json:"link"`
	WebLink    string       `json:"webLink"` // the https form, which messengers make tappable
	State      string       `json:"state"`   // active, expired, used_up, revoked
	Created    int64        `json:"created"`
	Expires    int64        `json:"expires,omitempty"`
	MaxDevices int          `json:"maxDevices"`
	QuotaBytes int64        `json:"quotaBytes,omitempty"`
	UsedBytes  int64        `json:"usedBytes"`
	Devices    []PassDevice `json:"devices"`
}

// PassDevice is one device bound to a pass.
type PassDevice struct {
	PeerID    string `json:"peerId"`
	JoinedAt  int64  `json:"joinedAt"`
	Connected bool   `json:"connected"`
}
