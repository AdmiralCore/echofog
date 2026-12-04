package node

import (
	"time"

	"github.com/echofog/echofog-core/internal/config"
	coreNode "github.com/echofog/echofog-core/internal/v2/node"
)

// The voluntary mail server of a desktop (K10).

type volunteerSetting struct {
	On       bool `json:"on,omitempty"`
	AlwaysOn bool `json:"always_on,omitempty"`
	DiskMB   int  `json:"disk_mb,omitempty"`
	// TrafficMB is the cap of one day.
	TrafficMB int `json:"traffic_mb,omitempty"`
	// DrainUntil is until when a role that was turned off gives out what it holds, unix seconds.
	DrainUntil int64 `json:"drain_until,omitempty"`
}

// VolunteerStatus is what the window shows of the role.
type VolunteerStatus struct {
	Protocol int  `json:"protocol"`
	Enabled  bool `json:"enabled"`
	AlwaysOn bool `json:"alwaysOn"`
	// Checked: Offer and Failed are the answer of a self-check just run.
	Checked bool     `json:"checked"`
	Offer   bool     `json:"offer"`
	Failed  []string `json:"failed"`
	DiskMB  int      `json:"diskMB"`
	// TrafficMB is the cap of one day.
	TrafficMB int `json:"trafficMB"`
	// Published: other people's nodes can find this server.
	Published bool `json:"published"`
	// DrainUntil, unix seconds, is set while a role turned off still gives out its mail.
	DrainUntil int64 `json:"drainUntil"`
}

// GetVolunteer reports the role.
func (n *NodeApi) GetVolunteer() (VolunteerStatus, error) { return VolunteerStatus{}, ErrV2NotBuilt }

// CheckVolunteer saves the person's word that the computer stays on and runs the self-check.
func (n *NodeApi) CheckVolunteer(alwaysOn bool) (VolunteerStatus, error) {
	return VolunteerStatus{}, ErrV2NotBuilt
}

// SetVolunteer turns the role on, which needs a passed self-check, or off.
func (n *NodeApi) SetVolunteer(on bool, diskMB, trafficMB int) (VolunteerStatus, error) {
	return VolunteerStatus{}, ErrV2NotBuilt
}

// volunteerRole is what the runtime is told of the saved setting.
func volunteerRole(v *volunteerSetting, now time.Time) *coreNode.VolunteerRole { return nil }

// noVolunteerAnchors: the anonymous mode and the strict anti-blocking mode keep the own mail off
// volunteers' servers.
func noVolunteerAnchors(c *config.AppConfig) bool { return false }
