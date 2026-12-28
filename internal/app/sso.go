package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// Single sign-on with an account server you run (NOTEHOP_SSO_URL). That
// server owns the account (sign-up, password, social logins, 2FA, email
// verification and resets); NoteHop only receives a short-lived ticket
// signed with the shared secret and keeps a local account linked by the
// server's user id. Since NoteHop never sees that password, the vault key
// for the dashboard comes from a separate phrase (see apiVault).

const (
	ssoCookie = "nh_sso"
	outCookie = "nh_out" // signed out by the hub, see ssoLogout
)

type ssoTicket struct {
	Sub      string   `json:"sub"`
	Aud      string   `json:"aud"` // the client the ticket is for; checked when set
	Email    string   `json:"email"`
	Name     string   `json:"name"`
	Username string   `json:"username"` // v2: the account server's username, used for a new account when free
	Avatar   string   `json:"avatar"`
	Admin    bool     `json:"admin"`
	Roles    []string `json:"roles"` // v2: nil when absent; present means promote or demote the local role
	Status   string   `json:"status"`
	// v2: "say who made what I share" at the account server; nil when absent.
	ShowOwner *bool  `json:"show_owner"`
	AuthTime  int64  `json:"auth_time"` // v2: when the person last signed in for real at the account server; 0 = unknown
	State     string `json:"state"`
	Iat       int64  `json:"iat"`
	Exp       int64  `json:"exp"`
	Jti       string `json:"jti"`
	V         int    `json:"v"`
}

// roleFromRoles maps the account server's roles to the local role: the
// owner, a global admin or an admin of this app is an admin here, anyone
// else a user. Called only when the ticket or profile carries roles.
func (a *App) roleFromRoles(roles []string) string {
	for _, r := range roles {
		if r == "owner" || r == "admin" || r == "admin:"+a.cfg.SSOClient {
			return db.RoleAdmin
		}
	}
	return db.RoleUser
}

var errBadTicket = errors.New("bad ticket")

// parseTicket checks the signature and lifetime of a sign-on ticket:
// b64u(json) "." b64u(HMAC-SHA256(secret, b64u(json))).
func parseTicket(raw, secret string, now time.Time) (*ssoTicket, error) {
	body, sig, ok := strings.Cut(raw, ".")
	if !ok || body == "" || sig == "" {
		return nil, errBadTicket
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, mac.Sum(nil)) {
		return nil, errBadTicket
	}
	js, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, errBadTicket
	}
	var t ssoTicket
	if err := json.Unmarshal(js, &t); err != nil || t.Sub == "" || t.Jti == "" || t.State == "" {
		return nil, errBadTicket
	}
	n := now.Unix()
	if t.Exp < n || t.Iat > n+60 || t.Exp-t.Iat > 600 {
		return nil, errBadTicket
	}
	return &t, nil
}

// usedTickets remembers ticket ids until they expire, so each works once.
type usedTickets struct {
	sync.Mutex
	m map[string]int64
}

func (u *usedTickets) first(jti string, exp int64) bool {
	u.Lock()
	defer u.Unlock()
	now := time.Now().Unix()
	for k, e := range u.m {
		if e < now {
			delete(u.m, k)
		}
	}
	if _, seen := u.m[jti]; seen {
		return false
	}
	u.m[jti] = exp
	return true
}

// safeNext keeps post-login redirects on this site. Browsers drop tabs and
// line breaks from a URL and read a backslash as a slash, so "/<tab>/host"
// would leave the site: control characters and backslashes are refused.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsFunc(next, func(r rune) bool {
		return r < ' ' || r == 0x7f || r == '\\'
	}) {
		return "/dashboard"
	}
	return next
}

