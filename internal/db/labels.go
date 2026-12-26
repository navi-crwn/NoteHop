package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// MaxTags is how many tags one note may carry.
const MaxTags = 10

// ErrTooManyTags means a change would give a note more than MaxTags tags.
var ErrTooManyTags = errors.New("too many tags")

func decodeTags(raw string) []string {
	tags := []string{}
	_ = json.Unmarshal([]byte(raw), &tags)
	return tags
}

// OwnedNoteIDs resolves link tokens to the ids of the notes they open, keeping only notes owned by userID.
// A token that opens nothing, or a note of someone else, is left out of the answer.
func (d *DB) OwnedNoteIDs(userID int64, tokens []string) ([]int64, error) {
	seen := map[int64]bool{}
	ids := []int64{}
	for _, t := range tokens {
		var id int64
		err := d.QueryRow(`SELECT n.id FROM links l JOIN notes n ON n.id = l.note_id WHERE l.token = ? AND n.owner_id = ?`, t, userID).Scan(&id)
		if err != nil {
			if isNoRows(err) {
				continue
			}
			return nil, err
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// LabelChange is one change to the folder and tags of a set of notes. Folder nil keeps each note's folder,
// "" takes the notes out of their folder. Tags are compared without regard to case.
type LabelChange struct {
	Folder *string
	Add    []string
	Remove []string
}

// ChangeLabels applies c to every note in ids, all or nothing: ErrTooManyTags leaves every note as it was.
func (d *DB) ChangeLabels(ids []int64, c LabelChange) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		folder, raw := "", "[]"
		err := tx.QueryRow(`SELECT folder, tags FROM note_labels WHERE note_id = ?`, id).Scan(&folder, &raw)
		if err != nil && !isNoRows(err) {
			return err
		}
		if c.Folder != nil {
			folder = *c.Folder
		}
		tags := applyTags(decodeTags(raw), c.Add, c.Remove)
		if len(tags) > MaxTags {
			return ErrTooManyTags
		}
		b, _ := json.Marshal(tags)
		if folder == "" && len(tags) == 0 {
			_, err = tx.Exec(`DELETE FROM note_labels WHERE note_id = ?`, id)
		} else {
			_, err = tx.Exec(`INSERT INTO note_labels (note_id, folder, tags) VALUES (?, ?, ?)
				ON CONFLICT(note_id) DO UPDATE SET folder = excluded.folder, tags = excluded.tags`, id, folder, string(b))
		}
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// applyTags removes, then adds, keeping the first spelling of a tag and the order the note had.
func applyTags(have, add, remove []string) []string {
	drop := map[string]bool{}
	for _, t := range remove {
		drop[strings.ToLower(t)] = true
	}
	out, seen := []string{}, map[string]bool{}
	for _, list := range [][]string{have, add} {
		for _, t := range list {
			k := strings.ToLower(t)
			if t == "" || seen[k] || (drop[k] && !containsFold(add, t)) {
				continue
			}
			seen[k] = true
			out = append(out, t)
		}
	}
	return out
}

func containsFold(list []string, t string) bool {
	for _, x := range list {
		if strings.EqualFold(x, t) {
			return true
		}
	}
	return false
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
