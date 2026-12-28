package app

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/navi-crwn/NoteHop/internal/i18n"
)

// https://hel.ink serves the HOP family fonts and app marks: styles, fonts and
// images only. Scripts stay 'self', so notes are never exposed to another origin.
// script-src names hel.ink for one file: the family's hop-ui.js, loaded with an SRI hash (base.html).
const csp = "default-src 'self'; script-src 'self' https://hel.ink; style-src 'self' https://hel.ink; img-src 'self' data: blob: https://hel.ink; media-src 'self' blob:; " +
	"connect-src 'self'; font-src 'self' https://hel.ink; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// aiOrigins are the AI providers a reader can bring their own key for (ai.js).
// The browser calls them directly; NoteHop never sees the text or the key.
var aiOrigins = []string{"https://api.anthropic.com", "https://api.openai.com", "https://generativelanguage.googleapis.com",
	"https://openrouter.ai", "http://localhost:11434", "http://127.0.0.1:11434"}

// cspFor opens connect-src to the AI providers on the pages with an editor
// only, and only when the operator allows API keys (NOTEHOP_AI=on).
func (a *App) cspFor(path string) string {
	if a.cfg.aiMode() != "on" || !(path == "/new" || strings.HasPrefix(path, "/n/") || shortName(strings.TrimPrefix(path, "/"))) {
		return csp
	}
	extra := strings.Join(append(append([]string{}, aiOrigins...), a.cfg.AIOrigins...), " ")
	return strings.Replace(csp, "connect-src 'self'", "connect-src 'self' "+extra, 1)
}

// startedWriter remembers whether the response has begun, so a panic that
// comes late is not answered with a second, mixed-up page.
type startedWriter struct {
	http.ResponseWriter
	started bool
}

func (w *startedWriter) WriteHeader(code int) {
	if code >= 200 {
		w.started = true
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *startedWriter) Write(b []byte) (int, error) {
	w.started = true
	return w.ResponseWriter.Write(b)
}

func (w *startedWriter) Flush() {
	w.started = true
	http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the real writer (live editing needs it).
func (w *startedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// recoverer turns a panic in a handler into a translated 500 page, or the
// JSON error for the API, and logs it with a stack. Once the response has
// started there is nothing to swap in, so the connection is cut instead of
// ending as if the page were complete. net/http's own abort passes through.
func (a *App) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &startedWriter{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			// The pattern, not the path: a note's link name is not for the log.
			log.Printf("panic serving %s %s: %v\n%s", r.Method, r.Pattern, v, debug.Stack())
			if sw.started {
				panic(http.ErrAbortHandler)
			}
			a.serverError(sw, r)
		}()
		next.ServeHTTP(sw, r)
	})
}

// serverError answers a fault on our side. It says nothing about the cause.
func (a *App) serverError(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/hop/") {
		hopFail(w, http.StatusInternalServerError, "server_error", "something went wrong on the server")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		apiErr(w, http.StatusInternalServerError, "err.internal")
		return
	}
	w.Header().Del("Content-Length")
	a.render(w, r, http.StatusInternalServerError, "error", pageData{Title: a.locale(w, r).T("title.server_error"), Fault: true, NoIndex: true})
}

