package app

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/echofog/echofog-core/internal/v2/store"
)

// Storage (STORE-1): how much the app keeps on this device, a ceiling for the media cache with eviction of the file
// touched longest ago, a button that clears the cache, and the size under which pictures and video are fetched
// without asking.
//
// The media cache is what this node received as files and keeps in its download folder. Cleared or evicted, a file
// is removed from the disk and its record stays with Cleared set: the chat still shows that it was there. A
// file the user pinned, an offer nobody accepted, a download in progress and the history are never touched, and
// nothing outside the download folder is ever removed.

// Kinds of StorageDir.
const (
	StorageHistory = "history" // the conversation log
	StorageDB      = "db"      // the node's own database
	StorageLogs    = "logs"
)

// StorageDir is a folder the Storage screen sizes.
type StorageDir struct{ Kind, Path string }

// StorageChat is what one chat takes on this device.
type StorageChat struct {
	Ref   ChatRef
	Bytes int64
	Files int
}

// StorageUsage is what the app keeps on this device. Voice is the long voice clips, which travel as files; a short
// clip is part of the message and counts in History.
type StorageUsage struct {
	History, Media, Voice, Logs, DB, Total int64
	MediaFiles                             int
	Chats                                  []StorageChat // the ten chats with the most media, biggest first
	DownloadDir                            string
	MediaLimit                             int64
	AutoDownloadMax                        int64
	VoiceAutoDownload                      bool
}

// CacheCleared is the result of ClearMediaCache.
type CacheCleared struct {
	Files int
	Bytes int64
}

// DefaultMediaLimit is the media cache ceiling when the user set none: 2 GiB.
const DefaultMediaLimit int64 = 2 << 30

const (
	limitKey = "st/limit"
	autoKey  = "st/auto"
	voiceKey = "st/voiceauto" // 0: voice messages are not fetched by themselves; absent: they are
	topChats = 10
)

// ErrBadSetting reports a setting out of range.
var ErrBadSetting = errors.New("app: bad setting")

type storageState struct {
	mu     sync.Mutex
	loaded bool
	limit  int64
	auto   int64
	voice  bool
}

// loadStorage reads the two settings once; the caller holds st.mu.
func (a *App) loadStorage() {
	s := &a.st
	if s.loaded {
		return
	}
	s.loaded = true
	s.limit = DefaultMediaLimit
	s.voice = true
	if v, err := a.cfg.Store.Get([]byte(voiceKey)); err == nil && len(v) == 8 {
		s.voice = binary.BigEndian.Uint64(v) != 0
	}
	if v, err := a.cfg.Store.Get([]byte(limitKey)); err == nil && len(v) == 8 {
		if n := int64(binary.BigEndian.Uint64(v)); n >= 0 {
			s.limit = n
		}
	}
	if v, err := a.cfg.Store.Get([]byte(autoKey)); err == nil && len(v) == 8 {
		if n := int64(binary.BigEndian.Uint64(v)); n >= 0 {
			s.auto = n
		}
	}
}

func (a *App) putInt(key string, n int64) error {
	var v [8]byte
	binary.BigEndian.PutUint64(v[:], uint64(n))
	return a.cfg.Store.Put([]byte(key), v[:])
}

// MediaLimit is the ceiling of the media cache in bytes.
func (a *App) MediaLimit() int64 {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	a.loadStorage()
	return a.st.limit
}

// SetMediaLimit sets the ceiling of the media cache and evicts at once what is over it. Zero keeps nothing that is
// not pinned.
func (a *App) SetMediaLimit(bytes int64) error {
	if bytes < 0 {
		return ErrBadSetting
	}
	a.st.mu.Lock()
	a.loadStorage()
	err := a.putInt(limitKey, bytes)
	if err == nil {
		a.st.limit = bytes
	}
	a.st.mu.Unlock()
	if err != nil {
		return err
	}
	a.enforceMediaLimit(nil)
	return nil
}

// VoiceAutoDownload reports whether the clips of voice messages are fetched without asking. It is on unless turned
// off, and does not depend on AutoDownload.
func (a *App) VoiceAutoDownload() bool {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	a.loadStorage()
	return a.st.voice
}

// SetVoiceAutoDownload turns that on or off.
func (a *App) SetVoiceAutoDownload(on bool) error {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	a.loadStorage()
	var n int64
	if on {
		n = 1
	}
	if err := a.putInt(voiceKey, n); err != nil {
		return err
	}
	a.st.voice = on
	return nil
}

// AutoDownload is the size in bytes up to which a picture or a video from a contact is fetched without asking; zero:
// never.
func (a *App) AutoDownload() int64 {
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	a.loadStorage()
	return a.st.auto
}

