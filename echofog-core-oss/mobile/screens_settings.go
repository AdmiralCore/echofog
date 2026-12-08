package mobile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/echofog/echofog-core/pkg/logging"
)

// Settings, storage, the log and the connection report on a phone (PHONE-SETTINGS-1). The names are the desktop's; the log
// is the node's own ring (scrubbed of addresses and ids by pkg/logging), and a file the user keeps or shares is put
// together here, by a command only the host calls: the page names a kind and never sees a path.

var errPhoneSettings = errors.New("Эти настройки относятся к компьютеру и на телефоне не меняются")

// settingsDTO has the shape of the desktop's connection settings. A phone has no direct socket to tune.
type settingsDTO struct {
	DirectSocket   bool `json:"directSocket"`
	SocketBufferMB int  `json:"socketBufferMb"`
}

func (i *instance) settingsMethods() map[string]any {
	return map[string]any{
		"GetSettings":      func() settingsDTO { return settingsDTO{} },
		"SetSettings":      func(settingsDTO) error { return errPhoneSettings },
		"GetStorageUsage":  i.storageUsage,
		"ClearMediaCache":  i.clearMediaCache,
		"SetAutoDownload":  i.app.SetAutoDownload,
		"SetMediaLimit":    i.app.SetMediaLimit,
		"ConnectionReport": func() v2api.ConnectionReport { return v2api.NewConnectionReport(i.app, version) },
		"GetLogs": func(limit int) []logging.Entry {
			if out := logging.Recent(limit); out != nil {
				return out
			}
			return []logging.Entry{}
		},
		"GetLogsText": logging.Dump,
		"LogUI":       logUI,
	}
}

// logsDir and exportDir are beside the files of the app; the first keeps the log file, the second what the host keeps or shares.
func (i *instance) logsDir() string   { return filepath.Join(filepath.Dir(i.files), "logs") }
func (i *instance) exportDir() string { return filepath.Join(filepath.Dir(i.files), "export") }

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil && info.Mode().IsRegular() {
			n += info.Size()
		}
		return nil
	})
	return n
}

func chatIDOf(r app.ChatRef) string {
	if r.Kind == app.KindGroup {
		return "g:" + r.ID
	}
	return "d:" + r.ID
}

func (i *instance) storageUsage() (dto.StorageUsageDTO, error) {
	u, err := i.app.StorageUsage()
	if err != nil {
		return dto.StorageUsageDTO{}, err
	}
	out := dto.StorageUsageDTO{History: u.History, Media: u.Media, Voice: u.Voice, Logs: u.Logs, DB: u.DB, Total: u.Total,
		MediaFiles: u.MediaFiles, Chats: make([]dto.StorageChatDTO, 0, len(u.Chats)), DownloadDir: "", MediaLimit: u.MediaLimit,
		AutoDownloadMax: u.AutoDownloadMax, VoiceAutoDownload: u.VoiceAutoDownload}
	for _, c := range u.Chats {
		out.Chats = append(out.Chats, dto.StorageChatDTO{ChatID: chatIDOf(c.Ref), Bytes: c.Bytes, Files: c.Files})
	}
	// the log file and the files made for keeping are the app's too (the folder of received files is the host's: no path is told)
	extra := dirSize(i.logsDir()) + dirSize(i.exportDir())
	out.Logs += extra
	out.Total += extra
	return out, nil
}

func (i *instance) clearMediaCache() (dto.CacheClearedDTO, error) {
	c, err := i.app.ClearMediaCache()
	return dto.CacheClearedDTO{Files: c.Files, Bytes: c.Bytes}, err
}

// ---- the log ----------------------------------------------------------------------------------------------------

var logsOnce sync.Mutex

// startLogs keeps the node's log: the ring for the page and one small file (with the one before it) for after a restart.
func startLogs(dataDir string) {
	logsOnce.Lock()
	defer logsOnce.Unlock()
	dir := filepath.Join(dataDir, "logs")
	path := ""
	if err := os.MkdirAll(dir, 0o700); err == nil {
		path = filepath.Join(dir, "echofog.log")
	}
	logging.Setup(logging.Options{Level: slog.LevelInfo, FilePath: path, FileMax: 1 << 20})
}

const (
	uiLogMaxMsg   = 300
	uiLogMaxAttrs = 24
	uiLogMaxValue = 400
	uiLogEvery    = 10 * time.Second
	uiLogBurst    = 5
)

type uiLogKey struct{ component, msg string }

type uiLogCount struct {
	since   time.Time
	n       int
	skipped int
}

var uiLog struct {
	mu   sync.Mutex
	seen map[uiLogKey]*uiLogCount
}

// uiLogAllow lets a burst of the same message through, then one line every uiLogEvery with how many were held back.
func uiLogAllow(k uiLogKey, now time.Time) (bool, int) {
	uiLog.mu.Lock()
	defer uiLog.mu.Unlock()
	if uiLog.seen == nil || len(uiLog.seen) > 512 {
		uiLog.seen = map[uiLogKey]*uiLogCount{}
	}
	c := uiLog.seen[k]
	if c == nil || now.Sub(c.since) >= uiLogEvery {
		skipped := 0
		if c != nil {
			skipped = c.skipped
		}
		uiLog.seen[k] = &uiLogCount{since: now, n: 1}
		return true, skipped
	}
	if c.n < uiLogBurst {
		c.n++
		return true, 0
	}
	c.skipped++
	return false, 0
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// logUI puts one line of the page into the node's log, so one file tells the whole story.
func logUI(level, component, msg string, attrs map[string]any) {
	component = clip(strings.TrimSpace(component), 32)
	msg = clip(strings.TrimSpace(msg), uiLogMaxMsg)
	if msg == "" {
		return
	}
	ok, skipped := uiLogAllow(uiLogKey{component, msg}, time.Now())
	if !ok {
		return
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	keys = keys[:min(len(keys), uiLogMaxAttrs)]
	args := make([]any, 0, 2*len(keys)+6)
	args = append(args, "component", "ui-"+component)
	for _, k := range keys {
		args = append(args, clip(k, 40), clip(fmt.Sprint(attrs[k]), uiLogMaxValue))
	}
	if skipped > 0 {
		args = append(args, "more_since_last", skipped)
	}
	lv := slog.LevelWarn
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "info":
		lv = slog.LevelInfo
	case "error":
		lv = slog.LevelError
	}
	slog.Log(context.Background(), lv, msg, args...)
}

// ---- what the host keeps or shares ---------------------------------------------------------------------------------

var errExportKind = errors.New("Нечего сохранить")

const keepExports = 4

// exportPath puts the log or the report in a file of its own and tells the host where it is. The text is the core's, never the page's.
func exportPath(_ context.Context, i *instance, raw []byte) (any, error) {
	var a struct {
		Kind string `json:"kind"`
	}
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	var text string
	switch a.Kind {
	case "logs":
		text = logging.Dump()
	case "report":
		text = v2api.NewConnectionReport(i.app, version).Text
	default:
		return nil, errExportKind
	}
	dir := i.exportDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	name := fmt.Sprintf("echofog-%s-%s.txt", a.Kind, time.Now().Format("2006-01-02-150405"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return nil, err
	}
	pruneExports(dir)
	return map[string]any{"path": path, "name": name, "risky": false}, nil
}

// pruneExports keeps the newest few: a file made for sharing is not kept for good.
func pruneExports(dir string) {
	list, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range list {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "echofog-") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	for len(names) > keepExports {
		_ = os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}
