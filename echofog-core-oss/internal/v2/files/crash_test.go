package files

import (
	"bytes"
	"os"
	"testing"
)

// The process is killed in the middle of a download: no Close, and what was put after the last Flush is not in the
// resume bitmap. The restart asks for those chunks again and ends with the right file.
func TestResumeAfterAKillWithoutClose(t *testing.T) {
	dir := t.TempDir()
	data := content(6*ChunkSize-9, 5)
	o := offerOf(t, "k.bin", data, fid(21))
	s, err := openStore(t, dir, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		_ = s.Put(i, chunkOf(data, i))
	}
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	for i := 2; i < 4; i++ {
		_ = s.Put(i, chunkOf(data, i))
	}
	// no Flush, no Close: a killed process only loses its open handles
	_ = s.part.Close()
	_ = s.leaves.Close()

	s2, err := openStore(t, dir, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s2.Count() != 2 || !s2.Have(0) || !s2.Have(1) || s2.Have(2) {
		t.Fatalf("%d chunks after the kill, want the 2 that were flushed", s2.Count())
	}
	for i := 2; i < 6; i++ {
		if err := s2.Put(i, chunkOf(data, i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s2.Commit(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(s2.Path()); !bytes.Equal(got, data) {
		t.Fatal("content differs")
	}
}
