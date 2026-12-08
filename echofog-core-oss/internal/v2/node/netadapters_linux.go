//go:build linux

package node

import (
	"net"
	"os"
	"path/filepath"
	"strings"
)

// arphrdPPP is the type sysfs gives a PPP link (ARPHRD_PPP).
const arphrdPPP = "512"

// adapterKindOf reads sysfs: an interface of a device has a device link there. The name only finds
// the directory of the interface. (A phone does not get here: its callback is asked.)
func adapterKindOf(ifi net.Interface) adapterKind {
	dir := filepath.Join("/sys/class/net", filepath.Base(ifi.Name))
	if _, err := os.Stat(dir); err != nil {
		return adapterUnknown
	}
	if _, err := os.Stat(filepath.Join(dir, "device")); err == nil {
		return adapterHardware
	} else if !os.IsNotExist(err) {
		return adapterUnknown
	}
	if kind, err := os.ReadFile(filepath.Join(dir, "type")); err == nil && strings.TrimSpace(string(kind)) == arphrdPPP {
		return adapterPPP
	}
	return adapterVirtual
}
