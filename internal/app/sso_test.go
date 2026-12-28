package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/navi-crwn/NoteHop/internal/db"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func signTicket(t ssoTicket, secret string) string {
	js, _ := json.Marshal(t)
	body := base64.RawURLEncoding.EncodeToString(js)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestParseTicket(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ok := ssoTicket{Sub: "7", Email: "a@b.c", State: "s", Jti: "j", Iat: now.Unix(), Exp: now.Unix() + 120}
	if _, err := parseTicket(signTicket(ok, testSecret), testSecret, now); err != nil {
		t.Fatalf("valid ticket: %v", err)
	}
	bad := map[string]string{
		"wrong secret": signTicket(ok, strings.Repeat("x", 32)),
		"no signature": strings.Split(signTicket(ok, testSecret), ".")[0],
		"garbage":      "a.b",
	}
	expired, long, future, noState := ok, ok, ok, ok
	expired.Exp = now.Unix() - 1
	long.Iat, long.Exp = now.Unix()-10, now.Unix()+700
	future.Iat = now.Unix() + 120
	noState.State = ""
	bad["expired"] = signTicket(expired, testSecret)
	bad["too long-lived"] = signTicket(long, testSecret)
	bad["issued in the future"] = signTicket(future, testSecret)
	bad["no state"] = signTicket(noState, testSecret)
	tampered := signTicket(ok, testSecret)
	tampered = "x" + tampered[1:]
	bad["tampered"] = tampered
	for name, raw := range bad {
		if _, err := parseTicket(raw, testSecret, now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/n/abc": "/n/abc", "": "/dashboard", "//evil.com": "/dashboard",
		"/\\evil.com": "/dashboard", "https://evil.com": "/dashboard",
		// Browsers drop tabs and line breaks inside a URL, so these become //evil.com.
		"/\t/evil.com": "/dashboard", "/\n/evil.com": "/dashboard", "/\r/evil.com": "/dashboard",
		"/\t\\evil.com": "/dashboard", "/a/\\evil.com": "/dashboard", "/a\x00b": "/dashboard",
		"/n/abc?x=1#k=abc": "/n/abc?x=1#k=abc",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, want %q", in, got, want)
		}
	}
}

func newSSOApp(t *testing.T, reg bool) *httptest.Server {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Registration: reg, BaseURL: "https://note.test", SSOURL: "https://accounts.test", SSOSecret: testSecret, SSOName: "Accounts", SSOClient: "notehop",
		SSOProviders: []Link{{Name: "Google", URL: "google"}}}, d)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { srv.Close(); d.Close() })
	return srv
}

// ssoLogin runs /auth/sso and returns the state the account server would receive.
func ssoStart(t *testing.T, c *client, next string) string {
	t.Helper()
	res, err := c.hc.Get(c.srv.URL + "/auth/sso?next=" + url.QueryEscape(next))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound || loc.Host != "accounts.test" || loc.Path != "/sso/notehop" ||
		loc.Query().Get("return_to") != "https://note.test/auth/sso/callback" {
		t.Fatalf("start: %d %s", res.StatusCode, loc)
	}
	return loc.Query().Get("state")
}

func ssoCallback(t *testing.T, c *client, ticket string) (int, string) {
	t.Helper()
	res, err := c.hc.Get(c.srv.URL + "/auth/sso/callback?ticket=" + url.QueryEscape(ticket))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode, res.Header.Get("Location")
}

func noRedirect(t *testing.T, srv *httptest.Server) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t: t, srv: srv, hc: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
}

func ticketFor(sub, state string) string {
	n := time.Now().Unix()
	return signTicket(ssoTicket{Sub: sub, Email: "Budi.Santoso@example.com", Username: "budi.s", Name: "Budi", State: state,
		Jti: randToken(16), Iat: n, Exp: n + 120}, testSecret)
}

// A ticket the account server made for another of its apps is refused; one
// for this app (or without aud, from older servers) is accepted.
func TestSSOAudience(t *testing.T) {
	srv := newSSOApp(t, true)
	c := noRedirect(t, srv)
	n := time.Now().Unix()
	state := ssoStart(t, c, "/dashboard")
	other := signTicket(ssoTicket{Sub: "9", Aud: "otherapp", Email: "a@example.com", State: state, Jti: randToken(16), Iat: n, Exp: n + 120}, testSecret)
	if code, _ := ssoCallback(t, c, other); code != http.StatusBadRequest {
		t.Fatalf("ticket for another app: %d", code)
	}
	state = ssoStart(t, c, "/dashboard")
	mine := signTicket(ssoTicket{Sub: "9", Aud: "notehop", Email: "a@example.com", State: state, Jti: randToken(16), Iat: n, Exp: n + 120}, testSecret)
	if code, loc := ssoCallback(t, c, mine); code != http.StatusSeeOther || loc != "/vault?next=%2Fdashboard" {
		t.Fatalf("ticket for this app: %d %s", code, loc)
	}
}

