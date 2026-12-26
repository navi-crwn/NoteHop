package app

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// "Link my HOP ID": a password account on a NoteHop connected to a HOP ID hub becomes a HOP ID account, keeping its
// notes. Nothing is ever matched or merged on its own:
//
//  1. The signed-in password account starts at /auth/sso?link=1 and signs in at the hub. The hub only gives a ticket
//     for an account whose e-mail address it has verified.
//  2. The callback changes nothing. It remembers the HOP ID it saw (signed cookie nh_link, ten minutes, bound to
//     this account) and goes back to the security page, which names that HOP ID and asks to confirm. A HOP ID that
//     already has its own NoteHop account is refused there, with the reason.
//  3. The person confirms with the NoteHop password (POST /api/me/link-hopid). The browser proves the password and
//     seals the same vault key with the vault phrase of the HOP ID account, which is that password, so private
//     notes still open. From then on the account signs in with HOP ID; the username sign-in stops.

const (
	linkCookie = "nh_link"
	linkTTL    = 10 * time.Minute
)

type linkClaim struct {
	UID   int64  `json:"uid"`
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Name  string `json:"name"`
	Taken string `json:"taken,omitempty"` // the NoteHop username that already has this HOP ID
	Exp   int64  `json:"exp"`
}

func (a *App) linkKey() []byte {
	m := hmac.New(sha256.New, []byte(a.cfg.SSOSecret))
	m.Write([]byte("notehop/link-hopid"))
	return m.Sum(nil)
}

func (a *App) signLink(c linkClaim) string {
	b, _ := json.Marshal(c)
	body := base64.RawURLEncoding.EncodeToString(b)
	m := hmac.New(sha256.New, a.linkKey())
	m.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// pendingLink is the HOP ID this browser brought back from the hub for account u, or nil.
func (a *App) pendingLink(r *http.Request, u *db.User) *linkClaim {
	if u == nil || u.SSOID != "" || !a.cfg.SSOEnabled() {
		return nil
	}
	ck, err := r.Cookie(linkCookie)
	if err != nil {
		return nil
	}
	body, sig, ok := strings.Cut(ck.Value, ".")
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if !ok || err != nil {
		return nil
	}
	m := hmac.New(sha256.New, a.linkKey())
	m.Write([]byte(body))
	if !hmac.Equal(got, m.Sum(nil)) {
		return nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	var c linkClaim
	if err != nil || json.Unmarshal(raw, &c) != nil || c.UID != u.ID || c.Sub == "" || c.Exp < time.Now().Unix() {
		return nil
	}
	return &c
}

func (a *App) dropLink(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: linkCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.cfg.SecureCookies, SameSite: http.SameSiteLaxMode})
}

// linkCallback handles a ticket asked for with link=1 (step 2): it remembers the HOP ID and changes nothing.
func (a *App) linkCallback(w http.ResponseWriter, r *http.Request, t *ssoTicket) {
	http.SetCookie(w, &http.Cookie{Name: ssoCookie, Path: "/auth/", MaxAge: -1})
	u := a.verifiedUser(r)
	if u == nil || u.SSOID != "" {
		a.authFail(w, r, http.StatusBadRequest, "err.link_no_account")
		return
	}
	c := linkClaim{UID: u.ID, Sub: t.Sub, Email: clip(t.Email, 254), Name: clip(t.Name, 60), Exp: time.Now().Add(linkTTL).Unix()}
	if other, err := a.db.UserBySSO(t.Sub); err == nil {
		c.Taken = other.Username
	}
	http.SetCookie(w, &http.Cookie{Name: linkCookie, Value: a.signLink(c), Path: "/", MaxAge: int(linkTTL.Seconds()),
		HttpOnly: true, Secure: a.cfg.SecureCookies, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/security#link", http.StatusSeeOther)
}

// apiLinkHopID is step 3: {auth, check, vault_wrap}. auth proves the NoteHop password; check and vault_wrap are the
// vault phrase's check value and the vault key sealed with it, made in the browser (security.js).
func (a *App) apiLinkHopID(w http.ResponseWriter, r *http.Request) {
	u := a.verifiedUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	c := a.pendingLink(r, u)
	if c == nil {
		apiErr(w, http.StatusBadRequest, "err.link_expired")
		return
	}
	if c.Taken != "" {
		apiErr(w, http.StatusConflict, "err.link_taken", "user", c.Taken)
		return
	}
	var q struct {
		Auth      string `json:"auth"`
		Check     string `json:"check"`
		VaultWrap string `json:"vault_wrap"`
	}
	if !readJSON(w, r, &q, 4096) {
		return
	}
	auth, err1 := base64.RawURLEncoding.DecodeString(q.Auth)
	check, err2 := base64.RawURLEncoding.DecodeString(q.Check)
	if err1 != nil || err2 != nil || len(auth) != 32 || len(check) != 32 || q.VaultWrap == "" || len(q.VaultWrap) > 1024 {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	if !checkAuth(auth, u.AuthHash) {
		apiErr(w, http.StatusUnauthorized, "err.password_wrong")
		return
	}
	switch err := a.db.LinkSSO(u.ID, c.Sub, c.Email, c.Name, hashAuth(check), q.VaultWrap); {
	case errors.Is(err, db.ErrTaken):
		apiErr(w, http.StatusConflict, "err.link_taken", "user", "")
		return
	case errors.Is(err, db.ErrConflict):
		apiErr(w, http.StatusBadRequest, "err.link_no_account")
		return
	case err != nil:
		log.Printf("link hop id: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.link_failed")
		return
	}
	log.Printf("link hop id: account %d now signs in with HOP ID", u.ID)
	a.dropLink(w)
	linked, err := a.db.UserBySSO(c.Sub)
	if err == nil {
		a.startSession(w, r, linked) // a fresh session: the hub vouched for this account a moment ago
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": u.Username})
}

// apiLinkCancel forgets the HOP ID brought back from the hub; nothing else changes.
func (a *App) apiLinkCancel(w http.ResponseWriter, r *http.Request) {
	if a.verifiedUser(r) == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	a.dropLink(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
