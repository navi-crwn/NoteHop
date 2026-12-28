package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
)

// Tables for the optional note features. Like notes, every content column
// holds what the browser sent: ciphertext for encrypted notes.

// ---------- version history ----------

const (
	maxVersions    = 100
	versionQuietly = 5 * 60 // seconds: edits closer together than this are one version
)

// keepVersion stores the text a save is replacing, unless the note was
// already saved moments ago: autosave runs every few seconds while typing,
// and history should hold the drafts people pause on, not every keystroke.
func keepVersion(tx *sql.Tx, noteID, version int64, content string, updated int64) error {
	var last int64
	_ = tx.QueryRow(`SELECT COALESCE(MAX(created), 0) FROM versions WHERE note_id = ?`, noteID).Scan(&last)
	if last != 0 && updated-last < versionQuietly {
		return nil
	}
	if _, err := tx.Exec(`INSERT INTO versions (note_id, version, content, created) VALUES (?, ?, ?, ?)`, noteID, version, content, updated); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM versions WHERE note_id = ? AND id NOT IN
		(SELECT id FROM versions WHERE note_id = ? ORDER BY version DESC LIMIT ?)`, noteID, noteID, maxVersions)
	return err
}

type Version struct {
	Version int64  `json:"version"`
	Created int64  `json:"created"`
	Size    int    `json:"size"`
	Content string `json:"content,omitempty"`
}

func (d *DB) Versions(noteID int64) ([]Version, error) {
	rows, err := d.Query(`SELECT version, created, length(content) FROM versions WHERE note_id = ? ORDER BY version DESC`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		var v Version
		if err := rows.Scan(&v.Version, &v.Created, &v.Size); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (d *DB) VersionContent(noteID, version int64) (*Version, error) {
	v := &Version{Version: version}
	err := d.QueryRow(`SELECT created, content FROM versions WHERE note_id = ? AND version = ?`, noteID, version).Scan(&v.Created, &v.Content)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	v.Size = len(v.Content)
	return v, err
}

// ---------- suggestions ----------

type Suggestion struct {
	ID          int64  `json:"id"`
	Content     string `json:"content"`
	BaseVersion int64  `json:"base_version"`
	Created     int64  `json:"created"`
}

func (d *DB) AddSuggestion(noteID int64, content string, base int64) (Suggestion, error) {
	s := Suggestion{Content: content, BaseVersion: base, Created: now()}
	res, err := d.Exec(`INSERT INTO suggestions (note_id, content, base_version, created) VALUES (?, ?, ?, ?)`, noteID, content, base, s.Created)
	if err != nil {
		return s, err
	}
	s.ID, _ = res.LastInsertId()
	return s, nil
}

func (d *DB) Suggestions(noteID int64) ([]Suggestion, error) {
	rows, err := d.Query(`SELECT id, content, base_version, created FROM suggestions WHERE note_id = ? ORDER BY id`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Suggestion{}
	for rows.Next() {
		var s Suggestion
		if err := rows.Scan(&s.ID, &s.Content, &s.BaseVersion, &s.Created); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) CountSuggestions(noteID int64) (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM suggestions WHERE note_id = ?`, noteID).Scan(&n)
	return n, err
}

func (d *DB) DeleteSuggestion(noteID, id int64) error {
	return deleted(d.Exec(`DELETE FROM suggestions WHERE note_id = ? AND id = ?`, noteID, id))
}

func deleted(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- sign-off ----------

type Signature struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Version  int64  `json:"version"`
	Snapshot string `json:"snapshot"`
	Created  int64  `json:"created"`
}

func (d *DB) AddSignature(noteID int64, s *Signature) error {
	s.Created = now()
	res, err := d.Exec(`INSERT INTO signatures (note_id, name, version, snapshot, created) VALUES (?, ?, ?, ?, ?)`,
		noteID, s.Name, s.Version, s.Snapshot, s.Created)
	if err != nil {
		return err
	}
	s.ID, _ = res.LastInsertId()
	return nil
}

