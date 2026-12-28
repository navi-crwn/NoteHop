package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/navi-crwn/NoteHop/internal/db"
)

func limitApp(t *testing.T) (*App, *httptest.Server) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Registration: true, TrustProxy: true}, d)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { srv.Close(); d.Close() })
	return a, srv
}

// writeAs sends one request from an address and returns the status and the Retry-After header.
func writeAs(t *testing.T, c *client, method, path, ip string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, c.srv.URL+path, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", ip)
	res, err := c.hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode, res.Header.Get("Retry-After")
}

// Every address that changes something, read from the route table itself so a new one cannot be forgotten: past its
// limit it answers 429 and says how long to wait.
func TestEveryWriteRouteIsLimited(t *testing.T) {
	src, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`HandleFunc\("(POST|PUT|DELETE|PATCH) ([^"]+)"`).FindAllStringSubmatch(string(src), -1)
	if len(routes) < 40 {
		t.Fatalf("found only %d routes in app.go", len(routes))
	}
	_, srv := limitApp(t)
	c := newClient(t, srv)
	for i, r := range routes {
		if strings.HasPrefix(r[2], "/hop/") {
			continue // signed calls of the hub, not of people
		}
		path := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(r[2], "x")
		ip := fmt.Sprintf("198.51.100.%d", i+1)
		_, limit := writeLimit(path, false)
		var code int
		var after string
		for n := 0; n <= limit; n++ {
			code, after = writeAs(t, c, r[1], path, ip)
			if code == http.StatusTooManyRequests {
				break
			}
		}
		if s, err := strconv.Atoi(after); code != http.StatusTooManyRequests || err != nil || s < 1 || s > 60 {
			t.Errorf("%s %s after %d requests: %d, Retry-After %q", r[1], r[2], limit+1, code, after)
		}
	}
}

// An account is limited wherever it connects from; another account and a visitor on the same address are not affected.
func TestWriteLimitFollowsTheAccount(t *testing.T) {
	_, srv := limitApp(t)
	ada, bob := signedIn(t, srv, "ada_lovelace"), signedIn(t, srv, "bob_barker")
	blocked := false
	for i := 0; i < 130 && !blocked; i++ {
		code, _ := writeAs(t, ada, "POST", "/api/me/reminders/dismiss", fmt.Sprintf("203.0.113.%d", i%200))
		blocked = code == http.StatusTooManyRequests
		if blocked && i < 120 {
			t.Fatalf("blocked after %d writes", i)
		}
	}
	if !blocked {
		t.Error("an account that changes its address for every request is never limited")
	}
	if code, _ := writeAs(t, bob, "POST", "/api/me/reminders/dismiss", "203.0.113.1"); code == http.StatusTooManyRequests {
		t.Error("another account was limited too")
	}
}

// A backup with many notes can be imported, and a long list exported, without running into the limit after 30 or 120.
func TestSignedInListsFitTheLimits(t *testing.T) {
	_, srv := limitApp(t)
	ada := signedIn(t, srv, "ada_lovelace")
	for i := 0; i < 100; i++ {
		if code, _ := writeAs(t, ada, "POST", "/api/notes", "203.0.113.1"); code == http.StatusTooManyRequests {
			t.Fatalf("note %d of an import is refused", i+1)
		}
	}
	for i := 0; i < 400; i++ {
		if code, _ := writeAs(t, ada, "POST", "/api/n/x/open", "203.0.113.1"); code == http.StatusTooManyRequests {
			t.Fatalf("note %d of an export is refused", i+1)
		}
	}
	guest := newClient(t, srv)
	for i := 0; i < 30; i++ {
		writeAs(t, guest, "POST", "/api/notes", "203.0.113.2")
	}
	if code, _ := writeAs(t, guest, "POST", "/api/notes", "203.0.113.2"); code != http.StatusTooManyRequests {
		t.Errorf("a visitor's note 31 in a minute: %d, want 429", code)
	}
}

// Guessing the password of one account from many addresses.
func TestLoginLimitPerUsername(t *testing.T) {
	_, srv := limitApp(t)
	signedIn(t, srv, "ada_lovelace")
	try := func(name, ip string) int {
		code, _, _ := newClient(t, srv).do("POST", "/api/login", map[string]any{"username": name, "auth": key()}, map[string]string{"X-Forwarded-For": ip})
		return code
	}
	for _, name := range []string{"ada_lovelace", "nobody_here"} {
		for i := 0; i < 20; i++ {
			if code := try(name, fmt.Sprintf("203.0.113.%d", i)); code != http.StatusUnauthorized {
				t.Fatalf("%s, try %d: %d", name, i+1, code)
			}
		}
		if code := try(name, "203.0.113.99"); code != http.StatusTooManyRequests {
			t.Errorf("%s, try 21 from a new address: %d, want 429", name, code)
		}
	}
	if code := try("grace_hopper", "203.0.113.100"); code != http.StatusUnauthorized {
		t.Errorf("another username: %d", code)
	}
}

func TestLimitAddr(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.7":        "203.0.113.7",
		"2001:db8:1:2::1":    "2001:db8:1:2::/64",
		"2001:db8:1:2:a::9":  "2001:db8:1:2::/64",
		"fe80::1%eth0":       "fe80::/64",
		"::ffff:203.0.113.7": "::ffff:203.0.113.7",
		"not an address":     "not an address",
	} {
		if got := limitAddr(in); got != want {
			t.Errorf("limitAddr(%q) = %q, want %q", in, got, want)
		}
	}
}
