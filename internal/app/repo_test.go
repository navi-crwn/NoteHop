package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// A fake GitHub answers once; the home page numbers come from the cache after that.
func TestRepoStats(t *testing.T) {
	var calls int32
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.Header.Get("User-Agent") == "" {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/repos/navi-crwn/NoteHop":
			w.Write([]byte(`{"html_url":"https://github.com/navi-crwn/NoteHop","stargazers_count":12,"forks_count":3,"open_issues_count":1,"pushed_at":"2026-10-27T18:00:00Z","license":{"spdx_id":"MIT"}}`))
		case "/repos/navi-crwn/NoteHop/languages":
			w.Write([]byte(`{"Go":600,"JavaScript":300,"CSS":100}`))
		case "/repos/navi-crwn/NoteHop/stats/participation":
			w.WriteHeader(202) // still counting
		default:
			w.WriteHeader(404)
		}
	}))
	defer gh.Close()
	old := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = old }()

	d, _ := db.Open(":memory:")
	defer d.Close()
	a, _ := New(Config{GitHub: "navi-crwn/NoteHop"}, d)
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	for i := 0; i < 3; i++ {
		res, err := http.Get(srv.URL + "/api/repo")
		if err != nil {
			t.Fatal(err)
		}
		var s repoStats
		json.NewDecoder(res.Body).Decode(&s)
		res.Body.Close()
		if res.StatusCode != 200 || s.Stars != 12 || s.Forks != 3 || s.License != "MIT" || len(s.Langs) != 3 || s.Langs[0].Name != "Go" || s.Langs[0].Share != .6 || s.Weeks != nil {
			t.Fatalf("stats: %d %+v", res.StatusCode, s)
		}
	}
	if n := atomic.LoadInt32(&calls); n != 3 {
		t.Fatalf("GitHub asked %d times, want 3 (one fetch, cached)", n)
	}

	// GitHub down before the first success: 503, and no new call on every visit.
	atomic.StoreInt32(&calls, 0)
	c, _ := New(Config{GitHub: "navi-crwn/Gone"}, d)
	cs := httptest.NewServer(c.Handler())
	for i := 0; i < 3; i++ {
		res, _ := http.Get(cs.URL + "/api/repo")
		res.Body.Close()
		if res.StatusCode != 503 {
			t.Errorf("down: %d", res.StatusCode)
		}
	}
	cs.Close()
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Errorf("GitHub down: asked %d times, want 1 (wait before trying again)", n)
	}

	// Hidden: no repository, or a bad name.
	for _, repo := range []string{"-", "", "not a repo", "../x"} {
		b, _ := New(Config{GitHub: repo}, d)
		s := httptest.NewServer(b.Handler())
		res, _ := http.Get(s.URL + "/api/repo")
		res.Body.Close()
		s.Close()
		if res.StatusCode != 404 {
			t.Errorf("GitHub=%q: %d", repo, res.StatusCode)
		}
	}
}

