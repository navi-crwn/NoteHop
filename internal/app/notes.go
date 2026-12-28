package app

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	nhclient "github.com/navi-crwn/NoteHop/internal/client"
	"github.com/navi-crwn/NoteHop/internal/db"
	"github.com/navi-crwn/NoteHop/internal/i18n"
)

const (
	maxContent    = 1 << 20 // per note, after encryption
	maxEntry      = 64 << 10
	maxEntries    = 2000
	maxOwnerBlob  = 4096
	maxCheckIndex = 4999
	maxViews      = 1000
	maxExpiry     = 365 * 24 * time.Hour
	maxBurnBlocks = 50
)

// Link modes. The server enforces them; the key in the URL fragment only
// decides who can read.
const (
	modeEdit    = "edit"    // change everything
	modeRead    = "read"    // look only
	modeAppend  = "append"  // add lines below, never change what's there
	modeCheck   = "check"   // look, and tick checkboxes
	modeSuggest = "suggest" // look, and propose a changed version for the admin to accept
)

func validMode(m string) bool {
	return m == modeEdit || m == modeRead || m == modeAppend || m == modeCheck || m == modeSuggest
}

var (
	slugRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,47}$`)
	keyRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`) // 32 bytes, base64url without padding
	b64Re    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	burnIDRe = regexp.MustCompile(`^[A-Za-z0-9]{6,16}$`)
)

const tokenAlphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func randToken(n int) string {
	b := make([]byte, n)
	max := big.NewInt(int64(len(tokenAlphabet)))
	for i := range b {
		k, _ := rand.Int(rand.Reader, max)
		b[i] = tokenAlphabet[k.Int64()]
	}
	return string(b)
}

func hashHex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func hashMatch(secret, want string) bool {
	return secret != "" && subtle.ConstantTimeCompare([]byte(hashHex(secret)), []byte(want)) == 1
}

// validContent checks shape only: ciphertext is base64url (IV + tag at least),
// a public note is JSON with string fields.
func validContent(encrypted bool, s string, max int, fields ...string) bool {
	if s == "" || len(s) > max {
		return false
	}
	if encrypted {
		return len(s) >= 38 && b64Re.MatchString(s)
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil {
		return false
	}
	for _, f := range fields {
		if _, ok := m[f].(string); !ok {
			return false
		}
	}
	return true
}

// contentErr says what is wrong with content that validContent refused.
func contentErr(s string, max int) string {
	if len(s) > max {
		return "err.too_large"
	}
	return "err.bad_content"
}

// ---------- access ----------

type access struct {
	note  *db.Note
	link  *db.Link
	admin bool
	write bool   // proved knowledge of the note key
	ip    string // for features that restrict by address
}

func (x access) can(modes ...string) bool {
	if x.admin {
		return true
	}
	for _, m := range modes {
		if x.link.Mode == m {
			return true
		}
	}
	return false
}

// noteByLink finds the note behind a link. A basic note of a suspended account is not there for anybody: its text is
// public and readable here, like the /@name page that lists it. An encrypted note stays: the server cannot tell what
// is in it, and only people who were given its key can read it.
func (a *App) noteByLink(token string) (*db.Note, *db.Link, error) {
	n, l, err := a.db.NoteByLink(token)
	if err != nil || n.Encrypted {
		return n, l, err
	}
	switch off, err := a.db.OwnerSuspended(n); {
	case err != nil:
		return nil, nil, err
	case off:
		return nil, nil, db.ErrNotFound
	}
	return n, l, nil
}

func (a *App) access(w http.ResponseWriter, r *http.Request) (access, bool) {
	n, l, err := a.noteByLink(r.PathValue("token"))
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			log.Printf("note lookup: %v", err)
		}
		apiErr(w, http.StatusNotFound, "err.note_missing")
		return access{}, false
	}
	x := access{note: n, link: l, admin: hashMatch(r.Header.Get("X-Admin"), n.AdminHash), ip: a.clientIP(r)}
	var wait time.Duration
	x.write, wait = a.writeProof(n, r.Header.Get("X-Write"), x.ip, func() bool { return a.ownerSession(r, n) })
	if wait > 0 {
		tooManyPasswordTries(w, wait)
		return access{}, false
	}
	return x, true
}

