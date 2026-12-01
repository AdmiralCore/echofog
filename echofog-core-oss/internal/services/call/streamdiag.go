package call

// What the regulator of a stream's rate does, for the stream's statistics and its log
// (STREAM-METRICS-1a).

// RegulatorDiag is the rate control of this node's streams as it is now.
type RegulatorDiag struct {
	TargetKbps  int    // what the encoders may send, all streams together
	PresetKbps  int    // what their presets ask for
	CarriedKbps int    // what a full path was found to carry lately; 0: none known
	Step        int    // the grade of the last rate tick: media.Congestion, 0 clean to 4 flood
	State       string // probe, hold, backoff or recover
	// CutReason says why the rate was cut since the statistics were last read, empty when it was
	// not: queue (this node's send queue), loss or delay (a viewer's report), carried (held below
	// what a full path carried).
	CutReason  string
	AppLimited bool // the encoder does not fill the rate
	EncOutKbps int  // what the encoders produced in the last rate tick
	Viewers    int  // viewers whose report on a stream of this node is fresh
}

// Why a key picture is asked of the node's own encoder.
const (
	keyframeForViewer = "viewer" // a viewer asked for it
)

// regulatorDiagLocked is the rate control now (nil: the node streams nothing). It takes the reason
// of the cuts told so far. m.mu must be held for writing.
func (m *CallManager) regulatorDiagLocked(room *ActiveRoomState) *RegulatorDiag { return nil }
