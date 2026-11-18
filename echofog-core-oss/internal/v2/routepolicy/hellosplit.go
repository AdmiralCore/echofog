package routepolicy

// HelloSplitMode says when a TCP carrier sends its ClientHello as two segments (SURV-7).
type HelloSplitMode uint8

const (
	// HelloSplitOff never splits the hello. It is the default: a browser sends the hello whole.
	HelloSplitOff HelloSplitMode = iota
	// HelloSplitAuto splits it on a network marked frozen (T6.4d).
	HelloSplitAuto
	// HelloSplitOn always splits it.
	HelloSplitOn
)

// SplitHello reports whether a hello goes out split.
func SplitHello(mode HelloSplitMode, frozen bool) bool {
	switch mode {
	case HelloSplitOn:
		return true
	case HelloSplitAuto:
		return frozen
	}
	return false
}