// writable gates every change: right link mode, proof of the key, not frozen.
func (a *App) writable(w http.ResponseWriter, x access, modes ...string) bool {
	switch {
	case x.note.Frozen:
		apiErr(w, http.StatusForbidden, "err.frozen")
	case !x.can(modes...):
		apiErr(w, http.StatusForbidden, "err.not_allowed")
	case !x.write:
		apiErr(w, http.StatusForbidden, "err.bad_key")
	default:
		if !x.admin {
			if e := runBeforeWrite(x.note, time.Now(), x.ip); e != nil {
				apiErr(w, e.status, e.key, e.kv...)
				return false
			}
		}
		return true
	}
	return false
}

// mayRead answers whether this link may see the note's text now: before the opening time and from outside the listed
// networks it may not. Every way to the text asks here (open, version history, self-destructing blocks); a fixed copy
// carries the same rules as its note. The owner link always may.
func (x access) mayRead() *hookErr {
	if x.admin {
		return nil
	}
	return runBeforeRead(x.note, time.Now(), x.ip)
}

func (a *App) requireAdmin(w http.ResponseWriter, x access) bool {
	if !x.admin {
		apiErr(w, http.StatusForbidden, "err.admin_only")
	}
	return x.admin
}

// ---------- create ----------

type createReq struct {
	UploadDraft    string `json:"upload_draft"`
	Encrypted      bool   `json:"encrypted"`
	Password       bool   `json:"password"`
	Salt           string `json:"salt"`
	Content        string `json:"content"`
	Mode           string `json:"mode"`
	Slug           string `json:"slug"`
	ExpiresIn      int64  `json:"expires_in"`
	MaxViews       int64  `json:"max_views"`
	Admin          string `json:"admin"`
	Write          string `json:"write"`
	OwnerBlob      string `json:"owner_blob"`
	OpenAt         int64  `json:"open_at"`
	LockAt         int64  `json:"lock_at"`
	SignOff        bool   `json:"sign_off"`
	ContentWarning string `json:"content_warning"`
	WarningReason  string `json:"warning_reason"`
	Decoy          *struct {
		Content string `json:"content"`
		Write   string `json:"write"`
	} `json:"decoy"`
	Burns []burnReq `json:"burns"`
}

type burnReq struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	MaxViews int64  `json:"max_views"`
}

func (b burnReq) valid() bool {
	return burnIDRe.MatchString(b.ID) && keyRe.MatchString(b.Key) && b.MaxViews >= 1 && b.MaxViews <= 100
}

func (q createReq) invalid() string {
	switch {
	case q.UploadDraft != "" && !keyRe.MatchString(q.UploadDraft):
		return "err.files_note"
	case !validMode(q.Mode):
		return "err.bad_mode"
	case !validContent(q.Encrypted, q.Content, maxContent, "t", "b"):
		return contentErr(q.Content, maxContent)
	case q.Password && (len(q.Salt) < 16 || len(q.Salt) > 64 || !b64Re.MatchString(q.Salt)):
		return "err.bad_password_data"
	case !keyRe.MatchString(q.Admin) || !keyRe.MatchString(q.Write):
		return "err.bad_keys"
	case q.Slug != "" && !slugRe.MatchString(q.Slug):
		return "err.bad_slug"
	case q.Slug != "" && q.Encrypted:
		return "err.slug_basic_only" // an encrypted note keeps the long link: its key rides in it
	case q.ExpiresIn < 0 || q.ExpiresIn > int64(maxExpiry/time.Second):
		return "err.bad_expiry"
	case q.MaxViews < 0 || q.MaxViews > maxViews:
		return "err.bad_views"
	case q.MaxViews > 0 && q.Mode != modeRead:
		return "err.burn_needs_read"
	case q.LockAt > 0 && q.Mode == modeRead:
		return "err.lock_needs_write"
	case len(q.OwnerBlob) > maxOwnerBlob:
		return "err.owner_blob"
	case q.Decoy != nil && (!q.Encrypted || !q.Password || !keyRe.MatchString(q.Decoy.Write) || !validContent(true, q.Decoy.Content, maxContent, "t", "b")):
		return "err.decoy_needs_password"
	case len(q.Burns) > 0 && !q.Encrypted:
		return "err.burn_block_needs_e2e"
	case len(q.Burns) > maxBurnBlocks:
		return "err.bad_burn_block"
	}
	for _, b := range q.Burns {
		if !b.valid() {
			return "err.bad_burn_block"
		}
	}
	return ""
}

