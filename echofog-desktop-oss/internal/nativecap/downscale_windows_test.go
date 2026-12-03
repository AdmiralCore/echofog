//go:build windows

package nativecap

import (
	"math"
	"testing"
	"unsafe"
)

// cubicWeight is the Mitchell-Netravali kernel with B=0, C=0.6, the bicubic ffmpeg scales with.
func cubicWeight(x float64) float64 {
	const c = 0.6
	x = math.Abs(x)
	switch {
	case x < 1:
		return (2-c)*x*x*x + (-3+c)*x*x + 1
	case x < 2:
		return -c*x*x*x + 5*c*x*x - 8*c*x + 4*c
	}
	return 0
}

// areaWeight is the overlap of the source pixel at distance x with a target pixel's footprint, scale source
// pixels wide.
func areaWeight(x, scale float64) float64 {
	lo, hi := math.Max(x-0.5, -scale/2), math.Min(x+0.5, scale/2)
	return math.Max(hi-lo, 0)
}

// resample is the CPU reference of the shader along one axis: the line to m pixels.
func resample(line []float64, m int, kind scaleKind) []float64 {
	n := len(line)
	scale := float64(n) / float64(m)
	stretch := math.Max(scale, 1)
	out := make([]float64, m)
	for i := range out {
		center := (float64(i) + 0.5) * scale
		radius := 2 * stretch
		if kind == scaleArea {
			radius = stretch/2 + 0.5
		}
		var sum, total float64
		for j := int(math.Floor(center - radius - 0.5)); j <= int(math.Ceil(center+radius)); j++ {
			x := float64(j) + 0.5 - center
			var w float64
			if kind == scaleArea {
				w = areaWeight(x, stretch)
			} else {
				w = cubicWeight(x / stretch)
			}
			sum += w * line[min(max(j, 0), n-1)]
			total += w
		}
		out[i] = sum / total
	}
	return out
}

// scaleReference scales a BGRA picture on the CPU the way the shader should: fit inside outW x outH, the rest black.
func scaleReference(pix []byte, w, h, outW, outH int, kind scaleKind) []byte {
	r := fitRect(uint32(w), uint32(h), uint32(outW), uint32(outH))
	dw, dh := int(r.Right-r.Left), int(r.Bottom-r.Top)
	out := make([]byte, outW*outH*4)
	for i := 3; i < len(out); i += 4 {
		out[i] = 255
	}
	for c := 0; c < 3; c++ {
		mid := make([][]float64, h)
		for y := range mid {
			line := make([]float64, w)
			for x := range line {
				line[x] = float64(pix[(y*w+x)*4+c])
			}
			mid[y] = resample(line, dw, kind)
		}
		for x := 0; x < dw; x++ {
			col := make([]float64, h)
			for y := range col {
				col[y] = mid[y][x]
			}
			for y, v := range resample(col, dh, kind) {
				out[((y+int(r.Top))*outW+x+int(r.Left))*4+c] = byte(math.Round(math.Min(math.Max(v, 0), 255)))
			}
		}
	}
	return out
}

// testPattern has fine detail: one-pixel lines, a checkerboard and gradients.
func testPattern(w, h int) []byte {
	pix := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := pix[(y*w+x)*4:]
			switch {
			case x < w/3:
				v := byte(255 * (x % 2))
				p[0], p[1], p[2] = v, v, v
			case x < 2*w/3:
				v := byte(255 * ((x/2 + y/2) % 2))
				p[0], p[1], p[2] = v, 255-v, v/2
			default:
				p[0], p[1], p[2] = byte(x), byte(y), byte(x+y)
			}
			p[3] = 255
		}
	}
	return pix
}

// uploadBGRA makes a BGRA texture with the given pixels that a shader and the video processor can read.
func uploadBGRA(t testing.TB, d *device, pix []byte, w, h int) unsafe.Pointer {
	tex, err := d.texture(texture2DDesc{Width: uint32(w), Height: uint32(h), Format: dxgiFormatB8G8R8A8, BindFlags: d3d11BindShaderResource | d3d11BindRenderTarget})
	if err != nil {
		t.Fatal(err)
	}
	comCall(d.ctx, 48 /* UpdateSubresource */, uintptr(tex), 0, 0, uintptr(unsafe.Pointer(&pix[0])), uintptr(w*4), 0)
	return tex
}

func testDevice(t testing.TB) *device {
	undo, err := mtaThread()
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(undo)
	d, err := newDevice()
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(d.close)
	return d
}

func TestScalerMatchesTheReference(t *testing.T) {
	d := testDevice(t)
	for _, c := range []struct{ w, h, outW, outH int }{
		{320, 180, 240, 136}, // 4:3, like 1440p to 1080p
		{384, 216, 192, 108}, // 2:1, like 2160p to 1080p
		{320, 200, 160, 160}, // letterboxed
		{160, 90, 160, 90},   // the same size is a copy
	} {
		for _, kind := range []scaleKind{scaleBicubic, scaleArea} {
			pix := testPattern(c.w, c.h)
			src := uploadBGRA(t, d, pix, c.w, c.h)
			s, err := newScaler(d, kind, uint32(c.outW), uint32(c.outH))
			if err != nil {
				t.Fatalf("%v: %v", kind, err)
			}
			out, err := s.scale(src, uint32(c.w), uint32(c.h))
			if err != nil {
				t.Fatalf("%v: %v", kind, err)
			}
			got, gw, gh, err := d.readPixels(out)
			if err != nil {
				t.Fatal(err)
			}
			if gw != c.outW || gh != c.outH {
				t.Fatalf("output %dx%d, want %dx%d", gw, gh, c.outW, c.outH)
			}
			want := scaleReference(pix, c.w, c.h, c.outW, c.outH, kind)
			worst, at := 0, 0
			for i := range got {
				if i%4 == 3 {
					continue
				}
				diff := int(got[i]) - int(want[i])
				if diff = max(diff, -diff); diff > worst {
					worst, at = diff, i
				}
			}
			if worst > 2 {
				t.Errorf("%v %dx%d to %dx%d: off by %d at pixel %d,%d", kind, c.w, c.h, c.outW, c.outH, worst, at/4%c.outW, at/4/c.outW)
			}
			s.close()
			release(src)
		}
	}
}

// With the scaler on, the converter hands the video processor a picture of the frame's size.
func TestConverterScalesWithOurShader(t *testing.T) {
	d := testDevice(t)
	t.Setenv("ECHOFOG_SCALER", "bicubic")
	conv, err := newConverter(d, 320, 180, 160, 90, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conv.close()
	if conv.pre == nil || conv.inW != 160 || conv.inH != 90 {
		t.Fatalf("scaler %v, processor input %dx%d: want our scaler and a processor that does not scale", conv.pre, conv.inW, conv.inH)
	}
	for _, c := range []struct {
		name    string
		in, out uint32
		rgb     bool
	}{{"thumbnails keep the driver", 320, 160, true}, {"no change of size needs no scaler", 160, 160, false}} {
		k, err := newConverter(d, c.in, 90, c.out, 90, c.rgb)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if k.pre != nil {
			t.Errorf("%s", c.name)
		}
		k.close()
	}
}
