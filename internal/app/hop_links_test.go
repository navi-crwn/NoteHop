package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// All links of a note share one key. Somebody who got the read-only link has that key, so the name of the editing link
// is all that keeps them from changing the note: the control center is told that such a link exists, never its name.
func TestControlCenterNeverGetsAnEditingLink(t *testing.T) {
	srv, a, d := hopApp(t, Config{})
	u := ssoUser(t, srv, "31", "sari@example.com", nil)
	basic := func(title string) string {
		b, _ := json.Marshal(map[string]string{"t": title, "b": "isi"})
		return string(b)
	}
	mustID := func(token string) string {
		t.Helper()
		n, _, err := d.NoteByLink(token)
		if err != nil {
			t.Fatal(token, err)
		}
		return strconv.FormatInt(n.ID, 10)
	}

	// The editing link comes first, as it does for a note that was made to be written in together.
	both := u.create(map[string]any{"slug": "rahasia-ubah", "mode": "edit", "encrypted": false, "content": basic("Rencana bersama")})
	for name, mode := range map[string]string{"rencana-baca": "read", "rahasia-tambah": "append", "rahasia-centang": "check", "rahasia-saran": "suggest"} {
		if code, m, _ := u.do("POST", "/api/n/"+both.token+"/links", map[string]any{"mode": mode, "slug": name}, both.adm()); code != 201 {
			t.Fatalf("link %s: %d %v", name, code, m)
		}
	}
	only := u.create(map[string]any{"slug": "rahasia-saja", "mode": "edit", "encrypted": false, "content": basic("Hanya ubah")})
	enc := u.create(map[string]any{"mode": "edit"})
	secrets := []string{"rahasia-", enc.token, both.admin, both.write, only.admin, only.write, enc.admin, enc.write}

	// Why the name matters: it does nothing alone, and it does everything with the key of the read-only link.
	change := func(token string, h map[string]string, version int) int {
		code, _, _ := u.do("PUT", "/api/n/"+token, map[string]any{"content": basic("Rencana bersama"), "version": version}, h)
		return code
	}
	if a, b, c := change("rahasia-ubah", nil, 1), change("rencana-baca", both.vis(), 1), change("rahasia-ubah", both.vis(), 1); a != 403 || b != 403 || c != 200 {
		t.Fatalf("editing name alone %d, read-only link with the key %d, both %d", a, b, c)
	}

	// Copies of both notes, whose text differs from the note's by now, and reports about every kind of link.
	_, f, _ := u.do("POST", "/api/n/rahasia-ubah/freeze", nil, both.adm())
	copyBoth := f["token"].(string)
	_, f, _ = u.do("POST", "/api/n/rahasia-saja/freeze", nil, only.adm())
	copyOnly := f["token"].(string)
	for _, n := range []note{both, only} {
		if code, m, _ := u.do("PUT", "/api/n/"+n.token, map[string]any{"content": basic("Rencana baru"), "version": map[string]int{both.token: 2, only.token: 1}[n.token]}, n.adm()); code != 200 {
			t.Fatalf("change: %d %v", code, m)
		}
	}
	for _, token := range []string{"rahasia-ubah", "rencana-baca", "rahasia-saja", enc.token} {
		if code, m, _ := u.do("POST", "/api/n/"+token+"/report", map[string]any{"reason": "spam", "note": "lihat https://note.test/" + token + ", bukan rencana"}, nil); code != 201 {
			t.Fatalf("report %s: %d %v", token, code, m)
		}
	}

	ask := func(method, path string, body any) map[string]any {
		t.Helper()
		code, env := call(t, srv, "imperium", method, path, body)
		raw, _ := json.Marshal(env)
		if code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, code, raw)
		}
		for _, s := range secrets {
			if strings.Contains(string(raw), s) {
				t.Errorf("%s %s tells %q: %s", method, path, s, raw)
			}
		}
		return env
	}
	for _, path := range []string{"/hop/content?type=note", "/hop/content?q=rencana", "/hop/content?owner=31", "/hop/reports", "/hop/search?q=rencana",
		"/hop/search?q=rahasia-ubah", "/hop/search?q=rahasia-saja", "/hop/search?q=" + enc.token, "/hop/users", "/hop/users/31", "/hop/audit",
		"/hop/x/names", "/hop/x/realtime", "/hop/stats", "/hop/content/note/" + mustID(only.token), "/hop/content/note/" + mustID(copyBoth),
		"/hop/content/note/" + mustID(copyOnly), "/hop/content/note/" + mustID(enc.token)} {
		ask("GET", path, nil)
	}

	// What a moderator does get: the address for reading, and which other links there are.
	row := data(ask("GET", "/hop/content/note/"+mustID(both.token), nil))
	if row["url"] != "https://note.test/rencana-baca" {
		t.Errorf("url: %v", row["url"])
	}
	modes := map[string]any{}
	for _, l := range row["links"].([]any) {
		m := l.(map[string]any)
		modes[m["mode"].(string)] = m["token"]
	}
	if len(modes) != 5 || modes["read"] != "rencana-baca" || modes["edit"] != nil || modes["append"] != nil {
		t.Errorf("links: %v", row["links"])
	}
	if row := data(ask("GET", "/hop/content/note/"+mustID(only.token), nil)); row["url"] != "" || len(row["links"].([]any)) != 1 {
		t.Errorf("a note without a read-only link: %v", row)
	}
	if p := data(ask("GET", "/hop/content/note/"+mustID(copyBoth), nil))["parent"]; p != "rencana-baca" {
		t.Errorf("parent: %v", p)
	}
	if l := list(ask("GET", "/hop/search?q=rahasia-ubah", nil)); len(l) != 1 || l[0].(map[string]any)["url"] != "https://note.test/rencana-baca" {
		t.Errorf("search by a whole editing name finds the note: %v", l)
	}
	for _, r := range list(ask("GET", "/hop/reports", nil)) {
		m := r.(map[string]any)
		want := ""
		if m["note_id"] == mustID(both.token) {
			want = "rencana-baca"
		}
		if m["token"] != want || m["url"] != a.noteURL(want) || !strings.Contains(m["note"].(string), "bukan rencana") {
			t.Errorf("report: %v", m)
		}
	}

	// The search box must not be a way to guess an editing name letter by letter; the whole name still finds the note.
	for q, want := range map[string]int{"rahasia": 0, "rahasia-uba": 0, enc.token[:6]: 0, "rahasia-ubah": 1, enc.token: 1, "rencana-b": 1} {
		if l := list(ask("GET", "/hop/content?q="+q, nil)); len(l) != want {
			t.Errorf("q=%s: %d rows, want %d", q, len(l), want)
		}
	}

	// A takedown of a copy names the note it was made from, which is still online.
	res := data(ask("POST", "/hop/content/note/"+mustID(copyBoth)+"/actions", map[string]any{"action": "takedown"}))
	if res["original"] != "https://note.test/rencana-baca" || res["original_id"] != mustID(both.token) {
		t.Errorf("takedown of a copy: %v", res)
	}
	res = data(ask("POST", "/hop/content/note/"+mustID(copyOnly)+"/actions", map[string]any{"action": "takedown"}))
	if res["original"] != nil || res["original_id"] != mustID(only.token) {
		t.Errorf("takedown of a copy of a note without a read-only link: %v", res)
	}
	ask("GET", "/hop/audit", nil)

	// Once the note is gone its old link opens nothing, and the name is all a moderator has to go by.
	ask("POST", "/hop/content/note/"+mustID(only.token)+"/actions", map[string]any{"action": "delete"})
	_, env := call(t, srv, "imperium", "GET", "/hop/reports", nil)
	if raw, _ := json.Marshal(env); !strings.Contains(string(raw), `"token":"rahasia-saja","url":""`) && !strings.Contains(fmt.Sprint(env), "token:rahasia-saja") {
		t.Errorf("report about a note that is gone: %s", raw)
	}
}

