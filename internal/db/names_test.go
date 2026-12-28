package db

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// undo20 takes migration 20 and the ones after it back out of a test database.
func undo20(d *DB) {
	d.Exec(`DROP TABLE inbox_keys`) // migration 21 runs again after it
	d.Exec(`DROP INDEX notes_admin`)
	for _, q := range []string{`DROP TABLE old_names`, `ALTER TABLE recovery_codes DROP COLUMN salt`, `ALTER TABLE recovery_codes DROP COLUMN names`,
		`ALTER TABLE users DROP COLUMN status_at`, `ALTER TABLE users DROP COLUMN profile_at`, `ALTER TABLE users DROP COLUMN show_owner`,
		`ALTER TABLE notes DROP COLUMN inbox_blocked`} {
		d.Exec(q)
	}
}

// Codes made before the salt was stored: the update finds the name they were made with, or keeps every name it may be.
func TestRecoverySaltsForOlderCodes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	made := time.Now().Add(-48 * time.Hour).Unix()
	member := func(sso, name, email string) int64 {
		res, err := d.Exec(`INSERT INTO users (username, auth_hash, created, sso_id, email) VALUES (?, '', 1, NULLIF(?, ''), ?)`, name, sso, email)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if _, err := d.Exec(`INSERT INTO recovery_codes (user_id, slot, proof_hash, wrap, created) VALUES (?, 0, ?, 'w', ?)`, id, name, made); err != nil {
			t.Fatal(err)
		}
		return id
	}
	record := func(at int64, sso, name, extra string) {
		if _, err := d.Exec(`INSERT INTO hop_audit (at, actor, app, action, target, detail) VALUES (?, '', 'helink', 'event.profile.updated', 'e', ?)`,
			at, fmt.Sprintf(`{"sub":%q,"username":%q%s}`, sso, name, extra)); err != nil {
			t.Fatal(err)
		}
	}
	const renamed, kept = `,"username_kept":false`, `,"username_kept":true`
	local := member("", "ada", "")
	quiet := member("1", "never_renamed", "a@example.com")
	before := member("2", "early2", "b@example.com") // renamed, then made the codes
	record(made-3600, "2", "early2", renamed)
	known := member("3", "known3", "c@example.com") // a record under the old name, then the codes, then two renames
	record(made-3600, "3", "known", "")
	record(made+3600, "3", "known2", renamed)
	record(made+7200, "3", "known3", renamed)
	later := member("4", "later2", "d@example.com") // the first record after the codes still shows the old name
	record(made+60, "4", "later", kept)
	record(made+3600, "4", "later2", renamed)
	lost := member("5", "lost3", "Rani.Putri@example.com") // nothing says what it was before the first rename
	record(made+60, "5", "lost2", renamed)
	record(made+3600, "5", "lost3", renamed)
	record(made-60, "55", "somebody_else", "")
	undo20(d)
	d.Exec(`PRAGMA user_version = 19`)
	d.Close()

	for i := 0; i < 2; i++ {
		if d, err = Open(path); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			id    int64
			salt  string
			names []string
		}{
			{local, "ada", []string{}}, {quiet, "never_renamed", []string{}}, {before, "early2", []string{}}, {known, "known", []string{}},
			{later, "later", []string{}}, {lost, "", []string{"lost3", "lost2", "rani_putri"}},
		} {
			codes, err := d.RecoveryCodes(c.id)
			if err != nil || len(codes) != 1 {
				t.Fatalf("codes of %d: %v %v", c.id, codes, err)
			}
			if codes[0].Salt != c.salt || !reflect.DeepEqual(codes[0].Names, c.names) || codes[0].Used != 0 || codes[0].Wrap != "w" {
				t.Errorf("account %d: salt %q names %v, want %q %v", c.id, codes[0].Salt, codes[0].Names, c.salt, c.names)
			}
		}
		if i == 0 {
			// A rename after the update leaves what is stored alone.
			if err := d.SetUsername(quiet, "renamed_now"); err != nil {
				t.Fatal(err)
			}
		}
		d.Close()
	}
}

func TestNamesAreHeld(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	rani := &User{SSOID: "1", Username: "rani", ShowOwner: true}
	budi := &User{SSOID: "2", Username: "budi", ShowOwner: true}
	for _, u := range []*User{rani, budi} {
		if err := d.CreateSSOUser(u); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.SetUsername(rani.ID, "rani.putri"); err != nil {
		t.Fatal(err)
	}
	if u, err := d.RenamedTo("rani"); err != nil || u.ID != rani.ID {
		t.Errorf("the old name no longer leads to the account: %v %v", u, err)
	}
	if err := d.SetUsername(budi.ID, "rani"); err != ErrTaken {
		t.Errorf("somebody else took a name given up a moment ago: %v", err)
	}
	if _, err := d.CreateUser("rani", "h"); err != ErrTaken {
		t.Errorf("a new account took it: %v", err)
	}
	if err := d.SetUsername(rani.ID, "rani"); err != nil {
		t.Errorf("the same account cannot take its name back: %v", err)
	}
	// Deleted: held for others, free for the same person, and nothing personal is kept.
	if err := d.DeleteUser(rani.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RenamedTo("rani.putri"); err != ErrNotFound {
		t.Errorf("a name of a deleted account still leads somewhere: %v", err)
	}
	if err := d.SetUsername(budi.ID, "rani"); err != ErrTaken {
		t.Errorf("somebody else took a deleted account's name: %v", err)
	}
	again := &User{SSOID: "1", Username: "rani", ShowOwner: true}
	if err := d.CreateSSOUser(again); err != nil {
		t.Errorf("the same person cannot have the name again: %v", err)
	}
	// After the hold anybody can have it.
	if err := d.SetUsername(again.ID, "rani_baru"); err != nil {
		t.Fatal(err)
	}
	d.Exec(`UPDATE old_names SET at = at - ?`, (NameHoldDays+1)*86400)
	if u, err := d.RenamedTo("rani"); err != nil || u.ID != again.ID {
		t.Errorf("the old address should work until somebody has the name: %v", err)
	}
	if err := d.SetUsername(budi.ID, "rani"); err != nil {
		t.Errorf("after the hold: %v", err)
	}
	if _, err := d.RenamedTo("rani"); err != ErrNotFound {
		t.Errorf("a name in use still leads to its last owner: %v", err)
	}
}
