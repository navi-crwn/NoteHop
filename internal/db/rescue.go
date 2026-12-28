package db

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// Bringing back inbox keys from a backup ("notehop rescue-inbox"). Up to version 1.7.0, switching the inbox of a note
// off deleted its key pair, and switching it on again replaced it, so the messages it had taken in could not be opened
// any more. Backups made before that still have the pair.
//
// Read from a backup: the inbox key pairs, and of their notes the id, the time they were made and the hash of the
// owner key. Written here: rows in inbox_keys that are missing, nothing else. A key is sealed with the key in the
// note's link, so nothing in this file can open a message.

// readOnly opens a database file without changing it: no upgrade, no new file when the path is wrong.
func readOnly(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	return sql.Open("sqlite", u.String())
}

// OpenForRescue opens a database that this version already runs on. Unlike Open it never upgrades one: that is for
// the service to do when it starts, not for a command beside it. With write false nothing can be changed.
func OpenForRescue(path string, write bool) (*DB, error) {
	s, err := readOnly(path)
	if err != nil {
		return nil, err
	}
	var v int
	if err := s.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		s.Close()
		return nil, err
	}
	if v != len(migrations) {
		s.Close()
		return nil, fmt.Errorf("this database is at schema version %d and this program needs %d: start NoteHop %s first", v, len(migrations),
			map[bool]string{true: "with this version", false: "from the same version as this program"}[v < len(migrations)])
	}
	s.SetMaxOpenConns(1)
	if !write {
		return &DB{DB: s}, nil
	}
	s.Close()
	return Open(path)
}

// errNoInboxes: the file is a NoteHop database from before inboxes existed.
var errNoInboxes = errors.New("made before notes had an inbox")

type rescued struct {
	id, created, at  int64
	admin, pub, priv string
}

// backupKeys reads the inbox key pairs in a backup.
func backupKeys(path string) ([]rescued, error) {
	old, err := readOnly(path)
	if err != nil {
		return nil, err
	}
	defer old.Close()
	tables := map[string]bool{}
	names, err := old.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return nil, err
	}
	for names.Next() {
		var n string
		if err := names.Scan(&n); err != nil {
			names.Close()
			return nil, err
		}
		tables[n] = true
	}
	names.Close()
	if err := names.Err(); err != nil {
		return nil, err
	}
	switch {
	case !tables["notes"] || !tables["links"]:
		return nil, errors.New("not a NoteHop database")
	case !tables["inboxes"]:
		return nil, errNoInboxes
	}
	const q = `SELECT n.id, n.created, n.admin_hash, i.pub, i.priv, i.created FROM %s i JOIN notes n ON n.id = i.note_id`
	from := fmt.Sprintf(q, "inboxes")
	if tables["inbox_keys"] { // a backup made since
		from += " UNION " + fmt.Sprintf(q, "inbox_keys")
	}
	rows, err := old.Query(from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []rescued
	for rows.Next() {
		var r rescued
		if err := rows.Scan(&r.id, &r.created, &r.admin, &r.pub, &r.priv, &r.at); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RescueInboxKeys puts the key pairs from the backup at path that are missing here back into inbox_keys, all of them
// or none, and returns how many notes got one. With dry it only counts.
//
// The note must be the same one: the number and the second it was made at agree (SQLite gives the number of a deleted
// last note to the next one). Its fixed copies get the key too, also when the note itself is gone. A note that was
// basic then and is encrypted now, or the other way round, is left out: the stored key would not open.
func (d *DB) RescueInboxKeys(path string, dry bool) (notes int, err error) {
	keys, err := backupKeys(path)
	if err != nil {
		if errors.Is(err, errNoInboxes) {
			return 0, nil
		}
		return 0, err
	}
	const missing = ` FROM notes n WHERE ((n.id = ?1 AND n.created = ?2)
			OR (n.frozen = 1 AND (n.admin_hash = ?3 OR n.parent_id = (SELECT id FROM notes WHERE id = ?1 AND created = ?2))))
		AND n.encrypted = ?4 AND NOT EXISTS (SELECT 1 FROM inbox_keys k WHERE k.note_id = n.id AND k.pub = ?5)`
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	got := map[int64]bool{}
	for _, r := range keys {
		sealed := len(r.priv) > 0 && r.priv[0] != '{'
		rows, err := tx.Query(`SELECT n.id`+missing, r.id, r.created, r.admin, sealed, r.pub)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return 0, err
			}
			got[id] = true
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return 0, err
		}
		if dry {
			continue
		}
		// Never newer than a pair the note has: the newest one is the pair in use.
		if _, err := tx.Exec(`INSERT INTO inbox_keys (note_id, pub, priv, created)
			SELECT n.id, ?5, ?6, MIN(?7, COALESCE((SELECT MIN(created) - 1 FROM inbox_keys WHERE note_id = n.id), ?7))`+missing,
			r.id, r.created, r.admin, sealed, r.pub, r.priv, r.at); err != nil {
			return 0, err
		}
	}
	if dry {
		return len(got), nil
	}
	return len(got), tx.Commit()
}

// InboxMessagesWithoutKey counts what can be told to be unreadable without opening anything: inbox messages that
// came in before the oldest key pair their note has. There can be more, when a pair in between is the missing one.
func (d *DB) InboxMessagesWithoutKey() (notes, messages int, err error) {
	err = d.QueryRow(`SELECT COUNT(DISTINCT e.note_id), COUNT(*) FROM entries e JOIN notes n ON n.id = e.note_id
		WHERE n.frozen = 0 AND e.content LIKE 'x1.%'
		AND e.created < COALESCE((SELECT MIN(k.created) FROM inbox_keys k WHERE k.note_id = e.note_id), e.created + 1)`).Scan(&notes, &messages)
	return notes, messages, err
}
