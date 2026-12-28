package app

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// Optional per-note features live in one JSON column (notes.config) and plug
// into the request path through hooks, so adding one is a new field in
// NoteConfig plus a feature value; notes.go doesn't change.
//
//   beforeRead  runs before content is handed out (time capsule, ...)
//   beforeWrite runs before any change by a non-admin link (scheduled lock, ...)
//   afterUpdate runs after content changed (webhooks, history, ...)
//   meta        copies what the browser needs to show into the metadata
//   every       runs from the janitor once a minute (cleanup, timed resets, ...)
//
// Every field here is metadata the server can see. Nothing that depends on the
// note's plaintext belongs here: the server never has it.

type NoteConfig struct {
	LockAt    int64    `json:"lock_at,omitempty"`   // unix time; after it, only the admin can change the note
	OpenAt    int64    `json:"open_at,omitempty"`   // unix time; before it, only the admin can read the note
	SignOff   bool     `json:"sign_off,omitempty"`  // readers can sign the current version
	IPAllow   []string `json:"ip_allow,omitempty"`  // CIDRs/IPs allowed to read or change (empty: anyone)
	Reset     string   `json:"reset,omitempty"`     // "daily", "weekly" or "monthly": clear checklist ticks
	ResetAt   int64    `json:"reset_at,omitempty"`  // next reset
	DMSDays   int      `json:"dms_days,omitempty"`  // dead man's switch: opens unless the admin checks in
	Watermark bool     `json:"watermark,omitempty"` // copies carry an invisible mark of the link used
	Watch     string   `json:"watch,omitempty"`     // webhook called (without content) when the note changes
	WatchKey  string   `json:"watch_key,omitempty"` // HMAC key for the webhook's signature header
	Profile   bool     `json:"profile,omitempty"`   // listed on the owner's public profile (public notes only)
}

func parseConfig(s string) NoteConfig {
	var c NoteConfig
	if s != "" && s != "{}" {
		if err := json.Unmarshal([]byte(s), &c); err != nil {
			log.Printf("note config: %v", err)
		}
	}
	return c
}

func (c NoteConfig) String() string {
	b, _ := json.Marshal(c)
	return string(b)
}

// hookErr is a refusal shown to the user: status, catalog key and the
// placeholder values for it (see apiErr).
type hookErr struct {
	status int
	key    string
	kv     []any
}

func (e *hookErr) Error() string { return e.key }

type hookCtx struct {
	app   *App
	event string // for afterUpdate: updated, entry, check, suggestion, signature
	note  *db.Note
	cfg   NoteConfig
	now   time.Time
	ip    string
}

type feature struct {
	name        string
	beforeRead  func(hookCtx) *hookErr
	beforeWrite func(hookCtx) *hookErr
	afterUpdate func(hookCtx)
	meta        func(hookCtx, *metaResp)
	every       func(context.Context, *db.DB, time.Time) error
}

// features is the registry; order matters only for which refusal wins.
var features = []feature{ipAllow, timeCapsule, scheduledLock, recurringReset, watchNote}

func runBeforeRead(n *db.Note, now time.Time, ip string) *hookErr {
	c := hookCtx{note: n, cfg: parseConfig(n.Config), now: now, ip: ip}
	for _, f := range features {
		if f.beforeRead != nil {
			if e := f.beforeRead(c); e != nil {
				return e
			}
		}
	}
	return nil
}

func runBeforeWrite(n *db.Note, now time.Time, ip string) *hookErr {
	c := hookCtx{note: n, cfg: parseConfig(n.Config), now: now, ip: ip}
	for _, f := range features {
		if f.beforeWrite != nil {
			if e := f.beforeWrite(c); e != nil {
				return e
			}
		}
	}
	return nil
}

func (a *App) runAfterUpdate(n *db.Note, now time.Time, event string) {
	c := hookCtx{app: a, event: event, note: n, cfg: parseConfig(n.Config), now: now}
	for _, f := range features {
		if f.afterUpdate != nil {
			f.afterUpdate(c)
		}
	}
}

func fillMeta(n *db.Note, m *metaResp, now time.Time) {
	c := hookCtx{note: n, cfg: parseConfig(n.Config), now: now}
	for _, f := range features {
		if f.meta != nil {
			f.meta(c, m)
		}
	}
}

// runJobs is the background worker's per-minute pass over feature jobs.
func (a *App) runJobs(ctx context.Context, now time.Time) {
	for _, f := range features {
		if f.every == nil {
			continue
		}
		if err := f.every(ctx, a.db, now); err != nil {
			log.Printf("job %s: %v", f.name, err)
		}
	}
}