// SetAutoDownload sets that size; zero turns the automatic download off.
func (a *App) SetAutoDownload(maxBytes int64) error {
	if maxBytes < 0 {
		return ErrBadSetting
	}
	a.st.mu.Lock()
	defer a.st.mu.Unlock()
	a.loadStorage()
	if err := a.putInt(autoKey, maxBytes); err != nil {
		return err
	}
	a.st.auto = maxBytes
	return nil
}

// cached is a received file this node holds on disk in its download folder and may remove.
func (a *App) cached(x *xfer) bool {
	r := &x.rec
	return r.Dir == DirIn && r.State == FileDone && !r.Voice && !r.Cleared && r.Path != ""
}

// inDownloads tells whether the path is a file directly in the download folder: only those are ours to remove.
func (a *App) inDownloads(p string) bool {
	if a.cfg.FileDir == "" || p == "" {
		return false
	}
	return filepath.Clean(filepath.Dir(p)) == filepath.Clean(a.cfg.FileDir)
}

func accessOf(x *xfer) int64 {
	if x.rec.Access > 0 {
		return x.rec.Access
	}
	return x.rec.Updated
}

// sizeOnDisk is the size of the received file; a file the user removed by hand counts as nothing.
func sizeOnDisk(p string) (int64, bool) {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return 0, false
	}
	return st.Size(), true
}

// dropCachedLocked removes the file of a cached transfer and marks the record; it returns the bytes freed and whether the
// record was marked. The caller holds fx.mu.
func (a *App) dropCachedLocked(x *xfer) (int64, bool) {
	if !a.inDownloads(x.rec.Path) {
		return 0, false
	}
	n, present := sizeOnDisk(x.rec.Path)
	if present {
		if err := os.Remove(x.rec.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, false
		}
	}
	x.rec.Path, x.rec.Cleared = "", true
	a.save(x)
	return n, true
}

// enforceMediaLimit evicts, oldest access first, until the cache fits the ceiling; pinned files stay even when they
// are over it, and so does keep, the file that has just arrived: a file bigger than the ceiling is not thrown away
// the moment it is received.
func (a *App) enforceMediaLimit(keep *xfer) {
	limit := a.MediaLimit()
	s := &a.fx
	s.mu.Lock()
	a.load()
	var total int64
	var cands []*xfer
	for _, x := range s.m {
		if !a.cached(x) {
			continue
		}
		n, _ := sizeOnDisk(x.rec.Path)
		total += n
		if !x.rec.Pin && x != keep {
			cands = append(cands, x)
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if ai, aj := accessOf(cands[i]), accessOf(cands[j]); ai != aj {
			return ai < aj
		}
		return cands[i].rec.ID < cands[j].rec.ID
	})
	var changed []Transfer
	for _, x := range cands {
		if total <= limit {
			break
		}
		if n, ok := a.dropCachedLocked(x); ok {
			total -= n
			changed = append(changed, snap(x))
		}
	}
	s.mu.Unlock()
	a.emit(changed...)
}

// ClearMediaCache removes every received file that is not pinned from this device. The history, the offers nobody
// accepted, the downloads in progress and the pinned files stay.
func (a *App) ClearMediaCache() (CacheCleared, error) {
	s := &a.fx
	s.mu.Lock()
	a.load()
	var out CacheCleared
	var changed []Transfer
	for _, x := range s.m {
		if !a.cached(x) || x.rec.Pin {
			continue
		}
		if n, ok := a.dropCachedLocked(x); ok {
			out.Files++
			out.Bytes += n
			changed = append(changed, snap(x))
		}
	}
	s.mu.Unlock()
	a.emit(changed...)
	return out, nil
}

// ForgetReceivedFile removes what this device received of a file whose message was deleted (SEC-REST-1): the file
// itself, pinned or not, or the parts of a download that is offered or under way. sender is the node (hex) that
// wrote the deleted message: only a file that node offered goes, so nobody removes another person's file by naming
// its ID in a message of their own. The record stays, marked cleared or cancelled, so the history knows the file is
// gone. An outgoing file, a voice message, another sender's file and an unknown ID are left alone: no error.
func (a *App) ForgetReceivedFile(id, sender string) error {
	s := &a.fx
	s.mu.Lock()
	x, err := a.get(id)
	if err != nil || x.rec.Dir != DirIn || x.rec.Voice || !strings.EqualFold(hex.EncodeToString(x.offer.Sender[:]), sender) {
		s.mu.Unlock()
		return nil
	}
	if !final(x.rec.State) {
		s.mu.Unlock()
		if err := a.CancelFile(id); err != nil && !errors.Is(err, ErrBadState) {
			return err
		}
		return nil
	}
	var changed []Transfer
	if a.cached(x) {
		if _, ok := a.dropCachedLocked(x); ok {
			changed = append(changed, snap(x))
		}
	}
	partial := x.rec.State != FileDone
	s.mu.Unlock()
	if partial {
		a.dropPartial(x.offer) // a failed or refused download may have left parts
	}
	a.emit(changed...)
	return nil
}