func TestSSOLoginAndVault(t *testing.T) {
	srv := newSSOApp(t, true)
	c := noRedirect(t, srv)

	if code, _, _ := c.do("GET", "/api/me", nil, nil); code != 401 {
		t.Fatalf("me before login: %d", code)
	}
	state := ssoStart(t, c, "/n/abc")
	tk := ticketFor("42", state)
	code, loc := ssoCallback(t, c, tk)
	if code != http.StatusSeeOther || loc != "/vault?next=%2Fn%2Fabc" {
		t.Fatalf("callback: %d %q", code, loc)
	}
	code, m, _ := c.do("GET", "/api/me", nil, nil)
	if code != 200 || m["username"] != "budi.s" {
		t.Fatalf("me: %d %v", code, m)
	}
	// A ticket works once.
	ssoStart(t, c, "/")
	if code, _ := ssoCallback(t, c, tk); code != http.StatusBadRequest {
		t.Fatalf("replay: %d", code)
	}
	// State must match this browser's cookie.
	ssoStart(t, c, "/")
	if code, _ := ssoCallback(t, c, ticketFor("42", "other-state")); code != http.StatusBadRequest {
		t.Fatalf("wrong state: %d", code)
	}
	// Without the cookie (another browser) it fails too.
	other := noRedirect(t, srv)
	if code, _ := ssoCallback(t, other, ticketFor("42", state)); code != http.StatusBadRequest {
		t.Fatalf("no cookie: %d", code)
	}

	if code, _, _ := c.do("GET", "/vault", nil, nil); code != 200 {
		t.Fatalf("vault page: %d", code)
	}
	check, wrong := key(), key()
	if code, m, _ := c.do("POST", "/api/vault", map[string]string{"check": check}, nil); code != 201 || m["created"] != true {
		t.Fatalf("vault create: %d %v", code, m)
	}
	if code, m, _ := c.do("POST", "/api/vault", map[string]string{"check": check}, nil); code != 200 || m["created"] != false {
		t.Fatalf("vault unlock: %d %v", code, m)
	}
	if code, _, _ := c.do("POST", "/api/vault", map[string]string{"check": wrong}, nil); code != 401 {
		t.Fatalf("wrong phrase: %d", code)
	}
	if code, _, _ := c.do("POST", "/api/vault", map[string]string{"check": "short"}, nil); code != 400 {
		t.Fatalf("bad check: %d", code)
	}

	// Signing in again (new device) reaches the same account, and a second
	// A sign-on user with the same email local part gets another username.
	d := noRedirect(t, srv)
	if code, _ := ssoCallback(t, d, ticketFor("42", ssoStart(t, d, "/"))); code != http.StatusSeeOther {
		t.Fatalf("second device: %d", code)
	}
	if _, m, _ := d.do("GET", "/api/me", nil, nil); m["username"] != "budi.s" {
		t.Fatalf("second device user: %v", m)
	}
	e := noRedirect(t, srv)
	ssoCallback(t, e, ticketFor("43", ssoStart(t, e, "/")))
	if _, m, _ := e.do("GET", "/api/me", nil, nil); !strings.HasPrefix(m["username"].(string), "user_") {
		t.Fatalf("second user: %v", m)
	}
	// SSO accounts have no password, so password login never works for them.
	if code, _, _ := e.do("POST", "/api/login", map[string]string{"username": "budi_santoso", "auth": key()}, nil); code != 401 {
		t.Fatalf("password login on SSO account: %d", code)
	}
}

func TestSSOOff(t *testing.T) {
	c := noRedirect(t, newTestApp(t))
	if code, _, _ := c.do("GET", "/auth/sso", nil, nil); code != 404 {
		t.Fatalf("start without config: %d", code)
	}
	if code, _, _ := c.do("GET", "/auth/sso/callback?ticket=x", nil, nil); code != 404 {
		t.Fatalf("callback without config: %d", code)
	}
	if code, _, body := c.do("GET", "/login", nil, nil); code != 200 || strings.Contains(body, "/auth/sso") {
		t.Fatalf("login page shows SSO while off: %d", code)
	}
}

func TestSSORegistrationClosed(t *testing.T) {
	c := noRedirect(t, newSSOApp(t, false))
	if code, _ := ssoCallback(t, c, ticketFor("9", ssoStart(t, c, "/"))); code != http.StatusForbidden {
		t.Fatalf("new account while registration closed: %d", code)
	}
}

