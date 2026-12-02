package convlog

import (
	"encoding/hex"
	"testing"
)

// SEC-REST-1: when a message with a file is deleted (by its author, here or on another device), the log still says
// which file it carried, so the app can remove the copy it received. A message that stands names nothing.
func TestDeletedFileNamesTheFileOfADeletedMessage(t *testing.T) {
	tm := newTeam(t, testRules{})
	a := goodAtt()
	raw, id, err := tm.lx.AppendAttachment(tm.c, "", a, "схема", EventID{}, EventID{})
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, tm.lf, tm.c, raw)
	if _, ok := tm.lf.DeletedFile(tm.c, id.String()); ok {
		t.Fatal("a message that stands names a deleted file")
	}
	del, _, err := tm.lx.AppendDelete(tm.c, id)
	if err != nil {
		t.Fatal(err)
	}
	ingest(t, tm.lf, tm.c, del) // the receiver hears the author's delete
	for name, l := range map[string]*Log{"author": tm.lx, "receiver": tm.lf} {
		fid, ok := l.DeletedFile(tm.c, id.String())
		if !ok || fid != hex.EncodeToString(a.Fid) {
			t.Fatalf("%s: DeletedFile = %q, %v", name, fid, ok)
		}
	}
	if _, ok := tm.lf.DeletedFile(tm.c, "not-an-id"); ok {
		t.Fatal("an unknown id names a file")
	}
}
