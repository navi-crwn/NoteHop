package app

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProfileAndMock(t *testing.T) {
	_, _, c := newAppDB(t)
	c.do("POST", "/api/register", map[string]any{"username": "budi", "auth": key()}, nil)
	pub := c.create(map[string]any{"encrypted": false, "content": `{"t":"Menu API","b":"contoh:\n` + "```json\\n" + `{\"items\":[{\"name\":\"kopi\"},{\"name\":\"teh\"}]}` + "\\n```" + `"}`})
	enc := c.create(map[string]any{})
	adm := func(n note) map[string]string { return map[string]string{"X-Admin": n.admin} }

	// Profile is only for public notes.
	if code, _, _ := c.do("POST", "/api/n/"+enc.token+"/config", map[string]any{"profile": true}, adm(enc)); code != 400 {
		t.Fatalf("encrypted note on profile: %d", code)
	}
	if code, _, _ := c.do("GET", "/@budi", nil, nil); code != 404 {
		t.Fatalf("empty profile should 404: %d", code)
	}
	if code, m, _ := c.do("POST", "/api/n/"+pub.token+"/config", map[string]any{"profile": true}, adm(pub)); code != 200 || m["profile"] != true {
		t.Fatalf("profile on: %d %v", code, m)
	}
	code, _, page := c.do("GET", "/@budi", nil, nil)
	if code != 200 || !strings.Contains(page, "Menu API") || !strings.Contains(page, `href="/`+pub.token+`"`) {
		t.Fatalf("profile page: %d", code)
	}
	if code, _, _ := c.do("GET", "/@nobody", nil, nil); code != 404 {
		t.Fatalf("unknown user: %d", code)
	}
	if code, _, _ := c.do("GET", "/budi", nil, nil); code != 404 {
		t.Fatalf("bare name: %d", code)
	}

	// Mock API
	res, err := http.Get(c.srv.URL + "/mock/" + pub.token + "/items/1/name")
	if err != nil || res.StatusCode != 200 || res.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("mock: %v %d", err, res.StatusCode)
	}
	buf := make([]byte, 64)
	nb, _ := res.Body.Read(buf)
	if strings.TrimSpace(string(buf[:nb])) != `"teh"` {
		t.Fatalf("mock value: %q", buf[:nb])
	}
	for path, want := range map[string]int{"/items/9": 404, "/nope": 404, "": 200} {
		if res, _ := http.Get(c.srv.URL + "/mock/" + pub.token + path); res.StatusCode != want {
			t.Fatalf("mock %s: %d", path, res.StatusCode)
		}
	}
	if res, _ := http.Get(c.srv.URL + "/mock/" + enc.token); res.StatusCode != 403 {
		t.Fatalf("mock of encrypted note: %d", res.StatusCode)
	}
}

// The profile list is found by looking for "profile":true in the note's JSON
// settings. Text the owner controls (the webhook address) is escaped inside
// that JSON, so it can never look like the setting.
func TestProfileNotFooledBySettingsText(t *testing.T) {
	_, _, c := newAppDB(t)
	c.do("POST", "/api/register", map[string]any{"username": "budi", "auth": key()}, nil)
	pub := c.create(map[string]any{"encrypted": false, "content": `{"t":"Rahasia","b":"x"}`})
	adm := map[string]string{"X-Admin": pub.admin}
	for _, u := range []string{`https://example.com/"profile":true`, `https://example.com/\"profile":true`, `https://example.com/x\`, `https://example.com/"profile`} {
		if code, _, raw := c.do("POST", "/api/n/"+pub.token+"/config", map[string]any{"watch": u}, adm); code != 200 {
			t.Fatalf("watch %q: %d %s", u, code, raw)
		}
		if code, _, _ := c.do("GET", "/@budi", nil, nil); code != 404 {
			t.Fatalf("watch %q put a note on the profile: %d", u, code)
		}
	}
}

// A program reads the answers of the mock address, so they are sentences and not names from the text catalog.
func TestMockErrorsAreText(t *testing.T) {
	a, _, c := newAppDB(t)
	n := c.create(map[string]any{"encrypted": false, "content": `{"t":"","b":"{}"}`, "open_at": time.Now().Unix() + 3600})
	code, m, raw := c.do("GET", "/mock/"+n.token, nil, nil)
	if msg, _ := m["error"].(string); code != http.StatusTooEarly || strings.HasPrefix(msg, "err.") || !strings.Contains(msg, " ") {
		t.Fatalf("mock of a note that opens later: %d %s", code, raw)
	}
	if out := a.sshGet(n.token); !strings.HasPrefix(out, "error: This note ") {
		t.Fatalf("ssh get of a note that opens later: %q", out)
	}
}

// Too large is said as such, also when somebody saves over the web.
func TestTooLargeIsNotDamaged(t *testing.T) {
	c := newClient(t, newTestApp(t))
	big := `{"t":"","b":"` + strings.Repeat("a", maxContent) + `"}`
	if _, m, raw := c.do("POST", "/api/notes", map[string]any{"encrypted": false, "content": big, "mode": "read", "admin": strings.Repeat("a", 43), "write": strings.Repeat("b", 43)}, nil); m["code"] != "err.too_large" {
		t.Errorf("create: %s", raw)
	}
}

func TestSSHNewRefusesWhatItWouldChange(t *testing.T) {
	a, _, _ := newAppDB(t)
	for text, want := range map[string]string{"caf\xe9": "not UTF-8", strings.Repeat("a", maxContent+1): "too large", strings.Repeat("a", maxContent): "too large"} {
		if out := a.sshRun("new", strings.NewReader(text), "198.51.100.9"); !strings.HasPrefix(out, "error: ") || !strings.Contains(out, want) {
			t.Errorf("want %q: %.120q", want, out)
		}
	}
}
