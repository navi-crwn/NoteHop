package app

import (
	"crypto/ecdh"
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (n note) adm() map[string]string {
	return map[string]string{"X-Admin": n.admin, "X-Write": n.write}
}

func (n note) vis() map[string]string { return map[string]string{"X-Write": n.write} }

func inboxPub() string {
	k, _ := ecdh.P256().GenerateKey(rand.Reader)
	return b64u.EncodeToString(k.PublicKey().Bytes())
}

func (c *client) inboxOn(n note, priv string) map[string]any {
	c.t.Helper()
	code, m, raw := c.do("POST", "/api/n/"+n.token+"/inbox", map[string]any{"pub": inboxPub(), "priv": strings.Repeat(priv, 60)}, n.adm())
	if code != 200 {
		c.t.Fatalf("inbox on: %d %s", code, raw)
	}
	return m
}

// Switching the inbox off and on again must not lose the key of the messages that are already there.
func TestInboxOffKeepsItsKey(t *testing.T) {
	_, _, c := newAppDB(t)
	n := c.create(nil)
	c.inboxOn(n, "s")
	first := strings.Repeat("s", 60)
	if code, _, _ := c.do("DELETE", "/api/n/"+n.token+"/inbox", nil, n.adm()); code != 200 {
		t.Fatalf("off: %d", code)
	}
	for who, h := range map[string]map[string]string{"owner": n.adm(), "reader": nil} {
		if _, m, _ := c.do("POST", "/api/n/"+n.token+"/open", nil, h); m["inbox_key"] != first || m["inbox"] != nil {
			t.Errorf("%s, inbox off: key %v, address %v", who, m["inbox_key"], m["inbox"])
		}
	}
	if m := c.inboxOn(n, "z"); m["inbox_key"] != first {
		t.Fatalf("on again: the key changed to %v", m["inbox_key"])
	}
	// The fixed copy holds the same messages.
	_, f, _ := c.do("POST", "/api/n/"+n.token+"/freeze", nil, n.adm())
	if _, m, _ := c.do("POST", "/api/n/"+f["token"].(string)+"/open", nil, nil); m["inbox_key"] != first {
		t.Fatalf("copy: %v", m["inbox_key"])
	}
	// A key found on a device opens old messages; the pair in use stays. Only the owner can add one.
	old := map[string]any{"pub": inboxPub(), "priv": strings.Repeat("o", 60)}
	if code, _, _ := c.do("POST", "/api/n/"+n.token+"/inbox/keys", old, n.vis()); code != 403 {
		t.Fatalf("a reader added a key: %d", code)
	}
	if code, _, raw := c.do("POST", "/api/n/"+n.token+"/inbox/keys", old, n.adm()); code != 200 {
		t.Fatalf("add old key: %d %s", code, raw)
	}
	if _, m, _ := c.do("POST", "/api/n/"+n.token+"/open", nil, nil); m["inbox_key"] != first || fmt.Sprint(m["inbox_old"]) != "["+strings.Repeat("o", 60)+"]" {
		t.Fatalf("after adding: %v %v", m["inbox_key"], m["inbox_old"])
	}
}

// The control center switches an inbox off (the owner cannot switch it on) and allows it again later: the messages it
// took in stay readable all the time, and the new ones open with the same key.
func TestInboxBlockedAndAllowedKeepsItsKey(t *testing.T) {
	srv, _, d := hopApp(t, Config{})
	c := newClient(t, srv)
	n := c.create(nil)
	c.inboxOn(n, "s")
	first := strings.Repeat("s", 60)
	x, _, _ := d.NoteByLink(n.token)
	act := func(action string) {
		t.Helper()
		if code, env := call(t, srv, "imperium", "POST", "/hop/content/note/"+strconv.FormatInt(x.ID, 10)+"/actions", map[string]any{"action": action, "reason": "spam"}); code != 200 {
			t.Fatalf("%s: %d %v", action, code, env)
		}
	}
	key := func() any {
		_, m, _ := c.do("POST", "/api/n/"+n.token+"/open", nil, nil)
		return m["inbox_key"]
	}
	act("disable_inbox")
	if key() != first {
		t.Fatal("blocked: the old messages lost their key")
	}
	if code, m, _ := c.do("POST", "/api/n/"+n.token+"/inbox", map[string]any{"pub": inboxPub(), "priv": strings.Repeat("z", 60), "fresh": true}, n.adm()); code != 403 || m["code"] != "err.inbox_blocked" {
		t.Fatalf("the owner switched a blocked inbox on: %d %v", code, m)
	}
	act("allow_inbox")
	if m := c.inboxOn(n, "z"); m["inbox_key"] != first || m["inbox"] == nil {
		t.Fatalf("allowed again: %v %v", m["inbox_key"], m["inbox"])
	}
}

func TestInboxStopsWithTheNote(t *testing.T) {
	_, d, c := newAppDB(t)
	n := c.create(map[string]any{"mode": "edit"})
	in := c.inboxOn(n, "s")["inbox"].(string)
	path := in[strings.Index(in, "/in/"):]
	x, _, _ := d.NoteByLink(n.token)
	cf := parseConfig(x.Config)
	cf.LockAt = time.Now().Unix() - 1
	d.SetConfig(x.ID, cf.String())
	res, err := http.Post(c.srv.URL+path, "text/plain", strings.NewReader("late"))
	if err != nil || res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusLocked {
		t.Fatalf("message after the closing date: %v %v", res.StatusCode, err)
	}
	if e, _ := d.Entries(x.ID); len(e) != 0 {
		t.Fatal("the message was added")
	}
}

func (c *client) sign(n note) string {
	c.t.Helper()
	code, s, raw := c.do("POST", "/api/n/"+n.token+"/signatures", map[string]any{"name": fakeCipher("Budi")}, n.vis())
	if code != 201 {
		c.t.Fatalf("sign: %d %s", code, raw)
	}
	return s["snapshot"].(string)
}

// A reader's signature makes a copy, and that copy has the limits of the note.
func TestSignedCopyFollowsTheNote(t *testing.T) {
	_, d, c := newAppDB(t)
	n := c.create(map[string]any{"sign_off": true, "expires_in": 3600, "max_views": 3})
	snap := c.sign(n)
	_, a, _ := c.do("GET", "/api/n/"+n.token, nil, nil)
	_, b, _ := c.do("GET", "/api/n/"+snap, nil, nil)
	if b["expires"] != a["expires"] || b["max_views"] != a["max_views"] {
		t.Fatalf("copy: expires %v views %v, note: %v %v", b["expires"], b["max_views"], a["expires"], a["max_views"])
	}
	for i, tok := range []string{snap, n.token, snap} {
		if code, _, raw := c.do("POST", "/api/n/"+tok+"/open", nil, nil); code != 200 {
			t.Fatalf("view %d: %d %s", i+1, code, raw)
		}
	}
	for _, tok := range []string{snap, n.token} {
		if code, _, _ := c.do("POST", "/api/n/"+tok+"/open", nil, nil); code != 404 {
			t.Fatalf("a fourth view of %s: %d", tok, code)
		}
	}

	// "Open later" and the list of networks, set before or after the signature.
	n = c.create(map[string]any{"sign_off": true})
	snap = c.sign(n)
	cfg := "/api/n/" + n.token + "/config"
	c.do("POST", cfg, map[string]any{"ip_allow": []string{"10.0.0.0/8"}}, n.adm())
	if code, m, _ := c.do("POST", "/api/n/"+snap+"/open", nil, nil); code != 403 || m["code"] != "err.ip_blocked" {
		t.Fatalf("copy from another network: %d %v", code, m)
	}
	c.do("POST", cfg, map[string]any{"ip_allow": []string{}, "open_at": time.Now().Unix() + 3600}, n.adm())
	if code, _, _ := c.do("POST", "/api/n/"+snap+"/open", nil, nil); code != http.StatusTooEarly {
		t.Fatalf("copy before the opening time: %d", code)
	}
	x, _, _ := d.NoteByLink(n.token)
	d.SetExpires(x.ID, time.Now().Unix()+60)
	if y, _, _ := d.NoteByLink(snap); y.Expires == 0 {
		t.Fatal("an end date set later did not reach the copy")
	}
}

func TestHistoryFollowsWhoMayRead(t *testing.T) {
	_, _, c := newAppDB(t)
	n := c.create(map[string]any{"mode": "edit"})
	c.do("PUT", "/api/n/"+n.token, map[string]any{"content": fakeCipher("v2"), "version": 1}, n.vis())
	for name, set := range map[string]map[string]any{
		"network": {"ip_allow": []string{"10.0.0.0/8"}, "open_at": 0},
		"later":   {"ip_allow": []string{}, "open_at": time.Now().Unix() + 3600},
	} {
		if code, _, raw := c.do("POST", "/api/n/"+n.token+"/config", set, n.adm()); code != 200 {
			t.Fatalf("%s: %d %s", name, code, raw)
		}
		for _, p := range []string{"/versions", "/versions/1"} {
			if code, m, _ := c.do("GET", "/api/n/"+n.token+p, nil, n.vis()); code != 403 && code != http.StatusTooEarly {
				t.Errorf("%s %s: %d %v", name, p, code, m)
			}
			if code, _, _ := c.do("GET", "/api/n/"+n.token+p, nil, n.adm()); code != 200 {
				t.Errorf("%s %s: closed for the owner: %d", name, p, code)
			}
		}
	}
}

// A guest's note and its copies go into the account together, and out of the server together.
func TestCopiesGoWithTheAccount(t *testing.T) {
	_, d, c := newAppDB(t)
	n := c.create(map[string]any{"sign_off": true})
	snap := c.sign(n)
	_, f, _ := c.do("POST", "/api/n/"+n.token+"/freeze", nil, n.adm())
	c.do("POST", "/api/register", map[string]string{"username": "guestno", "auth": key()}, nil)
	if code, _, raw := c.do("POST", "/api/n/"+n.token+"/claim", map[string]any{"owner_blob": fakeCipher("b")}, n.adm()); code != 200 {
		t.Fatalf("claim: %d %s", code, raw)
	}
	u, err := d.UserByName("guestno")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DeleteNotesByOwner(u.ID); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{n.token, snap, f["token"].(string)} {
		if _, _, err := d.NoteByLink(tok); err == nil {
			t.Errorf("%s survived the account", tok)
		}
	}
}

// A block that destroys itself has one count, wherever it is read.
func TestBurnBlockInACopySharesItsCount(t *testing.T) {
	_, _, c := newAppDB(t)
	bk := key()
	n := c.create(map[string]any{"burns": []map[string]any{{"id": "blk001", "key": bk, "max_views": 1}}})
	_, f, _ := c.do("POST", "/api/n/"+n.token+"/freeze", nil, n.adm())
	snap := f["token"].(string)
	if _, m, _ := c.do("POST", "/api/n/"+snap+"/burns/blk001/reveal", nil, n.vis()); m["key"] != bk {
		t.Fatalf("reveal in the copy: %v", m)
	}
	if code, _, _ := c.do("POST", "/api/n/"+n.token+"/burns/blk001/reveal", nil, n.vis()); code != 404 {
		t.Fatalf("one view allowed, a second one worked: %d", code)
	}
}

func TestTakedownTakesTheCopies(t *testing.T) {
	srv, _, d := hopApp(t, Config{})
	c := newClient(t, srv)
	down := func(tok string) map[string]any {
		t.Helper()
		x, _, err := d.NoteByLink(tok)
		if err != nil {
			t.Fatal(err)
		}
		code, env := call(t, srv, "imperium", "POST", "/hop/content/note/"+strconv.FormatInt(x.ID, 10)+"/actions", map[string]any{"action": "takedown", "reason": "spam"})
		if code != 200 {
			t.Fatalf("takedown: %d %v", code, env)
		}
		return data(env)
	}
	online := func(tok string) bool { _, _, err := d.NoteByLink(tok); return err == nil }
	freeze := func(n note) string {
		_, f, _ := c.do("POST", "/api/n/"+n.token+"/freeze", nil, n.adm())
		return f["token"].(string)
	}

	n := c.create(map[string]any{"slug": "iklan-obat", "mode": "edit"})
	one, two := freeze(n), freeze(n)
	if r := down(n.token); r["copies"].(float64) != 2 || online(n.token) || online(one) || online(two) {
		t.Fatalf("note: %v, copies online: %v %v", r, online(one), online(two))
	}

	// The reported link is a copy: the note with the same text goes too.
	n = c.create(map[string]any{"mode": "edit"})
	one, two = freeze(n), freeze(n)
	if r := down(one); r["original_id"] != nil || online(n.token) || online(two) {
		t.Fatalf("copy of an unchanged note: %v %v %v", r, online(n.token), online(two))
	}

	// The note changed since: its new text was not reported, so it stays and the answer names it.
	n = c.create(map[string]any{"mode": "edit"})
	one, two = freeze(n), freeze(n)
	c.do("PUT", "/api/n/"+n.token, map[string]any{"content": fakeCipher("other"), "version": 1}, n.adm())
	three := freeze(n)
	x, _, _ := d.NoteByLink(n.token)
	if r := down(one); r["original_id"] != strconv.FormatInt(x.ID, 10) || online(two) || !online(n.token) || !online(three) {
		t.Fatalf("copy of a changed note: %v, same text %v, note %v, newer copy %v", r, online(two), online(n.token), online(three))
	}
}

func TestWarningReachesTheCopies(t *testing.T) {
	srv, _, d := hopApp(t, Config{})
	c := newClient(t, srv)
	n := c.create(nil)
	_, f, _ := c.do("POST", "/api/n/"+n.token+"/freeze", nil, n.adm())
	x, _, _ := d.NoteByLink(n.token)
	call(t, srv, "imperium", "POST", "/hop/content/note/"+strconv.FormatInt(x.ID, 10)+"/actions", map[string]any{"action": "mark_nsfw", "reason": "18+"})
	if y, _, _ := d.NoteByLink(f["token"].(string)); y.ContentWarning == "" || y.ContentWarning == "none" {
		t.Fatalf("copy: %q", y.ContentWarning)
	}
}

// What the control center lists for a note must be what the note's action address accepts.
func TestNoteActionsInTheManifestWork(t *testing.T) {
	srv, _, d := hopApp(t, Config{})
	c := newClient(t, srv)
	_, env := call(t, srv, "imperium", "GET", "/hop/manifest", nil)
	raw := fmt.Sprint(env)
	for _, a := range []string{"mark_nsfw", "unmark_nsfw", "mark_sensitive"} {
		if !strings.Contains(raw, a) {
			t.Errorf("the manifest does not list %s", a)
		}
	}
	for _, a := range noteActions {
		n := c.create(nil)
		x, _, _ := d.NoteByLink(n.token)
		url := "/hop/content/note/" + strconv.FormatInt(x.ID, 10)
		if _, env := call(t, srv, "imperium", "GET", url, nil); !slices.Contains(data(env)["actions"].([]any), any(a)) {
			t.Errorf("%s is not offered on the note", a)
		}
		if code, env := call(t, srv, "imperium", "POST", url+"/actions", map[string]any{"action": a, "reason": "test"}); code != 200 {
			t.Errorf("%s: %d %v", a, code, env)
		}
	}
}

func TestConvertKeepsTicksAndRefusesPlainCopies(t *testing.T) {
	c := newClient(t, newTestApp(t))
	n := basic(c, map[string]any{"mode": "check", "content": `{"t":"","b":"- [ ] a\n- [ ] b"}`})
	url := "/api/n/" + n.token + "/convert"
	c.do("POST", "/api/n/"+n.token+"/checks", map[string]any{"index": 1, "checked": true}, n.vis())
	body := map[string]any{"to": "encrypted", "content": fakeCipher("x"), "version": 1}
	if code, m, _ := c.do("POST", url, body, n.adm()); code != 409 || m["code"] != "err.conflict" {
		t.Fatalf("a tick was thrown away: %d %v", code, m)
	}
	_, f, _ := c.do("POST", "/api/n/"+n.token+"/freeze", nil, n.adm())
	body["checks"] = map[string]bool{"1": true}
	if code, m, _ := c.do("POST", url, body, n.adm()); code != 409 || m["code"] != "err.convert_copies" {
		t.Fatalf("a readable copy stayed: %d %v", code, m)
	}
	c.do("DELETE", "/api/n/"+f["token"].(string), nil, n.adm())
	if code, m, _ := c.do("POST", url, body, n.adm()); code != 200 || m["encrypted"] != true {
		t.Fatalf("convert: %d %v", code, m)
	}
}