// The page of a basic note whose owner is suspended answers "not found", so the control center has to know.
func TestControlCenterKnowsASuspendedOwner(t *testing.T) {
	srv, _, d := hopApp(t, Config{})
	u := ssoUser(t, srv, "32", "tono@example.com", nil)
	n := u.create(map[string]any{"slug": "iklan-obat"})
	u.do("POST", "/api/n/"+n.token+"/report", map[string]any{"reason": "spam"}, nil)
	x, _, _ := d.NoteByLink(n.token)
	id := strconv.FormatInt(x.ID, 10)
	look := func() (status, reportURL, searchURL any) {
		_, env := call(t, srv, "imperium", "GET", "/hop/content/note/"+id, nil)
		status = data(env)["owner"].(map[string]any)["status"]
		_, env = call(t, srv, "imperium", "GET", "/hop/content?owner=32", nil)
		if s := list(env)[0].(map[string]any)["owner"].(map[string]any)["status"]; s != status {
			t.Errorf("list says %v, the note itself %v", s, status)
		}
		_, env = call(t, srv, "imperium", "GET", "/hop/reports", nil)
		reportURL = list(env)[0].(map[string]any)["url"]
		_, env = call(t, srv, "imperium", "GET", "/hop/search?q="+n.token, nil)
		return status, reportURL, list(env)[0].(map[string]any)["url"]
	}
	const page = "https://note.test/iklan-obat"
	if s, r, q := look(); s != "active" || r != page || q != page {
		t.Fatalf("active owner: %v %v %v", s, r, q)
	}
	owner, err := d.UserBySSO("32")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`UPDATE users SET status = ? WHERE id = ?`, db.StatusSuspended, owner.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := u.do("GET", "/api/n/"+n.token, nil, nil); code != 404 {
		t.Fatalf("the page of a suspended owner: %d", code)
	}
	if s, r, q := look(); s != "suspended" || r != "" || q != "" {
		t.Fatalf("suspended owner: %v, report %v, search %v", s, r, q)
	}
}