// secure adds security headers, rejects cross-site writes and rate-limits the API.
func (a *App) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", a.cspFor(r.URL.Path))
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), interest-cohort=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		// A note, basic or encrypted, never belongs in a search engine, and
		// neither does an account page, a profile, a file, the API or a route
		// added later: only the pages named in indexablePages may be listed.
		if !crawlable(r.URL.Path) {
			h.Set("X-Robots-Tag", noIndex)
		}
		if a.cfg.SecureCookies {
			h.Set("Strict-Transport-Security", "max-age=63072000")
		}
		// Public text and mock APIs are free to read, but not a free CDN: one
		// address gets 120 requests a minute across /raw and /mock.
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (strings.HasPrefix(r.URL.Path, "/raw/") || strings.HasPrefix(r.URL.Path, "/mock/")) &&
			!a.limit.allow("g"+limitAddr(a.clientIP(r)), 120) {
			a.tooMany(w, "g"+limitAddr(a.clientIP(r)))
			return
		}
		// The control center's calls are signed, not cookie-authenticated,
		// so the cross-site check and the per-address limits don't apply.
		if strings.HasPrefix(r.URL.Path, "/hop/") {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !sameOrigin(r) {
				apiErr(w, http.StatusForbidden, "err.cross_site")
				return
			}
			// Counted twice: per address, and per account for a signed-in browser, so an account cannot get around the
			// limit by moving between networks. Signed out, only the address counts.
			u := a.currentUser(r)
			bucket, rate := writeLimit(r.URL.Path, u != nil)
			keys := []string{bucket + limitAddr(a.clientIP(r))}
			if u != nil {
				keys = append(keys, bucket+"#"+strconv.FormatInt(u.ID, 10))
			}
			for _, k := range keys {
				if !a.limit.allow(k, rate) {
					a.tooMany(w, k)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// writeLimit is the limit a request that changes something counts against: a name for the group of addresses that
// share it, and how many a minute.
func writeLimit(path string, signedIn bool) (bucket string, perMin int) {
	switch {
	case path == "/api/notes" && signedIn:
		return "cu", 120 // importing a backup makes one note after another
	case path == "/api/notes":
		return "c", 30
	case signedIn && strings.HasPrefix(path, "/api/n/") && strings.HasSuffix(path, "/open"):
		return "o", 600 // reading: Export and the to-do, link and code filters open every note of the list
	case path == "/api/files" || (strings.HasPrefix(path, "/api/n/") && strings.HasSuffix(path, "/files")):
		return "f", 20
	case strings.HasPrefix(path, "/in/"):
		return "i", 60
	case strings.HasPrefix(path, "/api/telegram/"):
		return "tg", 600 // everybody's messages come from the few addresses of Telegram; the call carries a secret
	case path == "/api/login" || path == "/api/register" || path == "/api/vault":
		return "a", 15 // auth.go adds a limit per username
	case strings.HasPrefix(path, "/api/recover") || path == "/api/me/secret" || path == "/api/me/recovery" ||
		path == "/api/me/vault/reset" || strings.HasPrefix(path, "/api/me/link-hopid"):
		return "k", 20 // these check a password or a code; recovery.go adds a limit per account
	case path == "/api/me/notes/bulk":
		return "b", 60 // up to 500 notes in one request
	case strings.HasSuffix(path, "/report"):
		return "r", 10 // report.go adds 5 per hour per address
	}
	return "w", 120
}

// tooMany answers 429 and says when the window behind key ends.
func (a *App) tooMany(w http.ResponseWriter, key string) {
	w.Header().Set("Retry-After", strconv.Itoa(a.limit.wait(key)))
	apiErr(w, http.StatusTooManyRequests, "err.rate_limited")
}

// limitAddr is the address a limit is kept for. A home or a phone gets a whole IPv6 /64 and can use a new address for
// every request, so those count as one.
func limitAddr(ip string) string {
	if p, err := netip.ParseAddr(ip); err == nil && p.Is6() && !p.Is4In6() {
		if n, err := p.WithZone("").Prefix(64); err == nil {
			return n.String()
		}
	}
	return ip
}

// Fetch Metadata remains available when no-referrer makes a form's Origin
// opaque. The standard check prefers that browser-controlled metadata and
// falls back to Origin for older clients.
func sameOrigin(r *http.Request) bool {
	return http.NewCrossOriginProtection().Check(r) == nil
}

// clientIP is the address rate limits and quotas are keyed by. With
// NOTEHOP_TRUST_PROXY it reads the first X-Forwarded-For entry, which is only
// safe when the proxy overwrites the header with the connecting address
// (deploy/nginx.conf.example: proxy_set_header X-Forwarded-For $remote_addr);
// a proxy that appends would let a client choose its own address.
func (a *App) clientIP(r *http.Request) string {
	if a.cfg.TrustProxy {
		if f := r.Header.Get("X-Forwarded-For"); f != "" {
			return strings.TrimSpace(strings.Split(f, ",")[0])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limiter is a fixed one-minute window per key. Good enough for a single node.
type limiter struct {
	mu sync.Mutex
	m  map[string]*window
}

type window struct {
	start time.Time
	n     int
}

func newLimiter() *limiter { return &limiter{m: map[string]*window{}} }

func (l *limiter) allow(key string, perMin int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.m[key]
	if w == nil || time.Since(w.start) > time.Minute {
		l.m[key] = &window{start: time.Now(), n: 1}
		return true
	}
	w.n++
	return w.n <= perMin
}

// wait is how many seconds are left in key's window, at least one.
func (l *limiter) wait(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w := l.m[key]; w != nil {
		if left := time.Minute - time.Since(w.start); left > 0 {
			return int(left/time.Second) + 1
		}
	}
	return 1
}

func (l *limiter) gc() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, w := range l.m {
		if time.Since(w.start) > time.Minute {
			delete(l.m, k)
		}
	}
}

// ---------- JSON helpers ----------

func readJSON(w http.ResponseWriter, r *http.Request, v any, max int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			apiErr(w, http.StatusRequestEntityTooLarge, "err.too_large")
		} else {
			apiErr(w, http.StatusBadRequest, "err.bad_request")
		}
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiErr answers with a catalog key ("code"), its English text ("error",
// for curl and logs) and the values for its placeholders ("vars"); the
// browser shows the text in the reader's language. A time.Time value is
// sent as unix seconds so the browser can show it in local time.
func apiErr(w http.ResponseWriter, status int, key string, kv ...any) {
	resp := map[string]any{"error": i18n.T(i18n.Default, key, kv...), "code": key}
	if len(kv) > 1 {
		vars := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			name, _ := kv[i].(string)
			if t, ok := kv[i+1].(time.Time); ok {
				vars[name] = t.Unix()
			} else {
				vars[name] = kv[i+1]
			}
		}
		resp["vars"] = vars
	}
	writeJSON(w, status, resp)
}