// guestNote counts one note made without an account for ip (IPv6 grouped by
// /64, so one subscriber cannot rotate through its addresses) and reports
// whether it stays within NOTEHOP_GUEST_NOTES_IP.
func (a *App) guestNote(ip string) bool {
	return a.guests.take(limitAddr(ip), 1, int64(a.cfg.GuestNotesPerIP), time.Now())
}

func (a *App) apiCreate(w http.ResponseWriter, r *http.Request) {
	var q createReq
	if !readJSON(w, r, &q, maxContent+16<<10) {
		return
	}
	q.Slug = strings.ToLower(strings.TrimSpace(q.Slug))
	if msg := q.invalid(); msg != "" {
		apiErr(w, http.StatusBadRequest, msg)
		return
	}
	if q.Slug != "" {
		if key, kv := a.slugProblem(r, q.Slug); key != "" {
			apiErr(w, http.StatusBadRequest, key, kv...)
			return
		}
	}
	cw := strings.ToLower(strings.TrimSpace(q.ContentWarning))
	if cw != "adult" && cw != "sensitive" {
		cw = "none"
	}
	n := &db.Note{
		Encrypted:      q.Encrypted,
		Password:       q.Password,
		Content:        q.Content,
		AdminHash:      hashHex(q.Admin),
		WriteHash:      hashHex(q.Write),
		MaxViews:       q.MaxViews,
		ContentWarning: cw,
		WarningReason:  clip(strings.TrimSpace(q.WarningReason), 255),
	}
	if q.UploadDraft != "" {
		n.UploadDraft = "draft:" + hashHex(q.UploadDraft)
	}
	if q.Password {
		n.Salt = q.Salt
	}
	if q.ExpiresIn > 0 {
		n.Expires = time.Now().Unix() + q.ExpiresIn
	}
	cfg := NoteConfig{OpenAt: q.OpenAt, LockAt: q.LockAt, SignOff: q.SignOff}
	if msg := checkTimes(cfg, n.Expires, time.Now().Unix()); msg != "" {
		apiErr(w, http.StatusBadRequest, msg)
		return
	}
	n.Config = cfg.String()
	u := a.currentUser(r)
	if u == nil && !a.guestNote(a.clientIP(r)) {
		w.Header().Set("Retry-After", "3600")
		apiErr(w, http.StatusTooManyRequests, "err.guest_notes_quota", "n", a.cfg.GuestNotesPerIP)
		return
	}
	if u != nil && q.OwnerBlob != "" && a.vaultStale(w, r, u) {
		return
	}
	if u != nil {
		n.OwnerID = sql.NullInt64{Int64: u.ID, Valid: true}
		n.OwnerBlob = q.OwnerBlob
	}
	link := &db.Link{Token: q.Slug, Mode: q.Mode}
	if link.Token == "" {
		link.Token = randToken(10)
	}
	if err := a.db.CreateNote(n, link); err != nil {
		if errors.Is(err, db.ErrTaken) {
			apiErr(w, http.StatusConflict, "err.slug_taken")
			return
		}
		log.Printf("create: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.create_failed")
		return
	}
	if q.Slug != "" {
		a.db.ReleaseSlug(q.Slug) // its owner took it back
	}
	for _, b := range q.Burns {
		if err := a.db.AddBurnKey(n.ID, db.BurnKey{ID: b.ID, Key: b.Key, MaxViews: b.MaxViews}); err != nil {
			log.Printf("burn key: %v", err)
		}
	}
	if q.Decoy != nil {
		if err := a.db.SetDecoy(n.ID, q.Decoy.Content, hashHex(q.Decoy.Write)); err != nil {
			log.Printf("decoy: %v", err)
		}
	}
	res := map[string]any{"token": link.Token, "expires": n.Expires}
	if a.shareURL() != "" {
		// The short reader link, for clients that can't tell (the CLI).
		res["link"] = a.readerLink(link.Token)
	}
	// With the session gone the note belongs to nobody, although the page still thinks so: it then keeps the key itself.
	res["owned"] = n.OwnerID.Valid
	writeJSON(w, http.StatusCreated, res)
}

// ---------- read ----------

