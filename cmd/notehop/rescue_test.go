package main

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// The daily backups are gzip files: rescue-inbox reads them as they are.
func TestRescueFromCompressedBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notehop.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	n := &db.Note{Encrypted: true, Content: "c", AdminHash: "a", WriteHash: "w"}
	if err := d.CreateNote(n, &db.Link{Token: "n1", Mode: "read"}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetInbox(db.Inbox{Token: "in", NoteID: n.ID, Pub: "pub", Priv: "sealed"}, false); err != nil {
		t.Fatal(err)
	}
	copyDB := filepath.Join(dir, "copy.db")
	if err := d.Backup(copyDB); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(copyDB)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(copyDB + ".gz")
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	z.Write(raw)
	z.Close()
	f.Close()

	// What the older version did when the inbox was switched off.
	d.Exec(`DELETE FROM inboxes`)
	d.Exec(`DELETE FROM inbox_keys`)
	junk := filepath.Join(dir, "junk.db")
	os.WriteFile(junk, []byte("this is not a database, but it is long enough to be looked at"), 0o600)
	var out bytes.Buffer
	run := func(dry bool, paths ...string) (string, bool) {
		out.Reset()
		ok := rescueAll(&out, d, paths, dry)
		return out.String(), ok
	}
	if s, ok := run(true, copyDB+".gz"); !ok || !strings.Contains(s, "keys that can be brought back: 1") || !strings.Contains(s, "nothing was changed") {
		t.Fatalf("dry run: %v %s", ok, s)
	}
	if keys, _ := d.InboxKeys(n.ID); len(keys) != 0 {
		t.Fatal("the dry run changed something")
	}
	// A file that cannot be read does not stop the ones after it, and is reported.
	if s, ok := run(false, junk, filepath.Join(dir, "missing.db"), copyDB+".gz"); ok || strings.Count(s, "skipped") != 2 || !strings.Contains(s, "keys brought back: 1") {
		t.Fatalf("with bad files: %v %s", ok, s)
	}
	if keys, _ := d.InboxKeys(n.ID); len(keys) != 1 || keys[0] != "sealed" {
		t.Fatalf("keys: %v", keys)
	}
	if s, ok := run(false, copyDB+".gz"); !ok || !strings.Contains(s, "keys brought back: 0") {
		t.Fatalf("second run: %v %s", ok, s)
	}
}
