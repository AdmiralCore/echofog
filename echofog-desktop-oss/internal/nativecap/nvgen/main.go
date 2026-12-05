// Command nvgen reads the names of the NVENC constants this package writes into the vendor's structures and
// asks a C compiler what nvEncodeAPI.h says they are (offsetof, sizeof, the bit of each flag, the enum and
// macro values, the GUIDs). The header is not part of this repository.
//
//	go run ./internal/nativecap/nvgen -header D:\echofog-deps\nvcodec\12.1\nvEncodeAPI.h -out internal/nativecap/testdata/nvenc_12_1.txt
//
// The header is only compiled as declarations (-cc names the compiler: gcc, or cl from a Developer Command Prompt,
// the ABI the driver was built with); nothing of it is executed but our own program that prints the numbers.
package main

import (
	"crypto/sha256"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// The header this table is taken from: nv-codec-headers, the tag for SDK 12.1.
const (
	headerTag    = "n12.1.14.0"
	headerURL    = "https://github.com/FFmpeg/nv-codec-headers/blob/" + headerTag + "/include/ffnvcodec/nvEncodeAPI.h"
	headerSHA256 = "dbdaa8bcbc2b9325bd24bc68b36170a8432411518040e8d4c8421608cf217425"
)

// structs are the header's structures our names refer to; the longest that matches a name wins.
var structs = []string{
	"NV_ENCODE_API_FUNCTION_LIST", "NV_ENC_OPEN_ENCODE_SESSION_EX_PARAMS", "NV_ENC_INITIALIZE_PARAMS", "NV_ENC_CONFIG",
	"NV_ENC_CONFIG_H264", "NV_ENC_CONFIG_H264_VUI_PARAMETERS", "NV_ENC_RC_PARAMS", "NV_ENC_PRESET_CONFIG",
	"NV_ENC_CREATE_BITSTREAM_BUFFER", "NV_ENC_REGISTER_RESOURCE", "NV_ENC_MAP_INPUT_RESOURCE", "NV_ENC_PIC_PARAMS",
	"NV_ENC_LOCK_BITSTREAM", "NV_ENC_RECONFIGURE_PARAMS", "NV_ENC_EVENT_PARAMS", "NV_ENC_CAPS_PARAM",
}

// aliases are the short forms of structure names our constants use.
var aliases = map[string]string{"RC": "NV_ENC_RC_PARAMS", "H264": "NV_ENC_CONFIG_H264", "LOCK": "NV_ENC_LOCK_BITSTREAM", "EVENT": "NV_ENC_EVENT_PARAMS"}

var versions = map[string]string{
	"FUNCLIST": "NV_ENCODE_API_FUNCTION_LIST_VER", "OPEN": "NV_ENC_OPEN_ENCODE_SESSION_EX_PARAMS_VER",
	"INIT": "NV_ENC_INITIALIZE_PARAMS_VER", "CONFIG": "NV_ENC_CONFIG_VER", "PRESET": "NV_ENC_PRESET_CONFIG_VER",
	"RC": "NV_ENC_RC_PARAMS_VER", "CREATEBS": "NV_ENC_CREATE_BITSTREAM_BUFFER_VER", "REGISTER": "NV_ENC_REGISTER_RESOURCE_VER",
	"MAP": "NV_ENC_MAP_INPUT_RESOURCE_VER", "PIC": "NV_ENC_PIC_PARAMS_VER", "LOCK": "NV_ENC_LOCK_BITSTREAM_VER",
	"RECONF": "NV_ENC_RECONFIGURE_PARAMS_VER", "EVENT": "NV_ENC_EVENT_PARAMS_VER", "CAPS": "NV_ENC_CAPS_PARAM_VER",
}

var values = map[string]string{
	"nvAPIVersion": "NVENCAPI_VERSION", "nvInfiniteGOP": "NVENC_INFINITE_GOPLENGTH", "nvRateCBR": "NV_ENC_PARAMS_RC_CBR",
	"nvTuningLowLat": "NV_ENC_TUNING_INFO_LOW_LATENCY", "nvBufferNV12": "NV_ENC_BUFFER_FORMAT_NV12",
	"nvPicStructFrame": "NV_ENC_PIC_STRUCT_FRAME", "nvPicTypeIDR": "NV_ENC_PIC_TYPE_IDR", "nvPicFlagEOS": "NV_ENC_PIC_FLAG_EOS",
	"nvVUIBT709": "NV_ENC_VUI_COLOR_PRIMARIES_BT709", "picflag_FORCEIDR": "NV_ENC_PIC_FLAG_FORCEIDR",
	"picflag_OUTPUT_SPSPPS":   "NV_ENC_PIC_FLAG_OUTPUT_SPSPPS",
	"nvCapRefPicInvalidation": "NV_ENC_CAPS_SUPPORT_REF_PIC_INVALIDATION",
}

var guids = map[string]string{
	"nvGuidH264": "NV_ENC_CODEC_H264_GUID", "nvGuidP1": "NV_ENC_PRESET_P1_GUID", "nvGuidP2": "NV_ENC_PRESET_P2_GUID",
	"nvGuidP3": "NV_ENC_PRESET_P3_GUID", "nvGuidP4": "NV_ENC_PRESET_P4_GUID", "nvGuidP5": "NV_ENC_PRESET_P5_GUID",
	"nvGuidP6": "NV_ENC_PRESET_P6_GUID", "nvGuidP7": "NV_ENC_PRESET_P7_GUID",
	"nvGuidProfileHigh": "NV_ENC_H264_PROFILE_HIGH_GUID", "nvGuidProfileAuto": "NV_ENC_CODEC_PROFILE_AUTOSELECT_GUID",
}

// ignored are constants of ours that are not the vendor's.
var ignored = map[string]bool{"nvOutputBuffers": true, "nvBitstreamBuffer": true}

func main() {
	header := flag.String("header", "", "path of nvEncodeAPI.h")
	out := flag.String("out", "", "table to write (empty: standard output)")
	dir := flag.String("src", "internal/nativecap", "the package's directory")
	cc := flag.String("cc", "gcc", "C compiler")
	flag.Parse()
	if err := run(*header, *dir, *cc, *out); err != nil {
		fmt.Fprintln(os.Stderr, "nvgen:", err)
		os.Exit(1)
	}
}

func run(header, dir, cc, out string) error {
	data, err := os.ReadFile(header)
	if err != nil {
		return err
	}
	if sum := fmt.Sprintf("%x", sha256.Sum256(data)); sum != headerSHA256 {
		return fmt.Errorf("%s has sha256 %s, want %s of tag %s", header, sum, headerSHA256, headerTag)
	}
	names, err := constantNames(dir)
	if err != nil {
		return err
	}
	prog, err := program(names)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "nvgen")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	src, bin := filepath.Join(tmp, "offsets.c"), filepath.Join(tmp, "offsets.exe")
	if err := os.WriteFile(src, []byte(prog), 0o600); err != nil {
		return err
	}
	abs, err := filepath.Abs(filepath.Dir(header))
	if err != nil {
		return err
	}
	args := []string{"-I", abs, "-o", bin, src}
	if runtime.GOOS != "windows" {
		args = append([]string{"-mms-bitfields"}, args...) // the bit fields as the Windows driver lays them out
	}
	if base := strings.ToLower(filepath.Base(cc)); base == "cl" || base == "cl.exe" {
		args = []string{"/nologo", "/W0", "/I", abs, "/Fe:" + bin, "/Fo:" + filepath.Join(tmp, "offsets.obj"), src}
	}
	if msg, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %v\n%s", cc, err, msg)
	}
	table, err := exec.Command(bin).Output()
	if err != nil {
		return err
	}
	text := fmt.Sprintf("# NVENC constants of nvEncodeAPI.h, nv-codec-headers %s (%s)\n# sha256 %s\n# generated by internal/nativecap/nvgen; do not edit\n%s",
		headerTag, headerURL, headerSHA256, strings.ReplaceAll(string(table), "\r\n", "\n"))
	if out == "" {
		_, err = os.Stdout.WriteString(text)
		return err
	}
	return os.WriteFile(out, []byte(text), 0o644)
}

