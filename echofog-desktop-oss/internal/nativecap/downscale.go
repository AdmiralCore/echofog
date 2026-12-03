package nativecap

// scaleKind is what resizes a captured picture before the video engine converts it to NV12 (E30-SCALE-1).
type scaleKind int

const (
	scaleDriver  scaleKind = iota // the video processor scales, with whatever filter the driver picks
	scaleBicubic                  // our shader, bicubic stretched over the downscale
	scaleArea                     // our shader, the area of the source a target pixel covers
)

func (k scaleKind) String() string {
	switch k {
	case scaleBicubic:
		return "bicubic"
	case scaleArea:
		return "area"
	}
	return "driver"
}

// scalerWanted reads ECHOFOG_SCALER: "bicubic" or "area" turn our shader on, anything else leaves the driver's.
func scalerWanted(get func(string) string) scaleKind {
	switch get("ECHOFOG_SCALER") {
	case "bicubic":
		return scaleBicubic
	case "area":
		return scaleArea
	}
	return scaleDriver
}
