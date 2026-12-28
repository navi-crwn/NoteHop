package app

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// logoutStep calls the family's logout address the way a browser would, with what it says about the request.
func logoutStep(t *testing.T, e *recheckEnv, c *client, fetch map[string]string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/auth/sso/logout?next="+url.QueryEscape("https://bio.accounts.test/auth/sso/logout"), nil)
	for k, v := range fetch {
		req.Header.Set("Sec-Fetch-"+k, v)
	}
	res, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode, res.Header.Get("Location")
}

func stillIn(c *client) bool {
	code, _, _ := c.do("GET", "/api/me", nil, nil)
	return code == 200
}

// The chain signs out as before: a step that comes from the family's domain, or from a browser that says nothing.
func TestLogoutChainStillSignsOut(t *testing.T) {
	for name, h := range map[string]map[string]string{
		"from the hub":           {"Site": "same-site", "Mode": "navigate", "Dest": "document"},
		"through an old browser": {},
	} {
		e := newRecheckEnv(t)
		e.signIn(e.c, "42")
		if code, loc := logoutStep(t, e, e.c, h); code != http.StatusSeeOther || loc != "https://bio.accounts.test/auth/sso/logout" {
			t.Errorf("%s: %d %q, the chain must go on", name, code, loc)
		}
		if stillIn(e.c) {
			t.Errorf("%s: still signed in", name)
		}
		if n := count(t, e.db, `SELECT COUNT(*) FROM sessions`); n != 0 {
			t.Errorf("%s: %d session row(s) left", name, n)
		}
	}
}

// A picture, a frame or a script that points at the logout address does nothing, wherever it is.
func TestLogoutFromEmbeddedContentDoesNothing(t *testing.T) {
	e := newRecheckEnv(t)
	e.signIn(e.c, "42")
	for _, h := range []map[string]string{
		{"Site": "same-site", "Mode": "no-cors", "Dest": "image"},
		{"Site": "cross-site", "Mode": "no-cors", "Dest": "image"},
		{"Site": "same-origin", "Mode": "no-cors", "Dest": "image"},
		{"Site": "same-site", "Mode": "navigate", "Dest": "iframe"},
		{"Site": "same-site", "Mode": "no-cors", "Dest": "script"},
		{"Site": "same-site", "Mode": "cors", "Dest": "empty"},
	} {
		if code, loc := logoutStep(t, e, e.c, h); code != http.StatusForbidden || loc != "" {
			t.Errorf("%v: %d %q, want a refusal that does not go on", h, code, loc)
		}
		if !stillIn(e.c) {
			t.Fatalf("%v signed the person out", h)
		}
	}
}

// A link on another site, in an e-mail or in a note does not end the session. The account server is asked: it says the
// person is still signed in there, and they stay signed in here.
func TestLogoutLinkFromElsewhereAsksTheHub(t *testing.T) {
	for _, site := range []string{"cross-site", "none", "same-origin"} {
		e := newRecheckEnv(t)
		e.signIn(e.c, "42")
		before := e.sessionCookie(e.c)
		if code, _ := logoutStep(t, e, e.c, map[string]string{"Site": site, "Mode": "navigate", "Dest": "document"}); code != http.StatusSeeOther {
			t.Fatalf("%s: %d", site, code)
		}
		if e.sessionCookie(e.c) != before {
			t.Errorf("%s: the session cookie is gone", site)
		}
		page := pageOf(t, e.c, "/")
		if !strings.Contains(page, `data-stale="1"`) {
			t.Errorf("%s: the next page does not ask the account server", site)
		}
		// Not signed out at the hub: the quiet check brings the same account back.
		state := e.silentStart(e.c, "/auth/sso?prompt=none&next=%2F")
		ssoCallback(t, e.c, ticketFor("42", state))
		if !stillIn(e.c) {
			t.Errorf("%s: signed out although the hub still has the session", site)
		}
		// Signed out at the hub (a chain that began on another domain): the same check ends the session.
		logoutStep(t, e, e.c, map[string]string{"Site": site, "Mode": "navigate", "Dest": "document"})
		state = e.silentStart(e.c, "/auth/sso?prompt=none&next=%2F")
		res, err := e.c.hc.Get(e.srv.URL + "/auth/sso/callback?error=login_required&state=" + url.QueryEscape(state))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if stillIn(e.c) || count(t, e.db, `SELECT COUNT(*) FROM sessions`) != 0 {
			t.Errorf("%s: still signed in after the hub said there is no session", site)
		}
	}
}

// A password account is not part of the family's sign-out, so a link from elsewhere leaves it alone.
func TestLogoutLinkKeepsAPasswordAccount(t *testing.T) {
	e := newRecheckEnv(t)
	if code, m, _ := e.c.do("POST", "/api/register", map[string]any{"username": "rina_lokal", "auth": key()}, nil); code != 201 {
		t.Fatalf("register: %d %v", code, m)
	}
	logoutStep(t, e, e.c, map[string]string{"Site": "cross-site", "Mode": "navigate", "Dest": "document"})
	if !stillIn(e.c) {
		t.Error("a link on another site signed a password account out")
	}
}
