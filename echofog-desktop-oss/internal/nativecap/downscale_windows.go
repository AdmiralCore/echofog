//go:build windows

package nativecap

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modD3DCompiler = windows.NewLazySystemDLL("d3dcompiler_47.dll")
	procD3DCompile = modD3DCompiler.NewProc("D3DCompile")
)

const (
	dxgiFormatRGB10A2 = 24

	d3d11BindConstantBuffer = 0x4

	devCreateBuffer             = 3
	devCreateShaderResourceView = 7
	devCreateRenderTargetView   = 9
	devCreateVertexShader       = 12
	devCreatePixelShader        = 15
	devCreateSamplerState       = 23

	ctxPSSetShaderResources   = 8
	ctxPSSetShader            = 9
	ctxPSSetSamplers          = 10
	ctxVSSetShader            = 11
	ctxDraw                   = 13
	ctxPSSetConstantBuffers   = 16
	ctxIASetPrimitiveTopology = 24
	ctxOMSetRenderTargets     = 33
	ctxRSSetViewports         = 44
	ctxUpdateSubresource      = 48
	ctxClearRenderTargetView  = 50
	ctxClearState             = 110

	mtEnter = 3
	mtLeave = 4

	blobPointer = 3
	blobSize    = 4
)

// scaleShader filters one axis: the pixel shader weighs the source pixels around the target pixel's centre,
// the filter stretched over the downscale (so nothing aliases). Bicubic is the Mitchell-Netravali kernel with
// B=0, C=0.6 (ffmpeg's bicubic); area weighs each source pixel by its overlap with the target pixel's footprint.
const scaleShader = `
Texture2D<float4> src : register(t0);
SamplerState linearClamp : register(s0);
cbuffer P : register(b0) {
	float2 origin;  // the viewport's top left, in target pixels
	float  scale;   // source pixels per target pixel along the filtered axis
	float  last;    // the last source index along it
	uint   axis;    // 0: x, 1: y
	uint   kind;    // 1: bicubic, 2: area
	float2 inv;    // 1 / the source texture's size along the filtered axis, and across it
};

float4 vs(uint id : SV_VertexID) : SV_Position {
	float2 uv = float2((id << 1) & 2, id & 2);
	return float4(uv * float2(2, -2) + float2(-1, 1), 0, 1);
}

float cubic(float x) {
	const float C = 0.6;
	x = abs(x);
	if (x < 1) return (2 - C) * x * x * x + (-3 + C) * x * x + 1;
	if (x < 2) return -C * x * x * x + 5 * C * x * x - 8 * C * x + 4 * C;
	return 0;
}

float weight(float x, float stretch) {
	if (kind == 2) return max(min(x + 0.5, stretch * 0.5) - max(x - 0.5, -stretch * 0.5), 0);
	return cubic(x / stretch);
}

float4 ps(float4 pos : SV_Position) : SV_Target {
	float2 at = pos.xy - origin;       // the target pixel's centre
	float along = axis == 0 ? at.x : at.y;
	int other = int(axis == 0 ? at.y : at.x);
	float across = (other + 0.5) * inv.y;
	float center = along * scale;
	float stretch = max(scale, 1.0);
	float radius = kind == 2 ? stretch * 0.5 + 0.5 : 2.0 * stretch;
	int first = int(floor(center - radius - 0.5));
	int end = int(ceil(center + radius));
	int top = int(last);
	float3 sum = 0;
	float total = 0;
	// two neighbours of the same sign are one bilinear fetch between them
	[loop] for (int j = first; j <= end; j += 2) {
		float w1 = weight(j + 0.5 - center, stretch);
		float w2 = weight(j + 1.5 - center, stretch);
		float both = w1 + w2;
		total += both;
		if (w1 * w2 > 0 && j >= 0 && j < top) {
			float u = (j + 0.5 + w2 / both) * inv.x;
			sum += both * src.SampleLevel(linearClamp, axis == 0 ? float2(u, across) : float2(across, u), 0).rgb;
		} else {
			int c1 = clamp(j, 0, top), c2 = clamp(j + 1, 0, top);
			if (w1 != 0) sum += w1 * src.Load(int3(axis == 0 ? c1 : other, axis == 0 ? other : c1, 0)).rgb;
			if (w2 != 0) sum += w2 * src.Load(int3(axis == 0 ? c2 : other, axis == 0 ? other : c2, 0)).rgb;
		}
	}
	float3 v = sum / total;
	// between the passes the values keep the filter's overshoot: [-0.5, 1.5] stored in [0, 1]
	if (axis == 0) return float4(v * 0.5 + 0.25, 1);
	return float4(saturate(v * 2 - 0.5), 1);
}
`