// ssoStart sends the visitor to the account server to sign in. With prompt=none it is the
// quiet re-check of a session already held here: the account server must never show a page,
// it answers with a ticket (same or another account) or with error=login_required.
func (a *App) ssoStart(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.SSOEnabled() {
		a.notFound(w, r)
		return
	}
	state := randToken(32)
	silent := r.FormValue("prompt") == "none"
	relogin := !silent && r.FormValue("prompt") == "login" // a sign-in the account server must have seen just now
	mark := state + "|" + url.QueryEscape(safeNext(r.FormValue("next")))
	link := !silent && !relogin && r.FormValue("link") == "1" // "Link my HOP ID" (linkhopid.go)
	if link {
		if u := a.verifiedUser(r); u == nil || u.SSOID != "" {
			http.Redirect(w, r, "/security", http.StatusSeeOther)
			return
		}
		mark += "|link"
	} else if silent {
		mark += "|none"
	} else if relogin {
		mark += "|login"
	}
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Value: mark,
		Path: "/auth/", HttpOnly: true, Secure: a.cfg.SecureCookies, SameSite: http.SameSiteLaxMode, MaxAge: 900})
	q := url.Values{"state": {state}, "return_to": {a.cfg.BaseURL + "/auth/sso/callback"}}
	path := "/sso/" + url.PathEscape(a.cfg.SSOClient)
	if relogin {
		q.Set("max_age", strconv.Itoa(reLoginAge))
	}
	if silent {
		q.Set("prompt", "none")
	} else {
		// A provider button (Google, say) skips the account server's login page.
		// Only configured ids are passed on; anything else gets the plain login.
		for _, p := range a.cfg.SSOProviders {
			if p.URL == r.FormValue("provider") {
				path += "/" + url.PathEscape(p.URL)
			}
		}
	}
	http.Redirect(w, r, a.cfg.SSOURL+path+"?"+q.Encode(), http.StatusFound)
}

// withRC marks a path as "you have just been through the account server". A page that still
// finds the session unconfirmed with this mark shows a message instead of going round again.
func withRC(dest string) string {
	if strings.Contains(dest, "?") {
		return dest + "&_rc=1"
	}
	return dest + "?_rc=1"
}

func (a *App) ssoCallback(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.SSOEnabled() {
		a.notFound(w, r)
		return
	}
	c, err := r.Cookie(ssoCookie)
	if err != nil {
		a.authFail(w, r, http.StatusBadRequest, "err.sso_cookie")
		return
	}
	state, rest, _ := strings.Cut(c.Value, "|")
	next, flag, _ := strings.Cut(rest, "|")
	next, _ = url.QueryUnescape(next)
	silent := flag == "none"
	relogin := flag == "login"
	link := flag == "link"
	if e := r.FormValue("error"); e != "" {
		// Only the answer to a silent check, carrying our own state, counts.
		if !silent || !hmac.Equal([]byte(r.FormValue("state")), []byte(state)) {
			a.authFail(w, r, http.StatusBadRequest, "err.sso_ticket")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: ssoCookie, Path: "/auth/", MaxAge: -1})
		dest := safeNext(next)
		if e == "login_required" {
			// The account server has no session for this browser, so whatever account this app still
			// held is not valid. Public pages stay open as a guest; account pages go to sign in.
			a.endSession(w, r)
		} else {
			// temporarily_unavailable or anything else: keep the session, ask again on a later page load.
			http.SetCookie(w, &http.Cookie{Name: recheckCooldown, Value: "1", Path: "/", MaxAge: 60, HttpOnly: true, Secure: a.cfg.SecureCookies, SameSite: http.SameSiteLaxMode})
			dest = withRC(dest)
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}
	t, err := parseTicket(r.FormValue("ticket"), a.cfg.SSOSecret, time.Now())
	// A ticket the server made for another of its apps must not work here.
	if err != nil || !hmac.Equal([]byte(t.State), []byte(state)) || (t.Aud != "" && t.Aud != a.cfg.SSOClient) || !a.used.first(t.Jti, t.Exp) {
		a.authFail(w, r, http.StatusBadRequest, "err.sso_ticket")
		return
	}
	// The account server never issues a ticket for an account that is not active; refuse one that says
	// otherwise before any local account is made or linked (older servers send no status).
	if t.Status != "" && t.Status != "active" {
		a.authFail(w, r, http.StatusForbidden, "err.account_suspended")
		return
	}
	if link {
		a.linkCallback(w, r, t)
		return
	}
	// A sign-in asked for with max_age is only believed from the signed ticket: a browser can drop the parameter on
	// the way to the account server, but it cannot forge auth_time. An old account server sends none (0): refused,
	// with nothing changed, rather than let the action through unchecked.
	if relogin {
		switch age := time.Since(time.Unix(t.AuthTime, 0)); {
		case t.AuthTime <= 0:
			a.authFail(w, r, http.StatusForbidden, "err.sso_hub_old")
			return
		case age > reLoginWindow || age < -time.Minute:
			a.authFail(w, r, http.StatusForbidden, "err.sso_not_fresh")
			return
		}
	}
	u, err := a.linkSSOUser(t)
	if errors.Is(err, errRegClosed) {
		a.authFail(w, r, http.StatusForbidden, "err.sso_closed")
		return
	}
	if err != nil {
		log.Printf("sso: %v", err)
		a.authFail(w, r, http.StatusInternalServerError, "err.sso_failed")
		return
	}
	if u.Status == db.StatusSuspended {
		a.authFail(w, r, http.StatusForbidden, "err.account_suspended")
		return
	}
	// The account the browser held before this ticket: the same one means the re-check just
	// confirmed it (its vault key in this browser stays valid); another one means the account
	// was switched at the account server, and the old session ends inside startSession.
	old := a.currentUser(r)
	same := old != nil && old.ID == u.ID
	if tok := a.startSession(w, r, u); tok != "" && relogin {
		if err := a.db.SetSessionLoginAt(tok, t.AuthTime); err != nil {
			log.Printf("sso: login stamp: %v", err)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Path: "/auth/", MaxAge: -1})
	dest := safeNext(next)
	if silent {
		dest = withRC(dest)
	}
	// A sign-in asked for before a vault reset goes straight on: the person forgot the phrase the vault page would ask for.
	if (silent && same) || relogin {
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}
	// The vault page opens straight to next when this browser already holds
	// the vault key of this account, and asks for the vault phrase otherwise.
	http.Redirect(w, r, "/vault?next="+url.QueryEscape(dest), http.StatusSeeOther)
}

