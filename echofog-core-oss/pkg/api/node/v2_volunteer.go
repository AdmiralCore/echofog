package node

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/v2/mailbox"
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
	// RetryMinutes: no anchor would probe yet; the check can be repeated after so many minutes.
	RetryMinutes int `json:"retryMinutes,omitempty"`
}

// v2PublishVolunteers lets the card of a volunteer offer mail. It is off: other nodes find a
// volunteer by a public card with a reality2-quic address, and a desktop has no cover of its own to
// serve one with (wire.md D37).
const v2PublishVolunteers = false

const (
	// volunteerDrain is how long a role turned off still serves: the longest term of a queue.
	volunteerDrain = mailbox.MaxQueueDays * 24 * time.Hour
	// volunteerCheckTimeout bounds one self-check asked from the window.
	volunteerCheckTimeout = time.Minute
	// the caps the owner may set, in MiB
	volunteerMinDisk, volunteerMaxDisk       = 50, 20000
	volunteerMinTraffic, volunteerMaxTraffic = 100, 200000
)

func volunteerStatus(v *volunteerSetting, now time.Time) VolunteerStatus {
	st := VolunteerStatus{Protocol: 2, Failed: []string{},
		DiskMB: mailbox.DefaultVolunteerDisk >> 20, TrafficMB: mailbox.DefaultVolunteerTraffic >> 20}
	if v == nil {
		return st
	}
	st.Enabled, st.AlwaysOn = v.On, v.AlwaysOn
	st.Published = v.On && v2PublishVolunteers
	if v.DiskMB > 0 {
		st.DiskMB = v.DiskMB
	}
	if v.TrafficMB > 0 {
		st.TrafficMB = v.TrafficMB
	}
	if !v.On && v.DrainUntil > now.Unix() {
		st.DrainUntil = v.DrainUntil
	}
	return st
}

func (n *NodeApi) savedVolunteer() (*volunteerSetting, error) {
	set, err := loadV2Settings(n.v2Dir())
	return set.Volunteer, err
}

// GetVolunteer reports the role.
func (n *NodeApi) GetVolunteer() (VolunteerStatus, error) {
	if n.node == nil || n.node.Cfg == nil {
		return VolunteerStatus{}, errors.New("node not started")
	}
	if !n.node.Cfg.IsV2() {
		return VolunteerStatus{Protocol: 1, Failed: []string{}}, nil
	}
	v, err := n.savedVolunteer()
	if err != nil {
		return VolunteerStatus{}, err
	}
	return volunteerStatus(v, time.Now()), nil
}

func (n *NodeApi) updateVolunteer(fn func(*volunteerSetting)) error {
	return updateV2Settings(n.v2Dir(), func(s *v2Settings) {
		if s.Volunteer == nil {
			s.Volunteer = &volunteerSetting{}
		}
		fn(s.Volunteer)
	})
}

// retryMinutes rounds the pause up to whole minutes.
func retryMinutes(d time.Duration) int { return int((d + time.Minute - 1) / time.Minute) }

// volunteerRefusal is why the role is not turned on after a check that did not pass.
func volunteerRefusal(st VolunteerStatus) error {
	if st.RetryMinutes > 0 {
		return &v2UserError{Msg: fmt.Sprintf("Самопроверку можно повторить через %d мин: сервер не включён", st.RetryMinutes)}
	}
	return &v2UserError{Msg: "Самопроверка не пройдена: сервер не включён"}
}

// CheckVolunteer saves the person's word that the computer stays on and runs the self-check.
func (n *NodeApi) CheckVolunteer(alwaysOn bool) (VolunteerStatus, error) {
	if _, err := n.GetVolunteer(); err != nil {
		return VolunteerStatus{}, err
	}
	if !n.node.Cfg.IsV2() {
		return VolunteerStatus{}, ErrV2NotBuilt
	}
	n.v2l.Lock()
	s := n.v2s
	n.v2l.Unlock()
	if s == nil || s.rt == nil {
		return VolunteerStatus{}, &v2UserError{Msg: "Сеть не запущена: проверить сейчас нельзя"}
	}
	if err := n.updateVolunteer(func(v *volunteerSetting) { v.AlwaysOn = alwaysOn }); err != nil {
		return VolunteerStatus{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), volunteerCheckTimeout)
	defer cancel()
	res := s.rt.VolunteerSelfCheck(ctx, alwaysOn)
	st, err := n.GetVolunteer()
	if err != nil {
		return st, err
	}
	st.Checked, st.Offer = true, res.Offer
	st.RetryMinutes = retryMinutes(res.RetryIn)
	st.Failed = append(st.Failed, res.Failed...)
	return st, nil
}

// SetVolunteer turns the role on, which needs a passed self-check, or off; a cap of 0 stays as it
// is. A change restarts the network.
func (n *NodeApi) SetVolunteer(on bool, diskMB, trafficMB int) (VolunteerStatus, error) {
	was, err := n.GetVolunteer()
	if err != nil {
		return was, err
	}
	if !n.node.Cfg.IsV2() {
		return was, ErrV2NotBuilt
	}
	if diskMB != 0 && (diskMB < volunteerMinDisk || diskMB > volunteerMaxDisk) {
		return was, &v2UserError{Msg: fmt.Sprintf("Диск: от %d до %d МБ", volunteerMinDisk, volunteerMaxDisk)}
	}
	if trafficMB != 0 && (trafficMB < volunteerMinTraffic || trafficMB > volunteerMaxTraffic) {
		return was, &v2UserError{Msg: fmt.Sprintf("Трафик в сутки: от %d до %d МБ", volunteerMinTraffic, volunteerMaxTraffic)}
	}
	if on && !was.Enabled {
		st, err := n.CheckVolunteer(was.AlwaysOn)
		if err != nil {
			return st, err
		}
		if !st.Offer {
			return st, volunteerRefusal(st)
		}
	}
	if !on && !was.Enabled {
		return was, nil
	}
	until := time.Now().Add(volunteerDrain).Unix()
	if err := n.updateVolunteer(func(v *volunteerSetting) {
		v.On, v.DrainUntil = on, 0
		if !on {
			v.DrainUntil = until
		}
		if diskMB != 0 {
			v.DiskMB = diskMB
		}
		if trafficMB != 0 {
			v.TrafficMB = trafficMB
		}
	}); err != nil {
		return was, err
	}
	if err := n.restartV2(); err != nil {
		return was, err
	}
	return n.GetVolunteer()
}

// volunteerRole is what the runtime is told of the saved setting.
func volunteerRole(v *volunteerSetting, now time.Time) *coreNode.VolunteerRole {
	if v == nil || !v.On && v.DrainUntil <= now.Unix() {
		return nil
	}
	return &coreNode.VolunteerRole{Disk: int64(v.DiskMB) << 20, TrafficPerDay: int64(v.TrafficMB) << 20, Draining: !v.On}
}

// noVolunteerAnchors: the anonymous mode and the strict anti-blocking mode keep the own mail off
// volunteers' servers.
func noVolunteerAnchors(c *config.AppConfig) bool {
	return c != nil && (c.AntiDPI.GuardMode == config.GuardOn || c.Network.Anonymous != "")
}
