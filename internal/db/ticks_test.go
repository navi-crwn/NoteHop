package db

import (
	"path/filepath"
	"testing"
)

// A save clears only ticks its text has taken in. With a tick it does not know, it is refused and nothing is lost.
func TestSaveKeepsNewTicks(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	res, err := d.Exec(`INSERT INTO notes (encrypted, password, salt, content, version, created, updated, admin_hash, write_hash) VALUES (0, 0, '', 'a', 1, 1, 1, '', '')`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	ticks := func() (s string) {
		d.QueryRow(`SELECT checks FROM notes WHERE id = ?`, id).Scan(&s)
		return s
	}
	d.SetCheck(id, 0, true)
	d.SetCheck(id, 2, true)
	for _, folded := range []map[string]bool{{}, {"0": true}, {"0": true, "2": false}} {
		if _, err := d.UpdateContent(id, 1, "b", nil, folded); err != ErrConflict || ticks() != `{"0":true,"2":true}` {
			t.Errorf("a save that knows %v: %v, ticks %s", folded, err, ticks())
		}
	}
	if v, err := d.UpdateContent(id, 1, "b", nil, map[string]bool{"0": true, "2": true}); err != nil || v != 2 || ticks() != `{}` {
		t.Errorf("a save that knows them all: %d %v, ticks %s", v, err, ticks())
	}
	// A client that does not say (from before this): as it was.
	d.SetCheck(id, 1, true)
	if v, err := d.UpdateContent(id, 2, "c", nil, nil); err != nil || v != 3 || ticks() != `{}` {
		t.Errorf("an older client: %d %v, ticks %s", v, err, ticks())
	}
}