var errRegClosed = errors.New("registration closed")

// linkSSOUser finds the NoteHop account for a signed-on user, or makes one.
// Existing password accounts are never matched here (they have no e-mail);
// their owner links them on purpose from the security page (linkhopid.go).
func (a *App) linkSSOUser(t *ssoTicket) (*db.User, error) {
	prof := db.User{SSOID: t.Sub, Email: clip(t.Email, 254), DisplayName: clip(t.Name, 60), Avatar: a.avatarURL(t.Avatar),
		ShowOwner: t.ShowOwner == nil || *t.ShowOwner}
	if t.Roles != nil {
		prof.Role = a.roleFromRoles(t.Roles)
	}
	for try := 0; try < 6; try++ {
		u, err := a.db.UserBySSO(t.Sub)
		if err == nil {
			// A ticket lives two minutes. A profile or a suspension the hub sent after making this one is newer and stays.
			made := t.Iat * 1000
			newer := u.ProfileAt > made
			if !newer {
				u.Email, u.DisplayName, u.Avatar = prof.Email, prof.DisplayName, prof.Avatar
			}
			if !newer && t.ShowOwner != nil {
				u.ShowOwner = *t.ShowOwner
			}
			if err := a.db.UpdateSSOProfile(u); err != nil {
				return nil, err
			}
			// Otherwise the ticket counts: the hub calls the account active now, so a missed "active" is repaired by signing in.
			if t.Status != "" && made > u.StatusAt {
				if err := a.setStatus(u, t.Status); err != nil {
					return nil, err
				}
			}
			if !newer {
				if _, err := a.takeHubName(u, t.Username); err != nil {
					return nil, err
				}
			}
			if err := a.db.SetHubTimes(u.ID, ticketTime(t, t.Status != ""), ticketTime(t, true)); err != nil {
				return nil, err
			}
			// A v2 ticket carries roles: it promotes and demotes alike.
			if t.Roles != nil && prof.Role != u.Role {
				u.Role = prof.Role
				return u, a.db.SetRole(u.ID, u.Role)
			}
			return u, nil
		}
		if !errors.Is(err, db.ErrNotFound) {
			return nil, err
		}
		if !a.registration() {
			return nil, errRegClosed
		}
		u = &prof
		// The name from the account server, or one that says nothing: never one made from the e-mail address, which
		// would show on /@name.
		u.Username = neutralName()
		if n := strings.ToLower(strings.TrimSpace(t.Username)); try == 0 && a.goodHubName(n) {
			u.Username = n
		}
		err = a.db.CreateSSOUser(u)
		if err == nil {
			err = a.db.SetHubTimes(u.ID, ticketTime(t, t.Status != ""), ticketTime(t, true))
		}
		if !errors.Is(err, db.ErrTaken) {
			return u, err
		}
		// Taken: either the username (try another) or the sign-on id was
		// linked by a parallel request (the next lookup finds it).
	}
	return nil, errors.New("no free username")
}