// The last good answer survives a restart and an outage: the page shows those numbers while GitHub refuses, GitHub is
// left alone until the time it names, and fresh numbers replace the old ones when it answers again.
func TestRepoStatsSurviveAnOutage(t *testing.T) {
	var calls, stars int32
	atomic.StoreInt32(&stars, 12)
	var down atomic.Bool
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if down.Load() {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(40*time.Minute).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/repos/navi-crwn/NoteHop":
			w.Write([]byte(`{"html_url":"https://github.com/navi-crwn/NoteHop","stargazers_count":` + strconv.Itoa(int(atomic.LoadInt32(&stars))) + `,"pushed_at":"2026-10-27T18:00:00Z"}`))
		case "/repos/navi-crwn/NoteHop/languages":
			if atomic.LoadInt32(&stars) > 12 { // the allowance ran out after the first call
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Write([]byte(`{"Go":600,"CSS":400}`))
		default:
			w.Write([]byte(`{"all":[1,2,3]}`))
		}
	}))
	defer gh.Close()
	old := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = old }()

	d, err := db.Open(filepath.Join(t.TempDir(), "note.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	start := func() (*App, func() (int, repoStats)) {
		a, err := New(Config{GitHub: "navi-crwn/NoteHop"}, d)
		if err != nil {
			t.Fatal(err)
		}
		return a, func() (int, repoStats) {
			w := httptest.NewRecorder()
			a.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/repo", nil))
			var s repoStats
			_ = json.Unmarshal(w.Body.Bytes(), &s)
			return w.Code, s
		}
	}
	settle := func(a *App) {
		t.Helper()
		for i := 0; i < 500; i++ {
			a.repoCache.Lock()
			busy := a.repoCache.busy
			a.repoCache.Unlock()
			if !busy {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the refresh did not end")
	}
	_, get := start()
	if code, s := get(); code != 200 || s.Stars != 12 {
		t.Fatalf("first: %d %+v", code, s)
	}
	// A restart within the hour asks nobody.
	atomic.StoreInt32(&calls, 0)
	_, get = start()
	if code, s := get(); code != 200 || s.Stars != 12 || atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("after a restart: %d %+v, %d calls", code, s, atomic.LoadInt32(&calls))
	}
	// A restart two hours later while the allowance is used up: the saved numbers, and one try.
	saved, _ := d.Setting(settingRepoStats)
	var s0 repoStats
	_ = json.Unmarshal([]byte(saved), &s0)
	s0.Fetched -= 7200
	b, _ := json.Marshal(s0)
	_ = d.SetSetting(settingRepoStats, string(b))
	down.Store(true)
	a, get := start()
	for i := 0; i < 3; i++ {
		if code, s := get(); code != 200 || s.Stars != 12 || len(s.Weeks) != 3 {
			t.Fatalf("allowance used up: %d %+v", code, s)
		}
		settle(a)
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Errorf("allowance used up: GitHub asked %d times, want 1", n)
	}
	a.repoCache.Lock()
	wait := time.Until(a.repoCache.next)
	a.repoCache.Unlock()
	if wait < 39*time.Minute || wait > 41*time.Minute {
		t.Errorf("next try in %s, want the reset time GitHub named (40 minutes)", wait)
	}
	// GitHub answers again, but only the first of the three calls: the new number, the old languages.
	down.Store(false)
	atomic.StoreInt32(&stars, 20)
	a.repoCache.Lock()
	a.repoCache.next = time.Now()
	a.repoCache.Unlock()
	get()
	settle(a)
	if code, s := get(); code != 200 || s.Stars != 20 || len(s.Langs) != 2 {
		t.Fatalf("back again: %d %+v", code, s)
	}
	// Another repository never shows the saved numbers of this one.
	down.Store(true)
	x, _ := New(Config{GitHub: "someone/else"}, d)
	w := httptest.NewRecorder()
	x.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/repo", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("another repository: %d %s", w.Code, w.Body)
	}
}

func TestRepoRetryAfter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		h    map[string]string
		want time.Duration
	}{
		{nil, 10 * time.Minute},
		{map[string]string{"Retry-After": "60"}, 10 * time.Minute},
		{map[string]string{"Retry-After": "1800"}, 30 * time.Minute},
		{map[string]string{"Retry-After": "999999999999"}, time.Hour},
		{map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1800001495"}, 25 * time.Minute},
		{map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1"}, 10 * time.Minute},
		{map[string]string{"X-RateLimit-Remaining": "41", "X-RateLimit-Reset": "1800003000"}, 10 * time.Minute},
	} {
		h := http.Header{}
		for k, v := range c.h {
			h.Set(k, v)
		}
		if got := retryAfter(h, now); got != c.want {
			t.Errorf("retryAfter(%v) = %s, want %s", c.h, got, c.want)
		}
	}
}