type metaResp struct {
	Mode      string        `json:"mode"`
	Encrypted bool          `json:"encrypted"`
	Password  bool          `json:"password"`
	Salt      string        `json:"salt,omitempty"`
	Frozen    bool          `json:"frozen"`
	MaxViews  int64         `json:"max_views"`
	Views     int64         `json:"views"`
	Expires   int64         `json:"expires"`
	Created   int64         `json:"created"`
	Updated   int64         `json:"updated"`
	Version   int64         `json:"version"`
	Admin     bool          `json:"admin"`
	Owned     bool          `json:"owned"`
	Links     []db.Link     `json:"links,omitempty"`
	Snapshots []db.Snapshot `json:"snapshots,omitempty"`
	Parent    string        `json:"parent,omitempty"`
	LockAt    int64         `json:"lock_at,omitempty"`
	Locked    bool          `json:"locked,omitempty"`
	OpenAt    int64         `json:"open_at,omitempty"` // time capsule, until it opens
	IPLimited bool          `json:"ip_limited,omitempty"`
	Reset     string        `json:"reset,omitempty"`
	ResetAt   int64         `json:"reset_at,omitempty"`
	SignOff   bool          `json:"sign_off,omitempty"`
	Watermark bool          `json:"watermark,omitempty"`
	DMSDays   int           `json:"dms_days,omitempty"`
	// content warning gate
	ContentWarning string `json:"content_warning,omitempty"`
	WarningReason  string `json:"warning_reason,omitempty"`
	GatePassed     bool   `json:"gate_passed,omitempty"`
	// admin only
	IPAllow     []string   `json:"ip_allow,omitempty"`
	LastOpen    int64      `json:"last_open,omitempty"`
	Suggestions int        `json:"suggestions,omitempty"`
	Decoy       *decoyInfo `json:"decoy,omitempty"`
	Watch       string     `json:"watch,omitempty"`
	WatchKey    string     `json:"watch_key,omitempty"`
	Profile     bool       `json:"profile,omitempty"`
	InboxKey    string     `json:"inbox_key,omitempty"` // sealed private key: any key holder can read inbox entries
	InboxOld    []string   `json:"inbox_old,omitempty"` // keys of pairs the inbox had before: older entries need them
	Inbox       string     `json:"inbox,omitempty"`     // admin: the address that accepts posts
}

type decoyInfo struct {
	Opened     int64 `json:"opened"`
	LastOpened int64 `json:"last_opened"`
}

func (a *App) meta(r *http.Request, x access) metaResp {
	n := x.note
	m := metaResp{
		Mode: x.link.Mode, Encrypted: n.Encrypted, Password: n.Password, Salt: n.Salt, Frozen: n.Frozen,
		MaxViews: n.MaxViews, Views: n.Views, Expires: n.Expires, Created: n.Created, Updated: n.Updated,
		Version: n.Version, Admin: x.admin,
	}
	if u := a.currentUser(r); u != nil && n.OwnerID.Valid && n.OwnerID.Int64 == u.ID {
		m.Owned = true
	}
	// What the link allows is part of what the password protects: a decoy opens as view only (asReader), and next to a
	// link that says "can write" everybody could tell.
	if n.Password && n.Encrypted && !x.write && !x.admin && !m.Owned {
		m.Mode = modeRead
	}
	m.ContentWarning = n.ContentWarning
	m.WarningReason = n.WarningReason
	m.GatePassed = !n.HasWarning() || a.hasGatePassed(r, x.link.Token) || x.admin || m.Owned
	fillMeta(n, &m, time.Now())
	cfg := parseConfig(n.Config)
	m.SignOff, m.Watermark, m.DMSDays, m.Profile = cfg.SignOff, cfg.Watermark, cfg.DMSDays, cfg.Profile
	// The keys come along also while the inbox is off: the messages it took in are still there.
	if keys, err := a.db.InboxKeys(n.ID); err == nil && len(keys) > 0 && (x.write || !n.Password) {
		m.InboxKey, m.InboxOld = keys[0], keys[1:]
	}
	if in, err := a.db.InboxOf(n.ID); err == nil && x.admin {
		m.Inbox = a.origin(r) + "/in/" + in.Token
	}
	if x.admin {
		m.IPAllow, m.LastOpen = cfg.IPAllow, n.LastOpen
		m.Suggestions, _ = a.db.CountSuggestions(n.ID)
		if d, err := a.db.Decoy(n.ID); err == nil {
			m.Decoy = &decoyInfo{Opened: d.Opened, LastOpened: d.LastOpened}
		}
		m.Links, _ = a.db.Links(n.ID)
		m.Snapshots, _ = a.db.Snapshots(n.ID)
		m.Parent = a.db.ParentToken(n)
	}
	return m
}

