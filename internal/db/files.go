package db

import (
	"database/sql"
	"errors"
)

var ErrNoteFilesFull = errors.New("note attachment budget exceeded")

// ErrAccountFilesFull: the account already holds its limit of live attachments.
var ErrAccountFilesFull = errors.New("account attachment quota exceeded")

// NoteFilesBytes is the most all attachments of one note may total (ciphertext, encryption overhead included).
// One file may use all of it. The account's own limit (NOTEHOP_FILES_ACCOUNT_MB) is a separate, larger one.
const NoteFilesBytes = 20 << 20

// File is an attachment: AES-GCM ciphertext the browser made with a key the
// server never sees.
type File struct {
	ID      string
	Size    int64
	Data    []byte
	Created int64
	Expires int64
	Scope   string
	OwnerID int64 // the signed-in account that uploaded it; 0 for a guest
}

// AddFile stores an attachment unless that would take the total over limit
// bytes (0 = no limit). Checked in the same transaction as the insert, so
// parallel uploads can't overshoot it together.
func (d *DB) AddFile(f File, limit int64) (bool, error) {
	return d.AddFileFor(f, limit, 0)
}

// AccountFileBytes is the size of the live (not yet expired) attachments an
// account uploaded.
func (d *DB) AccountFileBytes(owner int64) (int64, error) {
	var used int64
	err := d.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM files WHERE owner_id = ? AND expires > ?`, owner, now()).Scan(&used)
	return used, err
}

// AddFileFor is AddFile with a per-account limit: when f.OwnerID is set and
// ownerLimit > 0, the account's live attachments plus f may not pass it
// (ErrAccountFilesFull). Same transaction, so parallel uploads can't overshoot.
func (d *DB) AddFileFor(f File, limit, ownerLimit int64) (bool, error) {
	tx, err := d.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if limit > 0 {
		var used int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM files`).Scan(&used); err != nil {
			return false, err
		}
		if used+f.Size > limit {
			return false, nil
		}
	}
	// Visitors without an account share half of the space: whoever fills that from many addresses does not keep the
	// people with an account from attaching anything.
	if f.OwnerID == 0 && limit > 0 {
		var used int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM files WHERE owner_id = 0`).Scan(&used); err != nil {
			return false, err
		}
		if used+f.Size > limit/2 {
			return false, nil
		}
	}
	if f.OwnerID != 0 && ownerLimit > 0 {
		var used int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM files WHERE owner_id = ? AND expires > ?`, f.OwnerID, now()).Scan(&used); err != nil {
			return false, err
		}
		if used+f.Size > ownerLimit {
			return false, ErrAccountFilesFull
		}
	}
	if f.Scope != "" {
		var used int64
		if err := tx.QueryRow(`SELECT COALESCE(SUM(size), 0) FROM files WHERE scope = ? AND expires > ?`, f.Scope, now()).Scan(&used); err != nil {
			return false, err
		}
		if used+f.Size > NoteFilesBytes {
			return false, ErrNoteFilesFull
		}
		var claimed int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM file_drafts WHERE scope = ?`, f.Scope).Scan(&claimed); err != nil {
			return false, err
		}
		if claimed > 0 {
			return false, ErrTaken
		}
	}
	if _, err := tx.Exec(`INSERT INTO files (id, size, data, created, expires, scope, owner_id) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		f.ID, f.Size, f.Data, f.Created, f.Expires, f.Scope, f.OwnerID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// GetFile returns an attachment that has not expired yet.
func (d *DB) GetFile(id string) (*File, error) {
	f := &File{ID: id}
	err := d.QueryRow(`SELECT size, data, created, expires FROM files WHERE id = ? AND expires > ?`, id, now()).
		Scan(&f.Size, &f.Data, &f.Created, &f.Expires)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return f, err
}

// Inbox lets outside services add entries to a note (webhook-to-note). Pub
// is the note's P-256 public key; Priv is its private key sealed by the
// browser with the note key, kept here only so every reader can fetch it.
//
// An entry can only be opened with the private key of the pair it was sealed
// to, so a pair is never deleted or replaced while the note exists: inbox_keys
// keeps every one the note had, inboxes only the address and the pair in use.
type Inbox struct {
	Token  string
	NoteID int64
	Pub    string
	Priv   string
}

// SetInbox gives the note an inbox at the address in.Token; an inbox that is
// on keeps the address it has. A note that had an inbox before goes on with the
// pair it has; in's own pair is used for a note without one, or when fresh says
// that the kept one cannot be opened any more.
func (d *DB) SetInbox(in Inbox, fresh bool) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if !fresh {
		err := tx.QueryRow(`SELECT pub, priv FROM inbox_keys WHERE note_id = ? ORDER BY created DESC, rowid DESC LIMIT 1`, in.NoteID).Scan(&in.Pub, &in.Priv)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO inbox_keys (note_id, pub, priv, created) VALUES (?, ?, ?, ?)`, in.NoteID, in.Pub, in.Priv, now()); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO inboxes (token, note_id, pub, priv, created) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(note_id) DO UPDATE SET pub = excluded.pub, priv = excluded.priv`,
		in.Token, in.NoteID, in.Pub, in.Priv, now()); err != nil {
		return err
	}
	return tx.Commit()
}

