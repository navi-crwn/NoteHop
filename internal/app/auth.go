package app

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// Accounts never send their password. The browser stretches it with PBKDF2
// into two halves: a vault key that stays local (it unlocks the note keys
// saved in the dashboard) and an auth secret that comes here and is hashed
// again with argon2id. So the server can log you in but can't open your notes.

const (
	sessionCookie = "nh_session"
	sessionTTL    = 30 * 24 * time.Hour
	argonMem      = 19 * 1024
	argonTime     = 2
	argonPar      = 1
)

var userRe = regexp.MustCompile(`^[a-z0-9_]{3,32}$`)

func hashAuth(secret []byte) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := argon2.IDKey(secret, salt, argonTime, argonMem, argonPar, 32)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMem, argonTime, argonPar,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func checkAuth(secret []byte, hash string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey(secret, salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash keeps login timing the same whether or not the username exists.
var dummyHash = hashAuth([]byte("notehop-dummy"))

type authReq struct {
	Username string `json:"username"`
	Auth     string `json:"auth"`
}

func (q *authReq) parse() ([]byte, error) {
	q.Username = strings.ToLower(strings.TrimSpace(q.Username))
	if !userRe.MatchString(q.Username) {
		return nil, errors.New("err.bad_username")
	}
	secret, err := base64.RawURLEncoding.DecodeString(q.Auth)
	if err != nil || len(secret) != 32 {
		return nil, errors.New("err.bad_auth")
	}
	return secret, nil
}

func (a *App) apiRegister(w http.ResponseWriter, r *http.Request) {
	if !a.registration() {
		apiErr(w, http.StatusForbidden, "err.registration_closed")
		return
	}
	var q authReq
	if !readJSON(w, r, &q, 1024) {
		return
	}
	secret, err := q.parse()
	if err != nil {
		apiErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if key := a.usernameProblem(q.Username); key != "" {
		// Name the rule and offer a name that passes it.
		apiErr(w, http.StatusBadRequest, key, "name", q.Username, "example", a.usernameSuggestion(q.Username))
		return
	}
	u, err := a.db.CreateUser(q.Username, hashAuth(secret))
	if errors.Is(err, db.ErrTaken) {
		apiErr(w, http.StatusConflict, "err.username_taken")
		return
	}
	if err != nil {
		log.Printf("register: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.register_failed")
		return
	}
	a.startSession(w, r, u)
	writeJSON(w, http.StatusCreated, map[string]string{"username": u.Username})
}

func (a *App) apiLogin(w http.ResponseWriter, r *http.Request) {
	var q authReq
	if !readJSON(w, r, &q, 1024) {
		return
	}
	secret, err := q.parse()
	if err != nil {
		apiErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// Guessing one account's password from many addresses: a limit per username, on top of the one per address. An
	// unknown name is counted the same way, so the answer does not tell which names exist.
	if key := "l" + q.Username; !a.limit.allow(key, 20) {
		a.tooMany(w, key)
		return
	}
	u, err := a.db.UserByName(q.Username)
	if err != nil {
		checkAuth(secret, dummyHash)
		apiErr(w, http.StatusUnauthorized, "err.bad_login")
		return
	}
	if !checkAuth(secret, u.AuthHash) {
		// An account linked to HOP ID (or made by it) has no password here any more: say where to sign in.
		if u.SSOID != "" && u.AuthHash == "" && a.cfg.SSOEnabled() {
			apiErr(w, http.StatusUnauthorized, "err.login_use_hopid", "name", a.cfg.SSOName)
			return
		}
		apiErr(w, http.StatusUnauthorized, "err.bad_login")
		return
	}
	if u.Status == db.StatusSuspended {
		apiErr(w, http.StatusForbidden, "err.account_suspended")
		return
	}
	a.startSession(w, r, u)
	// vault_wrap: the vault key sealed with the key from the password, once
	// the password has been changed or reset (empty before; see recovery.go).
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username, "vault_wrap": u.VaultWrap})
}

// startSession signs u in at this browser. Whatever session the browser held before
// belongs to whoever was signed in then, so that row ends here: a new sign-in never
// leaves the old account's session behind.
func (a *App) startSession(w http.ResponseWriter, r *http.Request, u *db.User) string {
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		_ = a.db.DeleteSession(hashHex(c.Value))
	}
	tok := randToken(40)
	if err := a.db.CreateSession(hashHex(tok), u.ID, sessionTTL); err != nil {
		log.Printf("session: %v", err)
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true, Secure: a.cfg.SecureCookies,
		SameSite: http.SameSiteLaxMode, MaxAge: int(sessionTTL.Seconds()),
	})
	return hashHex(tok)
}

