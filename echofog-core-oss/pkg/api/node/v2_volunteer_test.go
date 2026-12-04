package node

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/config"
	coreNode "github.com/echofog/echofog-core/internal/v2/node"
)

func TestV2VolunteerRoleOfTheSettings(t *testing.T) {
	now := time.Unix(1793664000, 0)
	assert.Nil(t, volunteerRole(nil, now))
	assert.Equal(t, &coreNode.VolunteerRole{Disk: 100 << 20, TrafficPerDay: 500 << 20},
		volunteerRole(&volunteerSetting{On: true, DiskMB: 100, TrafficMB: 500}, now))
	off := &volunteerSetting{DiskMB: 100, DrainUntil: now.Add(time.Hour).Unix()}
	assert.Equal(t, &coreNode.VolunteerRole{Disk: 100 << 20, Draining: true}, volunteerRole(off, now))
	assert.Nil(t, volunteerRole(off, now.Add(2*time.Hour)), "past the term of the last queue")
}

func TestV2NoVolunteerAnchorsInTheStrictModes(t *testing.T) {
	c := &config.AppConfig{}
	c.AntiDPI.GuardMode = config.GuardAuto
	assert.False(t, noVolunteerAnchors(c))
	c.AntiDPI.GuardMode = config.GuardOn
	assert.True(t, noVolunteerAnchors(c))
	c.AntiDPI.GuardMode, c.Network.Anonymous = config.GuardAuto, config.AnonTor
	assert.True(t, noVolunteerAnchors(c))
}

// The role is off by default, is not turned on without a passed self-check, and turned off it
// leaves what it holds to its term.
func TestV2VolunteerRoleOfAProfile(t *testing.T) {
	p := newV2Peer(t, "volunteer")
	p.start()

	st, err := p.api.GetVolunteer()
	require.NoError(t, err)
	assert.Equal(t, VolunteerStatus{Protocol: 2, DiskMB: 200, TrafficMB: 1024, Failed: []string{}}, st)

	st, err = p.api.CheckVolunteer(true)
	require.NoError(t, err)
	assert.True(t, st.Checked)
	assert.True(t, st.AlwaysOn, "the word of the person is kept")
	assert.False(t, st.Offer, "a node of a test has no public address")
	assert.Subset(t, st.Failed, []string{coreNode.CheckPublicIP, coreNode.CheckOutside})

	_, err = p.api.SetVolunteer(true, 100, 500)
	require.Error(t, err)
	set, err := loadV2Settings(p.api.v2Dir())
	require.NoError(t, err)
	assert.False(t, set.Volunteer.On)

	// a profile that has the role on turns it off
	require.NoError(t, updateV2Settings(p.api.v2Dir(), func(s *v2Settings) { s.Volunteer.On = true }))
	require.NoError(t, p.api.restartV2())
	st, err = p.api.SetVolunteer(false, 0, 0)
	require.NoError(t, err)
	assert.False(t, st.Enabled)
	assert.InDelta(t, time.Now().Add(30*24*time.Hour).Unix(), st.DrainUntil, 3600)
	st, err = p.api.GetVolunteer()
	require.NoError(t, err)
	assert.NotZero(t, st.DrainUntil, "kept over the restart")
}

// A refusal for the rate of the anchor is told as a wait, in whole minutes, not as a failed check.
func TestV2VolunteerRefusalSaysWhenToAskAgain(t *testing.T) {
	assert.Equal(t, 0, retryMinutes(0))
	assert.Equal(t, 1, retryMinutes(time.Second))
	assert.Equal(t, 10, retryMinutes(9*time.Minute+time.Second))
	assert.EqualError(t, volunteerRefusal(VolunteerStatus{RetryMinutes: 7}), "Самопроверку можно повторить через 7 мин: сервер не включён")
	assert.EqualError(t, volunteerRefusal(VolunteerStatus{}), "Самопроверка не пройдена: сервер не включён")
}