// scaleParams is the shader's constant buffer.
type scaleParams struct {
	originX, originY    float32
	scale, last         float32
	axis, kind          uint32
	invAlong, invAcross float32
}

// viewport is D3D11_VIEWPORT.
type viewport struct{ x, y, w, h, minDepth, maxDepth float32 }

// scaler resizes BGRA pictures on the GPU into a BGRA texture of its size, the picture fit inside and the rest
// black: two passes, across then down, through a 10-bit texture.
type scaler struct {
	d          *device
	kind       scaleKind
	outW, outH uint32

	vs, ps, params unsafe.Pointer
	linear         unsafe.Pointer // ID3D11SamplerState: bilinear, clamped
	out, outRTV    unsafe.Pointer

	mid, midRTV, midSRV unsafe.Pointer
	midW, midH          uint32

	inputs map[unsafe.Pointer]unsafe.Pointer // source texture -> its shader view
}

func newScaler(d *device, kind scaleKind, outW, outH uint32) (_ *scaler, err error) {
	if kind != scaleBicubic && kind != scaleArea {
		return nil, fmt.Errorf("scaler: unknown filter %v", kind)
	}
	s := &scaler{d: d, kind: kind, outW: outW, outH: outH, inputs: make(map[unsafe.Pointer]unsafe.Pointer)}
	defer func() {
		if err != nil {
			s.close()
		}
	}()
	vsCode, psCode, err := shaderCode()
	if err != nil {
		return nil, err
	}
	if err := comCall(d.dev, devCreateVertexShader, uintptr(unsafe.Pointer(&vsCode[0])), uintptr(len(vsCode)), 0, uintptr(unsafe.Pointer(&s.vs))).err("CreateVertexShader"); err != nil {
		return nil, err
	}
	if err := comCall(d.dev, devCreatePixelShader, uintptr(unsafe.Pointer(&psCode[0])), uintptr(len(psCode)), 0, uintptr(unsafe.Pointer(&s.ps))).err("CreatePixelShader"); err != nil {
		return nil, err
	}
	bd := struct {
		ByteWidth, Usage, BindFlags, CPUAccessFlags, MiscFlags, Stride uint32
	}{ByteWidth: uint32(unsafe.Sizeof(scaleParams{})), BindFlags: d3d11BindConstantBuffer}
	if err := comCall(d.dev, devCreateBuffer, uintptr(unsafe.Pointer(&bd)), 0, uintptr(unsafe.Pointer(&s.params))).err("CreateBuffer"); err != nil {
		return nil, err
	}
	sd := struct {
		Filter, AddressU, AddressV, AddressW uint32
		MipLODBias                           float32
		MaxAnisotropy, ComparisonFunc        uint32
		BorderColor                          [4]float32
		MinLOD, MaxLOD                       float32
	}{Filter: 0x15 /* MIN_MAG_MIP_LINEAR */, AddressU: 3, AddressV: 3, AddressW: 3, MaxAnisotropy: 1, ComparisonFunc: 1}
	if err := comCall(d.dev, devCreateSamplerState, uintptr(unsafe.Pointer(&sd)), uintptr(unsafe.Pointer(&s.linear))).err("CreateSamplerState"); err != nil {
		return nil, err
	}
	if s.out, err = d.texture(texture2DDesc{Width: outW, Height: outH, Format: dxgiFormatB8G8R8A8, BindFlags: d3d11BindRenderTarget | d3d11BindShaderResource}); err != nil {
		return nil, err
	}
	if s.outRTV, err = d.targetView(s.out); err != nil {
		return nil, err
	}
	return s, nil
}

// compiledShaders is the byte code of the two entry points.
type compiledShaders struct{ vs, ps []byte }