// ticketTime is when the hub made a ticket, in unix milliseconds like the time of an event; 0 when it does not count.
func ticketTime(t *ssoTicket, counts bool) int64 {
	if !counts {
		return 0
	}
	return t.Iat * 1000
}

// clip keeps the first n letters. Letters, not bytes: a cut inside one leaves a broken character.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

// avatarURL turns the avatar the account server sent into an address that
// works from any host. A path ("/storage/avatars/x.png", "avatars/x.png") or a
// scheme-less "//host/x.png" only means something on the account server's own
// host, so it is resolved against NOTEHOP_SSO_URL; anything else must already
// be an absolute http(s) address. What can't be made into one (other schemes,
// credentials, no host, longer than 500 bytes) is dropped rather than cut in
// half, so the control center never shows a broken picture.
func (a *App) avatarURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 500 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if !u.IsAbs() {
		base, err := url.Parse(a.cfg.SSOURL)
		if err != nil || base.Host == "" {
			return ""
		}
		if u.Host == "" {
			u.Path = "/" + strings.TrimLeft(u.Path, "/") // relative to the account server's root
		}
		u = base.ResolveReference(u)
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	if s := u.String(); len(s) <= 500 {
		return s
	}
	return ""
}

// authFail shows a sign-in error page; key is a catalog key.
func (a *App) authFail(w http.ResponseWriter, r *http.Request, status int, key string) {
	l := a.locale(w, r)
	a.render(w, r, status, "error", pageData{Title: l.T("title.sign_in_failed"), Msg: l.T(key), NoIndex: true})
}

// ---------- vault phrase for single sign-on accounts ----------

// vaultPage unlocks (or, the first time, creates) the vault key of a single
// sign-on account. A password account's key comes from its password, so for it
// the page is an "Unlock" card that asks only for the password: the key
// lives in the tab where it was typed, and a new tab used to land on the guest
// sign-in page next to the person's own avatar.
func (a *App) vaultPage(w http.ResponseWriter, r *http.Request) {
	u := a.accountPage(w, r)
	if u == nil {
		return
	}
	a.render(w, r, http.StatusOK, "vault", pageData{Title: a.locale(w, r).T("title.vault"), User: u, NoIndex: true})
}

// apiVault receives HMAC(vault, "notehop/vault-check") from the browser, never
// the vault key itself. The first call stores it (hashed like a login secret);
// later calls only say whether the phrase matches, so a typo doesn't leave the
// dashboard silently locked.
func (a *App) apiVault(w http.ResponseWriter, r *http.Request) {
	u := a.verifiedUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	if u.SSOID == "" {
		apiErr(w, http.StatusBadRequest, "err.vault_password_account")
		return
	}
	var q struct {
		Check string `json:"check"`
	}
	if !readJSON(w, r, &q, 1024) {
		return
	}
	check, err := base64.RawURLEncoding.DecodeString(q.Check)
	if err != nil || len(check) != 32 {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	if u.VaultCheck == "" {
		err := a.db.SetVaultCheck(u.ID, hashAuth(check))
		if err == nil {
			writeJSON(w, http.StatusCreated, map[string]bool{"created": true})
			return
		}
		if !errors.Is(err, db.ErrConflict) {
			log.Printf("vault: %v", err)
			apiErr(w, http.StatusInternalServerError, "err.vault_save_failed")
			return
		}
		// Set by another tab meanwhile: check against that one.
		if u, err = a.db.UserBySSO(u.SSOID); err != nil {
			apiErr(w, http.StatusInternalServerError, "err.vault_check_failed")
			return
		}
	}
	if !checkAuth(check, u.VaultCheck) {
		apiErr(w, http.StatusUnauthorized, "err.vault_wrong")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"created": false, "vault_wrap": u.VaultWrap})
}

