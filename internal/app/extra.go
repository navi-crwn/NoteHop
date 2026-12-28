package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// Handlers for the optional note features: history, suggestions, sign-off,
// polls, decoys, partial burn, claiming and private margins. As everywhere,
// the server stores what the browser sends and checks permissions; content
// stays ciphertext for encrypted notes.

const (
	maxSuggestions = 200
	votersPerNet   = 20 // different voters per poll from one address (a family, an office)
	maxSignatures  = 1000
	maxPolls       = 50
	maxPollOptions = 20
	maxMargin      = 64 << 10
)

// ---------- dead man's switch ----------

// checkIn pushes a dead man's switch forward whenever the admin shows up.
func (a *App) checkIn(x access) {
	if parseConfig(x.note.Config).DMSDays <= 0 {
		return
	}
	current, unlock, err := a.db.LockConfig(x.note.ID)
	defer unlock()
	cfg := parseConfig(current)
	if err != nil || cfg.DMSDays <= 0 {
		return
	}
	cfg.OpenAt = time.Now().Unix() + int64(cfg.DMSDays)*86400
	x.note.Config = cfg.String()
	if err := a.db.SetConfig(x.note.ID, x.note.Config); err != nil {
		log.Printf("check in: %v", err)
	}
}

// ---------- decoy ----------

