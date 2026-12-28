package app

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// Recovery codes and changing the password (or, for single sign-on accounts,
// the vault phrase). The vault key never comes here. The browser seals it
// with each recovery code and with the key from the password; the server keeps
// those sealed copies (users.vault_wrap, recovery_codes.wrap) and SHA-256 of
// each code's proof (HKDF of the code, see NHC.recoveryKeys). So it can tell a
// right code from a wrong one and hand back that code's sealed copy, but it
// can't open any of them. Without a code, nobody can reset a password: that
// is the price of a server that can't read your notes.

const (
	recoveryCount = 8
	maxProofs     = 10 // proofs of one typed code in one request: one for each value it may have been made with
)

var wrapRe = regexp.MustCompile(`^[A-Za-z0-9_-]{40,300}$`)

func secret32(s string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	return b, err == nil && len(b) == 32
}

// proves checks the account's current secret: the login secret for password
// accounts, the vault phrase check for single sign-on ones.
func proves(u *db.User, current string) bool {
	b, ok := secret32(current)
	hash := u.AuthHash
	if u.SSOID != "" {
		hash = u.VaultCheck
	}
	if !ok || hash == "" {
		checkAuth([]byte("x"), dummyHash) // same work either way
		return false
	}
	return checkAuth(b, hash)
}

func proofHash(proof []byte) string { s := sha256.Sum256(proof); return hex.EncodeToString(s[:]) }

// recoveryTickets lets the second step of a recovery (the new password) use
// the code checked in the first step, once, within ten minutes.
type recoveryTickets struct {
	sync.Mutex
	m map[string]recoveryTicket
}

type recoveryTicket struct {
	user int64
	slot int
	exp  time.Time
}

func (t *recoveryTickets) put(user int64, slot int) string {
	t.Lock()
	defer t.Unlock()
	for k, v := range t.m {
		if time.Now().After(v.exp) {
			delete(t.m, k)
		}
	}
	tok := randToken(32)
	t.m[tok] = recoveryTicket{user: user, slot: slot, exp: time.Now().Add(10 * time.Minute)}
	return tok
}

func (t *recoveryTickets) take(tok string) (recoveryTicket, bool) {
	t.Lock()
	defer t.Unlock()
	v, ok := t.m[tok]
	delete(t.m, tok)
	return v, ok && time.Now().Before(v.exp)
}

// dropUser forgets the recoveries an account had started: its id may go to the next account.
func (t *recoveryTickets) dropUser(user int64) {
	t.Lock()
	defer t.Unlock()
	for k, v := range t.m {
		if v.user == user {
			delete(t.m, k)
		}
	}
}

type recoveryStatus struct {
	Total   int   `json:"total"`
	Left    int   `json:"left"`
	Created int64 `json:"created"`
	Unsure  bool  `json:"unsure"` // the name may have changed since these codes were made: new ones are safer
}

// recoverySalt is what the browser mixes into an account's recovery codes: something that never changes. A HOP ID
// account's username follows the hub, so it is the HOP ID itself; a password account's username is fixed. It is stored
// with every set, so linking a HOP ID or a rename leaves the codes as they are.
func recoverySalt(u *db.User) string {
	if u.SSOID != "" {
		return "sub/" + u.SSOID
	}
	return u.Username
}

// recoverySalts are the values the recover page tries for the signed-in HOP ID account: what its codes were made with, or
// every name they may have been made with. Only the account itself is told; signed out, the typed username is the value.
// legacy says that a name is among them, so the page can also ask for one it does not know.
func (a *App) recoverySalts(u *db.User) (salts []string, legacy bool) {
	codes, err := a.db.RecoveryCodes(u.ID)
	if err != nil {
		log.Printf("recovery codes: %v", err)
	}
	add := func(s string) {
		if s != "" && !slices.Contains(salts, s) && len(salts) < maxProofs-1 {
			salts = append(salts, s)
		}
	}
	for _, c := range codes {
		add(c.Salt)
		for _, n := range c.Names {
			add(n)
		}
	}
	for _, s := range salts {
		legacy = legacy || !strings.HasPrefix(s, "sub/")
	}
	add(recoverySalt(u))
	return salts, legacy
}