// apiMeta describes a note without revealing (or spending a view on) its content.
func (a *App) apiMeta(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok {
		return
	}
	if x.admin {
		a.checkIn(x)
	}
	writeJSON(w, http.StatusOK, a.meta(r, x))
}

type openResp struct {
	metaResp
	Content    string                      `json:"content"`
	Checks     json.RawMessage             `json:"checks"`
	Entries    []db.Entry                  `json:"entries"`
	Burned     bool                        `json:"burned"`
	Votes      map[string]map[string]int64 `json:"votes,omitempty"`
	BurnBlocks map[string]db.BurnKey       `json:"burn_blocks,omitempty"`
	Signatures []db.Signature              `json:"signatures,omitempty"`
}

// apiOpen returns the content. Readers spend a view; once a burn-after-reading
// note hits its limit it is deleted right after this response is built.
// {"poll": true} refreshes an open editor without counting, and is refused on
// burn notes so polling can't be used to read them for free.
func (a *App) apiOpen(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok {
		return
	}
	if !a.meta(r, x).GatePassed {
		apiErr(w, http.StatusForbidden, "gate.sensitive_title")
		return
	}
	var q struct {
		Poll bool `json:"poll"`
	}
	if r.ContentLength > 0 && !readJSON(w, r, &q, 1024) {
		return
	}
	n := x.note
	// With a password the write key doubles as a password check, so a wrong
	// guess is refused here instead of spending a burn-after-reading view.
	// A decoy password opens the decoy text instead, looking just the same.
	if n.Password && !x.write {
		if a.openDecoy(w, r, x, q.Poll) {
			return
		}
		apiErr(w, http.StatusForbidden, "err.bad_password")
		return
	}
	if x.admin {
		a.checkIn(x)
	}
	if e := x.mayRead(); e != nil {
		apiErr(w, e.status, e.key, e.kv...)
		return
	}
	burnable := n.MaxViews > 0 && !x.admin
	if q.Poll && burnable {
		apiErr(w, http.StatusForbidden, "err.burn_no_poll")
		return
	}
	if !x.admin && !q.Poll {
		views, err := a.db.TakeView(n)
		if err != nil {
			apiErr(w, http.StatusNotFound, "err.burned")
			return
		}
		n.Views = views
	}
	entries, err := a.db.Entries(n.ID)
	if err != nil {
		log.Printf("entries: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.read_failed")
		return
	}
	resp := openResp{metaResp: a.meta(r, x), Content: n.Content, Checks: json.RawMessage(n.Checks), Entries: entries}
	resp.Votes, _ = a.db.Votes(n.ID)
	resp.BurnBlocks, _ = a.db.BurnKeys(n.ID)
	if resp.SignOff {
		resp.Signatures, _ = a.db.Signatures(n.ID)
	}
	if burnable && n.Views >= n.MaxViews {
		resp.Burned = true
		if err := a.db.BurnNote(n.ID); err != nil {
			log.Printf("burn: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// raw serves plain text for curl. Encrypted notes can't be decrypted here,
// so they explain that instead of pretending.
func (a *App) raw(w http.ResponseWriter, r *http.Request) {
	n, _, err := a.noteByLink(r.PathValue("token"))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("not found\n"))
		return
	}
	if n.Encrypted {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("This note is end-to-end encrypted; the server cannot read it.\n" +
			"Open it in a browser with the full link (including the #key part).\n"))
		return
	}
	if n.Password {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("This note is locked with a password; the server cannot ask for it here.\n" +
			"Open it in a browser, or read it with \"notehop get\" and the password.\n"))
		return
	}
	if n.HasWarning() && !a.hasGatePassed(r, r.PathValue("token")) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte("Content warning: open this note's page and confirm before reading.\n"))
		return
	}
	if e := runBeforeRead(n, time.Now(), a.clientIP(r)); e != nil {
		w.WriteHeader(e.status)
		w.Write([]byte(i18n.T(i18n.Default, e.key, e.kv...) + "\n"))
		return
	}
	// curl -I and the preview a chat app makes of a link read no text, so they spend no view either.
	if r.Method == http.MethodHead {
		return
	}
	if n.MaxViews > 0 && isPreviewBot(r.UserAgent()) {
		title, desc := previewText(n, a.locale(w, r))
		w.Write([]byte(title + "\n" + desc + "\n"))
		return
	}
	views, err := a.db.TakeView(n)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		w.Write([]byte("not found\n"))
		return
	}
	body := a.basicText(n).Body
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	if n.MaxViews > 0 && views >= n.MaxViews {
		_ = a.db.BurnNote(n.ID)
	}
	w.Write([]byte(body))
}