// PinFile keeps a received file: the cache never evicts or clears a pinned one.
func (a *App) PinFile(id string, pin bool) error {
	s := &a.fx
	s.mu.Lock()
	x, err := a.get(id)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if x.rec.Dir != DirIn {
		s.mu.Unlock()
		return ErrBadState
	}
	x.rec.Pin = pin
	a.save(x)
	t := snap(x)
	s.mu.Unlock()
	a.emit(t)
	return nil
}

// touchLocked renews the access time of a received file; the caller holds fx.mu.
func (a *App) touchLocked(x *xfer) {
	if x.rec.Dir == DirIn {
		x.rec.Access = a.now().UnixMilli()
		a.save(x)
	}
}

// StorageUsage adds up what the app keeps on this device.
func (a *App) StorageUsage() (StorageUsage, error) {
	u := StorageUsage{DownloadDir: a.cfg.FileDir, MediaLimit: a.MediaLimit(), AutoDownloadMax: a.AutoDownload(),
		VoiceAutoDownload: a.VoiceAutoDownload()}
	for _, d := range a.cfg.StorageDirs {
		n := dirSize(d.Path)
		switch d.Kind {
		case StorageHistory:
			u.History += n
		case StorageDB:
			u.DB += n
		case StorageLogs:
			u.Logs += n
		}
	}
	type key struct{ kind, id string }
	byChat := map[key]*StorageChat{}
	s := &a.fx
	s.mu.Lock()
	a.load()
	for _, x := range s.m {
		r := &x.rec
		if r.Dir == DirIn && r.State == FileDone && r.Voice {
			u.Voice += r.Size
			continue
		}
		if !a.cached(x) {
			continue
		}
		n, present := sizeOnDisk(r.Path)
		if !present {
			continue
		}
		u.Media += n
		u.MediaFiles++
		k := key{KindDM, r.Peer}
		if r.Group != "" {
			k = key{KindGroup, r.Group}
		}
		c := byChat[k]
		if c == nil {
			c = &StorageChat{Ref: ChatRef{Kind: k.kind, ID: k.id}}
			byChat[k] = c
		}
		c.Bytes += n
		c.Files++
	}
	s.mu.Unlock()
	for _, c := range byChat {
		u.Chats = append(u.Chats, *c)
	}
	sort.Slice(u.Chats, func(i, j int) bool {
		if u.Chats[i].Bytes != u.Chats[j].Bytes {
			return u.Chats[i].Bytes > u.Chats[j].Bytes
		}
		return u.Chats[i].Ref.ID < u.Chats[j].Ref.ID
	})
	if len(u.Chats) > topChats {
		u.Chats = u.Chats[:topChats]
	}
	if a.cfg.HistoryKV != nil {
		h := kvSize(a.cfg.HistoryKV)
		u.History += h
		u.DB = max(0, u.DB-h)
	}
	u.Total = u.History + u.Media + u.Voice + u.Logs + u.DB
	return u, nil
}

// kvSize adds up the keys and values of a namespace.
func kvSize(kv store.KV) int64 {
	var n int64
	var start []byte
	for {
		page, err := kv.ScanFrom(nil, start, store.MaxScanLimit)
		if err != nil || len(page) == 0 {
			return n
		}
		for _, e := range page {
			n += int64(len(e.Key) + len(e.Value))
			start = e.Key
		}
		if len(page) < store.MaxScanLimit {
			return n
		}
	}
}

// dirSize adds up the regular files under a folder; links are not followed, and what cannot be read counts as nothing.
func dirSize(root string) int64 {
	if root == "" {
		return 0
	}
	var n int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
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

var (
	pictureExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".heic": true, ".avif": true}
	videoExt   = map[string]bool{".mp4": true, ".mov": true, ".webm": true, ".mkv": true, ".avi": true, ".m4v": true}
)

// isPictureOrVideo says so by the type the sender named, or by the extension when it named none.
func isPictureOrVideo(name, mime string) bool {
	if m := strings.ToLower(mime); m != "" {
		return strings.HasPrefix(m, "image/") || strings.HasPrefix(m, "video/")
	}
	ext := strings.ToLower(filepath.Ext(name))
	return pictureExt[ext] || videoExt[ext]
}

// autoAccept fetches a freshly offered picture or video without asking, when the user allowed it up to a size and the
// sender is a contact.
func (a *App) autoAccept(x *xfer, from [32]byte) {
	limit := a.AutoDownload()
	if limit <= 0 || x.rec.Voice || x.rec.Dir != DirIn || x.rec.Size > limit || a.contactOK(from) != nil {
		return
	}
	a.fx.mu.Lock()
	ok := x.rec.State == FileOffered && isPictureOrVideo(x.rec.Name, x.rec.Mime)
	a.fx.mu.Unlock()
	if ok {
		_, _ = a.AcceptFile(x.rec.ID)
	}
}