// apiConfig lets the admin change a note's optional features. The body is a
// partial config: fields that are absent stay as they are.
func (a *App) apiConfig(w http.ResponseWriter, r *http.Request) {
	x, ok := a.access(w, r)
	if !ok || !a.requireAdmin(w, x) {
		return
	}
	if x.note.Frozen {
		apiErr(w, http.StatusForbidden, "err.frozen")
		return
	}
	var q struct {
		LockAt    *int64    `json:"lock_at"`
		OpenAt    *int64    `json:"open_at"`
		SignOff   *bool     `json:"sign_off"`
		IPAllow   *[]string `json:"ip_allow"`
		Reset     *string   `json:"reset"`
		DMSDays   *int      `json:"dms_days"`
		Watermark *bool     `json:"watermark"`
		Watch     *string   `json:"watch"`
		Profile   *bool     `json:"profile"`
		CheckIn   bool      `json:"check_in"`
	}
	if !readJSON(w, r, &q, 8192) {
		return
	}
	now := time.Now()
	// Read the settings again under the lock: somebody else may have saved one since access() read the note.
	current, unlock, err := a.db.LockConfig(x.note.ID)
	defer unlock()
	if err != nil {
		apiErr(w, http.StatusInternalServerError, "err.config_failed")
		return
	}
	x.note.Config = current
	cfg, old := parseConfig(current), parseConfig(current)
	if q.LockAt != nil {
		cfg.LockAt = *q.LockAt
	}
	if q.OpenAt != nil {
		if cfg.DMSDays > 0 && (q.DMSDays == nil || *q.DMSDays > 0) {
			apiErr(w, http.StatusBadRequest, "err.dms_capsule")
			return
		}
		cfg.OpenAt = *q.OpenAt
	}
	if q.SignOff != nil {
		cfg.SignOff = *q.SignOff
	}
	if q.Watermark != nil {
		cfg.Watermark = *q.Watermark
	}
	if q.IPAllow != nil {
		list, ok := cleanIPList(*q.IPAllow)
		if !ok {
			apiErr(w, http.StatusBadRequest, "err.bad_ip_list")
			return
		}
		cfg.IPAllow = list
	}
	if q.Reset != nil {
		switch *q.Reset {
		case "":
			cfg.Reset, cfg.ResetAt = "", 0
		case "daily", "weekly", "monthly":
			if cfg.Reset != *q.Reset || cfg.ResetAt == 0 {
				cfg.Reset, cfg.ResetAt = *q.Reset, nextReset(*q.Reset, now)
			}
		default:
			apiErr(w, http.StatusBadRequest, "err.bad_reset")
			return
		}
	}
	if q.DMSDays != nil {
		if *q.DMSDays < 0 || *q.DMSDays > 365 {
			apiErr(w, http.StatusBadRequest, "err.bad_dms")
			return
		}
		cfg.DMSDays = *q.DMSDays
		if cfg.DMSDays == 0 && old.DMSDays > 0 {
			cfg.OpenAt = 0 // switching the switch off also lifts the hold
		}
	}
	if cfg.DMSDays > 0 && (q.DMSDays != nil || q.CheckIn) {
		cfg.OpenAt = now.Unix() + int64(cfg.DMSDays)*86400
	}
	if q.Watch != nil {
		u := strings.TrimSpace(*q.Watch)
		if u != "" && !a.hookURLOK(u) {
			apiErr(w, http.StatusBadRequest, "err.bad_watch")
			return
		}
		if u != cfg.Watch {
			cfg.Watch, cfg.WatchKey = u, ""
			if u != "" {
				cfg.WatchKey = randToken(32) // new address, new key
			}
		}
	}
	if q.Profile != nil {
		if *q.Profile && x.note.Password { // a locked note is not for a public page
			apiErr(w, http.StatusBadRequest, "err.profile_locked")
			return
		}
		if *q.Profile && (x.note.Encrypted || !x.note.OwnerID.Valid) {
			apiErr(w, http.StatusBadRequest, "err.profile_public")
			return
		}
		cfg.Profile = *q.Profile
	}
	// Times already in effect (a lock that has passed) aren't re-validated
	// as "must be in the future"; only the ones being set now are.
	check := cfg
	if q.LockAt == nil && old.LockAt <= now.Unix() {
		check.LockAt = 0
	}
	if q.OpenAt == nil && q.DMSDays == nil && !q.CheckIn && old.OpenAt <= now.Unix() {
		check.OpenAt = 0
	}
	if msg := checkTimes(check, x.note.Expires, now.Unix()); msg != "" {
		apiErr(w, http.StatusBadRequest, msg)
		return
	}
	x.note.Config = cfg.String()
	if err := a.db.SetConfig(x.note.ID, x.note.Config); err != nil { // its fixed copies follow
		apiErr(w, http.StatusInternalServerError, "err.config_failed")
		return
	}
	writeJSON(w, http.StatusOK, a.meta(r, x))
}

// checkTimes keeps timed features from contradicting each other or the
// note's expiry. Zero means "not set".
func checkTimes(c NoteConfig, expires, now int64) string {
	inRange := func(t int64) bool { return t > now && t-now <= int64(maxExpiry/time.Second) }
	switch {
	case c.OpenAt != 0 && !inRange(c.OpenAt):
		return "err.open_at_range"
	case c.LockAt != 0 && !inRange(c.LockAt):
		return "err.lock_at_range"
	case c.OpenAt != 0 && c.LockAt != 0 && c.LockAt <= c.OpenAt:
		return "err.lock_before_open"
	case c.OpenAt != 0 && expires != 0 && expires <= c.OpenAt:
		return "err.expires_before_open"
	case c.LockAt != 0 && expires != 0 && expires <= c.LockAt:
		return "err.expires_before_lock"
	}
	return ""
}
