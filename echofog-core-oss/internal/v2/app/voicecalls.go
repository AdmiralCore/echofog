package app

// NewCallVoiceRooms is who is in the voice rooms as the calls of the rooms tell it.
func NewCallVoiceRooms(app func() *App) VoiceRooms { return callRooms{app} }

type callRooms struct{ app func() *App }

func (r callRooms) Roster(group, channel string) []VoiceMember { return nil }
