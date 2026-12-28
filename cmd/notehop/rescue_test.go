package main

import (
	"compress/gzip"
	"os"
	"path/filepath"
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
	if k, err := rescueFrom(d, copyDB+".gz"); err != nil || k != 1 {
		t.Fatalf("rescued %d %v", k, err)
	}
	if keys, _ := d.InboxKeys(n.ID); len(keys) != 1 || keys[0] != "sealed" {
		t.Fatalf("keys: %v", keys)
	}
	if _, err := rescueFrom(d, filepath.Join(dir, "missing.db")); err == nil {
		t.Fatal("a file that is not there was accepted")
	}
}