// basicText is a basic note as plain text: the body with its ticks, and the lines added below it.
func (a *App) basicText(n *db.Note) nhclient.Note {
	o := nhclient.Opened{Content: n.Content}
	_ = json.Unmarshal([]byte(n.Checks), &o.Checks)
	entries, _ := a.db.Entries(n.ID)
	for _, e := range entries {
		o.Entries = append(o.Entries, nhclient.Entry{Content: e.Content})
	}
	o.InboxOld, _ = a.db.InboxKeys(n.ID)
	t, _ := o.Note(nil)
	return t
}

// ---------- write ----------

func (a *App) apiSave(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.writable(w, x, modeEdit) {
		return
	}
	var q struct {
		Content   string  `json:"content"`
		Version   int64   `json:"version"`
		OwnerBlob *string `json:"owner_blob"`
		// The ticks this text has taken in; with others stored the answer is 409, as for a newer version.
		Checks map[string]bool `json:"checks"`
	}
	if !readJSON(w, r, &q, maxContent+128<<10) {
		return
	}
	if !validContent(x.note.Encrypted, q.Content, maxContent, "t", "b") {
		apiErr(w, http.StatusBadRequest, contentErr(q.Content, maxContent))
		return
	}
	if q.OwnerBlob != nil {
		u := a.currentUser(r)
		if !x.admin || u == nil || !x.note.OwnerID.Valid || x.note.OwnerID.Int64 != u.ID || len(*q.OwnerBlob) > maxOwnerBlob || !epochCurrent(r, u) {
			// A page loaded before a vault reset seals with a key that no longer exists: keep the text, skip the blob.
			q.OwnerBlob = nil
		}
	}
	v, err := a.db.UpdateContent(x.note.ID, q.Version, q.Content, q.OwnerBlob, q.Checks)
	if errors.Is(err, db.ErrConflict) {
		apiErr(w, http.StatusConflict, "err.conflict")
		return
	}
	if err != nil {
		log.Printf("save: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.save_failed")
		return
	}
	a.runAfterUpdate(x.note, time.Now(), "updated")
	writeJSON(w, http.StatusOK, map[string]any{"version": v})
}

func (a *App) apiAddEntry(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.writable(w, x, modeEdit, modeAppend) {
		return
	}
	var q struct {
		Content string `json:"content"`
	}
	if !readJSON(w, r, &q, maxEntry+1024) {
		return
	}
	if !validContent(x.note.Encrypted, q.Content, maxEntry, "b") {
		apiErr(w, http.StatusBadRequest, "err.bad_entry")
		return
	}
	if c, _ := a.db.CountEntries(x.note.ID); c >= maxEntries {
		apiErr(w, http.StatusForbidden, "err.full")
		return
	}
	e, err := a.db.AddEntry(x.note.ID, q.Content)
	if err != nil {
		log.Printf("entry: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.append_failed")
		return
	}
	a.runAfterUpdate(x.note, time.Now(), "entry")
	writeJSON(w, http.StatusCreated, e)
}

