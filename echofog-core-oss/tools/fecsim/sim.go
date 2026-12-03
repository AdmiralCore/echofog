// Command fecsim counts, on frame-size traces and models of packet loss, how many frames parity alone does not repair:
// the stream's XOR groups as they are sent today against Reed-Solomon parity per frame. A research tool; nothing of
// the product imports it.
package main

// Stubs: the behaviour follows in the next commit.

const packetBytes = 1150 // frame bytes one packet carries (an RTP packet of 1200 less its headers)

type frame struct {
	Bytes int
	Key   bool
}

type loss interface{ Lost() bool }

type result struct {
	Frames, Broken       int
	Data, Parity, Missed int
}

func gilbertAvg(avg, burst float64, seed int64) loss { return nil }

func iid(p float64, seed int64) loss { return nil }

func simXOR(frames []frame, fps int, ch loss) result { return result{} }

func simRS(frames []frame, ratio float64, ch loss) result { return result{} }

func gfMul(a, b byte) byte { return 0 }

func gfInv(a byte) byte { return 0 }

func main() {}