// hubLogoutURL is where a signed-out HOP ID account goes next: the account
// server's logout, told to return to this app's home once the chain is done.
// Empty when single sign-on or the public address is not configured.
func (a *App) hubLogoutURL() string {
	hub, home := strings.TrimRight(a.cfg.SSOURL, "/"), strings.TrimRight(a.cfg.BaseURL, "/")
	if hub == "" || home == "" {
		return ""
	}
	return hub + "/logout?return=" + url.QueryEscape(home+"/")
}

// ssoLogout is a step of the account server's chained logout: signing out
// there (or in another app of the family) sends the browser through every
// app's logout address in turn, so a session here does not outlive the others.
// It goes on to ?next=, but only to an https address on the account server's
// own domain (hub.hel.ink -> hel.ink and its subdomains).
//
// The address is a plain GET, so anybody can link to it. What the browser says
// about the request (Sec-Fetch-*) decides what it may do:
//   - an image, a frame or a script on another page: nothing at all;
//   - a step that comes from the family's own domain, as the chain does, or a
//     browser that does not say: the session ends here;
//   - anything else (a link on another site, in an e-mail or in a note): the
//     session is only marked as unconfirmed. The next page asks the account
//     server, which ends it when the person did sign out there and confirms it
//     when they did not. A chain that starts on another domain ends up here
//     too, and still signs out. A password account has no account server to
//     ask and is not part of the family's sign-out: it stays signed in.
func (a *App) ssoLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if embedded(r) {
		apiErr(w, http.StatusForbidden, "err.cross_site")
		return
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-site":
		if _, err := r.Cookie(sessionCookie); err == nil {
			// No page of ours opens here: this tells the next one to forget the account's keys (app.js reads and clears it).
			http.SetCookie(w, &http.Cookie{Name: outCookie, Value: "1", Path: "/", MaxAge: 30 * 86400, Secure: a.cfg.SecureCookies, SameSite: http.SameSiteLaxMode})
		}
		a.endSession(w, r)
	default:
		if c, err := r.Cookie(sessionCookie); err == nil {
			if err := a.db.UnverifySession(hashHex(c.Value)); err != nil {
				log.Printf("sso logout: %v", err)
			}
		}
	}
	next := "/"
	if n := r.URL.Query().Get("next"); familyURL(n, a.cfg.SSOURL) {
		next = n
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// embedded reports whether the browser fetched this address for another page (a picture, a frame, a script, a preload)
// and not because somebody went there. Sec-Fetch-Mode is the test for most of them: a service worker that passes a
// page load on changes Sec-Fetch-Dest but keeps the mode.
func embedded(r *http.Request) bool {
	if m := r.Header.Get("Sec-Fetch-Mode"); m != "" && m != "navigate" {
		return true
	}
	switch r.Header.Get("Sec-Fetch-Dest") {
	case "iframe", "frame", "fencedframe", "embed", "object":
		return true
	}
	return strings.HasPrefix(r.Header.Get("Sec-Purpose"), "prefetch")
}

// countrySeconds are the names under a country's domain where anybody can register (co.uk, com.au, web.id).
var countrySeconds = strings.Fields("ac asso biz co com desa edu firm gen go gob gouv gov gv id ind info ltd me mil my name ne net nom nic or org plc ponpes press pro sch web")

// familyURL reports whether u is an https address on the domain of the
// account server at sso (the parent domain of its host).
func familyURL(u, sso string) bool {
	if u == "" || sso == "" {
		return false
	}
	t, err := url.Parse(u)
	h, err2 := url.Parse(sso)
	if err != nil || err2 != nil || t.Scheme != "https" || t.Host == "" || t.User != nil {
		return false
	}
	base, own := h.Hostname(), 2
	parts := strings.Split(base, ".")
	if n := len(parts); n > 2 && len(parts[n-1]) == 2 && slices.Contains(countrySeconds, parts[n-2]) {
		own = 3 // example.co.uk, not co.uk, which is open to everybody
	}
	if len(parts) > own {
		base = strings.Join(parts[len(parts)-own:], ".")
	}
	host := t.Hostname()
	return host == base || strings.HasSuffix(host, "."+base)
}
