package db

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openBefore makes a database as it was before inbox_keys (version 1.7.0), runs fill on it, and opens it with this version.
func openBefore(t *testing.T, fill func(old *sql.DB)) *DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.db")
	all := migrations
	for i, m := range all {
		if strings.Contains(m, "CREATE TABLE inbox_keys") {
			migrations = all[:i]
		}
	}
	d, err := Open(path)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	fill(d.DB)
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func exec(t *testing.T, d *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := d.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func byLink(t *testing.T, d *DB, token string) *Note {
	t.Helper()
	n, _, err := d.NoteByLink(token)
	if err != nil {
		t.Fatalf("%s: %v", token, err)
	}
	return n
}

// Data of the version before: the inbox key, the owner and the limits reach the copies that were made without them.
func TestUpgradeGivesCopiesWhatBelongsToThem(t *testing.T) {
	soon := time.Now().Add(time.Hour).Unix()
	d := openBefore(t, func(o *sql.DB) {
		exec(t, o, `INSERT INTO users (id, username, auth_hash, created) VALUES (1, 'u', 'h', 1)`)
		note := func(id int, owner any, parent any, frozen int, admin, token string) {
			exec(t, o, `INSERT INTO notes (id, owner_id, owner_blob, encrypted, content, admin_hash, write_hash, parent_id, frozen, created, updated) VALUES (?, ?, 'blob', 1, 'c', ?, 'w', ?, ?, 1, 1)`, id, owner, admin, parent, frozen)
			exec(t, o, `INSERT INTO links (token, note_id, mode, created) VALUES (?, ?, 'read', 1)`, token, id)
		}
		note(1, 1, nil, 0, "a1", "note1")
		note(2, nil, 1, 1, "a1", "signed0010") // 10 characters: made by a signature
		note(3, nil, 1, 1, "a1", "ownercopy012")
		note(4, nil, nil, 0, "a2", "guest")
		exec(t, o, `UPDATE notes SET expires = ?, max_views = 5, views = 2, config = '{"open_at":99,"ip_allow":["10.0.0.0/8"],"reset":"daily"}' WHERE id = 1`, soon)
		exec(t, o, `INSERT INTO signatures (note_id, version, name, snapshot, created) VALUES (1, 1, 'n', 'signed0010', 1)`)
		exec(t, o, `INSERT INTO inboxes (token, note_id, pub, priv, created) VALUES ('in', 1, 'pub', 'priv', 7)`)
	})
	signed, own, guest := byLink(t, d, "signed0010"), byLink(t, d, "ownercopy012"), byLink(t, d, "guest")
	if signed.Expires != soon || signed.MaxViews != 5 || signed.Views != 2 || !strings.Contains(signed.Config, `"open_at":99`) || strings.Contains(signed.Config, "reset") {
		t.Errorf("signed copy did not take over the limits: %+v", signed)
	}
	if own.Expires != 0 || own.MaxViews != 0 || own.Config != "{}" {
		t.Errorf("a copy the owner made on purpose changed: %+v", own)
	}
	if signed.OwnerID.Int64 != 1 || own.OwnerID.Int64 != 1 || guest.OwnerID.Valid {
		t.Errorf("owners: signed %v, own %v, guest %v", signed.OwnerID, own.OwnerID, guest.OwnerID)
	}
	for _, id := range []int64{1, 2, 3} {
		if k, err := d.InboxKeys(id); err != nil || len(k) != 1 || k[0] != "priv" {
			t.Errorf("inbox keys of note %d: %v %v", id, k, err)
		}
	}
	// The owner's old copy stays as it was, also when the note's rules change later.
	if err := d.SetConfig(1, `{"open_at":500}`); err != nil {
		t.Fatal(err)
	}
	if own, signed := byLink(t, d, "ownercopy012"), byLink(t, d, "signed0010"); own.Config != "{}" || signed.Config != `{"open_at":500}` {
		t.Errorf("after a change: own %s, signed %s", own.Config, signed.Config)
	}
}

func TestInboxKeysAreKept(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, _ := d.CreateUser("u", "h")
	n := newOwnedNote(t, d, u.ID, "inbox-note")
	on := func(token, pub string, fresh bool) Inbox {
		t.Helper()
		if err := d.SetInbox(Inbox{Token: token, NoteID: n.ID, Pub: pub, Priv: "priv-" + pub}, fresh); err != nil {
			t.Fatal(err)
		}
		in, err := d.InboxOf(n.ID)
		if err != nil {
			t.Fatal(err)
		}
		return *in
	}
	on("t1", "p1", false)
	if in := on("t2", "p2", false); in.Token != "t1" || in.Pub != "p1" {
		t.Fatalf("switching on twice moved the inbox: %+v", in)
	}
	if err := d.DeleteInbox(n.ID); err != nil {
		t.Fatal(err)
	}
	if k, _ := d.InboxKeys(n.ID); len(k) != 1 {
		t.Fatalf("keys while off: %v", k)
	}
	if in := on("t3", "p3", false); in.Token != "t3" || in.Pub != "p1" || in.Priv != "priv-p1" {
		t.Fatalf("on again must use the pair the note had: %+v", in)
	}
	// Only a browser that cannot open the kept pair asks for a new one; the old one still stays.
	if in := on("t4", "p4", true); in.Pub != "p4" || in.Token != "t3" {
		t.Fatalf("fresh pair: %+v", in)
	}
	if k, _ := d.InboxKeys(n.ID); len(k) != 2 {
		t.Fatalf("keys: %v", k)
	}
	if err := d.DeleteNote(n.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	d.QueryRow(`SELECT COUNT(*) FROM inbox_keys`).Scan(&left)
	if left != 0 {
		t.Fatal("the keys outlived their note")
	}
}

func TestRescueInboxKeys(t *testing.T) {
	dir := t.TempDir()
	cur, err := Open(filepath.Join(dir, "cur.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer cur.Close()
	u, _ := cur.CreateUser("u", "h")
	a, b := newOwnedNote(t, cur, u.ID, "note-a"), newOwnedNote(t, cur, u.ID, "note-b")
	backup := openBefore(t, func(o *sql.DB) {
		exec(t, o, `INSERT INTO notes (id, encrypted, content, admin_hash, write_hash, created, updated) VALUES (?, 0, 'c', 'a', 'w', ?, 1), (?, 0, 'c', 'a', 'w', ?, 1)`, a.ID, a.Created, b.ID, b.Created-99)
		exec(t, o, `INSERT INTO inboxes (token, note_id, pub, priv, created) VALUES ('x', ?, 'old', '{"jwk":1}', 1), ('y', ?, 'other', '{"jwk":2}', 1)`, a.ID, b.ID)
	})
	var path string
	backup.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path)
	backup.Close()
	for i, want := range []int{1, 0} { // the second run finds nothing missing
		if n, err := cur.RescueInboxKeys(path); err != nil || n != want {
			t.Fatalf("run %d: %d %v", i, n, err)
		}
	}
	if k, _ := cur.InboxKeys(a.ID); len(k) != 1 || k[0] != `{"jwk":1}` {
		t.Fatalf("rescued: %v", k)
	}
	if k, _ := cur.InboxKeys(b.ID); len(k) != 0 {
		t.Fatalf("another note with the same number got a key: %v", k)
	}
}

func TestNotesByOwnerPages(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, _ := d.CreateUser("u", "h")
	for i := range NotesPage + 3 {
		newOwnedNote(t, d, u.ID, "n-"+itoa(int64(i)))
	}
	seen, before := map[string]bool{}, int64(0)
	for range 3 {
		list, next, err := d.NotesByOwner(u.ID, before)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range list {
			seen[n.Token] = true
		}
		if before = next; next == 0 {
			break
		}
	}
	if len(seen) != NotesPage+3 {
		t.Fatalf("listed %d of %d notes", len(seen), NotesPage+3)
	}
}

func TestLimitIsSharedWithCopies(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u, _ := d.CreateUser("u", "h")
	n := newOwnedNote(t, d, u.ID, "limited")
	exec(t, d.DB, `UPDATE notes SET max_views = 2 WHERE id = ?`, n.ID)
	if _, err := d.Freeze(byLink(t, d, "limited"), "copy"); err != nil {
		t.Fatal(err)
	}
	if v, err := d.TakeView(byLink(t, d, "limited")); err != nil || v != 1 {
		t.Fatalf("first: %d %v", v, err)
	}
	c := byLink(t, d, "copy")
	if v, err := d.TakeView(c); err != nil || v != 2 {
		t.Fatalf("the copy must count on: %d %v", v, err)
	}
	if _, err := d.TakeView(byLink(t, d, "limited")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a third view: %v", err)
	}
	if err := d.BurnNote(c.ID); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{"copy", "limited"} {
		if _, _, err := d.NoteByLink(tok); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s is still there after the last view: %v", tok, err)
		}
	}
}