// shaders compiles them once for the process: a converter is made again on every change of level or of the
// window's size, on the capture thread, and compiling takes tens of milliseconds.
var shaders = sync.OnceValues(func() (compiledShaders, error) {
	vs, err := compileShader("vs", "vs_5_0")
	if err != nil {
		return compiledShaders{}, err
	}
	ps, err := compileShader("ps", "ps_5_0")
	return compiledShaders{vs, ps}, err
})

// shaderCode is the compiled byte code.
func shaderCode() (vs, ps []byte, err error) {
	c, err := shaders()
	return c.vs, c.ps, err
}

// shaderCompiles counts the runs of the system's compiler (it takes tens of milliseconds).
var shaderCompiles atomic.Int32

// compileShader compiles one entry point of scaleShader with the system's D3DCompiler.
func compileShader(entry, target string) ([]byte, error) {
	shaderCompiles.Add(1)
	if err := procD3DCompile.Find(); err != nil {
		return nil, fmt.Errorf("d3dcompiler_47.dll: %w", err)
	}
	code := []byte(scaleShader)
	e, t := append([]byte(entry), 0), append([]byte(target), 0)
	var blob, msgs unsafe.Pointer
	hr := procCall(procD3DCompile, uintptr(unsafe.Pointer(&code[0])), uintptr(len(code)), 0, 0, 0,
		uintptr(unsafe.Pointer(&e[0])), uintptr(unsafe.Pointer(&t[0])), 1<<15 /* OPTIMIZATION_LEVEL3 */, 0,
		uintptr(unsafe.Pointer(&blob)), uintptr(unsafe.Pointer(&msgs)))
	defer release(msgs)
	defer release(blob)
	if err := hr.err("D3DCompile " + entry); err != nil {
		if msgs != nil {
			return nil, fmt.Errorf("%w: %s", err, blobBytes(msgs))
		}
		return nil, err
	}
	return blobBytes(blob), nil
}

// blobBytes copies an ID3DBlob.
func blobBytes(blob unsafe.Pointer) []byte {
	p := blobCall(blob, blobPointer)
	n := blobCall(blob, blobSize)
	return append([]byte(nil), unsafe.Slice((*byte)(*(*unsafe.Pointer)(unsafe.Pointer(&p))), n)...)
}

// blobCall calls a method of an ID3DBlob that returns a value of pointer size (an HRESULT would cut it).
func blobCall(blob unsafe.Pointer, idx int) uintptr {
	vtbl := *(*unsafe.Pointer)(blob)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, uintptr(blob))
	return r
}

// targetView makes a render target view of a texture.
func (d *device) targetView(tex unsafe.Pointer) (unsafe.Pointer, error) {
	var v unsafe.Pointer
	err := comCall(d.dev, devCreateRenderTargetView, uintptr(tex), 0, uintptr(unsafe.Pointer(&v))).err("CreateRenderTargetView")
	return v, err
}

// shaderView makes a shader resource view of a texture.
func (d *device) shaderView(tex unsafe.Pointer) (unsafe.Pointer, error) {
	var v unsafe.Pointer
	err := comCall(d.dev, devCreateShaderResourceView, uintptr(tex), 0, uintptr(unsafe.Pointer(&v))).err("CreateShaderResourceView")
	return v, err
}

// input returns the shader view of a source texture, made once per texture.
func (s *scaler) input(tex unsafe.Pointer) (unsafe.Pointer, error) {
	if v, ok := s.inputs[tex]; ok {
		return v, nil
	}
	v, err := s.d.shaderView(tex)
	if err != nil {
		return nil, err
	}
	s.inputs[tex] = v
	return v, nil
}

// middle makes the texture between the two passes, w x h.
func (s *scaler) middle(w, h uint32) (err error) {
	if s.mid != nil && s.midW == w && s.midH == h {
		return nil
	}
	s.freeMiddle()
	if s.mid, err = s.d.texture(texture2DDesc{Width: w, Height: h, Format: dxgiFormatRGB10A2, BindFlags: d3d11BindRenderTarget | d3d11BindShaderResource}); err != nil {
		return err
	}
	if s.midRTV, err = s.d.targetView(s.mid); err != nil {
		return err
	}
	if s.midSRV, err = s.d.shaderView(s.mid); err != nil {
		return err
	}
	s.midW, s.midH = w, h
	return nil
}