// recoverPage is the way back in with a recovery code.
func (a *App) recoverPage(w http.ResponseWriter, r *http.Request) {
	d := pageData{Title: a.locale(w, r).T("rec.title")}
	if u := a.currentUser(r); u != nil && u.SSOID != "" {
		salts, legacy := a.recoverySalts(u)
		b, _ := json.Marshal(salts)
		d.RecoverSalts, d.RecoverLegacy, d.RecoverUnsure = string(b), legacy, a.recoveryStatus(u).Unsure
	}
	a.render(w, r, http.StatusOK, "recover", d)
}

func (a *App) recoveryStatus(u *db.User) recoveryStatus {
	codes, err := a.db.RecoveryCodes(u.ID)
	if err != nil {
		log.Printf("recovery codes: %v", err)
	}
	var s recoveryStatus
	for _, c := range codes {
		s.Total++
		if c.Used == 0 {
			s.Left++
			s.Unsure = s.Unsure || (c.Salt == "" && u.SSOID != "")
		}
		s.Created = c.Created
	}
	return s
}

func (a *App) securityPage(w http.ResponseWriter, r *http.Request) {
	u := a.accountPage(w, r)
	if u == nil {
		return
	}
	a.render(w, r, http.StatusOK, "security", pageData{Title: a.locale(w, r).T("sec.title"), User: u, NoIndex: true,
		LinkOffer: a.cfg.SSOEnabled() && u.SSOID == "", LinkPending: a.pendingLink(r, u)})
}

