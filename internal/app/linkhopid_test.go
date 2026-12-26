package app

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// A password account links a HOP ID only on purpose: the hub sign-in changes nothing by itself, the page names the
// HOP ID and asks for the password, a HOP ID that already has a NoteHop account is refused, and after linking the
// same account (with its notes) signs in with HOP ID while the password sign-in stops.
func TestLinkHopIDNeverMergesSilently(t *testing.T) {
	e := newRecheckEnv(t)
	register := func(name string) (*client, string) {
		c := noRedirect(t, e.srv)
		auth := key()
		if code, m, _ := c.do("POST", "/api/register", map[string]any{"username": name, "auth": auth}, nil); code != 201 {
			t.Fatalf("register %s: %d %v", name, code, m)
		}
		return c, auth
	}
	start := func(c *client) (int, string) {
		res, err := c.hc.Get(e.srv.URL + "/auth/sso?link=1")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		loc, _ := url.Parse(res.Header.Get("Location"))
		return res.StatusCode, loc.Query().Get("state")
	}
	user := func(name string) (id int64, sso, hash string) {
		u, err := e.db.UserByName(name)
		if err != nil {
			t.Fatal(err)
		}
		return u.ID, u.SSOID, u.AuthHash
	}
	body := func(auth string) map[string]string {
		return map[string]string{"auth": auth, "check": key(), "vault_wrap": "sealed-with-the-phrase"}
	}

	rina, rinaAuth := register("rina_local")
	rina.create(nil)
	rinaID, _, _ := user("rina_local")

	// nobody signed in, or a HOP ID account, cannot start a link
	if code, _ := start(noRedirect(t, e.srv)); code != http.StatusSeeOther {
		t.Errorf("guest start: %d", code)
	}

	// the hub sign-in only brings the HOP ID back; nothing is linked yet
	code, state := start(rina)
	if code != http.StatusFound || state == "" {
		t.Fatalf("start: %d", code)
	}
	if code, loc := ssoCallback(t, rina, ticketFor("8001", state)); code != http.StatusSeeOther || loc != "/security#link" {
		t.Fatalf("callback: %d %s", code, loc)
	}
	if _, sso, _ := user("rina_local"); sso != "" {
		t.Fatal("the hub sign-in linked the account without asking")
	}
	page := pageOf(t, rina, "/security")
	if !strings.Contains(page, `id="link-form"`) || !strings.Contains(page, `data-sub="8001"`) || !strings.Contains(page, "Budi.Santoso@example.com") {
		t.Fatal("the security page does not ask to confirm the HOP ID it saw")
	}

	// the wrong password, or another account carrying this browser's cookie, changes nothing
	if code, m, _ := rina.do("POST", "/api/me/link-hopid", body(key()), nil); code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d %v", code, m)
	}
	thief, _ := register("thief_local")
	u, _ := url.Parse(e.srv.URL)
	for _, ck := range rina.hc.Jar.Cookies(u) {
		if ck.Name == linkCookie {
			thief.hc.Jar.SetCookies(u, []*http.Cookie{ck})
		}
	}
	if code, m, _ := thief.do("POST", "/api/me/link-hopid", body(rinaAuth), nil); code != http.StatusBadRequest || m["code"] != "err.link_expired" {
		t.Errorf("another account with the cookie: %d %v", code, m)
	}
	if _, sso, _ := user("rina_local"); sso != "" {
		t.Fatal("a refused link changed the account")
	}

	// confirmed with the password: linked, the password sign-in stops, the vault key now opens with the phrase
	if code, m, _ := rina.do("POST", "/api/me/link-hopid", body(rinaAuth), nil); code != http.StatusOK {
		t.Fatalf("link: %d %v", code, m)
	}
	id, sso, hash := user("rina_local")
	if id != rinaID || sso != "8001" || hash != "" {
		t.Fatalf("after link: id %d sso %q hash %q", id, sso, hash)
	}
	if lu, _ := e.db.UserBySSO("8001"); lu.VaultWrap != "sealed-with-the-phrase" || lu.VaultCheck == "" || lu.Email != "Budi.Santoso@example.com" {
		t.Fatalf("vault or profile not stored: %+v", lu)
	}
	if code, m, _ := noRedirect(t, e.srv).do("POST", "/api/login", map[string]any{"username": "rina_local", "auth": rinaAuth}, nil); code != http.StatusUnauthorized || m["code"] != "err.login_use_hopid" {
		t.Errorf("password sign-in after linking: %d %v", code, m)
	}
	// signing in with that HOP ID opens the same account and its note
	fresh := noRedirect(t, e.srv)
	e.signIn(fresh, "8001")
	if _, m, _ := fresh.do("GET", "/api/me/notes", nil, nil); len(m["notes"].([]any)) != 1 {
		t.Fatalf("the linked account's notes: %v", m)
	}
	if code, _ := start(rina); code != http.StatusSeeOther {
		t.Errorf("a linked account can start linking again: %d", code)
	}

	// a HOP ID that already has its own NoteHop account is refused, with the reason; never merged
	e.member("8002", 0)
	owner8002, _ := e.db.UserBySSO("8002")
	dewi, dewiAuth := register("dewi_local")
	_, state = start(dewi)
	ssoCallback(t, dewi, ticketFor("8002", state))
	page = pageOf(t, dewi, "/security")
	if strings.Contains(page, `id="link-form"`) || !strings.Contains(page, owner8002.Username) {
		t.Fatal("a HOP ID with its own account is offered for linking")
	}
	if code, m, _ := dewi.do("POST", "/api/me/link-hopid", body(dewiAuth), nil); code != http.StatusConflict {
		t.Errorf("taken HOP ID: %d %v", code, m)
	}
	if _, sso, _ := user("dewi_local"); sso != "" {
		t.Fatal("a taken HOP ID was linked")
	}
	if code, _, _ := dewi.do("POST", "/api/me/link-hopid/cancel", nil, nil); code != 200 || strings.Contains(pageOf(t, dewi, "/security"), owner8002.Username) {
		t.Error("Don't link does not forget the HOP ID")
	}
}