// scale resizes the w x h top left part of src (a BGRA texture with the shader bind) and returns the scaler's
// own outW x outH BGRA texture with the picture fit inside it.
func (s *scaler) scale(src unsafe.Pointer, w, h uint32) (unsafe.Pointer, error) {
	if w == 0 || h == 0 {
		return nil, errors.New("empty frame")
	}
	desc := textureDesc(src)
	w, h = min(w, desc.Width), min(h, desc.Height)
	r := fitRect(w, h, s.outW, s.outH)
	dw, dh := uint32(r.Right-r.Left), uint32(r.Bottom-r.Top)
	if dw == 0 || dh == 0 {
		return nil, errors.New("scaler: the picture does not fit")
	}
	in, err := s.input(src)
	if err != nil {
		return nil, err
	}
	if err := s.middle(dw, h); err != nil {
		return nil, err
	}
	// the device is shared with the capture and the encoder: our passes' state must not mix with another thread's
	comCall(s.d.mt, mtEnter)
	defer comCall(s.d.mt, mtLeave)
	black := [4]float32{0, 0, 0, 1}
	comCall(s.d.ctx, ctxClearRenderTargetView, uintptr(s.outRTV), uintptr(unsafe.Pointer(&black)))
	comCall(s.d.ctx, ctxIASetPrimitiveTopology, 4 /* TRIANGLELIST */)
	comCall(s.d.ctx, ctxVSSetShader, uintptr(s.vs), 0, 0)
	comCall(s.d.ctx, ctxPSSetShader, uintptr(s.ps), 0, 0)
	comCall(s.d.ctx, ctxPSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&s.params)))
	comCall(s.d.ctx, ctxPSSetSamplers, 0, 1, uintptr(unsafe.Pointer(&s.linear)))
	s.pass(in, s.midRTV, viewport{0, 0, float32(dw), float32(h), 0, 1},
		scaleParams{scale: float32(w) / float32(dw), last: float32(w - 1), axis: 0, kind: uint32(s.kind),
			invAlong: 1 / float32(desc.Width), invAcross: 1 / float32(desc.Height)})
	s.pass(s.midSRV, s.outRTV, viewport{float32(r.Left), float32(r.Top), float32(dw), float32(dh), 0, 1},
		scaleParams{originX: float32(r.Left), originY: float32(r.Top), scale: float32(h) / float32(dh), last: float32(h - 1), axis: 1, kind: uint32(s.kind),
			invAlong: 1 / float32(h), invAcross: 1 / float32(dw)})
	comCall(s.d.ctx, ctxClearState)
	return s.out, nil
}

// pass draws one filtered axis: source view in, target view out, into the viewport.
func (s *scaler) pass(in, out unsafe.Pointer, vp viewport, p scaleParams) {
	comCall(s.d.ctx, ctxUpdateSubresource, uintptr(s.params), 0, 0, uintptr(unsafe.Pointer(&p)), 0, 0)
	// the target of one pass is the source of the next: unbind before binding
	var none unsafe.Pointer
	comCall(s.d.ctx, ctxPSSetShaderResources, 0, 1, uintptr(unsafe.Pointer(&none)))
	comCall(s.d.ctx, ctxOMSetRenderTargets, 1, uintptr(unsafe.Pointer(&out)), 0)
	comCall(s.d.ctx, ctxRSSetViewports, 1, uintptr(unsafe.Pointer(&vp)))
	comCall(s.d.ctx, ctxPSSetShaderResources, 0, 1, uintptr(unsafe.Pointer(&in)))
	comCall(s.d.ctx, ctxDraw, 3, 0)
	comCall(s.d.ctx, ctxOMSetRenderTargets, 0, 0, 0)
}

// freeMiddle releases the texture between the passes and its views.
func (s *scaler) freeMiddle() {
	for _, p := range []*unsafe.Pointer{&s.midSRV, &s.midRTV, &s.mid} {
		release(*p)
		*p = nil
	}
}

// close releases everything the scaler made.
func (s *scaler) close() {
	if s == nil {
		return
	}
	for _, v := range s.inputs {
		release(v)
	}
	s.inputs = nil
	s.freeMiddle()
	for _, p := range []*unsafe.Pointer{&s.outRTV, &s.out, &s.linear, &s.params, &s.ps, &s.vs} {
		release(*p)
		*p = nil
	}
}
