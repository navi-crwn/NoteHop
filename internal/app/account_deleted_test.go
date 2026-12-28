package app

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// deletedEvent sends the hub's account.deleted as the hub words it: sub, hop_id, the address and the file lists.
func deletedEvent(t *testing.T, e *recheckEnv, id, sub string) (int, map[string]any) {
	t.Helper()
	return call(t, e.srv, "helink", "POST", "/hop/events", map[string]any{"id": id, "type": "account.deleted", "at": "2026-12-28T00:00:00Z",
		"data": map[string]any{"sub": sub, "hop_id": sub, "email": "gone@example.com", "qr_codes": []string{}, "bio_uploads": []string{"avatars/x.png"}}})
}

// rowsOf counts what still names an account, table by table.
func rowsOf(t *testing.T, d *db.DB, id int64) map[string]int {
	t.Helper()
	out := map[string]int{}
	for name, q := range map[string]string{
		"users":          `SELECT COUNT(*) FROM users WHERE id = ?`,
		"notes":          `SELECT COUNT(*) FROM notes WHERE owner_id = ?`,
		"sessions":       `SELECT COUNT(*) FROM sessions WHERE user_id = ?`,
		"margins":        `SELECT COUNT(*) FROM margins WHERE user_id = ?`,
		"recovery_codes": `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ?`,
		"reminders":      `SELECT COUNT(*) FROM reminders WHERE user_id = ?`,
		"files":          `SELECT COUNT(*) FROM files WHERE owner_id = ?`,
		"slug_holds":     `SELECT COUNT(*) FROM slug_holds WHERE owner_id = ?`,
		"admin_seeds":    `SELECT COUNT(*) FROM admin_seeds WHERE user_id = ?`,
	} {
		var n int
		if err := d.QueryRow(q, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			out[name] = n
		}
	}
	return out
}