// openDecoy serves the decoy when the X-Write proof matches the decoy
// password. It counts views like a real open (so burn limits behave the
// same) and records the opening for the admin. Reports whether it answered.
func (a *App) openDecoy(w http.ResponseWriter, r *http.Request, x access, poll bool) bool {
	d, err := a.db.Decoy(x.note.ID)
	if err != nil || !hashMatch(r.Header.Get("X-Write"), d.WriteHash) {
		return false
	}
	n := x.note
	if e := runBeforeRead(n, time.Now(), x.ip); e != nil {
		apiErr(w, e.status, e.key, e.kv...)
		return true
	}
	burnable := n.MaxViews > 0
	if poll && burnable {
		apiErr(w, http.StatusForbidden, "err.burn_no_poll")
		return true
	}
	if !poll {
		views, err := a.db.TakeView(n)
		if err != nil {
			apiErr(w, http.StatusNotFound, "err.burned")
			return true
		}
		n.Views = views
		if err := a.db.DecoyOpened(n.ID); err != nil {
			log.Printf("decoy opened: %v", err)
		}
	}
	resp := openResp{metaResp: a.meta(r, x).asReader(), Content: d.Content, Checks: json.RawMessage("{}"), Entries: []db.Entry{}}
	if burnable && n.Views >= n.MaxViews {
		resp.Burned = true
		if err := a.db.BurnNote(n.ID); err != nil {
			log.Printf("burn: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, resp)
	return true
}

// asReader strips everything a stranger with the reader link would not get.
// The decoy has to look exactly like the real note does to that stranger,
// even when the request carries the owner link or the owner's session:
// whoever forces the owner to open the note on the owner's own device must
// not see an Owner badge, an editor, the link list or "someone opened the
// decoy", or the decoy has given itself away. It can only be read, whatever
// the link allows: what somebody wrote there would have nowhere to go. That
// does not show, because the link says what it allows only to the real
// password (see meta). Signing is left out for the same reason.
func (m metaResp) asReader() metaResp {
	m.Mode = modeRead
	m.Admin, m.Owned = false, false
	m.Links, m.Snapshots, m.Parent = nil, nil, ""
	m.IPAllow, m.LastOpen, m.Suggestions, m.Decoy = nil, 0, 0, nil
	m.Watch, m.WatchKey, m.Inbox = "", "", ""
	m.SignOff = false
	return m
}

func (a *App) apiSetDecoy(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	if !x.note.Password || !x.note.Encrypted { // a decoy is sealed text; a basic note's server-readable text cannot hide one
		apiErr(w, http.StatusBadRequest, "err.decoy_needs_password")
		return
	}
	var q struct {
		Content string `json:"content"`
		Write   string `json:"write"`
	}
	if !readJSON(w, r, &q, maxContent+8<<10) {
		return
	}
	if !keyRe.MatchString(q.Write) || !validContent(true, q.Content, maxContent, "t", "b") || hashHex(q.Write) == x.note.WriteHash {
		apiErr(w, http.StatusBadRequest, "err.bad_decoy")
		return
	}
	if err := a.db.SetDecoy(x.note.ID, q.Content, hashHex(q.Write)); err != nil {
		apiErr(w, http.StatusInternalServerError, "err.save_failed")
		return
	}
	a.live.closePeers(decoyRoom(x.note.ID), nil)
	writeJSON(w, http.StatusOK, a.meta(r, x))
}

func (a *App) apiDeleteDecoy(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	if err := a.db.DeleteDecoy(x.note.ID); err != nil {
		apiErr(w, http.StatusInternalServerError, "err.delete_failed")
		return
	}
	a.live.closePeers(decoyRoom(x.note.ID), nil)
	writeJSON(w, http.StatusOK, a.meta(r, x))
}

// ---------- version history ----------

// History is for those who can change the note: the admin, or edit links.
// With a password the old texts are as private as the current one, so even the admin needs the password.
func (a *App) canHistory(w http.ResponseWriter, x access) bool {
	if !(x.admin && (!x.note.Password || x.write)) && !(x.link.Mode == modeEdit && x.write) {
		apiErr(w, http.StatusForbidden, "err.not_allowed")
		return false
	}
	if e := x.mayRead(); e != nil {
		apiErr(w, e.status, e.key, e.kv...)
		return false
	}
	return true
}

func (a *App) apiVersions(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.canHistory(w, x) {
		return
	}
	v, err := a.db.Versions(x.note.ID)
	if err != nil {
		apiErr(w, http.StatusInternalServerError, "err.read_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"versions": v, "current": x.note.Version})
}

func (a *App) apiVersion(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.canHistory(w, x) {
		return
	}
	if !a.meta(r, x).GatePassed {
		apiErr(w, http.StatusForbidden, "gate.sensitive_title")
		return
	}
	ver, _ := strconv.ParseInt(r.PathValue("v"), 10, 64)
	v, err := a.db.VersionContent(x.note.ID, ver)
	if err != nil {
		apiErr(w, http.StatusNotFound, "err.not_found")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// ---------- suggestions ----------

func (a *App) apiSuggest(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.writable(w, x, modeSuggest, modeEdit) {
		return
	}
	var q struct {
		Content     string `json:"content"`
		BaseVersion int64  `json:"base_version"`
	}
	if !readJSON(w, r, &q, maxContent+8<<10) {
		return
	}
	if !validContent(x.note.Encrypted, q.Content, maxContent, "t", "b") {
		apiErr(w, http.StatusBadRequest, contentErr(q.Content, maxContent))
		return
	}
	if c, _ := a.db.CountSuggestions(x.note.ID); c >= maxSuggestions {
		apiErr(w, http.StatusForbidden, "err.full")
		return
	}
	s, err := a.db.AddSuggestion(x.note.ID, q.Content, q.BaseVersion)
	if err != nil {
		apiErr(w, http.StatusInternalServerError, "err.save_failed")
		return
	}
	a.runAfterUpdate(x.note, time.Now(), "suggestion")
	writeJSON(w, http.StatusCreated, map[string]any{"id": s.ID})
}

func (a *App) apiSuggestions(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	if x.note.Password && !x.write { // the suggested texts are plain text on a basic note
		apiErr(w, http.StatusForbidden, "err.bad_password")
		return
	}
	list, err := a.db.Suggestions(x.note.ID)
	if err != nil {
		apiErr(w, http.StatusInternalServerError, "err.read_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"suggestions": list})
}

func (a *App) apiDeleteSuggestion(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := a.db.DeleteSuggestion(x.note.ID, id); err != nil {
		apiErr(w, http.StatusNotFound, "err.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- sign-off ----------

// apiSign records a reader's signature on the current version. Each signed
// version gets a frozen snapshot, so what was signed can't change later. The
// snapshot has the limits of the note (db.Freeze): a reader cannot sign a note
// to keep it longer or open it more often than its owner allowed.
func (a *App) apiSign(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok {
		return
	}
	n := x.note
	switch {
	case !parseConfig(n.Config).SignOff:
		apiErr(w, http.StatusForbidden, "err.sign_off_off")
		return
	case n.Frozen:
		apiErr(w, http.StatusForbidden, "err.frozen")
		return
	case !x.write:
		apiErr(w, http.StatusForbidden, "err.bad_key")
		return
	}
	if !x.admin {
		if e := runBeforeWrite(n, time.Now(), x.ip); e != nil {
			apiErr(w, e.status, e.key, e.kv...)
			return
		}
	}
	var q struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &q, 4096) {
		return
	}
	if !validContent(n.Encrypted, q.Name, 2048, "n") {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	if list, _ := a.db.Signatures(n.ID); len(list) >= maxSignatures {
		apiErr(w, http.StatusForbidden, "err.full")
		return
	}
	snap := a.db.SnapshotOfVersion(n.ID, n.Version)
	if snap == "" {
		l, err := a.db.Freeze(n, randToken(10))
		if err != nil {
			log.Printf("sign snapshot: %v", err)
			apiErr(w, http.StatusInternalServerError, "err.freeze_failed")
			return
		}
		snap = l.Token
	}
	s := &db.Signature{Name: q.Name, Version: n.Version, Snapshot: snap}
	if err := a.db.AddSignature(n.ID, s); err != nil {
		apiErr(w, http.StatusInternalServerError, "err.save_failed")
		return
	}
	a.runAfterUpdate(n, time.Now(), "signature")
	writeJSON(w, http.StatusCreated, s)
}

// ---------- polls ----------

func (a *App) apiVote(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok {
		return
	}
	n := x.note
	switch {
	case n.Frozen:
		apiErr(w, http.StatusForbidden, "err.frozen")
		return
	case !x.write:
		apiErr(w, http.StatusForbidden, "err.bad_key")
		return
	}
	if !x.admin {
		if e := runBeforeWrite(n, time.Now(), x.ip); e != nil {
			apiErr(w, e.status, e.key, e.kv...)
			return
		}
	}
	var q struct {
		Poll   int    `json:"poll"`
		Option int    `json:"option"`
		Voter  string `json:"voter"` // random id this browser keeps
	}
	if !readJSON(w, r, &q, 256) {
		return
	}
	if q.Poll < 0 || q.Poll >= maxPolls || q.Option < -1 || q.Option >= maxPollOptions || !voterRe.MatchString(q.Voter) {
		apiErr(w, http.StatusBadRequest, "err.bad_vote")
		return
	}
	votes, err := a.db.Vote(n.ID, q.Poll, q.Option, q.Voter, netHash(x.ip, n.ID), votersPerNet)
	if errors.Is(err, db.ErrVoteLimit) {
		w.Header().Set("Retry-After", "86400") // this network has used its votes on this poll: waiting a minute is no use
		apiErr(w, http.StatusTooManyRequests, "err.vote_limit")
		return
	}
	if err != nil {
		apiErr(w, http.StatusInternalServerError, "err.save_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"votes": votes})
}

// ---------- claiming ----------

// apiClaim puts a note made before signing in into the signed-in account, or
// seals the key of a note already in the account whose blob is still empty.
// Needs the admin link (proof of ownership) and a vault-sealed blob.
func (a *App) apiClaim(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	u := a.currentUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	var q struct {
		OwnerBlob string `json:"owner_blob"`
	}
	if !readJSON(w, r, &q, maxOwnerBlob+256) {
		return
	}
	if q.OwnerBlob == "" || len(q.OwnerBlob) > maxOwnerBlob {
		apiErr(w, http.StatusBadRequest, "err.owner_blob")
		return
	}
	if a.vaultStale(w, r, u) {
		return
	}
	if err := a.db.Claim(x.note.ID, u.ID, q.OwnerBlob); err != nil {
		apiErr(w, http.StatusConflict, "err.already_owned")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- partial burn ----------

func (a *App) apiAddBurn(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.writable(w, x, modeEdit) {
		return
	}
	if !x.note.Encrypted {
		apiErr(w, http.StatusBadRequest, "err.burn_block_needs_e2e")
		return
	}
	var q burnReq
	if !readJSON(w, r, &q, 512) {
		return
	}
	if !q.valid() {
		apiErr(w, http.StatusBadRequest, "err.bad_burn_block")
		return
	}
	if list, _ := a.db.BurnKeys(x.note.ID); len(list) >= maxBurnBlocks {
		apiErr(w, http.StatusForbidden, "err.full")
		return
	}
	if err := a.db.AddBurnKey(x.note.ID, db.BurnKey{ID: q.ID, Key: q.Key, MaxViews: q.MaxViews}); err != nil {
		if errors.Is(err, db.ErrTaken) {
			apiErr(w, http.StatusConflict, "err.bad_burn_block")
			return
		}
		apiErr(w, http.StatusInternalServerError, "err.save_failed")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

// apiRevealBurn hands out a block key, counting a view unless it's the
// admin. Needs X-Write: only holders of the note key can ask.
func (a *App) apiRevealBurn(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok {
		return
	}
	if !x.write {
		apiErr(w, http.StatusForbidden, "err.bad_key")
		return
	}
	if e := x.mayRead(); e != nil {
		apiErr(w, e.status, e.key, e.kv...)
		return
	}
	key, left, err := a.db.RevealBurnKey(x.note.ID, r.PathValue("id"), !x.admin)
	if err != nil {
		apiErr(w, http.StatusNotFound, "err.block_burned")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "left": left})
}

// ---------- private margins ----------

var refRe = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (a *App) apiMargin(w http.ResponseWriter, r *http.Request) {
	u := a.verifiedUser(r)
	if u == nil {
		apiErr(w, http.StatusUnauthorized, "err.not_signed_in")
		return
	}
	ref := r.PathValue("ref")
	if !refRe.MatchString(ref) {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	if r.Method == http.MethodGet {
		c, err := a.db.Margin(u.ID, ref)
		if err != nil {
			apiErr(w, http.StatusInternalServerError, "err.read_failed")
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"content": c})
		return
	}
	var q struct {
		Content string `json:"content"`
	}
	if !readJSON(w, r, &q, maxMargin+256) {
		return
	}
	if q.Content != "" && (len(q.Content) > maxMargin || !b64Re.MatchString(q.Content)) {
		apiErr(w, http.StatusBadRequest, "err.bad_data")
		return
	}
	if a.vaultStale(w, r, u) {
		return
	}
	if err := a.db.SetMargin(u.ID, ref, q.Content); err != nil {
		apiErr(w, http.StatusInternalServerError, "err.save_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var voterRe = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

// netHash identifies an address per note without storing the address.
func netHash(ip string, note int64) string {
	h := sha256.Sum256([]byte(limitAddr(ip) + "/" + strconv.FormatInt(note, 10)))
	return hex.EncodeToString(h[:8])
}
