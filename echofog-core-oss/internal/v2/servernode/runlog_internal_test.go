package servernode

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// runEnv answers the variables `v2 run` reads: the level and a data directory.
func runEnv(level string) func(string) string {
	return func(k string) string {
		switch k {
		case "ECHOFOG_LOG_LEVEL":
			return level
		case "ECHOFOG_DATA_DIR":
			return "/data"
		}
		return ""
	}
}

// The level of `v2 run` comes from --log-level or ECHOFOG_LOG_LEVEL, defaults to info, and an
// unknown name is a usage error before any profile is opened.
func TestRunLogLevelFlagAndEnvironment(t *testing.T) {
	cases := []struct {
		name string
		env  string
		args []string
		want slog.Level
		bad  bool
	}{
		{"default is info", "", nil, slog.LevelInfo, false},
		{"environment debug", "debug", nil, slog.LevelDebug, false},
		{"environment warn", "warn", nil, slog.LevelWarn, false},
		{"environment error", "error", nil, slog.LevelError, false},
		{"flag wins over the environment", "error", []string{"--log-level", "debug"}, slog.LevelDebug, false},
		{"equals form", "", []string{"--log-level=error"}, slog.LevelError, false},
		{"name in capitals", "DEBUG", nil, slog.LevelDebug, false},
		{"unknown name", "", []string{"--log-level", "trace"}, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseRun(tc.args, runEnv(tc.env))
			if tc.bad {
				if err == nil {
					t.Fatalf("--log-level %v was accepted", tc.args)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseRun: %v", err)
			}
			if got.Level != tc.want {
				t.Fatalf("level %v, want %v", got.Level, tc.want)
			}
			if got.Data != "/data" {
				t.Fatalf("data %q, want /data", got.Data)
			}
		})
	}
}

// The refusal journal is written at Debug: with `--log-level debug` the line appears, at the default
// info it does not. This is the flag that makes point 8 of FIRST-RUN-1 observable on a plain node.
func TestRunLoggerShowsRefusalsOnlyAtDebug(t *testing.T) {
	const refusal = "node: incoming session refused"

	output := func(level string) string {
		t.Helper()
		opts, err := parseRun(nil, runEnv(level))
		if err != nil {
			t.Fatalf("parseRun(%q): %v", level, err)
		}
		var buf bytes.Buffer
		runLogger(&buf, opts.Level).Debug(refusal, "class", "policy")
		return buf.String()
	}

	if got := output("debug"); !strings.Contains(got, refusal) {
		t.Errorf("debug does not show the refusal line: %q", got)
	}
	if got := output("info"); got != "" {
		t.Errorf("info shows the refusal line: %q", got)
	}
}
