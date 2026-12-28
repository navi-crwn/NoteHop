package db

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// ---------- names an account no longer has ----------

// NameHoldDays is how long a username stays reserved after a rename or a deletion. The account that had it may take
// it back at once; nobody else can.
const NameHoldDays = 90

// nameOwner is what is kept to recognise the account a name belonged to: a hash of its HOP ID, or its number here for a
// password account (which is dropped when the account goes, because the number can be given out again).
func nameOwner(ssoID string, userID int64) string {
	if ssoID == "" {
		return "u" + strconv.FormatInt(userID, 10)
	}
	h := sha256.Sum256([]byte("name-owner/" + ssoID))
	return hex.EncodeToString(h[:])
}

type queryer interface {
	execer
	QueryRow(query string, args ...any) *sql.Row
}

// nameHeld reports whether name was given up less than NameHoldDays ago by an account other than owner.
func nameHeld(q queryer, name, owner string) (bool, error) {
	var n int
	err := q.QueryRow(`SELECT COUNT(*) FROM old_names WHERE name = ? AND owner != ? AND at > ?`, name, owner, now()-NameHoldDays*86400).Scan(&n)
	return n > 0, err
}

// RenamedTo finds the account that used to have name, as long as nobody else has taken it.
func (d *DB) RenamedTo(name string) (*User, error) {
	return scanUser(d.QueryRow(`SELECT `+userCols+` FROM old_names o JOIN users u ON u.id = o.user_id WHERE o.name = ?`, name))
}

// OldNames lists the names an account gave up and nobody else has taken.
func (d *DB) OldNames(userID int64) []string {
	rows, err := d.Query(`SELECT name FROM old_names WHERE user_id = ? ORDER BY at DESC LIMIT 20`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out
}

// SetUsername renames an account and remembers the old name; ErrTaken when the new one is in use or held for its last
// owner. Recovery codes are not affected: each set keeps the salt it was made with.
func (d *DB) SetUsername(userID int64, username string) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var old, sso string
	if err := tx.QueryRow(`SELECT username, COALESCE(sso_id, '') FROM users WHERE id = ?`, userID).Scan(&old, &sso); err != nil {
		return err
	}
	owner := nameOwner(sso, userID)
	if held, err := nameHeld(tx, username, owner); err != nil {
		return err
	} else if held {
		return ErrTaken
	}
	if _, err := tx.Exec(`UPDATE users SET username = ? WHERE id = ?`, username, userID); isUnique(err) {
		return ErrTaken
	} else if err != nil {
		return err
	}
	if err := freeName(tx, username); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO old_names (name, user_id, owner, at) VALUES (?, ?, ?, ?)`, old, userID, owner, now()); err != nil {
		return err
	}
	return tx.Commit()
}

// freeName ends the record of a name that has an account again.
func freeName(q execer, name string) error {
	_, err := q.Exec(`DELETE FROM old_names WHERE name = ?`, name)
	return err
}

// ---------- what recovery codes were made with ----------

// auditedName is one record of the name an account had, from the control center's log.
type auditedName struct {
	at      int64
	name    string
	renamed bool // the name was new with this record
}

// fillRecoverySalts works out, for codes made before the salt was stored, which username they were made with. A
// password account's name never changes. A HOP ID account's name changes only with a profile from the hub, and each of
// those left a record in hop_audit with the name after it. When that does not settle it, every name known for the
// account is kept: the recover page tries them all and the security page asks for new codes.
func (d *DB) fillRecoverySalts() error {
	rows, err := d.Query(`SELECT u.id, u.username, COALESCE(u.sso_id, ''), u.email, MAX(r.created) FROM recovery_codes r JOIN users u ON u.id = r.user_id
		WHERE r.salt = '' AND r.names = '' GROUP BY u.id`)
	if err != nil {
		return err
	}
	type set struct {
		id               int64
		name, sso, email string
		created          int64
	}
	var sets []set
	for rows.Next() {
		var s set
		if err := rows.Scan(&s.id, &s.name, &s.sso, &s.email, &s.created); err != nil {
			rows.Close()
			return err
		}
		sets = append(sets, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, s := range sets {
		salt, names := s.name, []string{}
		if s.sso != "" {
			seen, err := d.auditedNames(s.sso)
			if err != nil {
				return err
			}
			salt, names = nameAt(s.name, s.created, seen)
			if salt == "" {
				names = append(names, MailName(s.email)) // the name an account got when the hub's did not fit
			}
		}
		list, _ := json.Marshal(cleanNames(names))
		if _, err := d.Exec(`UPDATE recovery_codes SET salt = ?, names = ? WHERE user_id = ? AND salt = '' AND names = ''`, salt, string(list), s.id); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) auditedNames(sso string) ([]auditedName, error) {
	rows, err := d.Query(`SELECT at, detail FROM hop_audit WHERE action IN ('event.profile.updated', 'profile.update') AND detail LIKE '%"username"%' ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []auditedName
	for rows.Next() {
		var at int64
		var detail string
		if err := rows.Scan(&at, &detail); err != nil {
			return nil, err
		}
		var v struct {
			Sub  string `json:"sub"`
			Name string `json:"username"`
			Kept *bool  `json:"username_kept"`
		}
		if json.Unmarshal([]byte(detail), &v) == nil && v.Sub == sso && v.Name != "" {
			out = append(out, auditedName{at: at, name: v.Name, renamed: v.Kept != nil && !*v.Kept})
		}
	}
	return out, rows.Err()
}

// nameAt is the name an account had at a moment, or "" and every name known for it when the records do not say.
func nameAt(current string, at int64, seen []auditedName) (string, []string) {
	name, sure := current, true
	for i := len(seen) - 1; i >= 0; i-- {
		e := seen[i]
		if e.at < at {
			name, sure = e.name, true
			break
		}
		// After the moment, or in the same second: the name before this record is the one it shows, unless it brought it.
		name, sure = e.name, !e.renamed
	}
	if sure {
		return name, nil
	}
	names := []string{current}
	for _, e := range seen {
		names = append(names, e.name)
	}
	return "", names
}

func cleanNames(in []string) []string {
	out := []string{}
	for _, n := range in {
		dup := n == ""
		for _, o := range out {
			dup = dup || o == n
		}
		if !dup && len(out) < 8 {
			out = append(out, n)
		}
	}
	return out
}

var notNameChar = regexp.MustCompile(`[^a-z0-9_]+`)

// MailName is the name NoteHop used to make from an e-mail address. No account gets one any more; it is only used to
// recognise the names that were made that way.
func MailName(email string) string {
	local, _, _ := strings.Cut(strings.ToLower(email), "@")
	base := strings.Trim(notNameChar.ReplaceAllString(local, "_"), "_")
	if len(base) > 24 {
		base = base[:24]
	}
	if len(base) < 3 {
		return ""
	}
	return base
}
