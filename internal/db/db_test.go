package db

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

// A database made by the first release (no user_version, old users table)
// must upgrade in place and keep its rows.
func TestMigrateOldDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	old, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE, auth_hash TEXT NOT NULL, created INTEGER NOT NULL);
		INSERT INTO users (username, auth_hash, created) VALUES ('lama', 'h', 1);`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	for i := 0; i < 2; i++ { // second open must be a no-op
		d, err := Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		var v int
		d.QueryRow(`PRAGMA user_version`).Scan(&v)
		if v != len(migrations) {
			t.Fatalf("user_version = %d, want %d", v, len(migrations))
		}
		u, err := d.UserByName("lama")
		if err != nil || u.SSOID != "" || u.AuthHash != "h" {
			t.Fatalf("old user: %+v %v", u, err)
		}
		d.Close()
	}
}

func TestMigrateRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d.Exec(`PRAGMA user_version = 999`)
	d.Close()
	if _, err := Open(path); err == nil {
		t.Fatal("want error for a schema newer than the binary")
	}
}

func TestSSOUser(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	u := &User{Username: "budi", SSOID: "42", Email: "budi@example.com"}
	if err := d.CreateSSOUser(u); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateSSOUser(&User{Username: "budi2", SSOID: "42"}); err != ErrTaken {
		t.Fatalf("duplicate sso id: %v", err)
	}
	if err := d.SetVaultCheck(u.ID, "x"); err != nil {
		t.Fatal(err)
	}
	if err := d.SetVaultCheck(u.ID, "y"); err != ErrConflict {
		t.Fatalf("second vault check: %v", err)
	}
	got, err := d.UserBySSO("42")
	if err != nil || got.VaultCheck != "x" || got.Email != "budi@example.com" {
		t.Fatalf("by sso id: %+v %v", got, err)
	}
}

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.CreateUser("salin", "h"); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "copy.db")
	if err := d.Backup(out); err != nil {
		t.Fatal(err)
	}
	c, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.UserByName("salin"); err != nil {
		t.Fatalf("user missing from backup: %v", err)
	}
	if err := d.Backup(out); err == nil {
		t.Fatal("backup over an existing file must fail")
	}
}

// SQLite copies a database with broken pages without a word, and parts of the notes are missing in the copy.
func TestBackupRefusesDamage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "live.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		if _, err := d.Exec(`INSERT INTO users (username, auth_hash, created) VALUES (?, ?, 0)`, fmt.Sprint("u", i), strings.Repeat("x", 6000)); err != nil {
			t.Fatal(err)
		}
	}
	d.Close()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A long row goes on in other pages, and its first page says where. Now some of them point to nowhere.
	broken := 0
	for p := 4096; p < len(b); p += 4096 {
		if b[p] == 0x0d && bytes.Contains(b[p:p+4096], []byte("xxxx")) {
			// Rows are written from the end of the page towards its start: the last bytes of the page belong to the first.
			copy(b[p+4092:], []byte{0, 0xff, 0xff, 0xff})
			broken++
		}
	}
	if broken == 0 {
		t.Fatal("no page to break")
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	out := filepath.Join(dir, "copy.db")
	if err := d.Backup(out); err == nil {
		t.Fatal("a damaged database was copied without a word")
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("a refused backup left a file")
	}
}

// A database from before sessions.verified_at: the column is added once, old sessions read as
// "never confirmed" (0, so they are re-checked), new ones carry the time they were made.
func TestSessionVerifiedAt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	u, err := d.CreateUser("ada", "h")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`ALTER TABLE sessions DROP COLUMN verified_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO sessions (token_hash, user_id, expires) VALUES ('old', ?, ?)`, u.ID, time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	// Migration 15 (files.owner_id) runs again too, so take it out as well.
	d.Exec(`DROP INDEX files_owner`)
	d.Exec(`ALTER TABLE files DROP COLUMN owner_id`)
	// and migration 16 (users.vault_epoch)
	d.Exec(`ALTER TABLE users DROP COLUMN vault_epoch`)
	// and migration 17 (sessions.login_at)
	d.Exec(`ALTER TABLE sessions DROP COLUMN login_at`)
	// and migration 18 (admin_seeds)
	d.Exec(`DROP TABLE admin_seeds`)
	// and migration 19 (note_labels)
	d.Exec(`DROP TABLE note_labels`)
	undo20(d)
	d.Exec(`PRAGMA user_version = 13`)
	d.Close()

	for i := 0; i < 2; i++ { // migrating again must change nothing
		d, err = Open(path)
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		at, err := d.SessionVerifiedAt("old")
		if err != nil || at.Unix() != 0 {
			t.Fatalf("old session: %v %v", at, err)
		}
		if l, err := d.SessionLoginAt("old"); err != nil || l != 0 {
			t.Fatalf("old session login stamp: %v %v", l, err)
		}
		d.Close()
	}
	d, _ = Open(path)
	defer d.Close()
	if err := d.CreateSession("new", u.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	at, err := d.SessionVerifiedAt("new")
	if err != nil || time.Since(at) > time.Minute {
		t.Fatalf("new session: %v %v", at, err)
	}
	if _, err := d.SessionVerifiedAt("missing"); err == nil {
		t.Fatal("unknown session should not have a time")
	}
}
