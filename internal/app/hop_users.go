package app

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// Accounts as the control center and the account server see them: a
// summary per user, admin actions, profile pushes and account events. The
// account server owns the account; NoteHop keeps a copy of the profile and
// decides the local role from the roles it is given.

func (a *App) hopUserView(u *db.User) map[string]any {
	c, _ := a.db.UserCounts(u.ID)
	return map[string]any{
		"sub": u.SSOID, "id": hopUserID(u), "local_id": u.ID, "username": u.Username, "email": u.Email, "display_name": u.DisplayName,
		"avatar": a.avatarURL(u.Avatar), "role": u.Role, "status": u.Status, "sso": u.SSOID != "", "vault_set": u.VaultCheck != "" || u.AuthHash != "",
		"notes": c.Notes, "notes_public": c.NotesPublic, "sessions": c.Sessions, "created_at": iso(u.Created),
		"url": a.cfg.BaseURL + "/@" + u.Username,
	}
}

func (a *App) hopUsers(w http.ResponseWriter, r *http.Request, _ []byte) {
	cursor, limit := hopPaging(r)
	users, err := a.db.ListUsers(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))), cursor, limit)
	if err != nil {
		hopServerErr(w, "users", err)
		return
	}
	out := make([]map[string]any, 0, len(users))
	for i := range users {
		out = append(out, a.hopUserView(&users[i]))
	}
	next := ""
	if len(users) == limit {
		next = strconv.FormatInt(users[len(users)-1].ID, 10)
	}
	hopList(w, out, next, 0)
}

func (a *App) hopUser(w http.ResponseWriter, r *http.Request, _ []byte) {
	u, err := a.hopFindUser(r.PathValue("id"))
	if errors.Is(err, db.ErrNotFound) {
		hopFail(w, http.StatusNotFound, "not_found", "no account with that id here")
		return
	}
	if err != nil {
		hopServerErr(w, "user", err)
		return
	}
	hopOK(w, a.hopUserView(u))
}

func (a *App) hopUserAction(w http.ResponseWriter, r *http.Request, body []byte) {
	u, err := a.hopFindUser(r.PathValue("id"))
	if errors.Is(err, db.ErrNotFound) {
		hopFail(w, http.StatusNotFound, "not_found", "no account with that id here")
		return
	}
	if err != nil {
		hopServerErr(w, "user", err)
		return
	}
	var q actionReq
	if !hopBody(w, body, &q) {
		return
	}
	result, err := a.userAction(u, q)
	if errors.Is(err, errHopUnknownAction) {
		hopFail(w, http.StatusBadRequest, "unknown_action", "that action does not exist for users")
		return
	}
	if err != nil {
		if strings.HasPrefix(err.Error(), "bad_") {
			hopFail(w, http.StatusBadRequest, err.Error(), "the action's parameters are not valid")
			return
		}
		hopServerErr(w, "user action "+q.Action, err)
		return
	}
	a.audit(r, "user."+q.Action, hopUserID(u), map[string]any{"reason": clip(q.Reason, 500), "params": q.Params, "result": result})
	hopOK(w, result)
}

// userAction runs one admin action on an account and returns what it did.
func (a *App) userAction(u *db.User, q actionReq) (map[string]any, error) {
	switch q.Action {
	case "revoke_sessions":
		return map[string]any{"revoked": true}, a.db.DeleteOtherSessions(u.ID, "")
	case "delete_notes":
		n, err := a.db.DeleteNotesByOwner(u.ID)
		a.dropGoneRooms()
		return map[string]any{"deleted_notes": n}, err
	case "purge":
		return a.purgeUser(u)
	case "set_role":
		role := q.str("role")
		if role != db.RoleAdmin && role != db.RoleUser {
			return nil, errors.New("bad_role")
		}
		return map[string]any{"role": role}, a.db.SetRole(u.ID, role)
	case "reset_vault":
		if u.SSOID == "" {
			return nil, errors.New("bad_account") // password accounts derive the vault key from the password
		}
		// The same wipe as the account's own reset: the encrypted notes sealed with the lost phrase go too (they could
		// never be opened again and would only sit in the database), and the live rooms of those notes are closed.
		// Every session ends. The audit line is written by hopUserAction, so none is passed here.
		counts, err := a.db.ResetVault(u.ID, "", nil)
		a.dropGoneRooms()
		if err != nil {
			return nil, err
		}
		return map[string]any{"vault_reset": true, "counts": counts}, nil
	}
	return nil, errHopUnknownAction
}

// purgeUser deletes an account: its notes with their attachments, folders and tags,
// the vault, sessions and the account itself. This is what account.deleted asks for,
// also for a password account linked to that HOP ID. What stays is listed at
// db.DeleteUser, and the reports about its notes and the audit log stay too.
func (a *App) purgeUser(u *db.User) (map[string]any, error) {
	notes, err := a.db.DeleteNotesByOwner(u.ID)
	a.dropGoneRooms()
	if err != nil {
		return nil, err
	}
	if err := a.db.DeleteUser(u.ID); err != nil {
		return nil, err
	}
	a.tickets.dropUser(u.ID)
	return map[string]any{"purged": true, "counts": map[string]any{"notes": notes, "users": 1}}, nil
}