func TestVaultNeedsSSOAccount(t *testing.T) {
	c := noRedirect(t, newTestApp(t))
	if code, _, _ := c.do("POST", "/api/vault", map[string]string{"check": key()}, nil); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
	c.do("POST", "/api/register", map[string]string{"username": "pw_user", "auth": key()}, nil)
	if code, _, _ := c.do("POST", "/api/vault", map[string]string{"check": key()}, nil); code != 400 {
		t.Fatalf("password account: %d", code)
	}
	// A signed-in password account gets an Unlock card that asks only for its password, not the guest sign-in page.
	code, _, body := c.do("GET", "/vault?next=%2Fdashboard", nil, nil)
	if code != http.StatusOK || !strings.Contains(body, `data-unlock="1"`) || !strings.Contains(body, `value="pw_user" readonly`) || strings.Contains(body, `id="vault-form"`) || strings.Contains(body, "/auth/sso?next") {
		t.Fatalf("vault page for password account: %d", code)
	}
}

// A provider button goes to /sso/<client>/<id>, but only for configured ids,
// and the login page shows it above the account server's own button.
func TestSSOProvider(t *testing.T) {
	srv := newSSOApp(t, true)
	c := noRedirect(t, srv)
	for provider, want := range map[string]string{"google": "/sso/notehop/google", "evil/../x": "/sso/notehop", "": "/sso/notehop"} {
		res, err := c.hc.Get(srv.URL + "/auth/sso?next=%2Fdashboard&provider=" + url.QueryEscape(provider))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		loc, _ := url.Parse(res.Header.Get("Location"))
		if res.StatusCode != http.StatusFound || loc.Path != want || loc.Query().Get("state") == "" {
			t.Errorf("provider %q: %d %s, want path %s", provider, res.StatusCode, loc, want)
		}
	}
	for _, page := range []string{"/login", "/register"} {
		res, err := c.hc.Get(srv.URL + page)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		html := string(b)
		g, own := strings.Index(html, "/auth/sso?provider=google&amp;next="), strings.Index(html, `href="/auth/sso?next=`)
		if g < 0 || own < 0 || g > own || !strings.Contains(html, "Continue with Google") || !strings.Contains(html, "handled by Accounts") {
			t.Errorf("%s: provider button missing or after the account button", page)
		}
	}
}

func TestSSOChainedLogout(t *testing.T) {
	srv := newSSOApp(t, true)
	c := noRedirect(t, srv)
	state := ssoStart(t, c, "/")
	if code, _ := ssoCallback(t, c, ticketFor("42", state)); code != http.StatusSeeOther {
		t.Fatalf("login: %d", code)
	}
	for _, tc := range []struct{ next, want string }{
		{"https://bio.accounts.test/x", "https://bio.accounts.test/x"},
		{"https://accounts.test/", "https://accounts.test/"},
		{"https://test/", "/"},
		{"https://evil.example/", "/"},
		{"http://test/", "/"},
	} {
		res, err := c.hc.Get(srv.URL + "/auth/sso/logout?next=" + url.QueryEscape(tc.next))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		// The browser learns once that it has to forget the account's keys; somebody without a session gets no cookie.
		if told := strings.Contains(strings.Join(res.Header.Values("Set-Cookie"), "\n"), outCookie+"=1"); told != (tc.next == "https://bio.accounts.test/x") {
			t.Fatalf("next=%q: sign-out cookie %v", tc.next, told)
		}
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != tc.want {
			t.Fatalf("next=%q: %d %q, want %q", tc.next, res.StatusCode, res.Header.Get("Location"), tc.want)
		}
	}
	if code, _, _ := c.do("GET", "/api/me", nil, nil); code != 401 {
		t.Fatalf("still signed in after logout: %d", code)
	}
}

// A ticket that says the account is not active is refused even when the signature is good,
// and no local account is created for it (the hub never issues one, this is defence in depth).
func TestSSOTicketStatusClaim(t *testing.T) {
	srv := newSSOApp(t, true)
	n := time.Now().Unix()
	for _, status := range []string{"suspended", "banned", "locked"} {
		c := noRedirect(t, srv)
		state := ssoStart(t, c, "/dashboard")
		tk := signTicket(ssoTicket{Sub: "77" + status, Aud: "notehop", Email: status + "@example.com", Status: status, State: state, Jti: randToken(16), Iat: n, Exp: n + 120}, testSecret)
		if code, _ := ssoCallback(t, c, tk); code != http.StatusForbidden {
			t.Errorf("status=%s: %d, want 403", status, code)
		}
		res, err := c.hc.Get(srv.URL + "/api/me")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode == http.StatusOK {
			t.Errorf("status=%s: a session was opened", status)
		}
	}
	// active and absent (older servers) still sign in
	for _, status := range []string{"active", ""} {
		c := noRedirect(t, srv)
		state := ssoStart(t, c, "/dashboard")
		tk := signTicket(ssoTicket{Sub: "88" + status, Aud: "notehop", Email: "ok" + status + "@example.com", Status: status, State: state, Jti: randToken(16), Iat: n, Exp: n + 120}, testSecret)
		if code, _ := ssoCallback(t, c, tk); code != http.StatusSeeOther {
			t.Errorf("status=%q: %d, want 303", status, code)
		}
	}
}

