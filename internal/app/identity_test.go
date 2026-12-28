package app

import (
	"crypto/ecdh"
	crand "crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

type hubSide struct {
	t *testing.T
	e *recheckEnv
	n int
}

func newHubSide(t *testing.T) *hubSide { return &hubSide{t: t, e: newRecheckEnv(t)} }

// event sends one account event with the time the hub made it.
func (h *hubSide) event(typ string, at time.Time, d map[string]any) (int, map[string]any) {
	h.t.Helper()
	h.n++
	b := map[string]any{"id": fmt.Sprintf("id-%d", h.n), "type": typ, "data": d}
	if !at.IsZero() {
		b["at"] = at.Format(time.RFC3339)
	}
	code, env := call(h.t, h.e.srv, "helink", "POST", "/hop/events", b)
	out, _ := env["data"].(map[string]any)
	return code, out
}

// ticket signs somebody in with a ticket as the hub makes it.
func (h *hubSide) ticket(c *client, t ssoTicket) int {
	h.t.Helper()
	t.State = ssoStart(h.t, c, "/")
	t.Jti, t.Iat, t.Exp = randToken(16), time.Now().Unix(), time.Now().Unix()+120
	code, _ := ssoCallback(h.t, c, signTicket(t, testSecret))
	return code
}

func (h *hubSide) user(sub string) *db.User {
	h.t.Helper()
	u, err := h.e.db.UserBySSO(sub)
	if err != nil {
		h.t.Fatal(err)
	}
	return u
}

func proofs(n int) (p []string, codes []map[string]string) {
	for i := 0; i < n; i++ {
		p = append(p, key())
		codes = append(codes, map[string]string{"proof": p[i], "wrap": strings.Repeat("w", 59) + string(rune('a'+i))})
	}
	return p, codes
}

func recoverSalts(t *testing.T, c *client) (salts []string, page string) {
	t.Helper()
	page = pageOf(t, c, "/recover")
	m := regexp.MustCompile(`data-salts="([^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		return nil, page
	}
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &salts); err != nil {
		t.Fatal(err)
	}
	return salts, page
}

// Recovery codes outlive a rename: the server keeps what they were made with and tells only the account itself.
func TestRecoveryCodesSurviveARename(t *testing.T) {
	h := newHubSide(t)
	c := h.e.c
	if code := h.ticket(c, ssoTicket{Sub: "42", Username: "budi", Email: "b@example.com", Status: "active"}); code != 303 {
		t.Fatal(code)
	}
	check := key()
	if code, m, _ := c.do("POST", "/api/vault", map[string]any{"check": check}, nil); code >= 300 {
		t.Fatalf("vault: %d %v", code, m)
	}
	p, codes := proofs(8)
	if code, m, _ := c.do("POST", "/api/me/recovery", map[string]any{"current": check, "salt": "budi", "codes": codes}, nil); code != 400 {
		t.Errorf("codes made with a name that can change were accepted: %d %v", code, m)
	}
	if code, m, _ := c.do("POST", "/api/me/recovery", map[string]any{"current": check, "salt": "sub/42", "codes": codes}, nil); code != 200 || m["unsure"] != false {
		t.Fatalf("new codes: %d %v", code, m)
	}
	if code, d := h.event("profile.updated", time.Now(), map[string]any{"sub": "42", "username": "budi.baru", "email": "b@example.com"}); code != 200 || d["username"] != "budi.baru" {
		t.Fatalf("rename: %d %v", code, d)
	}
	if salts, _ := recoverSalts(t, c); len(salts) != 1 || salts[0] != "sub/42" {
		t.Errorf("recover page tries %v, want the HOP ID", salts)
	}
	// The page sends one proof for each value it tries; the answer says which one fitted.
	code, m, _ := c.do("POST", "/api/recover", map[string]any{"username": "", "proofs": []string{key(), p[3], key()}}, nil)
	if w, _ := m["wrap"].(string); code != 200 || m["match"] != float64(1) || !strings.HasSuffix(w, "d") {
		t.Fatalf("recover: %d %v", code, m)
	}
	if code, _, _ := c.do("POST", "/api/recover", map[string]any{"username": "", "proofs": make([]string, 11)}, nil); code != 400 {
		t.Errorf("more proofs than the page ever sends: %d", code)
	}

	// A page opened before the update: it sends no salt, and mixed in the name it was opened with.
	p, codes = proofs(8)
	if code, m, _ := c.do("POST", "/api/me/recovery", map[string]any{"current": check, "codes": codes}, nil); code != 200 || m["unsure"] != true {
		t.Fatalf("codes from an older page: %d %v", code, m)
	}
	h.event("profile.updated", time.Now(), map[string]any{"sub": "42", "username": "budi3", "email": "b@example.com"})
	salts, page := recoverSalts(t, c)
	if len(salts) != 2 || salts[0] != "budi.baru" || !strings.Contains(page, `id="old-name"`) {
		t.Errorf("older codes after a rename: tries %v", salts)
	}
	if code, _, _ := c.do("POST", "/api/recover", map[string]any{"username": "", "proof": p[0]}, nil); code != 200 {
		t.Errorf("an older recover page: %d", code)
	}
	// Nobody else is told anything.
	if salts, page := recoverSalts(t, newClient(t, h.e.srv)); salts != nil || strings.Contains(page, "budi") {
		t.Errorf("a visitor sees %v", salts)
	}
}

// Linking a HOP ID and the rename that follows leave a password account's codes as they are.
func TestRecoveryCodesSurviveLinking(t *testing.T) {
	h := newHubSide(t)
	c := h.e.c
	auth := key()
	if code, m, _ := c.do("POST", "/api/register", map[string]any{"username": "rina", "auth": auth}, nil); code >= 300 {
		t.Fatalf("register: %d %v", code, m)
	}
	p, codes := proofs(8)
	if code, m, _ := c.do("POST", "/api/me/recovery", map[string]any{"current": auth, "salt": "rina", "codes": codes}, nil); code != 200 || m["unsure"] != false {
		t.Fatalf("codes: %d %v", code, m)
	}
	u, _ := h.e.db.UserByName("rina")
	if err := h.e.db.LinkSSO(u.ID, "77", "r@example.com", "Rina", "check", strings.Repeat("v", 60)); err != nil {
		t.Fatal(err)
	}
	c = noRedirect(t, h.e.srv)
	if code := h.ticket(c, ssoTicket{Sub: "77", Username: "rina.putri", Email: "r@example.com", Status: "active"}); code != 303 {
		t.Fatal(code)
	}
	if got := h.user("77").Username; got != "rina.putri" {
		t.Errorf("name after signing in: %q", got)
	}
	if salts, _ := recoverSalts(t, c); len(salts) != 2 || salts[0] != "rina" {
		t.Errorf("recover page tries %v, want the name the codes were made with first", salts)
	}
	if code, _, _ := c.do("POST", "/api/recover", map[string]any{"username": "", "proofs": []string{p[0], key()}}, nil); code != 200 {
		t.Errorf("recover: %d", code)
	}
}

// A name never comes from the e-mail address, and one that did is replaced without breaking its links.
func TestNamesNeverComeFromTheAddress(t *testing.T) {
	h := newHubSide(t)
	for sub, c := range map[string]struct{ hub, want string }{
		"1": {"rani.putri", `^rani\.putri$`}, "2": {"a-b_c", `^a-b_c$`}, "3": {"", `^user_[a-z0-9]{6}$`}, "4": {"admin", `^user_[a-z0-9]{6}$`},
		"5": {"bad..name", `^user_[a-z0-9]{6}$`},
	} {
		h.ticket(noRedirect(t, h.e.srv), ssoTicket{Sub: sub, Username: c.hub, Email: "private.address@example.com", Status: "active"})
		if got := h.user(sub).Username; !regexp.MustCompile(c.want).MatchString(got) {
			t.Errorf("hub name %q gives %q, want %s", c.hub, got, c.want)
		}
	}
	// An account from before, with a public note.
	c := noRedirect(t, h.e.srv)
	h.ticket(c, ssoTicket{Sub: "9", Username: "temp", Email: "sari.private@example.com", Status: "active"})
	if _, err := h.e.db.Exec(`UPDATE users SET username = 'sari_private' WHERE sso_id = '9'`); err != nil {
		t.Fatal(err)
	}
	n := c.create(map[string]any{"encrypted": false, "content": `{"t":"Recipe","b":"x"}`})
	if code, m, _ := c.do("POST", "/api/n/"+n.token+"/config", map[string]any{"profile": true}, map[string]string{"X-Admin": n.admin}); code != 200 {
		t.Fatalf("list on the profile: %d %v", code, m)
	}
	get := func(path string) (int, string) {
		t.Helper()
		res, err := noRedirect(t, h.e.srv).hc.Get(h.e.srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode, res.Header.Get("Location")
	}
	h.ticket(noRedirect(t, h.e.srv), ssoTicket{Sub: "9", Username: "sari.dewi", Email: "sari.private@example.com", Status: "active"})
	if code, loc := get("/@sari_private"); code != http.StatusFound || loc != "/@sari.dewi" {
		t.Errorf("the old address: %d %q", code, loc)
	}
	if code, _ := get("/@sari.dewi"); code != 200 {
		t.Errorf("the new address: %d", code)
	}
	// "Say who made what I share" off at the hub: no page, under either name.
	h.event("profile.updated", time.Now(), map[string]any{"sub": "9", "username": "sari.dewi", "email": "sari.private@example.com", "show_owner": false})
	for _, p := range []string{"/@sari.dewi", "/@sari_private"} {
		if code, loc := get(p); code != 404 {
			t.Errorf("%s with the setting off: %d %q", p, code, loc)
		}
	}
	// A hub that does not send the setting changes nothing about it.
	h.event("profile.updated", time.Now(), map[string]any{"sub": "9", "username": "sari.dewi", "email": "sari.private@example.com"})
	if h.user("9").ShowOwner {
		t.Error("a profile without the setting switched it on")
	}
	h.event("profile.updated", time.Now(), map[string]any{"sub": "9", "username": "sari.dewi", "show_owner": true})
	if code, _ := get("/@sari.dewi"); code != 200 {
		t.Errorf("with the setting on again: %d", code)
	}
	// The hub's name is taken here: the name made from the address still goes.
	if _, err := h.e.db.Exec(`UPDATE users SET username = 'private_address' WHERE sso_id = '3'`); err != nil {
		t.Fatal(err)
	}
	h.event("profile.updated", time.Now(), map[string]any{"sub": "3", "username": "sari.dewi", "email": "private.address@example.com"})
	if got := h.user("3").Username; !strings.HasPrefix(got, "user_") {
		t.Errorf("a name made from the address stayed: %q", got)
	}
}

// Events arrive late and out of order: the newest by the hub's clock counts, and signing in repairs a missed one.
func TestEventsApplyInTheHubsOrder(t *testing.T) {
	h := newHubSide(t)
	who := ssoTicket{Sub: "42", Username: "budi", Email: "b@example.com", Status: "active"}
	h.ticket(h.e.c, who)
	t0 := time.Now().Add(-time.Hour)
	h.e.db.Exec(`UPDATE users SET status_at = 0, profile_at = 0`)
	status := func(s string, at time.Time) (int, map[string]any) {
		return h.event("account.status", at, map[string]any{"sub": "42", "status": s})
	}
	status("active", t0.Add(10*time.Minute))
	if code, d := status("suspended", t0); code != 200 || d["ignored"] != true || h.user("42").Status != db.StatusActive {
		t.Errorf("a late, older suspension: %d %v, account %s", code, d, h.user("42").Status)
	}
	status("suspended", t0.Add(20*time.Minute))
	if code, _ := h.event("profile.updated", t0.Add(30*time.Minute), map[string]any{"sub": "42", "username": "budi", "name": "New", "status": "active"}); code != 200 || h.user("42").Status != db.StatusSuspended {
		t.Errorf("a profile lifted a suspension: %d, account %s", code, h.user("42").Status)
	}
	if code, _ := call(t, h.e.srv, "helink", "POST", "/hop/profile", map[string]any{"sub": "42", "status": "active"}); code != 200 || h.user("42").Status != db.StatusSuspended {
		t.Errorf("a pushed profile lifted a suspension: %d", code)
	}
	name := h.user("42").DisplayName
	if code, d := h.event("profile.updated", t0, map[string]any{"sub": "42", "username": "budi", "name": "Old"}); code != 200 || d["ignored"] != true || h.user("42").DisplayName != name {
		t.Errorf("an older profile: %d %v, name %q", code, d, h.user("42").DisplayName)
	}
	// The missed "active" is repaired by a ticket the hub signs now.
	if code := h.ticket(noRedirect(t, h.e.srv), who); code != 303 || h.user("42").Status != db.StatusActive {
		t.Errorf("sign-in with an active ticket: %d, account %s", code, h.user("42").Status)
	}
	// A suspension made after the ticket stays, although the ticket can still be used.
	status("suspended", time.Now().Add(time.Minute))
	if code := h.ticket(noRedirect(t, h.e.srv), who); code != 403 || h.user("42").Status != db.StatusSuspended {
		t.Errorf("a ticket from before the suspension: %d, account %s", code, h.user("42").Status)
	}
	h.e.db.Exec(`UPDATE users SET status = 'active'`)
	// No time: applied as it comes.
	status("suspended", time.Time{})
	if h.user("42").Status != db.StatusSuspended {
		t.Error("an event without a time was left out")
	}
	// Recorded only when it was applied: a database error is answered 5xx, and the retry works.
	ev := map[string]any{"id": "retry", "type": "account.status", "at": time.Now().Add(9 * time.Hour).Format(time.RFC3339), "data": map[string]any{"sub": "42", "status": "active"}}
	if _, err := h.e.db.Exec(`CREATE TRIGGER broken BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
		t.Fatal(err)
	}
	if code, _ := call(t, h.e.srv, "helink", "POST", "/hop/events", ev); code < 500 {
		t.Errorf("a database error answers %d", code)
	}
	h.e.db.Exec(`DROP TRIGGER broken`)
	if code, env := call(t, h.e.srv, "helink", "POST", "/hop/events", ev); code != 200 || data(env)["duplicate"] != nil || h.user("42").Status != db.StatusActive {
		t.Errorf("the retry: %d %v", code, env)
	}
	if _, env := call(t, h.e.srv, "helink", "POST", "/hop/events", ev); data(env)["duplicate"] != true {
		t.Errorf("a third delivery: %v", env)
	}
}

// A suspended person's basic notes and /@name are gone until the account is active again; encrypted notes stay.
func TestSuspendedOwnersPublicNotes(t *testing.T) {
	h := newHubSide(t)
	c := h.e.c
	h.ticket(c, ssoTicket{Sub: "42", Username: "budi", Email: "b@example.com", Status: "active"})
	pub := c.create(map[string]any{"encrypted": false, "content": `{"t":"Menu","b":"[1]"}`})
	c.do("POST", "/api/n/"+pub.token+"/config", map[string]any{"profile": true}, map[string]string{"X-Admin": pub.admin})
	enc := c.create(nil)
	guest := newClient(t, h.e.srv)
	want := func(when string, public int) {
		t.Helper()
		for _, p := range []string{"/@budi", "/" + pub.token, "/raw/" + pub.token, "/api/n/" + pub.token} {
			if code, _, _ := guest.do("GET", p, nil, nil); code != public {
				t.Errorf("%s: %s answers %d, want %d", when, p, code, public)
			}
		}
		if code, _, _ := guest.do("POST", "/api/n/"+pub.token+"/open", map[string]any{}, nil); code != public {
			t.Errorf("%s: open answers %d, want %d", when, code, public)
		}
		for _, p := range []string{"/" + enc.token, "/api/n/" + enc.token} {
			if code, _, _ := guest.do("GET", p, nil, nil); code != 200 {
				t.Errorf("%s: the encrypted note %s answers %d", when, p, code)
			}
		}
	}
	want("active", 200)
	h.event("account.status", time.Time{}, map[string]any{"sub": "42", "status": "suspended"})
	want("suspended", 404)
	h.event("account.status", time.Time{}, map[string]any{"sub": "42", "status": "active"})
	want("active again", 200)
}

// An inbox the control center switched off stays off, whatever the owner does.
func TestInboxStaysOff(t *testing.T) {
	h := newHubSide(t)
	c := h.e.c
	h.ticket(c, ssoTicket{Sub: "42", Username: "budi", Email: "b@example.com", Status: "active"})
	n := c.create(nil)
	var id int64
	if err := h.e.db.QueryRow(`SELECT note_id FROM links WHERE token = ?`, n.token).Scan(&id); err != nil {
		t.Fatal(err)
	}
	on := func() (int, map[string]any) {
		k, _ := ecdh.P256().GenerateKey(crand.Reader)
		code, m, _ := c.do("POST", "/api/n/"+n.token+"/inbox", map[string]any{"pub": base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), "priv": strings.Repeat("s", 60)}, map[string]string{"X-Admin": n.admin})
		return code, m
	}
	if code, m := on(); code != 200 {
		t.Fatalf("switch on: %d %v", code, m)
	}
	act := func(a string) {
		t.Helper()
		if code, env := call(t, h.e.srv, "imperium", "POST", fmt.Sprintf("/hop/content/note/%d/actions", id), map[string]any{"action": a, "reason": "abuse"}); code != 200 {
			t.Fatalf("%s: %d %v", a, code, env)
		}
	}
	act("disable_inbox")
	if code, m := on(); code != 403 || m["code"] != "err.inbox_blocked" {
		t.Errorf("the owner switched it on again: %d %v", code, m)
	}
	act("allow_inbox")
	if code, m := on(); code != 200 {
		t.Errorf("after it is allowed again: %d %v", code, m)
	}
}

// A page of a renamed account names its earlier usernames, so a browser finds the vault key it kept under one of them.
func TestRenamedAccountPageNamesTheOldOne(t *testing.T) {
	h := newHubSide(t)
	h.ticket(h.e.c, ssoTicket{Sub: "42", Username: "budi", Email: "b@example.com", Status: "active"})
	h.event("profile.updated", time.Now(), map[string]any{"sub": "42", "username": "budi.baru"})
	for _, p := range []string{"/dashboard", "/security", "/faq"} {
		if page := pageOf(t, h.e.c, p); !strings.Contains(page, `data-vid="42" data-was="budi"`) {
			t.Errorf("%s does not carry the earlier name", p)
		}
	}
}