// ---------- profile push ----------

type hopProfile struct {
	Sub            string   `json:"sub"`
	HopID          string   `json:"hop_id"`
	Username       string   `json:"username"`
	DisplayName    string   `json:"display_name"`
	Name           string   `json:"name"`
	Email          string   `json:"email"`
	Avatar         string   `json:"avatar"`
	AvatarURL      string   `json:"avatar_url"`
	Roles          []string `json:"roles"`
	ShowOwner      *bool    `json:"show_owner"` // nil: a hub that does not say
	Status         string   `json:"status"`
	ProfileVersion int      `json:"profile_version"`
}

func (p hopProfile) id() string {
	if p.Sub != "" {
		return p.Sub
	}
	return p.HopID
}

func (a *App) hopProfile(w http.ResponseWriter, r *http.Request, body []byte) {
	var p hopProfile
	if !hopBody(w, body, &p) {
		return
	}
	res, err := a.applyProfile(p)
	if errors.Is(err, db.ErrNotFound) {
		hopFail(w, http.StatusNotFound, "not_found", "no account with that id here; it is made at first sign-on")
		return
	}
	if err != nil {
		hopServerErr(w, "profile", err)
		return
	}
	a.audit(r, "profile.update", p.id(), res)
	hopOK(w, res)
}

// applyProfile updates the local copy of an account's profile. It never
// creates an account (that happens at first sign-on). The username only
// changes when the new one passes the name rules and is free; otherwise the
// old one stays and the reply says so. The status in a profile is left alone:
// it is the one from when the profile was sent, and only account.status and a
// sign-in say what holds now.
func (a *App) applyProfile(p hopProfile) (map[string]any, error) {
	if p.id() == "" {
		return nil, db.ErrNotFound
	}
	u, err := a.db.UserBySSO(p.id())
	if err != nil {
		return nil, err
	}
	res := map[string]any{"sub": u.SSOID, "local_id": u.ID}
	if p.Name != "" && p.DisplayName == "" {
		p.DisplayName = p.Name
	}
	if p.Avatar == "" {
		p.Avatar = p.AvatarURL
	}
	u.Email, u.DisplayName, u.Avatar = clip(p.Email, 254), clip(p.DisplayName, 60), a.avatarURL(p.Avatar)
	if p.ShowOwner != nil {
		u.ShowOwner = *p.ShowOwner
	}
	if err := a.db.UpdateSSOProfile(u); err != nil {
		return nil, err
	}
	if name := strings.ToLower(strings.TrimSpace(p.Username)); name != "" && name != u.Username {
		kept, err := a.takeHubName(u, name)
		if err != nil {
			return nil, err
		}
		res["username_kept"] = kept
	}
	if p.Roles != nil {
		role := a.roleFromRoles(p.Roles)
		if role != u.Role {
			if err := a.db.SetRole(u.ID, role); err != nil {
				return nil, err
			}
			u.Role = role
		}
	}
	res["username"], res["role"], res["status"] = u.Username, u.Role, u.Status
	return res, nil
}

// hubNameRe is the hub's rule for usernames (plus the names NoteHop itself always allowed): dots and dashes are fine
// for a HOP ID account, so /@name is the same name as in every other HOP app.
var hubNameRe = regexp.MustCompile(`^[a-z0-9_][a-z0-9._-]{2,31}$`)

func (a *App) goodHubName(name string) bool {
	return hubNameRe.MatchString(name) && !strings.Contains(name, "..") && !strings.HasSuffix(name, ".") && a.usernameProblem(name) == ""
}

// takeHubName gives a HOP ID account the name it has at the hub, when that name fits and is free here; kept says the
// account's own name stayed. A name NoteHop once made from the e-mail address does not stay in any case: it told
// everybody the address, so it gives way to a neutral one.
func (a *App) takeHubName(u *db.User, name string) (kept bool, err error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == u.Username {
		return true, nil
	}
	if a.goodHubName(name) {
		switch err := a.db.SetUsername(u.ID, name); {
		case err == nil:
			u.Username = name
			return false, nil
		case !errors.Is(err, db.ErrTaken):
			return true, err
		}
	}
	if !madeFromMail(u.Username, u.Email) {
		return true, nil
	}
	for try := 0; try < 6; try++ {
		n := neutralName()
		err := a.db.SetUsername(u.ID, n)
		if err == nil {
			u.Username = n
			return false, nil
		}
		if !errors.Is(err, db.ErrTaken) {
			return true, err
		}
	}
	return true, nil
}

