package nativecap

import (
	"bufio"
	"encoding/hex"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"math/bits"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// nvencTable reads testdata/nvenc_12_1.txt, what nvEncodeAPI.h 12.1 says (see internal/nativecap/nvgen).
func nvencTable(t *testing.T) map[string]string {
	f, err := os.Open(filepath.Join("testdata", "nvenc_12_1.txt"))
	if err != nil {
		t.Fatalf("no table of the header's values (run nvgen): %v", err)
	}
	defer f.Close()
	table := map[string]string{}
	for s := bufio.NewScanner(f); s.Scan(); {
		if name, v, ok := strings.Cut(s.Text(), " "); ok && !strings.HasPrefix(name, "#") {
			table[name] = v
		}
	}
	return table
}

// nvencConstants evaluates the vendor constants and GUIDs of the package's NVENC files from their source, so
// the check runs on any system.
func nvencConstants(t *testing.T) (map[string]uint64, map[string]string) {
	files, err := filepath.Glob("nvenc*.go")
	if err != nil {
		t.Fatal(err)
	}
	exprs := map[string]ast.Expr{}
	guids := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range parsed.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || (g.Tok != token.CONST && g.Tok != token.VAR) {
				continue
			}
			for _, s := range g.Specs {
				v := s.(*ast.ValueSpec)
				for i, n := range v.Names {
					if i >= len(v.Values) {
						continue
					}
					if strings.HasPrefix(n.Name, "nvGuid") {
						var b []byte
						for _, el := range v.Values[i].(*ast.CompositeLit).Elts {
							x, err := strconv.ParseUint(el.(*ast.BasicLit).Value, 0, 8)
							if err != nil {
								t.Fatal(err)
							}
							b = append(b, byte(x))
						}
						guids[n.Name] = hex.EncodeToString(b)
					} else if g.Tok == token.CONST {
						exprs[n.Name] = v.Values[i]
					}
				}
			}
		}
	}
	var eval func(e ast.Expr) constant.Value
	eval = func(e ast.Expr) constant.Value {
		switch x := e.(type) {
		case *ast.BasicLit:
			return constant.MakeFromLiteral(x.Value, x.Kind, 0)
		case *ast.Ident:
			return eval(exprs[x.Name])
		case *ast.ParenExpr:
			return eval(x.X)
		case *ast.BinaryExpr:
			if x.Op == token.SHL || x.Op == token.SHR {
				n, _ := constant.Uint64Val(eval(x.Y))
				return constant.Shift(eval(x.X), x.Op, uint(n))
			}
			return constant.BinaryOp(eval(x.X), x.Op, eval(x.Y))
		}
		t.Fatalf("cannot evaluate %T", e)
		return nil
	}
	values := map[string]uint64{}
	for n, e := range exprs {
		if !vendorConstant(n) {
			continue
		}
		v, ok := constant.Uint64Val(constant.ToInt(eval(e)))
		if !ok {
			t.Fatalf("%s is not an integer", n)
		}
		values[n] = v
	}
	return values, guids
}

// vendorConstant says whether a constant stands for something in the header.
func vendorConstant(n string) bool {
	for _, p := range []string{"size_", "off_", "ver_", "bits_", "picflag_"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	switch n {
	case "nvAPIVersion", "nvInfiniteGOP", "nvRateCBR", "nvTuningLowLat", "nvBufferNV12", "nvPicStructFrame", "nvPicTypeIDR", "nvPicFlagEOS", "nvVUIBT709", "nvCapRefPicInvalidation":
		return true
	}
	return false
}

// Every number this package writes into the vendor's structures is what nvEncodeAPI.h 12.1 says.
func TestNvencConstantsFollowTheHeader(t *testing.T) {
	table := nvencTable(t)
	values, guids := nvencConstants(t)
	if len(values) < 100 || len(guids) < 9 {
		t.Fatalf("read only %d constants and %d GUIDs", len(values), len(guids))
	}
	want := func(name string) uint64 {
		v, ok := table[name]
		if !ok {
			t.Errorf("%s: not in the header's table", name)
			return 0
		}
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			t.Errorf("%s: the header says %q", name, v)
		}
		return n
	}
	for name, v := range values {
		w := want(name)
		switch {
		case strings.HasSuffix(name, "Shift"):
			w = uint64(bits.TrailingZeros64(w))
		case strings.HasPrefix(name, "bits_") && !strings.HasSuffix(name, "Mask"):
			if bits.OnesCount64(w) > 1 {
				t.Errorf("%s: the header's field has more than one bit (%#x)", name, w)
			}
		}
		if v != w {
			t.Errorf("%s = %d (%#x), the header says %d (%#x)", name, v, v, w, w)
		}
	}
	for name, g := range guids {
		if g != table[name] {
			t.Errorf("%s = %s, the header says %s", name, g, table[name])
		}
	}
	// the flag words the code reads and writes are where the header has them
	for name := range values {
		if !strings.HasPrefix(name, "bits_") || strings.HasSuffix(name, "Shift") || strings.HasSuffix(name, "Mask") {
			continue
		}
		word := want(name + ".word")
		var at uint64
		switch {
		case strings.HasPrefix(name, "bits_RC_"):
			at = values["off_NV_ENC_RC_PARAMS_vbvInitialDelay"] + 4
		case strings.HasPrefix(name, "bits_LOCK_"):
			at = 4
		}
		if word != at {
			t.Errorf("%s is in the word at %d, the code uses the word at %d", name, word, at)
		}
	}
}