func (a *App) apiDeleteEntry(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := a.db.DeleteEntry(x.note.ID, id); err != nil {
		apiErr(w, http.StatusNotFound, "err.entry_missing")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) apiCheck(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.writable(w, x, modeEdit, modeCheck) {
		return
	}
	var q struct {
		Index   int  `json:"index"`
		Checked bool `json:"checked"`
	}
	if !readJSON(w, r, &q, 256) {
		return
	}
	if q.Index < 0 || q.Index > maxCheckIndex {
		apiErr(w, http.StatusBadRequest, "err.bad_checkbox")
		return
	}
	checks, err := a.db.SetCheck(x.note.ID, q.Index, q.Checked)
	if err != nil {
		log.Printf("check: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.check_failed")
		return
	}
	a.runAfterUpdate(x.note, time.Now(), "check")
	writeJSON(w, http.StatusOK, map[string]any{"checks": checks})
}

// ---------- admin ----------

func (a *App) apiFreeze(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	if x.note.Frozen {
		apiErr(w, http.StatusBadRequest, "err.already_snapshot")
		return
	}
	l, err := a.db.Freeze(x.note, randToken(12))
	if err != nil {
		log.Printf("freeze: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.freeze_failed")
		return
	}
	writeJSON(w, http.StatusCreated, l)
}

func (a *App) apiAddLink(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	var q struct {
		Mode string `json:"mode"`
		Slug string `json:"slug"`
	}
	if !readJSON(w, r, &q, 512) {
		return
	}
	q.Slug = strings.ToLower(strings.TrimSpace(q.Slug))
	switch {
	case !validMode(q.Mode):
		apiErr(w, http.StatusBadRequest, "err.bad_mode")
		return
	case x.note.Frozen && q.Mode != modeRead:
		apiErr(w, http.StatusBadRequest, "err.snapshot_read_only")
		return
	case x.note.MaxViews > 0 && q.Mode != modeRead:
		apiErr(w, http.StatusBadRequest, "err.burn_read_only")
		return
	case q.Slug != "" && !slugRe.MatchString(q.Slug):
		apiErr(w, http.StatusBadRequest, "err.bad_slug")
		return
	case q.Slug != "" && x.note.Encrypted:
		apiErr(w, http.StatusBadRequest, "err.slug_basic_only")
		return
	}
	if q.Slug != "" {
		if key, kv := a.slugProblem(r, q.Slug); key != "" {
			apiErr(w, http.StatusBadRequest, key, kv...)
			return
		}
	}
	l := &db.Link{Token: q.Slug, NoteID: x.note.ID, Mode: q.Mode}
	if l.Token == "" {
		l.Token = randToken(10)
	}
	if err := a.db.AddLink(l); err != nil {
		if errors.Is(err, db.ErrTaken) {
			apiErr(w, http.StatusConflict, "err.slug_taken")
			return
		}
		log.Printf("link: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.link_failed")
		return
	}
	if q.Slug != "" {
		a.db.ReleaseSlug(q.Slug)
	}
	writeJSON(w, http.StatusCreated, l)
}

func (a *App) apiDeleteLink(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	switch err := a.db.DeleteLink(x.note.ID, r.PathValue("link")); {
	case errors.Is(err, db.ErrLastLink):
		apiErr(w, http.StatusBadRequest, "err.last_link")
	case errors.Is(err, db.ErrNotFound):
		apiErr(w, http.StatusNotFound, "err.link_missing")
	case err != nil:
		log.Printf("unlink: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.link_delete_failed")
	default:
		a.live.closeLink(x.note.ID, r.PathValue("link"))
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (a *App) apiDelete(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok {
		return
	}
	owner := false
	if u := a.currentUser(r); u != nil && x.note.OwnerID.Valid && x.note.OwnerID.Int64 == u.ID {
		owner = true
	}
	if !x.admin && !owner {
		apiErr(w, http.StatusForbidden, "err.owner_only_delete")
		return
	}
	if err := a.db.DeleteNote(x.note.ID); err != nil {
		log.Printf("delete: %v", err)
		apiErr(w, http.StatusInternalServerError, "err.delete_failed")
		return
	}
	a.dropGoneRooms()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func gateCookieName(tok string) string {
	return "hop_gate_nh_" + tok
}

func (a *App) hasGatePassed(r *http.Request, tok string) bool {
	c, err := r.Cookie(gateCookieName(tok))
	return err == nil && c.Value == "1"
}

func (a *App) gateConfirm(w http.ResponseWriter, r *http.Request) {
	tok := r.PathValue("token")
	if tok == "" {
		tok = r.PathValue("at")
	}
	_, _, err := a.noteByLink(tok)
	if err != nil {
		a.notFound(w, r)
		return
	}
	maxAge := 0
	if r.FormValue("remember") == "1" {
		maxAge = 86400
	}
	http.SetCookie(w, &http.Cookie{
		Name:     gateCookieName(tok),
		Value:    "1",
		Path:     "/",
		HttpOnly: true,
		Secure:   strings.HasPrefix(a.origin(r), "https://"),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
	if strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	http.Redirect(w, r, "/"+tok, http.StatusSeeOther)
}