func count(t *testing.T, d *db.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := d.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// account.deleted leaves nothing of the account: notes with folders and attachments, the vault, margins, recovery
// codes, unfinished uploads and sessions. Another member and a note that belongs to somebody else are untouched.
func TestAccountDeletedLeavesNothing(t *testing.T) {
	e := newRecheckEnv(t)
	other := e.member("9002", 1)
	m := e.member("9001", 2)
	id := m.user.ID
	if code, body, _ := m.c.do("POST", "/api/me/notes/bulk", map[string]any{"action": "label", "tokens": []string{m.notes[0].token, m.basic.token}, "folder": "Kerja", "add_tags": []string{"penting"}}, nil); code != 200 {
		t.Fatalf("label: %d %v", code, body)
	}
	if _, err := e.db.Exec(`INSERT INTO reminders (user_id, key, dismissed_at) VALUES (?, 'recovery-codes', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.SeedAdmins([]string{m.user.Username}); err != nil {
		t.Fatal(err)
	}
	add := func(fid, token string) {
		n, _, err := e.db.NoteByLink(token)
		if err != nil {
			t.Fatal(err)
		}
		f := db.File{ID: fid, Size: 4, Data: []byte("data"), Created: time.Now().Unix(), Expires: time.Now().Add(time.Hour).Unix(), Scope: "note:" + strconv.FormatInt(n.ID, 10), OwnerID: id}
		if ok, err := e.db.AddFileFor(f, 0, 0); err != nil || !ok {
			t.Fatalf("file: %v %v", ok, err)
		}
	}
	add("own-file", m.notes[0].token)
	add("guest-file", other.basic.token) // added to somebody else's note: it stays there
	labels := count(t, e.db, `SELECT COUNT(*) FROM note_labels`)
	ticket := e.app.tickets.put(id, 0)

	code, env := deletedEvent(t, e, "del-1", "9001")
	if code != 200 || data(env)["purged"] != true {
		t.Fatalf("account.deleted: %d %v", code, env)
	}
	if left := rowsOf(t, e.db, id); len(left) != 0 {
		t.Errorf("rows that still name the deleted account: %v", left)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM note_labels`); n != labels-2 {
		t.Errorf("folders and tags of the deleted notes: %d rows, want %d", n, labels-2)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM files WHERE id IN ('own-file', 'draft-9001')`); n != 0 {
		t.Errorf("%d attachment(s) of the deleted account are still stored", n)
	}
	if n := count(t, e.db, `SELECT COUNT(*) FROM files WHERE id = 'guest-file' AND owner_id = 0`); n != 1 {
		t.Error("a file in somebody else's note must stay, without an owner")
	}
	if _, ok := e.app.tickets.take(ticket); ok {
		t.Error("a recovery the account had started still works")
	}
	for _, tok := range []string{m.notes[0].token, m.notes[1].token, m.basic.token} {
		if code, _, _ := newClient(t, e.srv).do("GET", "/api/n/"+tok, nil, nil); code != http.StatusNotFound {
			t.Errorf("note %s: %d", tok, code)
		}
	}
	if code, _, _ := m.c.do("GET", "/api/me", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("the deleted account's session: %d", code)
	}
	// The other member keeps everything.
	if code, _, _ := other.c.do("GET", "/api/n/"+other.notes[0].token, nil, nil); code != 200 {
		t.Errorf("another member's note: %d", code)
	}
	if left := rowsOf(t, e.db, other.user.ID); left["notes"] != 2 || left["files"] != 1 || left["margins"] != 1 {
		t.Errorf("another member lost something: %v", left)
	}
	// Sent twice with a new id (the hub calls more than once): acknowledged, nothing to do.
	if code, env := deletedEvent(t, e, "del-2", "9001"); code != 200 || data(env)["ignored"] != true {
		t.Errorf("again: %d %v", code, env)
	}
}

// SQLite gives the id of the last deleted account to the next one. A new account that takes the old name and gets the
// old number must not become an admin through NOTEHOP_ADMINS.
func TestDeletedAdminNameGrantsNothing(t *testing.T) {
	e := newRecheckEnv(t)
	m := e.member("9100", 0)
	name := m.user.Username
	if _, err := e.db.SeedAdmins([]string{name}); err != nil {
		t.Fatal(err)
	}
	if code, env := deletedEvent(t, e, "del-a", "9100"); code != 200 {
		t.Fatalf("account.deleted: %d %v", code, env)
	}
	// The name is held for a while; this is about the day it is free again.
	if _, err := e.db.Exec(`UPDATE old_names SET at = 1`); err != nil {
		t.Fatal(err)
	}
	u, err := e.db.CreateUser(name, "h")
	if err != nil {
		t.Fatal(err)
	}
	if u.ID != m.user.ID {
		t.Skipf("the id was not reused (%d, %d)", u.ID, m.user.ID)
	}
	if _, err := e.db.SeedAdmins([]string{name}); err != nil {
		t.Fatal(err)
	}
	if u, _ = e.db.UserByID(u.ID); u.Role != db.RoleUser {
		t.Fatalf("a new account with a deleted admin's name got the role %q", u.Role)
	}
}

// A password account that was linked to a HOP ID goes with that HOP ID, notes included.
func TestAccountDeletedLinkedPasswordAccount(t *testing.T) {
	e := newRecheckEnv(t)
	c := noRedirect(t, e.srv)
	if code, m, _ := c.do("POST", "/api/register", map[string]any{"username": "rina_lama", "auth": key()}, nil); code != 201 {
		t.Fatalf("register: %d %v", code, m)
	}
	n := c.create(nil)
	u, _ := e.db.UserByName("rina_lama")
	if err := e.db.LinkSSO(u.ID, "9200", "rina@example.com", "Rina", "check", "wrap"); err != nil {
		t.Fatal(err)
	}
	if code, env := deletedEvent(t, e, "del-l", "9200"); code != 200 || data(env)["purged"] != true {
		t.Fatalf("account.deleted: %d %v", code, env)
	}
	if _, err := e.db.UserByName("rina_lama"); err != db.ErrNotFound {
		t.Errorf("the linked account is still here: %v", err)
	}
	if left := rowsOf(t, e.db, u.ID); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	if code, _, _ := newClient(t, e.srv).do("GET", "/api/n/"+n.token, nil, nil); code != http.StatusNotFound {
		t.Errorf("its note: %d", code)
	}
}

// An event this app has no use for is acknowledged, so the hub does not retry it and does not count a failure.
func TestUnknownEventsAreAcknowledged(t *testing.T) {
	e := newRecheckEnv(t)
	m := e.member("9300", 1)
	for i, payload := range []any{
		map[string]any{"sub": "9300", "hop_id": "9300", "token_hashes": []string{strings.Repeat("a", 64)}},
		map[string]any{"sub": "9300", "hop_id": "9300", "token_hashes": []string{}},
		map[string]any{"sub": "nobody", "token_hashes": []string{}},
		nil,
	} {
		code, env := call(t, e.srv, "helink", "POST", "/hop/events", map[string]any{"id": "tok-" + strconv.Itoa(i), "type": "api_tokens.revoked", "at": "2026-12-28T00:00:00Z", "data": payload})
		if code != 200 || env["ok"] != true || data(env)["ignored"] != true {
			t.Errorf("api_tokens.revoked %d: %d %v", i, code, env)
		}
	}
	if code, _, _ := m.c.do("GET", "/api/me", nil, nil); code != 200 {
		t.Errorf("api_tokens.revoked must not sign anybody out: %d", code)
	}
	if left := rowsOf(t, e.db, m.user.ID); left["notes"] != 2 {
		t.Errorf("api_tokens.revoked changed the account: %v", left)
	}
}

// A report stays after its note is gone, and the note's number may go to the next note. Taking down the old report
// must not delete that new note.
func TestReportTakedownSparesANewNote(t *testing.T) {
	e := newRecheckEnv(t)
	m := e.member("9400", 0)
	old, _, err := e.db.NoteByLink(m.basic.token)
	if err != nil {
		t.Fatal(err)
	}
	rep := &db.Report{NoteID: old.ID, Token: m.basic.token, Reason: "spam", IPHash: "x"}
	if err := e.db.AddReport(rep); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE reports SET created = created - 60`); err != nil {
		t.Fatal(err)
	}
	deletedEvent(t, e, "del-r", "9400")
	fresh := &db.Note{OwnerID: sql.NullInt64{}, Content: `{"t":"","b":"baru"}`, AdminHash: "a", WriteHash: "w"}
	if err := e.db.CreateNote(fresh, &db.Link{Token: "NewNoteToken", Mode: "read"}); err != nil {
		t.Fatal(err)
	}
	if fresh.ID != old.ID {
		t.Skip("the id was not reused")
	}
	code, env := call(t, e.srv, "imperium", "POST", "/hop/reports/"+strconv.FormatInt(rep.ID, 10)+"/actions", map[string]any{"action": "takedown"})
	if code != 200 || data(env)["deleted"] != false {
		t.Errorf("takedown of an old report: %d %v", code, env)
	}
	if _, _, err := e.db.NoteByLink("NewNoteToken"); err != nil {
		t.Errorf("a note made after the report was taken down: %v", err)
	}
}
