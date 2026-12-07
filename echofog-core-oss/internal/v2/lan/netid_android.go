//go:build android

package lan

// An application on Android cannot read the route table or the neighbours: the network and its identifier come
// from the system through NetTransport.List (auto-lan.md §8.2).
func defaultNetwork() (link int, id string, ok bool) { return 0, "", false }
