package app

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"
)

// The home page's "built in the open" numbers. The browser may only talk to
// this site (CSP), so the server asks GitHub's public API and keeps the answer
// for an hour (well inside the 60 requests an hour GitHub allows without a token).
// That allowance is counted per address, so a server that runs other apps can find it used up by them. The last good
// answer is therefore kept in the database as well: a restart or an outage shows those numbers, never empty ones.
// NOTEHOP_GITHUB names the repository ("owner/name"); "-" turns this off.

var githubAPI = "https://api.github.com" // tests point this at a fake

var repoRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}/[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

type langShare struct {
	Name  string  `json:"name"`
	Share float64 `json:"share"` // 0..1
}

type repoStats struct {
	Repo    string      `json:"repo"`
	URL     string      `json:"url"`
	Stars   int         `json:"stars"`
	Forks   int         `json:"forks"`
	Issues  int         `json:"issues"`
	License string      `json:"license"`
	Pushed  int64       `json:"pushed"`
	Langs   []langShare `json:"langs"`
	Weeks   []int       `json:"weeks"` // commits per week, the last 52
	Fetched int64       `json:"fetched"`
}

type repoCache struct {
	sync.Mutex
	stats  *repoStats
	next   time.Time // when GitHub may be asked again
	busy   bool
	loaded bool // the copy in the database has been read
}

const (
	repoFresh = time.Hour        // how long an answer is used before GitHub is asked again
	repoRetry = 10 * time.Minute // the shortest wait after a failed try
)

// settingRepoStats names the last good answer in the settings table. It is not in settingsList.
const settingRepoStats = "repo_stats"

func (c Config) repo() string {
	if repoRe.MatchString(c.GitHub) {
		return c.GitHub
	}
	return ""
}

func (a *App) apiRepo(w http.ResponseWriter, r *http.Request) {
	repo := a.cfg.repo()
	if repo == "" {
		a.notFound(w, r)
		return
	}
	c := &a.repoCache
	c.Lock()
	if !c.loaded {
		c.loaded = true
		if s := a.savedRepo(repo); s != nil {
			c.stats, c.next = s, time.Unix(s.Fetched, 0).Add(repoFresh)
		}
	}
	// One fetch at a time. c.next moves on after a failed try too, so an outage costs one call per wait, not one per
	// visit. Visitors get the numbers there are, and only the very first one waits for GitHub.
	if !c.busy && !time.Now().Before(c.next) {
		c.busy = true
		if old := c.stats; old != nil {
			go a.refreshRepo(repo, old)
		} else {
			c.Unlock()
			a.refreshRepo(repo, nil)
			c.Lock()
		}
	}
	s := c.stats
	c.Unlock()
	if s == nil {
		w.Header().Set("Retry-After", strconv.Itoa(int(repoRetry/time.Second)))
		apiErr(w, http.StatusServiceUnavailable, "err.repo_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=600")
	writeJSON(w, http.StatusOK, s)
}

// refreshRepo asks GitHub and stores the answer; old is what is shown until then (nil: nothing).
func (a *App) refreshRepo(repo string, old *repoStats) {
	s, wait, err := fetchRepo(repo)
	if err == nil {
		// GitHub is still counting, or the allowance ran out halfway: keep the parts it left out from last time.
		if old != nil && len(s.Langs) == 0 {
			s.Langs = old.Langs
		}
		if old != nil && len(s.Weeks) == 0 {
			s.Weeks = old.Weeks
		}
		b, _ := json.Marshal(s)
		if err := a.db.SetSetting(settingRepoStats, string(b)); err != nil {
			log.Printf("github stats: not saved: %v", err)
		}
	} else {
		log.Printf("github stats: %v (next try in %s)", err, wait.Round(time.Second))
	}
	c := &a.repoCache
	c.Lock()
	defer c.Unlock()
	c.busy, c.next = false, time.Now().Add(wait)
	if err == nil {
		c.stats = s
	}
}

// savedRepo is the last good answer from the database, nil when there is none for this repository.
func (a *App) savedRepo(repo string) *repoStats {
	v, ok := a.db.Setting(settingRepoStats)
	if !ok {
		return nil
	}
	var s repoStats
	if json.Unmarshal([]byte(v), &s) != nil || s.Repo != repo || s.Fetched <= 0 || s.Fetched > time.Now().Unix() {
		return nil
	}
	return &s
}

// retryAfter is how long to leave GitHub alone after a refusal: until the time it names when the allowance is used up,
// between repoRetry and repoFresh in any case.
func retryAfter(h http.Header, now time.Time) time.Duration {
	wait := repoRetry
	if n, err := strconv.Atoi(h.Get("Retry-After")); err == nil {
		wait = time.Duration(min(n, 86400)) * time.Second
	} else if h.Get("X-RateLimit-Remaining") == "0" {
		if t, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			wait = time.Unix(t, 0).Sub(now) + 5*time.Second
		}
	}
	return min(max(wait, repoRetry), repoFresh)
}

var githubClient = &http.Client{Timeout: 6 * time.Second}

func githubGet(path string, v any) (int, http.Header, error) {
	req, _ := http.NewRequest("GET", githubAPI+path, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "NoteHop")
	res, err := githubClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode, res.Header, nil
	}
	return res.StatusCode, res.Header, json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v)
}

// fetchRepo asks GitHub and says how long to wait before asking again.
func fetchRepo(repo string) (*repoStats, time.Duration, error) {
	var info struct {
		HTMLURL string `json:"html_url"`
		Stars   int    `json:"stargazers_count"`
		Forks   int    `json:"forks_count"`
		Issues  int    `json:"open_issues_count"`
		Pushed  string `json:"pushed_at"`
		License *struct {
			SPDX string `json:"spdx_id"`
		} `json:"license"`
	}
	code, head, err := githubGet("/repos/"+repo, &info)
	if err != nil {
		return nil, repoRetry, err
	}
	if code != http.StatusOK {
		return nil, retryAfter(head, time.Now()), fmt.Errorf("repo %s: HTTP %d", repo, code)
	}
	s := &repoStats{Repo: repo, URL: info.HTMLURL, Stars: info.Stars, Forks: info.Forks, Issues: info.Issues, Fetched: time.Now().Unix()}
	if info.License != nil && info.License.SPDX != "NOASSERTION" {
		s.License = info.License.SPDX
	}
	if t, err := time.Parse(time.RFC3339, info.Pushed); err == nil {
		s.Pushed = t.Unix()
	}
	// Languages and weekly commits are extras: a failure leaves them empty.
	var langs map[string]float64
	if code, _, err := githubGet("/repos/"+repo+"/languages", &langs); err == nil && code == http.StatusOK {
		total := 0.0
		for _, b := range langs {
			total += b
		}
		for n, b := range langs {
			if total > 0 {
				s.Langs = append(s.Langs, langShare{Name: n, Share: b / total})
			}
		}
		sort.Slice(s.Langs, func(i, j int) bool { return s.Langs[i].Share > s.Langs[j].Share })
		if len(s.Langs) > 6 {
			s.Langs = s.Langs[:6]
		}
	}
	var part struct {
		All []int `json:"all"`
	}
	if code, _, err := githubGet("/repos/"+repo+"/stats/participation", &part); err == nil && code == http.StatusOK {
		s.Weeks = part.All // 202 means GitHub is still counting: no weeks this time
	}
	return s, repoFresh, nil
}