// Signed in through the hub, the family sidebar opens every other app through the hub's
// launcher (/apps/{slug}), which signs the person in there too. The bare app address
// would land them signed out in an app they have not used yet.
func TestSSOFamilyLinksOpenThroughHub(t *testing.T) {
	srv := newSSOApp(t, true)
	c := noRedirect(t, srv)
	state := ssoStart(t, c, "/dashboard")
	if code, _ := ssoCallback(t, c, ticketFor("42", state)); code != http.StatusSeeOther {
		t.Fatalf("callback: %d", code)
	}
	resp, err := c.hc.Get(c.srv.URL + "/dashboard")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	parts := strings.SplitN(string(b), `class="shell-nav shell-family"`, 2)
	if resp.StatusCode != 200 || len(parts) != 2 {
		t.Fatalf("dashboard: %d, sidebar found: %v", resp.StatusCode, len(parts) == 2)
	}
	side, _, _ := strings.Cut(parts[1], "</nav>")
	for _, want := range []string{`href="https://accounts.test/dashboard"`, `href="https://accounts.test/apps/linkhop"`, `href="https://accounts.test/apps/filehop"`} {
		if !strings.Contains(side, want) {
			t.Errorf("family sidebar lacks %s", want)
		}
	}
	if strings.Contains(side, `href="https://file.hel.ink"`) {
		t.Error("family sidebar links FileHop by its bare address")
	}
}

// Signing out a HOP ID account goes through the account server and asks it to
// come back to this app; a local account just signs out.
func TestSSOSignOutReturnsToApp(t *testing.T) {
	srv := newSSOApp(t, true)
	c := noRedirect(t, srv)
	state := ssoStart(t, c, "/")
	if code, _ := ssoCallback(t, c, ticketFor("42", state)); code != http.StatusSeeOther {
		t.Fatalf("login: %d", code)
	}
	code, m, _ := c.do("POST", "/api/logout", map[string]any{}, nil)
	if want := "https://accounts.test/logout?return=" + url.QueryEscape("https://note.test/"); code != 200 || m["next"] != want {
		t.Fatalf("logout: %d %v, want next %q", code, m, want)
	}
	if code, _, _ := c.do("GET", "/api/me", nil, nil); code != 401 {
		t.Fatalf("still signed in: %d", code)
	}
}

// With NOTEHOP_SSO_NAME unset the button names the HOP ID hub, never the bare word "SSO".
func TestSSOButtonDefaultsToHOPID(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Registration: true, BaseURL: "https://note.test", SSOURL: "https://accounts.test", SSOSecret: testSecret, SSOClient: "notehop"}, d)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { srv.Close(); d.Close() })
	c := noRedirect(t, srv)
	for _, p := range []string{"/login", "/register"} {
		code, _, body := c.do("GET", p, nil, nil)
		if code != 200 || !strings.Contains(body, "Continue with HOP ID") || strings.Contains(body, "Continue with SSO") {
			t.Errorf("%s: %d, button does not say HOP ID", p, code)
		}
	}
}

func TestFamilyURL(t *testing.T) {
	for _, tc := range []struct {
		next, hub string
		want      bool
	}{
		{"https://bio.hel.ink/", "https://hub.hel.ink", true},
		{"https://hel.ink/", "https://hub.hel.ink", true},
		{"https://evil.ink/", "https://hub.hel.ink", false},
		{"https://note.example.co.uk/", "https://hub.example.co.uk", true},
		{"https://example.co.uk/", "https://hub.example.co.uk", true},
		{"https://evil.co.uk/", "https://hub.example.co.uk", false},
		{"https://evil.co.uk/", "https://example.co.uk", false},
		{"https://evil.web.id/", "https://hub.contoh.web.id", false},
		{"https://catatan.contoh.my.id/", "https://hub.contoh.my.id", true},
		{"https://note.foo.io/", "https://hub.foo.io", true},
		{"https://note.localhost/", "https://hub.localhost", false},
	} {
		if got := familyURL(tc.next, tc.hub); got != tc.want {
			t.Errorf("familyURL(%q, %q) = %v", tc.next, tc.hub, got)
		}
	}
}

// A cut in the middle of a letter leaves a byte that is no text: the page shows a broken character.
func TestClipCutsBetweenLetters(t *testing.T) {
	for _, s := range []string{strings.Repeat("あ", 70), strings.Repeat("Ж", 70), strings.Repeat("é", 70), "plain"} {
		got := clip(s, 60)
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) != min(60, utf8.RuneCountInString(s)) {
			t.Errorf("clip(%.12s…) = %q", s, got)
		}
	}
}