// apiSetRecovery stores a new set of recovery codes (the old ones stop
// working). It asks for the current secret, so a stolen session cookie can't
// swap in codes of its own.
func (a *App) apiSetRecovery(w http.ResponseWriter, r *http.Request) {
	u := a.verifiedUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	var q struct {
		Current string `json:"current"`
		Salt    string `json:"salt"` // what the browser made them with; a page from before this field leaves it out
		Codes   []struct {
			Proof string `json:"proof"`
			Wrap  string `json:"wrap"`
		} `json:"codes"`
	}
	if !readJSON(w, r, &q, 8<<10) {
		return
	}
	if len(q.Codes) != recoveryCount {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	if q.Salt != "" && q.Salt != recoverySalt(u) {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	salt, names := q.Salt, []string(nil)
	if salt == "" && u.SSOID == "" {
		salt = u.Username
	} else if salt == "" {
		names = []string{u.Username} // the page mixed in the name it was opened with, which should be this one
	}
	codes := make([]db.RecoveryCode, len(q.Codes))
	seen := map[string]bool{}
	for i, c := range q.Codes {
		p, ok := secret32(c.Proof)
		if !ok || !wrapRe.MatchString(c.Wrap) || seen[c.Proof] {
			apiErr(w, http.StatusBadRequest, "err.bad_data")
			return
		}
		seen[c.Proof] = true
		codes[i] = db.RecoveryCode{ProofHash: proofHash(p), Wrap: c.Wrap, Salt: salt, Names: names}
	}
	if !proves(u, q.Current) {
		apiErr(w, http.StatusUnauthorized, secretWrong(u))
		return
	}
	if err := a.db.SetRecoveryCodes(u.ID, codes); err != nil {
		log.Printf("set recovery: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.recovery_failed")
		return
	}
	writeJSON(w, http.StatusOK, a.recoveryStatus(u))
}

func secretWrong(u *db.User) string {
	if u.SSOID != "" {
		return "err.vault_wrong"
	}
	return "err.password_wrong"
}

// apiChangeSecret sets a new password (or vault phrase). The vault key stays
// the same, sealed again with the new one; other devices are signed out.
func (a *App) apiChangeSecret(w http.ResponseWriter, r *http.Request) {
	u := a.verifiedUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	var q struct {
		Current   string `json:"current"`
		Next      string `json:"next"`
		VaultWrap string `json:"vault_wrap"`
	}
	if !readJSON(w, r, &q, 2048) {
		return
	}
	next, ok := secret32(q.Next)
	if !ok || !wrapRe.MatchString(q.VaultWrap) {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	if !proves(u, q.Current) {
		apiErr(w, http.StatusUnauthorized, secretWrong(u))
		return
	}
	if err := a.db.SetSecret(u.ID, u.SSOID != "", hashAuth(next), q.VaultWrap); err != nil {
		log.Printf("change secret: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.recovery_failed")
		return
	}
	keep := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		keep = hashHex(c.Value)
	}
	if err := a.db.DeleteOtherSessions(u.ID, keep); err != nil {
		log.Printf("sign out others: %v", err)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// apiRecover checks a recovery code (step 1). Password accounts give their
// username; single sign-on accounts are signed in already and only lost their
// vault phrase. The answer is that code's sealed vault key and a ticket for
// step 2. A wrong code and an unknown username get the same answer.
func (a *App) apiRecover(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Username string   `json:"username"`
		Proof    string   `json:"proof"`
		Proofs   []string `json:"proofs"` // the same code with each value it may have been made with
	}
	if !readJSON(w, r, &q, 2048) {
		return
	}
	q.Username = strings.ToLower(strings.TrimSpace(q.Username))
	if len(q.Proofs) == 0 {
		q.Proofs = []string{q.Proof}
	}
	want := make([]string, len(q.Proofs))
	for i, p := range q.Proofs {
		b, ok := secret32(p)
		if !ok || i >= maxProofs {
			apiErr(w, http.StatusBadRequest, "err.bad_data")
			return
		}
		want[i] = proofHash(b)
	}
	var u *db.User
	if me := a.verifiedUser(r); me != nil && me.SSOID != "" && (q.Username == "" || q.Username == me.Username) {
		u = me
	} else if hubNameRe.MatchString(q.Username) { // a HOP ID name may have dots and dashes: say where to go, below
		if found, err := a.db.UserByName(q.Username); err == nil && found.SSOID == "" {
			u = found
		} else if err == nil {
			apiErr(w, http.StatusBadRequest, "err.recover_sso", "name", a.cfg.SSOName)
			return
		}
	} else {
		apiErr(w, http.StatusBadRequest, "err.bad_username")
		return
	}
	// Online guessing: on top of the per-address limit, a few tries a minute per account.
	who := q.Username
	if u != nil {
		who = u.Username
	}
	if !a.limit.allow("rc"+who, 5) {
		a.tooMany(w, "rc"+who)
		return
	}
	var codes []db.RecoveryCode
	if u != nil {
		codes, _ = a.db.RecoveryCodes(u.ID)
	}
	slot, match := -1, 0
	var wrap string
	for _, c := range codes {
		for i, h := range want {
			if c.Used == 0 && subtle.ConstantTimeCompare([]byte(c.ProofHash), []byte(h)) == 1 {
				slot, wrap, match = c.Slot, c.Wrap, i
			}
		}
	}
	if slot < 0 {
		apiErr(w, http.StatusUnauthorized, "err.recover_wrong")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"username": u.Username, "sso": u.SSOID != "", "wrap": wrap, "match": match, "ticket": a.tickets.put(u.ID, slot)})
}

// apiRecoverFinish sets the new password (or vault phrase) with the ticket
// from step 1. The code is spent, every device is signed out, and this one
// is signed in again.
func (a *App) apiRecoverFinish(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Ticket    string `json:"ticket"`
		Next      string `json:"next"`
		VaultWrap string `json:"vault_wrap"`
	}
	if !readJSON(w, r, &q, 2048) {
		return
	}
	next, ok := secret32(q.Next)
	if !ok || !wrapRe.MatchString(q.VaultWrap) {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	t, ok := a.tickets.take(q.Ticket)
	if !ok {
		apiErr(w, http.StatusBadRequest, "err.recover_expired")
		return
	}
	u, err := a.db.UserByID(t.user)
	if err != nil {
		apiErr(w, http.StatusBadRequest, "err.recover_expired")
		return
	}
	err = a.db.Recover(u.ID, t.slot, u.SSOID != "", hashAuth(next), q.VaultWrap)
	if errors.Is(err, db.ErrConflict) {
		apiErr(w, http.StatusConflict, "err.recover_used")
		return
	}
	if err != nil {
		log.Printf("recover: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.recovery_failed")
		return
	}
	a.startSession(w, r, u)
	writeJSON(w, http.StatusOK, map[string]any{"username": u.Username, "left": a.recoveryStatus(u).Left})
}
