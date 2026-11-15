package node

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeExporter struct {
	path string
	err  error
	got  struct {
		stream string
		last   time.Duration
	}
}

func (f *fakeExporter) ExportClip(stream string, last time.Duration) (call.Clip, error) {
	f.got.stream, f.got.last = stream, last
	if f.err != nil {
		return call.Clip{}, f.err
	}
	return call.Clip{Path: f.path}, nil
}

func clipFile(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "clip-1.mp4")
	require.NoError(t, os.WriteFile(p, []byte("mp4"), 0o600))
	return p
}

// The clip goes the way every file goes: it is cut, then offered to the contact by the ordinary file
// transfer, which is told the path.
func TestSendStreamClipOffersTheClipAsAFile(t *testing.T) {
	exp := &fakeExporter{path: clipFile(t)}
	var sent string
	tr, err := sendStreamClip(exp, func(path string) (dto.FileTransferDTO, error) {
		sent = path
		return dto.FileTransferDTO{ID: "t1"}, nil
	}, "stream-1", 12)
	require.NoError(t, err)
	assert.Equal(t, "t1", tr.ID)
	assert.Equal(t, exp.path, sent)
	assert.Equal(t, "stream-1", exp.got.stream)
	assert.Equal(t, 12*time.Second, exp.got.last)
	assert.FileExists(t, exp.path, "the file stays: the transfer reads it")
}

// A ban is not a UI matter: the refusal comes from the export and nothing is sent.
func TestSendStreamClipSendsNothingWhenClipsAreForbidden(t *testing.T) {
	exp := &fakeExporter{err: call.ErrClipsForbidden}
	called := false
	_, err := sendStreamClip(exp, func(string) (dto.FileTransferDTO, error) { called = true; return dto.FileTransferDTO{}, nil }, "s", 10)
	assert.ErrorIs(t, err, call.ErrClipsForbidden)
	assert.False(t, called)
}

func TestSendStreamClipRemovesTheFileWhenTheTransferIsRefused(t *testing.T) {
	exp := &fakeExporter{path: clipFile(t)}
	boom := errors.New("contact is not reachable")
	_, err := sendStreamClip(exp, func(string) (dto.FileTransferDTO, error) { return dto.FileTransferDTO{}, boom }, "s", 10)
	assert.ErrorIs(t, err, boom)
	assert.NoFileExists(t, exp.path)
}
