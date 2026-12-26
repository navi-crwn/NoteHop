package db

import (
	"strconv"
	"testing"
	"time"
)

// A note burned on its last view leaves its attachments for BurnGrace, so the reader's browser can still fetch
// them; a plain delete drops them at once.
func TestBurnKeepsAttachmentsForAShortWhile(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, err := d.CreateUser("pembaca", "h")
	if err != nil {
		t.Fatal(err)
	}
	burned := newOwnedNote(t, d, u.ID, "burnme")
	addFile(t, d, "f-burned", "note:"+strconv.FormatInt(burned.ID, 10))
	deleted := newOwnedNote(t, d, u.ID, "delme")
	addFile(t, d, "f-deleted", "note:"+strconv.FormatInt(deleted.ID, 10))

	if err := d.BurnNote(burned.ID); err != nil {
		t.Fatal(err)
	}
	f, err := d.GetFile("f-burned")
	if err != nil {
		t.Fatalf("the burned note's attachment is gone right away: %v", err)
	}
	if left := f.Expires - time.Now().Unix(); left > BurnGrace || left < BurnGrace-5 {
		t.Fatalf("attachment kept for %ds, want about %ds", left, BurnGrace)
	}
	if err := d.DeleteNote(deleted.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetFile("f-deleted"); err == nil {
		t.Fatal("a deleted note kept its attachment")
	}
}
