package app

import (
	"net/http"
	"strings"
	"testing"
)

// My notes can put many notes in a folder, tag them and delete them at once. Only the owner's own notes change,
// tags stay within the limit, and the list hands the folder and tags back.
func TestBulkFoldersTagsAndDelete(t *testing.T) {
	e := newRecheckEnv(t)
	a := e.member("7101", 3)
	b := e.member("7102", 1)
	labels := func(m *resetMember) map[string][2]any {
		_, res, raw := m.c.do("GET", "/api/me/notes", nil, nil)
		notes, _ := res["notes"].([]any)
		if notes == nil {
			t.Fatalf("list: %s", raw)
		}
		out := map[string][2]any{}
		for _, x := range notes {
			n := x.(map[string]any)
			out[n["token"].(string)] = [2]any{n["folder"], n["tags"]}
		}
		return out
	}
	bulk := func(m *resetMember, body map[string]any) (int, map[string]any) {
		code, res, _ := m.c.do("POST", "/api/me/notes/bulk", body, nil)
		return code, res
	}
	toks := []string{a.notes[0].token, a.notes[1].token, b.notes[0].token, "nosuchtoken"}
	code, res := bulk(a, map[string]any{"action": "label", "tokens": toks, "folder": "  Work   2026 ", "add_tags": []string{"#Budget", "q1"}})
	if code != http.StatusOK || res["done"] != float64(2) || res["skipped"] != float64(2) {
		t.Fatalf("label: %d %v", code, res)
	}
	got := labels(a)
	if f := got[a.notes[0].token][0]; f != "Work 2026" {
		t.Errorf("folder: %v", f)
	}
	if tags := got[a.notes[1].token][1].([]any); len(tags) != 2 || tags[0] != "Budget" || tags[1] != "q1" {
		t.Errorf("tags: %v", tags)
	}
	if f := got[a.notes[2].token][0]; f != "" {
		t.Errorf("a note that was not picked got folder %v", f)
	}
	if f := labels(b)[b.notes[0].token][0]; f != "" {
		t.Fatalf("another account's note was changed: %v", f)
	}

	// remove a tag in any case, keep the folder when none is given, take a note out of its folder
	if code, res := bulk(a, map[string]any{"action": "label", "tokens": toks[:1], "remove_tags": []string{"BUDGET"}}); code != 200 {
		t.Fatalf("remove tag: %d %v", code, res)
	}
	got = labels(a)
	if v := got[a.notes[0].token]; v[0] != "Work 2026" || len(v[1].([]any)) != 1 {
		t.Errorf("after removing a tag: %v", v)
	}
	empty := ""
	bulk(a, map[string]any{"action": "label", "tokens": toks[1:2], "folder": &empty})
	if v := labels(a)[a.notes[1].token]; v[0] != "" || len(v[1].([]any)) != 2 {
		t.Errorf("out of the folder: %v", v)
	}

	// refusals change nothing
	many := []string{}
	for i := 0; i < 9; i++ {
		many = append(many, "t"+string(rune('a'+i)))
	}
	if code, _ := bulk(a, map[string]any{"action": "label", "tokens": toks[:2], "add_tags": many}); code != http.StatusBadRequest {
		t.Errorf("more than 10 tags on a note: %d", code)
	}
	for name, body := range map[string]map[string]any{
		"long folder":    {"action": "label", "tokens": toks[:1], "folder": strings.Repeat("x", 61)},
		"comma in tag":   {"action": "label", "tokens": toks[:1], "add_tags": []string{"a,b"}},
		"control char":   {"action": "label", "tokens": toks[:1], "folder": "a\x07b"},
		"no tokens":      {"action": "label", "tokens": []string{}},
		"unknown action": {"action": "burn", "tokens": toks[:1]},
	} {
		if code, _ := bulk(a, body); code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, code)
		}
	}
	if v := labels(a)[a.notes[0].token]; len(v[1].([]any)) != 1 {
		t.Errorf("a refused change was applied: %v", v)
	}
	if code, _, _ := a.c.do("POST", "/api/me/notes/bulk", map[string]any{"action": "delete", "tokens": toks}, map[string]string{"Sec-Fetch-Site": "cross-site"}); code != http.StatusForbidden {
		t.Errorf("from another site: %d", code)
	}
	if code, _, _ := noRedirect(t, e.srv).do("POST", "/api/me/notes/bulk", map[string]any{"action": "delete", "tokens": toks}, nil); code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", code)
	}

	// delete: the owner's two notes go, the other account's note stays
	if code, res := bulk(a, map[string]any{"action": "delete", "tokens": toks}); code != 200 || res["done"] != float64(2) {
		t.Fatalf("delete: %d %v", code, res)
	}
	got = labels(a)
	if _, ok := got[a.notes[0].token]; ok || len(got) != 2 {
		t.Errorf("after delete the list has %d notes", len(got))
	}
	if _, ok := labels(b)[b.notes[0].token]; !ok {
		t.Fatal("another account's note was deleted")
	}
	var n int
	e.db.QueryRow(`SELECT COUNT(*) FROM note_labels`).Scan(&n)
	if n != 0 {
		t.Errorf("labels of deleted notes are left: %d", n)
	}
}