// constantNames lists the vendor constants and GUIDs declared in the package's NVENC files.
func constantNames(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "nvenc*.go"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			return nil, err
		}
		for _, d := range parsed.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || (g.Tok != token.CONST && g.Tok != token.VAR) {
				continue
			}
			for _, s := range g.Specs {
				for _, n := range s.(*ast.ValueSpec).Names {
					if vendorName(n.Name) {
						names = append(names, n.Name)
					}
				}
			}
		}
	}
	sort.Strings(names)
	return names, nil
}

// vendorName says whether a constant stands for something in the header.
func vendorName(n string) bool {
	for _, p := range []string{"size_", "off_", "ver_", "bits_", "picflag_", "nvGuid"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	return values[n] != "" && !ignored[n]
}

// member splits "NV_ENC_CONFIG_H264_idrPeriod" or "RC_minQP" into the structure and the field.
func member(rest string) (string, string, error) {
	best := ""
	for _, s := range structs {
		if strings.HasPrefix(rest, s+"_") && len(s) > len(best) {
			best = s
		}
	}
	if best != "" {
		return best, rest[len(best)+1:], nil
	}
	short, field, ok := strings.Cut(rest, "_")
	if ok && aliases[short] != "" {
		return aliases[short], field, nil
	}
	return "", "", fmt.Errorf("no structure for %q", rest)
}

// program is the C source that prints "name value" for every name.
func program(names []string) (string, error) {
	var b strings.Builder
	b.WriteString(`#include <stdio.h>
#include <stddef.h>
#include <string.h>
#ifdef _WIN32
#include <windows.h>
#endif
#include "nvEncodeAPI.h"

/* the 32-bit word and its offset that a bit field's largest value sets in a zeroed structure */
static void bits(const char *name, const void *p, size_t n) {
	const unsigned char *b = p;
	for (size_t i = 0; i + 4 <= n; i += 4) {
		unsigned w;
		memcpy(&w, b + i, 4);
		if (w) { printf("%s %u\n%s.word %u\n", name, w, name, (unsigned)i); return; }
	}
	printf("%s missing\n", name);
}
static void guid(const char *name, GUID g) {
	const unsigned char *b = (const unsigned char *)&g;
	printf("%s ", name);
	for (int i = 0; i < 16; i++) printf("%02x", b[i]);
	printf("\n");
}
int main(void) {
`)
	for _, n := range names {
		switch {
		case strings.HasPrefix(n, "nvGuid"):
			if guids[n] == "" {
				return "", fmt.Errorf("no header GUID for %s", n)
			}
			fmt.Fprintf(&b, "\tguid(%q, %s);\n", n, guids[n])
		case values[n] != "":
			fmt.Fprintf(&b, "\tprintf(\"%s %%u\\n\", (unsigned)(%s));\n", n, values[n])
		case strings.HasPrefix(n, "ver_"):
			v := versions[n[4:]]
			if v == "" {
				return "", fmt.Errorf("no header version for %s", n)
			}
			fmt.Fprintf(&b, "\tprintf(\"%s %%u\\n\", (unsigned)(%s));\n", n, v)
		case strings.HasPrefix(n, "size_"):
			t := n[5:]
			if t == "RC" {
				t = "NV_ENC_RC_PARAMS"
			}
			fmt.Fprintf(&b, "\tprintf(\"%s %%u\\n\", (unsigned)sizeof(%s));\n", n, t)
		case strings.HasPrefix(n, "off_"):
			s, f, err := member(n[4:])
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&b, "\tprintf(\"%s %%u\\n\", (unsigned)offsetof(%s, %s));\n", n, s, f)
		case strings.HasPrefix(n, "bits_"):
			// bits_RC_aqStrengthShift and bits_RC_aqStrengthMask are both of the field aqStrength
			rest := strings.TrimSuffix(strings.TrimSuffix(n[5:], "Shift"), "Mask")
			s, f, err := member(rest)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&b, "\t{ %s s; memset(&s, 0, sizeof s); s.%s = ~0u; bits(%q, &s, sizeof s); }\n", s, f, n)
		default:
			return "", fmt.Errorf("unknown constant %s", n)
		}
	}
	b.WriteString("\treturn 0;\n}\n")
	return b.String(), nil
}
