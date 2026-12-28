package client_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"crypto/ecdh"
	"crypto/rand"

	"github.com/navi-crwn/NoteHop/internal/app"
	. "github.com/navi-crwn/NoteHop/internal/client"
	"github.com/navi-crwn/NoteHop/internal/db"
)

// "notehop get" prints what the page shows: ticks set through a checklist link, replies, and messages from the inbox,
// also those that came in before the inbox was switched off and on.
func TestGetPrintsTicksAndLinesBelow(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := app.New(app.Config{}, d)
	srv := httptest.NewServer(a.Handler())
	defer func() { srv.Close(); d.Close() }()

	do := func(method, path string, body any, hdr map[string]string) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, raw)
		}
		var m map[string]any
		json.Unmarshal(raw, &m)
		return m
	}
	for _, public := range []bool{false, true} {
		c, err := Create(srv.URL, Note{Title: "Daftar", Body: "- [ ] susu\n- [ ] telur\n"}, Options{Public: public})
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(c.Admin)
		q, _ := url.ParseQuery(u.Fragment)
		keys, _ := Derive(q.Get("k"), "", "")
		tok, adm := u.Path[strings.LastIndex(u.Path, "/")+1:], map[string]string{"X-Admin": q.Get("a"), "X-Write": keys.Write}
		seal := func(v any) string {
			b, _ := json.Marshal(v)
			if public {
				return string(b)
			}
			s, err := Seal(keys.AES, b)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}
		inbox := func() string {
			k, _ := ecdh.P256().GenerateKey(rand.Reader)
			b64 := base64.RawURLEncoding
			priv := seal(map[string]any{"jwk": map[string]string{"kty": "EC", "crv": "P-256", "d": b64.EncodeToString(k.Bytes())}})
			m := do("POST", "/api/n/"+tok+"/inbox", map[string]any{"pub": b64.EncodeToString(k.PublicKey().Bytes()), "priv": priv, "fresh": true}, adm)
			in := m["inbox"].(string)
			return in[strings.Index(in, "/in/"):]
		}
		do("POST", "/api/n/"+tok+"/checks", map[string]any{"index": 1, "checked": true}, adm)
		do("POST", "/api/n/"+tok+"/entries", map[string]any{"content": seal(map[string]string{"n": "Ani", "b": "balasan"})}, adm)
		do("POST", inbox(), map[string]string{"text": "lama"}, nil)
		do("DELETE", "/api/n/"+tok+"/inbox", nil, adm)
		do("POST", inbox(), map[string]string{"text": "baru"}, nil)

		const want = "- [ ] susu\n- [x] telur\n\nbalasan\nlama\nbaru\n"
		if n, err := Get(c.Admin, "", false); err != nil || n.Title != "Daftar" || n.Body != want {
			t.Errorf("public %v: %q %v", public, n.Body, err)
		}
		if public {
			res, _ := http.Get(srv.URL + "/raw/" + tok)
			raw, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(raw) != want {
				t.Errorf("/raw: %q", raw)
			}
		}
		n, _, _ := d.NoteByLink(tok)
		d.SetNoteWarning(n.ID, "sensitive", "darah")
		if _, err := Get(c.Admin, "", false); err == nil || !strings.Contains(err.Error(), "darah") || !strings.Contains(err.Error(), "-accept-warning") {
			t.Errorf("content warning: %v", err)
		}
		if n, err := Get(c.Admin, "", true); err != nil || n.Body != want {
			t.Errorf("accepted warning: %q %v", n.Body, err)
		}
	}
}
