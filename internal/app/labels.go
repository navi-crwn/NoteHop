package app

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// Folders, tags and actions on many notes at once in My notes (dashboard.js).
//
// POST /api/me/notes/bulk {action, tokens, folder?, add_tags?, remove_tags?}
//   - action "label": move the notes to folder ("" takes them out of their folder; absent keeps it) and add or
//     remove tags. All or nothing: a note that would get more than db.MaxTags tags refuses the whole request.
//   - action "delete": delete the notes. The page waits for its Undo time before it sends this.
//
// Only the signed-in owner's notes are touched; a token for someone else's note, or one that opens nothing, is
// counted in "skipped" and left alone. Folder and tag names are plain text on the server, also for encrypted notes.

const (
	bulkMax      = 500
	folderMaxLen = 60
	tagMaxLen    = 32
)

func (a *App) apiBulk(w http.ResponseWriter, r *http.Request) {
	u := a.verifiedUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	var q struct {
		Action     string   `json:"action"`
		Tokens     []string `json:"tokens"`
		Folder     *string  `json:"folder"`
		AddTags    []string `json:"add_tags"`
		RemoveTags []string `json:"remove_tags"`
	}
	if !readJSON(w, r, &q, 64<<10) {
		return
	}
	if len(q.Tokens) == 0 || len(q.Tokens) > bulkMax {
		apiErr(w, http.StatusBadRequest, "err.bulk_count", "max", bulkMax)
		return
	}
	ids, err := a.db.OwnedNoteIDs(u.ID, q.Tokens)
	if err != nil {
		log.Printf("bulk: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.bulk_failed")
		return
	}
	skipped := len(q.Tokens) - len(ids)
	switch q.Action {
	case "label":
		c := db.LabelChange{}
		if q.Folder != nil {
			f, ok := cleanLabel(*q.Folder, folderMaxLen)
			if !ok {
				apiErr(w, http.StatusBadRequest, "err.folder_name", "max", folderMaxLen)
				return
			}
			c.Folder = &f
		}
		var ok bool
		if c.Add, ok = cleanTags(q.AddTags); !ok {
			apiErr(w, http.StatusBadRequest, "err.tag_name", "max", tagMaxLen)
			return
		}
		if c.Remove, ok = cleanTags(q.RemoveTags); !ok {
			apiErr(w, http.StatusBadRequest, "err.tag_name", "max", tagMaxLen)
			return
		}
		if err := a.db.ChangeLabels(ids, c); err != nil {
			if errors.Is(err, db.ErrTooManyTags) {
				apiErr(w, http.StatusBadRequest, "err.tags_too_many", "max", db.MaxTags)
				return
			}
			log.Printf("bulk label: %v", err)
			apiErr(w, http.StatusInternalServerError, "err.bulk_failed")
			return
		}
	case "delete":
		for i, id := range ids {
			if err := a.db.DeleteNote(id); err != nil && !errors.Is(err, db.ErrNotFound) {
				log.Printf("bulk delete: %v", err)
				a.dropGoneRooms()
				apiErr(w, http.StatusInternalServerError, "err.bulk_failed", "done", i)
				return
			}
		}
		a.dropGoneRooms()
	default:
		apiErr(w, http.StatusBadRequest, "err.bad_request")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "done": len(ids), "skipped": skipped})
}

// cleanLabel trims a folder or tag name and folds runs of spaces into one. It refuses control characters and
// names longer than max characters. "" is a valid answer (no folder).
func cleanLabel(s string, max int) (string, bool) {
	s = strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
	if utf8.RuneCountInString(s) > max || !utf8.ValidString(s) || strings.ContainsFunc(s, unicode.IsControl) {
		return "", false
	}
	return s, true
}

// cleanTags cleans each tag like cleanLabel; a leading "#" is dropped, empty tags are skipped and commas refused
// (the page splits typed text on them).
func cleanTags(in []string) ([]string, bool) {
	if len(in) > db.MaxTags {
		return nil, false
	}
	out := []string{}
	for _, t := range in {
		t, ok := cleanLabel(strings.TrimLeft(strings.TrimSpace(t), "#"), tagMaxLen)
		if !ok || strings.Contains(t, ",") {
			return nil, false
		}
		if t != "" {
			out = append(out, t)
		}
	}
	return out, true
}