// reLoginWindow is how old the account server's own stamp of a sign-in may be for a vault reset: the five minutes
// asked for (max_age) and the minute of slack the contract allows for clocks and the trip through the hub.
const (
	reLoginAge    = 300
	reLoginWindow = (reLoginAge + 60) * time.Second
)

// freshlyLoggedIn is the proof a vault reset needs on top of freshlyVouched: for a HOP ID account, this very session
// was made from a ticket whose auth_time (the account server's stamp of an interactive sign-in) is recent. A cookie
// kept alive by quiet re-checks never has one. A password account has no account server and passes (its own,
// existing confirmation applies).
func (a *App) freshlyLoggedIn(r *http.Request, u *db.User) bool {
	if u.SSOID == "" {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	at, err := a.db.SessionLoginAt(hashHex(c.Value))
	if err != nil || at <= 0 {
		return false
	}
	age := time.Since(time.Unix(at, 0))
	return age <= reLoginWindow && age >= -time.Minute
}

// endSession drops this browser's session row and cookie, nothing else.
func (a *App) endSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = a.db.DeleteSession(hashHex(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: a.cfg.SecureCookies, SameSite: http.SameSiteLaxMode})
}

func (a *App) apiLogout(w http.ResponseWriter, r *http.Request) {
	u := a.currentUser(r)
	a.endSession(w, r)
	out := map[string]any{"ok": true}
	if u != nil && u.SSOID != "" {
		// A HOP ID account signs out of the whole family and comes back here.
		if next := a.hubLogoutURL(); next != "" {
			out["next"] = next
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// currentUser is the account behind this browser's session cookie, whether or not the
// account server has vouched for it lately. Use it where the session only decides
// what a note's owner may do (so text being written is never refused halfway); use
// verifiedUser for anything that shows or changes the account itself.
func (a *App) currentUser(r *http.Request) *db.User {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil
	}
	u, err := a.db.UserBySession(hashHex(c.Value))
	if err != nil || u.Status == db.StatusSuspended {
		return nil
	}
	return u
}

// recheckAfter is how long the account server's word is trusted. A HOP ID session older
// than this is not shown as an account and does not open the account pages until the
// browser has been through the account server again, which costs nothing while the same
// HOP ID is still signed in there and swaps the account if it is not. A var so tests can move it.
var recheckAfter = 5 * time.Minute

// sessionState is the account behind the cookie (nil when there is none) and whether it can be
// taken at its word: a password account always, a HOP ID account while the account server
// vouched for it recently. A live but not fresh session is "stale": worth one silent trip.
func (a *App) sessionState(r *http.Request) (*db.User, bool) {
	u := a.currentUser(r)
	if u == nil {
		return nil, false
	}
	if u.SSOID == "" || !a.cfg.SSOEnabled() {
		return u, true
	}
	c, _ := r.Cookie(sessionCookie)
	at, err := a.db.SessionVerifiedAt(hashHex(c.Value))
	if err == nil && time.Since(at) <= recheckAfter {
		return u, true
	}
	// Stale. While the account server cannot confirm the account right now (unreachable, or it
	// answered "not now" and the cooldown cookie is set) the session already held here stays
	// trusted: nobody is signed out, locked out or sent away; the re-check is tried again later.
	return u, a.cooling(r) || !a.hubUp()
}

// verifiedUser is the account to show and to act as: the session's, but only while the
// account server has vouched for it recently. A stale session may belong to an account that
// is no longer the one signed in there (switched without signing out), so it counts as
// nobody until the next trip through the account server.
func (a *App) verifiedUser(r *http.Request) *db.User {
	u, fresh := a.sessionState(r)
	if !fresh {
		return nil
	}
	return u
}

// freshlyVouched is the strict proof for actions that cannot be undone or that hand over control (a vault reset,
// taking a note over): for a HOP ID account, the account server must have vouched for THIS session within
// recheckAfter, with no shortcut. verifiedUser would also pass a stale session while the hub is unreachable, while
// the (unsigned, so forgeable) cooldown cookie is set, or when single sign-on is switched off; that leniency keeps
// pages open and is wrong here. A password account has no hub: its session is all there is.
func (a *App) freshlyVouched(r *http.Request, u *db.User) bool {
	if u.SSOID == "" {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || !a.cfg.SSOEnabled() {
		return false
	}
	at, err := a.db.SessionVerifiedAt(hashHex(c.Value))
	return err == nil && time.Since(at) <= recheckAfter
}

// vaultStale answers 409 when a write that seals something with the vault key comes from a page that was loaded
// before the vault was reset: its key is out of date, and what it sealed could never be opened. Callers that send no
// generation (the command line, other apps) are not affected.
func (a *App) vaultStale(w http.ResponseWriter, r *http.Request, u *db.User) bool {
	if epochCurrent(r, u) {
		return false
	}
	apiErr(w, http.StatusConflict, "err.vault_stale")
	return true
}

// epochCurrent is false only when the request names a vault generation that is not the account's current one.
func epochCurrent(r *http.Request, u *db.User) bool {
	h := r.Header.Get("X-Vault-Epoch")
	return h == "" || u == nil || h == strconv.FormatInt(u.VaultEpoch, 10)
}

// recheckCooldown marks a browser the account server answered "not now" (temporarily_unavailable):
// no page asks again for a minute, so a hub that keeps saying so is not visited on every navigation.
const recheckCooldown = "nh_recheck"

func (a *App) cooling(r *http.Request) bool {
	c, err := r.Cookie(recheckCooldown)
	return err == nil && c.Value != ""
}

// accountPage is the gate of a page that belongs to a signed-in account. It returns the
// verified account, or has already answered: a stale HOP ID session goes through the account
// server once, quietly (prompt=none), and comes back; nobody goes to sign in. Never a loop:
// the way back carries _rc=1, and a session still unconfirmed then gets a message instead.
func (a *App) accountPage(w http.ResponseWriter, r *http.Request) *db.User {
	u, fresh := a.sessionState(r)
	if u != nil && fresh {
		return u
	}
	w.Header().Set("Cache-Control", "no-store")
	here := r.URL.Path
	switch {
	case u == nil:
		http.Redirect(w, r, "/login?next="+url.QueryEscape(here), http.StatusSeeOther)
	case r.URL.Query().Get("_rc") != "":
		a.authFail(w, r, http.StatusBadRequest, "err.sso_recheck")
	default:
		http.Redirect(w, r, "/auth/sso?prompt=none&next="+url.QueryEscape(here), http.StatusFound)
	}
	return nil
}

func (a *App) apiMe(w http.ResponseWriter, r *http.Request) {
	u := a.verifiedUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"username": u.Username, "sso": u.SSOID != "", "vault_wrap": u.VaultWrap,
		"recovery": a.recoveryStatus(u)})
}

func (a *App) apiMyNotes(w http.ResponseWriter, r *http.Request) {
	u := a.verifiedUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	notes, next, err := a.db.NotesByOwner(u.ID, before)
	if err != nil {
		log.Printf("my notes: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.load_notes_failed")
		return
	}
	// A basic note is named from its own text, which the server can read
	// anyway; an encrypted note's title lives only in the vault blob.
	for i := range notes {
		notes[i].Title = publicTitle(&db.Note{Encrypted: notes[i].Encrypted, Content: notes[i].Content})
		notes[i].Content = ""
	}
	res := map[string]any{"notes": notes}
	if next != 0 { // more notes: the same request with ?before=<next>
		res["next"] = strconv.FormatInt(next, 10)
	}
	writeJSON(w, http.StatusOK, res)
}