// InboxKeys are the sealed private keys of every pair the note's inbox had, the newest first.
func (d *DB) InboxKeys(noteID int64) ([]string, error) {
	rows, err := d.Query(`SELECT priv FROM inbox_keys WHERE note_id = ? ORDER BY created DESC, rowid DESC`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// AddOldInboxKey gives a note back a pair its inbox had before (found on a
// device or in a backup), and its fixed copies too. created 1 sorts it after every pair in use.
func (d *DB) AddOldInboxKey(noteID int64, pub, priv string) (added bool, err error) {
	res, err := d.Exec(`INSERT OR IGNORE INTO inbox_keys (note_id, pub, priv, created)
		SELECT id, ?1, ?2, 1 FROM notes WHERE id = ?3 OR (parent_id = ?3 AND frozen = 1)`, pub, priv, noteID)
	if err != nil {
		return false, err
	}
	k, _ := res.RowsAffected()
	return k > 0, nil
}

// RescueInboxKeys brings back the pairs in the backup at path that this
// database no longer has: until inbox_keys came, switching an inbox off or on
// again deleted them. The keys stay sealed; nothing is read. Only a note that
// is still here and is the same note (made at the same second) gets its key.
func (d *DB) RescueInboxKeys(path string) (int, error) {
	old, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return 0, err
	}
	defer old.Close()
	rows, err := old.Query(`SELECT n.id, n.created, i.pub, i.priv FROM inboxes i JOIN notes n ON n.id = i.note_id`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, created int64
		var pub, priv string
		if err := rows.Scan(&id, &created, &pub, &priv); err != nil {
			return n, err
		}
		cur, err := d.NoteByID(id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		var had int
		if err := d.QueryRow(`SELECT COUNT(*) FROM inbox_keys WHERE note_id = ? AND pub = ?`, id, pub).Scan(&had); err != nil {
			return n, err
		}
		if cur.Created != created || had > 0 || cur.Encrypted == (len(priv) > 0 && priv[0] == '{') {
			continue // another note, nothing missing, or a note that changed type since: its key would not open anything
		}
		if _, err := d.AddOldInboxKey(id, pub, priv); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

// BlockInbox switches a note's inbox off for good, or allows one again (the control center's decision, not the owner's).
func (d *DB) BlockInbox(noteID int64, blocked bool) error {
	if err := deleted(d.Exec(`UPDATE notes SET inbox_blocked = ? WHERE id = ?`, blocked, noteID)); err != nil || !blocked {
		return err
	}
	return d.DeleteInbox(noteID)
}

func (d *DB) InboxBlocked(noteID int64) (bool, error) {
	var b bool
	err := d.QueryRow(`SELECT inbox_blocked FROM notes WHERE id = ?`, noteID).Scan(&b)
	return b, err
}

// DeleteInbox takes the address away. The key pair stays: the messages that
// already came in are sealed to it.
func (d *DB) DeleteInbox(noteID int64) error {
	_, err := d.Exec(`DELETE FROM inboxes WHERE note_id = ?`, noteID)
	return err
}

func (d *DB) InboxOf(noteID int64) (*Inbox, error) {
	in := &Inbox{NoteID: noteID}
	err := d.QueryRow(`SELECT token, pub, priv FROM inboxes WHERE note_id = ?`, noteID).Scan(&in.Token, &in.Pub, &in.Priv)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return in, err
}

func (d *DB) InboxByToken(token string) (*Inbox, error) {
	in := &Inbox{Token: token}
	err := d.QueryRow(`SELECT note_id, pub, priv FROM inboxes WHERE token = ?`, token).Scan(&in.NoteID, &in.Pub, &in.Priv)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return in, err
}

// Telegram chats send their messages to one inbox each.
func (d *DB) LinkTelegram(chatID int64, inbox string) error {
	_, err := d.Exec(`INSERT INTO telegram_chats (chat_id, inbox, created) VALUES (?, ?, ?)
		ON CONFLICT(chat_id) DO UPDATE SET inbox = excluded.inbox`, chatID, inbox, now())
	return err
}

func (d *DB) UnlinkTelegram(chatID int64) error {
	_, err := d.Exec(`DELETE FROM telegram_chats WHERE chat_id = ?`, chatID)
	return err
}

func (d *DB) TelegramInbox(chatID int64) (string, error) {
	var t string
	err := d.QueryRow(`SELECT inbox FROM telegram_chats WHERE chat_id = ?`, chatID).Scan(&t)
	if err == sql.ErrNoRows {
		return "", ErrNotFound
	}
	return t, err
}

// NoteByID is for server-side jobs that start from a note id.
func (d *DB) NoteByID(id int64) (*Note, error) {
	return scanNote(d.QueryRow(`SELECT `+noteCols+` FROM notes n WHERE n.id = ?`, id))
}

// ProfileNotes are a user's public notes marked "on my profile".
func (d *DB) ProfileNotes(userID int64) ([]*Note, error) {
	rows, err := d.Query(`SELECT `+noteCols+` FROM notes n WHERE n.owner_id = ? AND n.encrypted = 0 AND n.password = 0
		AND n.config LIKE '%"profile":true%' AND (n.expires = 0 OR n.expires > ?) ORDER BY n.updated DESC LIMIT 200`, userID, now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Note
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// SlugHoldDays is how long a link name stays reserved after its note or link
// is gone. Only the same account may take it back in that time.
const SlugHoldDays = 90

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// dropNoteFiles removes the attachments of the notes matching where (over
// notes n). They belong to the note, so they go with it instead of lingering
// until their own 24 hours are up. Call it before the notes are deleted.
func dropNoteFiles(e execer, where string, args ...any) error {
	_, err := e.Exec(`DELETE FROM files WHERE scope IN (SELECT 'note:' || n.id FROM notes n WHERE `+where+`)`, args...)
	return err
}

// holdSlugs reserves the names of the links matching where (over links l
// joined with notes n). Random tokens almost always contain capitals, so
// only lowercase names, the custom ones, are held.
func holdSlugs(e execer, where string, args ...any) error {
	_, err := e.Exec(`INSERT OR REPLACE INTO slug_holds (slug, owner_id, until)
		SELECT l.token, n.owner_id, ? FROM links l JOIN notes n ON n.id = l.note_id
		WHERE `+where+` AND l.token NOT GLOB '*[A-Z]*'`, append([]any{now() + SlugHoldDays*86400}, args...)...)
	return err
}

// SlugHold reports whether a name is on hold, and for which account (if any).
func (d *DB) SlugHold(slug string) (owner sql.NullInt64, until int64, held bool) {
	err := d.QueryRow(`SELECT owner_id, until FROM slug_holds WHERE slug = ? AND until > ?`, slug, now()).Scan(&owner, &until)
	return owner, until, err == nil
}

// ReleaseSlug drops a hold once the name is in use again.
func (d *DB) ReleaseSlug(slug string) {
	d.Exec(`DELETE FROM slug_holds WHERE slug = ?`, slug)
}

// Takedown removes a reported note with its fixed copies. When the reported
// note is itself a fixed copy, everything with the very same text goes: the
// other copies of that version, and the note they were made from (with all its
// copies) if its text has not changed since. Link names are held for a year for
// everyone, the owner included, so the same content can't come straight back
// under the same address. It returns how many notes went, copies included, and
// a link to the note the copy was made from when that one is still online.
func (d *DB) Takedown(noteID int64) (gone int64, original string, err error) {
	tx, err := d.Begin()
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()
	// top: the note itself, or the note a copy was made from when both hold the same text.
	var top, parent int64
	err = tx.QueryRow(`SELECT n.id, COALESCE(p.id, 0) FROM notes n LEFT JOIN notes p ON p.id = n.parent_id AND n.frozen = 1 WHERE n.id = ?`, noteID).Scan(&top, &parent)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrNotFound
	}
	if err != nil {
		return 0, "", err
	}
	if parent != 0 {
		var same bool
		if err := tx.QueryRow(`SELECT (SELECT content FROM notes WHERE id = ?) = (SELECT content FROM notes WHERE id = ?)`, parent, noteID).Scan(&same); err != nil {
			return 0, "", err
		}
		if same {
			top = parent
		} else if err := tx.QueryRow(`SELECT token FROM links WHERE note_id = ? ORDER BY rowid LIMIT 1`, parent).Scan(&original); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, "", err
		}
	}
	const where = `(n.id = ? OR (n.frozen = 1 AND (n.parent_id = ?
		OR (n.admin_hash = (SELECT admin_hash FROM notes WHERE id = ?) AND n.content = (SELECT content FROM notes WHERE id = ?)))))`
	args := []any{top, top, noteID, noteID}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO slug_holds (slug, owner_id, until)
		SELECT l.token, NULL, ? FROM links l JOIN notes n ON n.id = l.note_id WHERE `+where+` AND l.token NOT GLOB '*[A-Z]*'`,
		append([]any{now() + 365*86400}, args...)...); err != nil {
		return 0, "", err
	}
	if err := dropNoteFiles(tx, where, args...); err != nil {
		return 0, "", err
	}
	res, err := tx.Exec(`DELETE FROM notes WHERE id IN (SELECT n.id FROM notes n WHERE `+where+`)`, args...)
	if err != nil {
		return 0, "", err
	}
	gone, _ = res.RowsAffected()
	return gone, original, tx.Commit()
}

// DeleteFile removes an attachment before its 24 hours are up.
func (d *DB) DeleteFile(id string) (bool, error) {
	res, err := d.Exec(`DELETE FROM files WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	k, _ := res.RowsAffected()
	return k > 0, nil
}