func (d *DB) Signatures(noteID int64) ([]Signature, error) {
	rows, err := d.Query(`SELECT id, name, version, snapshot, created FROM signatures WHERE note_id = ? ORDER BY id`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Signature{}
	for rows.Next() {
		var s Signature
		if err := rows.Scan(&s.ID, &s.Name, &s.Version, &s.Snapshot, &s.Created); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SnapshotOfVersion finds a frozen copy made from noteID at version, so many
// signatures of the same text share one snapshot. Only a copy with the note's
// own limits counts: one the owner made before copies had limits stays theirs.
func (d *DB) SnapshotOfVersion(noteID, version int64) string {
	var tok string
	_ = d.QueryRow(`SELECT l.token FROM notes n JOIN links l ON l.note_id = n.id JOIN notes p ON p.id = n.parent_id
		WHERE p.id = ? AND n.frozen = 1 AND n.version = ? AND n.expires = p.expires AND n.max_views = p.max_views
		AND `+copyRules+` = n.config ORDER BY n.id DESC, l.rowid LIMIT 1`, noteID, version).Scan(&tok)
	return tok
}

// ---------- polls ----------

// Vote moves one vote: adds to option, and takes it back from prev (>= 0)
// when the voter changes their mind.
// ErrVoteLimit: too many different voters from one network on this poll.
var ErrVoteLimit = errors.New("vote limit")

// Vote records voter's choice in a poll (option -1 takes the vote back).
// The previous choice comes from the server's own record, so nobody can
// remove other people's votes, and at most perNet voters may come from one
// network (net is a hash of the address, never the address itself).
func (d *DB) Vote(noteID int64, poll, option int, voter, net string, perNet int) (map[string]map[string]int64, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	prev := -1
	err = tx.QueryRow(`SELECT option FROM poll_voters WHERE note_id = ? AND poll = ? AND voter = ?`, noteID, poll, voter).Scan(&prev)
	if errors.Is(err, sql.ErrNoRows) {
		var n int
		tx.QueryRow(`SELECT COUNT(*) FROM poll_voters WHERE note_id = ? AND poll = ? AND net = ?`, noteID, poll, net).Scan(&n)
		if option >= 0 && n >= perNet {
			return nil, ErrVoteLimit
		}
	} else if err != nil {
		return nil, err
	}
	if option != prev {
		if option >= 0 {
			if _, err := tx.Exec(`INSERT INTO votes (note_id, poll, option, count) VALUES (?, ?, ?, 1)
				ON CONFLICT (note_id, poll, option) DO UPDATE SET count = count + 1`, noteID, poll, option); err != nil {
				return nil, err
			}
		}
		if prev >= 0 {
			if _, err := tx.Exec(`UPDATE votes SET count = MAX(count - 1, 0) WHERE note_id = ? AND poll = ? AND option = ?`, noteID, poll, prev); err != nil {
				return nil, err
			}
		}
		if option >= 0 {
			_, err = tx.Exec(`INSERT INTO poll_voters (note_id, poll, voter, option, net) VALUES (?, ?, ?, ?, ?)
				ON CONFLICT (note_id, poll, voter) DO UPDATE SET option = excluded.option`, noteID, poll, voter, option, net)
		} else {
			_, err = tx.Exec(`DELETE FROM poll_voters WHERE note_id = ? AND poll = ? AND voter = ?`, noteID, poll, voter)
		}
		if err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.Votes(noteID)
}

func (d *DB) Votes(noteID int64) (map[string]map[string]int64, error) {
	rows, err := d.Query(`SELECT poll, option, count FROM votes WHERE note_id = ?`, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int64{}
	for rows.Next() {
		var p, o int
		var c int64
		if err := rows.Scan(&p, &o, &c); err != nil {
			return nil, err
		}
		k := strconv.Itoa(p)
		if out[k] == nil {
			out[k] = map[string]int64{}
		}
		out[k][strconv.Itoa(o)] = c
	}
	return out, rows.Err()
}

// ---------- decoy ----------

type Decoy struct {
	Content    string
	WriteHash  string
	Opened     int64
	LastOpened int64
}

func (d *DB) SetDecoy(noteID int64, content, writeHash string) error {
	_, err := d.Exec(`INSERT INTO decoys (note_id, content, write_hash) VALUES (?, ?, ?)
		ON CONFLICT (note_id) DO UPDATE SET content = excluded.content, write_hash = excluded.write_hash`, noteID, content, writeHash)
	return err
}

func (d *DB) DeleteDecoy(noteID int64) error {
	_, err := d.Exec(`DELETE FROM decoys WHERE note_id = ?`, noteID)
	return err
}

func (d *DB) Decoy(noteID int64) (*Decoy, error) {
	x := &Decoy{}
	err := d.QueryRow(`SELECT content, write_hash, opened, last_opened FROM decoys WHERE note_id = ?`, noteID).Scan(&x.Content, &x.WriteHash, &x.Opened, &x.LastOpened)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return x, err
}

func (d *DB) DecoyOpened(noteID int64) error {
	_, err := d.Exec(`UPDATE decoys SET opened = opened + 1, last_opened = ? WHERE note_id = ?`, now(), noteID)
	return err
}

// ---------- private margins ----------

// A margin is a user's own note beside someone else's, sealed with their
// vault key. ref is a hash of the note link, so the server can't tell which
// note it belongs to without already knowing the link.
func (d *DB) Margin(userID int64, ref string) (string, error) {
	var c string
	err := d.QueryRow(`SELECT content FROM margins WHERE user_id = ? AND ref = ?`, userID, ref).Scan(&c)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return c, err
}

func (d *DB) SetMargin(userID int64, ref, content string) error {
	if content == "" {
		_, err := d.Exec(`DELETE FROM margins WHERE user_id = ? AND ref = ?`, userID, ref)
		return err
	}
	_, err := d.Exec(`INSERT INTO margins (user_id, ref, content, updated) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id, ref) DO UPDATE SET content = excluded.content, updated = excluded.updated`, userID, ref, content, now())
	return err
}

// ---------- partial burn ----------

// A burn block's text sits in the note, encrypted with its own key; the
// server keeps only that key and hands it out max_views times. The block
// text lives inside the note's ciphertext, so the server can't use the key.
// A fixed copy holds the same block and shares its key and its count with the
// note it was made from (burnNote), so a copy never gives a block more views.
type BurnKey struct {
	ID       string `json:"id"`
	Key      string `json:"-"`
	MaxViews int64  `json:"max_views"`
	Views    int64  `json:"views"`
}

func (d *DB) AddBurnKey(noteID int64, b BurnKey) error {
	_, err := d.Exec(`INSERT INTO burn_keys (note_id, id, key, max_views) VALUES (?, ?, ?, ?)`, noteID, b.ID, b.Key, b.MaxViews)
	if isUnique(err) {
		return ErrTaken
	}
	return err
}

// RevealBurnKey counts one view and returns the key; the key is deleted
// once its views are used up. ErrNotFound means it's gone.
func (d *DB) RevealBurnKey(noteID int64, id string, count bool) (key string, left int64, err error) {
	tx, err := d.Begin()
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	var b BurnKey
	if err := tx.QueryRow(`SELECT note_id, key, max_views, views FROM burn_keys WHERE note_id = `+burnNote+` AND id = ?2`, noteID, id).Scan(&noteID, &b.Key, &b.MaxViews, &b.Views); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, ErrNotFound
		}
		return "", 0, err
	}
	if count {
		b.Views++
		if b.Views >= b.MaxViews {
			_, err = tx.Exec(`DELETE FROM burn_keys WHERE note_id = ? AND id = ?`, noteID, id)
		} else {
			_, err = tx.Exec(`UPDATE burn_keys SET views = ? WHERE note_id = ? AND id = ?`, b.Views, noteID, id)
		}
		if err != nil {
			return "", 0, err
		}
	}
	return b.Key, b.MaxViews - b.Views, tx.Commit()
}

// burnNote is the note that holds the block keys for note ?1: a fixed copy asks the note it was made from.
const burnNote = `(SELECT CASE WHEN frozen = 1 AND parent_id IS NOT NULL THEN parent_id ELSE id END FROM notes WHERE id = ?1)`

func (d *DB) BurnKeys(noteID int64) (map[string]BurnKey, error) {
	rows, err := d.Query(`SELECT id, max_views, views FROM burn_keys WHERE note_id = `+burnNote, noteID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]BurnKey{}
	for rows.Next() {
		var b BurnKey
		if err := rows.Scan(&b.ID, &b.MaxViews, &b.Views); err != nil {
			return nil, err
		}
		out[b.ID] = b
	}
	return out, rows.Err()
}

// ---------- claiming and configs ----------

// Claim gives an ownerless note to a user (notes made before signing in).
// Claim puts a guest note into an account. The same account may also claim a
// note it already owns but whose blob is empty (made while its vault was
// closed): that seals the key into the vault at last, so the dashboard can
// open the note again. A note in another account is never moved.
// The note's fixed copies come along, also those whose note is gone: they carry
// the same owner key, which the caller has just proved.
func (d *DB) Claim(noteID, userID int64, blob string) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const free = ` AND (owner_id IS NULL OR (owner_id = ?1 AND owner_blob = ''))`
	if err := deleted(tx.Exec(`UPDATE notes SET owner_id = ?1, owner_blob = ?2 WHERE id = ?3`+free, userID, blob, noteID)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE notes SET owner_id = ?1, owner_blob = ?2
		WHERE frozen = 1 AND admin_hash = (SELECT admin_hash FROM notes WHERE id = ?3)`+free, userID, blob, noteID); err != nil {
		return err
	}
	return tx.Commit()
}

// NotesWithConfig lists notes whose config mentions key, for worker jobs.
func (d *DB) NotesWithConfig(key string) ([]Note, error) {
	rows, err := d.Query(`SELECT `+noteCols+` FROM notes n WHERE n.config LIKE ?`, `%"`+key+`"%`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Note
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// ResetChecks clears checklist ticks (recurring checklists).
func (d *DB) ResetChecks(noteID int64) error {
	_, err := d.Exec(`UPDATE notes SET checks = '{}', updated = ? WHERE id = ?`, now(), noteID)
	return err
}

// ---------- basic and encrypted notes ----------

// RenameLink gives a link of a note a new address: a name the owner chose,
// for a basic note. The old name is held for the account, so nobody else can
// take it the day after.
func (d *DB) RenameLink(noteID int64, from, to string) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := holdSlugs(tx, `l.note_id = ? AND l.token = ?`, noteID, from); err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE links SET token = ? WHERE note_id = ? AND token = ?`, to, noteID, from)
	if err != nil {
		if isUnique(err) {
			return ErrTaken
		}
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// ConvertBlockers names what a note carries that a change between basic and
// encrypted cannot take along, because it is stored in the note's own form:
// added lines, suggestions, a decoy, burn blocks, an inbox, sign-off marks.
func (d *DB) ConvertBlockers(noteID int64) ([]string, error) {
	var out []string
	for _, c := range []struct{ name, q string }{
		{"entries", `SELECT COUNT(*) FROM entries WHERE note_id = ?`},
		{"suggestions", `SELECT COUNT(*) FROM suggestions WHERE note_id = ?`},
		{"decoy", `SELECT COUNT(*) FROM decoys WHERE note_id = ?`},
		{"burn", `SELECT COUNT(*) FROM burn_keys WHERE note_id = ?`},
		{"inbox", `SELECT COUNT(*) FROM inboxes WHERE note_id = ?`},
		{"signatures", `SELECT COUNT(*) FROM signatures WHERE note_id = ?`},
		{"password", `SELECT COUNT(*) FROM notes WHERE id = ? AND password = 1`}, // its proof is made differently in each form
	} {
		var n int
		if err := d.QueryRow(c.q, noteID).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			out = append(out, c.name)
		}
	}
	return out, nil
}

// ConvertNote swaps a note between basic and encrypted with the new content
// the owner's browser prepared. Links, keys and settings stay as they are; the
// version history is dropped, because it is stored in the old form. A password
// goes with a change to basic. baseVersion guards against a save that landed
// in the meantime, folded (the ticks that content has taken in, nil from an
// older page) against a tick that did.
func (d *DB) ConvertNote(id, baseVersion int64, encrypted bool, content string, folded map[string]bool) (int64, error) {
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var ticks string
	if err := tx.QueryRow(`SELECT checks FROM notes WHERE id = ?`, id).Scan(&ticks); err != nil {
		return 0, err
	}
	var stored map[string]bool
	_ = json.Unmarshal([]byte(ticks), &stored)
	for i, on := range stored {
		if f, ok := folded[i]; !ok || f != on {
			return 0, ErrConflict
		}
	}
	var v int64
	err = tx.QueryRow(`UPDATE notes SET encrypted = ?, content = ?, version = version + 1, checks = '{}', updated = ?,
		password = CASE WHEN ? THEN password ELSE 0 END, salt = CASE WHEN ? THEN salt ELSE '' END
		WHERE id = ? AND version = ? AND frozen = 0 RETURNING version`,
		encrypted, content, now(), encrypted, encrypted, id, baseVersion).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrConflict
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM versions WHERE note_id = ?`, id); err != nil {
		return 0, err
	}
	// The keys of an inbox that was switched off are stored in the old form too. There are no messages left for them
	// (ConvertBlockers), and the next inbox gets a new pair.
	if _, err := tx.Exec(`DELETE FROM inbox_keys WHERE note_id = ?`, id); err != nil {
		return 0, err
	}
	return v, tx.Commit()
}

// ---------- reminder cards ----------

// DismissReminder records that a member hid a reminder card just now; hiding
// it again later moves the time forward.
func (d *DB) DismissReminder(userID int64, key string) error {
	_, err := d.Exec(`INSERT INTO reminders (user_id, key, dismissed_at) VALUES (?, ?, ?)
		ON CONFLICT(user_id, key) DO UPDATE SET dismissed_at = excluded.dismissed_at`, userID, key, now())
	return err
}

// ReminderDismissedAt is when the member last hid that card, 0 when never.
func (d *DB) ReminderDismissedAt(userID int64, key string) (int64, error) {
	var at int64
	err := d.QueryRow(`SELECT dismissed_at FROM reminders WHERE user_id = ? AND key = ?`, userID, key).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return at, err
}
