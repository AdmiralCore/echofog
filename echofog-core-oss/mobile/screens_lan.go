package mobile

import "github.com/echofog/echofog-core/pkg/api/v2api"

// The screen of nearby contacts (lan.go), by the desktop's names.
func (i *instance) nearbyMethods() map[string]any {
	return map[string]any{
		"GetLANDiscovery": func() (v2api.LANStatus, error) { return i.nearby.side.Status(), nil },
		"SetLANDiscovery": func(mode string) error { return i.nearby.side.SetMode(mode) },
		"SetLANNetwork":   func(own bool) error { return i.nearby.side.SetNetwork(own) },
	}
}