// neutralName is for an account whose hub name cannot be used here: it says nothing about the person.
func neutralName() string {
	const abc = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, 6)
	rand.Read(b)
	for i := range b {
		b[i] = abc[int(b[i])%len(abc)]
	}
	return "user_" + string(b)
}

// madeFromMail recognises the names NoteHop used to make: the part before the @, with a random tail when that was taken.
func madeFromMail(name, email string) bool {
	base := db.MailName(email)
	if base == "" {
		return false
	}
	tail, ok := strings.CutPrefix(name, base+"_")
	return name == base || (ok && len(tail) == 5)
}

// eventTime is when the hub made an event, in unix milliseconds; 0 when it does not say.
func eventTime(at string) int64 {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return 0
	}
	return t.UnixMilli()
}

// staleEvent is the answer to a message that is older than what is already applied: done, and nothing changes.
func staleEvent(u *db.User) map[string]any {
	return map[string]any{"ignored": true, "reason": "older than what is already applied", "sub": u.SSOID}
}

// setStatus marks an account suspended (locked and banned count as
// suspended here: the account can't sign in) or active, and signs a
// suspended account out everywhere.
func (a *App) setStatus(u *db.User, status string) error {
	s := db.StatusActive
	switch status {
	case "suspended", "locked", "banned", "disabled":
		s = db.StatusSuspended
	}
	if s == u.Status {
		return nil
	}
	if err := a.db.SetStatus(u.ID, s); err != nil {
		return err
	}
	u.Status = s
	if s == db.StatusSuspended {
		return a.db.DeleteOtherSessions(u.ID, "")
	}
	return nil
}

// ---------- events from the account server ----------

type hopEvent struct {
	ID   string          `json:"id"`
	Type string          `json:"type"`
	At   string          `json:"at"`
	Data json.RawMessage `json:"data"`
}

func (a *App) hopEvent(w http.ResponseWriter, r *http.Request, body []byte) {
	var e hopEvent
	if !hopBody(w, body, &e) {
		return
	}
	if e.ID == "" || e.Type == "" {
		hopFail(w, http.StatusBadRequest, "bad_request", "an event needs an id and a type")
		return
	}
	seen, err := a.db.EventSeen(e.ID)
	if err != nil {
		hopServerErr(w, "event", err)
		return
	}
	if seen {
		hopOK(w, map[string]any{"duplicate": true})
		return
	}
	res, err := a.applyEvent(e)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		hopServerErr(w, "event "+e.Type, err) // not recorded, so the account server's retry gets another go
		return
	}
	if err := a.db.MarkEvent(e.ID); err != nil {
		hopServerErr(w, "event", err)
		return
	}
	if err != nil {
		// Nothing here for that account: the event is done as far as we're concerned.
		hopOK(w, map[string]any{"ignored": true, "reason": "no such account here"})
		return
	}
	a.audit(r, "event."+e.Type, e.ID, res)
	hopOK(w, res)
}

func (a *App) applyEvent(e hopEvent) (map[string]any, error) {
	var d struct {
		hopProfile
		Profile *hopProfile `json:"profile"`
	}
	_ = json.Unmarshal(e.Data, &d)
	p := d.hopProfile
	if d.Profile != nil {
		p = *d.Profile
	}
	// Deliveries are retried for hours, so they can arrive in another order than they were made: per account, a status or
	// a profile older than the one applied last is left out. A hub that sends no time is applied as it comes.
	at := eventTime(e.At)
	switch e.Type {
	case "profile.updated":
		u, err := a.db.UserBySSO(p.id())
		if err != nil {
			return nil, err
		}
		if at != 0 && at < u.ProfileAt {
			return staleEvent(u), nil
		}
		res, err := a.applyProfile(p)
		if err != nil {
			return nil, err
		}
		return res, a.db.SetHubTimes(u.ID, 0, at)
	case "account.status":
		u, err := a.db.UserBySSO(p.id())
		if err != nil {
			return nil, err
		}
		if at != 0 && at < u.StatusAt {
			return staleEvent(u), nil
		}
		if err := a.setStatus(u, p.Status); err != nil {
			return nil, err
		}
		if err := a.db.SetHubTimes(u.ID, at, 0); err != nil {
			return nil, err
		}
		return map[string]any{"sub": u.SSOID, "status": u.Status}, nil
	case "account.deleted":
		u, err := a.db.UserBySSO(p.id())
		if err != nil {
			return nil, err
		}
		return a.purgeUser(u)
	case "session.revoked":
		u, err := a.db.UserBySSO(p.id())
		if err != nil {
			return nil, err
		}
		return map[string]any{"sub": u.SSOID, "revoked": true}, a.db.DeleteOtherSessions(u.ID, "")
	case "app.secret_rotated":
		// The secret comes from the environment here; nothing to do but acknowledge.
		return map[string]any{"noted": true}, nil
	}
	return map[string]any{"ignored": true, "reason": "unknown event type"}, nil
}
