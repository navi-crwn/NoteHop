package app

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// Real-time collaboration. The server is a relay: every payload ("d") is
// encrypted in the browser with the note key, so it only sees message types,
// sizes and who is connected. Document state lives in the browsers (Yjs);
// the oldest open editor in the room is the source for newcomers and the one who
// saves to the database.
//
// Client → server: {"t": "auth", "write": proof, "admin": token} first, then
// {"t": type, "to": peer id (optional), "d": ciphertext}.
// Types: "y" doc update (writers only), "saved" what was just saved and as which
// version (writers only), "need" ask for the doc state,
// "sync" reply to "need" (writers only), "aw" presence and cursor, "chat",
// "follow" presenter position.

const (
	liveMaxMsg   = 2 << 20 // a full document state can be big
	livePeers    = 50
	liveRate     = 60 // messages per second per connection, burst included
	liveRecheck  = 10 * time.Second
	liveWriteTTL = 10 * time.Second
)

type livePeer struct {
	id     int
	token  string // the access link this connection came in through
	write  bool   // may change the document, and has the editor open
	saves  bool   // said so itself: only such a tab may be the one that saves
	admin  bool
	name   string
	send   chan []byte
	cancel context.CancelFunc
}

type liveRoom struct {
	mu    sync.Mutex
	peers map[int]*livePeer
}

// decoyRoom is the room of the people who opened a note with its second password. They see each other, as in any note,
// and never the people who have the real text: without a room the page had no live bar and kept trying to connect.
func decoyRoom(note int64) int64 { return -note }

// noteOf is the note a room belongs to.
func noteOf(room int64) int64 { return max(room, -room) }

type liveHub struct {
	mu    sync.Mutex
	seq   int
	rooms map[int64]*liveRoom
}

func (h *liveHub) join(note int64, p *livePeer) (*liveRoom, []*livePeer, bool) {
	// The hub stays locked until the peer is in the room: leave drops an empty
	// room under the same lock, so a joiner never lands in a dropped one.
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rooms == nil {
		h.rooms = map[int64]*liveRoom{}
	}
	r := h.rooms[note]
	if r == nil {
		r = &liveRoom{peers: map[int]*livePeer{}}
		h.rooms[note] = r
	}
	h.seq++
	p.id = h.seq

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.peers) >= livePeers {
		return nil, nil, false
	}
	others := r.list()
	r.peers[p.id] = p
	return r, others, true
}

func (h *liveHub) leave(note int64, r *liveRoom, p *livePeer) {
	r.mu.Lock()
	delete(r.peers, p.id)
	empty := len(r.peers) == 0
	r.mu.Unlock()
	if empty {
		h.mu.Lock()
		if h.rooms[note] == r {
			r.mu.Lock()
			if len(r.peers) == 0 {
				delete(h.rooms, note)
			}
			r.mu.Unlock()
		}
		h.mu.Unlock()
	}
}

// closePeers cancels the peers of one room that match (all of them when match
// is nil). Cancelling wakes idle readers too; each handler then leaves the room.
func (h *liveHub) closePeers(note int64, match func(*livePeer) bool) {
	h.mu.Lock()
	r := h.rooms[note]
	h.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	peers := r.list()
	r.mu.Unlock()
	for _, p := range peers {
		if match == nil || match(p) {
			p.cancel()
		}
	}
}

// closeLink drops the connections that came in through a revoked access link.
func (h *liveHub) closeLink(note int64, token string) {
	for _, room := range []int64{note, decoyRoom(note)} {
		h.closePeers(room, func(p *livePeer) bool { return p.token == token })
	}
}

// dropGone closes every room whose note gone reports as deleted or expired.
func (h *liveHub) dropGone(gone func(note int64) bool) {
	for _, ri := range h.snapshot() {
		if gone(ri.note) {
			h.closePeers(ri.note, nil)
			h.closePeers(decoyRoom(ri.note), nil)
		}
	}
}

// count is how many rooms are open, for stats.
func (h *liveHub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rooms)
}

type liveRoomInfo struct {
	note  int64
	peers int
}

// snapshot lists the open rooms and how many people are in each, for the
// control center. Note ids only: it can't see who or what.
func (h *liveHub) snapshot() []liveRoomInfo {
	h.mu.Lock()
	rooms := make(map[int64]*liveRoom, len(h.rooms))
	for k, v := range h.rooms {
		rooms[k] = v
	}
	h.mu.Unlock()
	people := make(map[int64]int, len(rooms))
	for room, r := range rooms {
		r.mu.Lock()
		people[noteOf(room)] += len(r.peers)
		r.mu.Unlock()
	}
	out := make([]liveRoomInfo, 0, len(people))
	for note, n := range people {
		out = append(out, liveRoomInfo{note: note, peers: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].note < out[j].note })
	return out
}

// list returns the peers in join order. Callers hold r.mu.
func (r *liveRoom) list() []*livePeer {
	out := make([]*livePeer, 0, len(r.peers))
	for _, p := range r.peers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// deliver queues a message; a peer too slow to keep up is dropped rather
// than holding up the room.
func deliver(p *livePeer, msg []byte) {
	select {
	case p.send <- msg:
	default:
		p.cancel()
	}
}

func (r *liveRoom) broadcast(from int, msg []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, p := range r.peers {
		if id != from {
			deliver(p, msg)
		}
	}
}

// peerInfo tells the others about one connection. w: this one can be the one that saves, so its editor must be open. A tab
// showing the note never saves, whatever rights it has, and the others would wait for it for ever. c: it may change the
// text. A tab from before "ed" was sent counts as c only: it saves for itself.
type peerInfo struct {
	ID    int  `json:"id"`
	Write bool `json:"w"`
	Can   bool `json:"c"`
}

func info(ps []*livePeer) []peerInfo {
	out := make([]peerInfo, len(ps))
	for i, p := range ps {
		out[i] = peerInfo{p.id, p.saves, p.write}
	}
	return out
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func (a *App) apiLive(w http.ResponseWriter, r *http.Request) {
	if key := "lv" + limitAddr(a.clientIP(r)); !a.limit.allow(key, 120) {
		a.tooMany(w, key)
		return
	}
	x, ok := a.access(w, r)
	if !ok {
		return
	}
	n := x.note
	// Self-destructing notes would leak their content to every open tab, and
	// frozen ones never change.
	if n.Frozen || n.MaxViews > 0 {
		apiErr(w, http.StatusForbidden, "err.live_off")
		return
	}
	// The server's read/write timeouts are meant for plain requests.
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Time{})
	// Same-origin only: the default origin check rejects other sites.
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c.SetReadLimit(liveMaxMsg)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer c.CloseNow()

	// First message proves the key (and maybe admin): headers can't be set on
	// a browser WebSocket, and URLs end up in logs.
	authCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	_, raw, err := c.Read(authCtx)
	stop()
	var auth struct {
		T     string `json:"t"`
		Write string `json:"write"`
		Admin string `json:"admin"`
		Ed    *bool  `json:"ed"` // is the editor open in this tab
	}
	if err != nil || json.Unmarshal(raw, &auth) != nil || auth.T != "auth" {
		c.Close(websocket.StatusPolicyViolation, "auth")
		return
	}
	x.admin = hashMatch(auth.Admin, n.AdminHash)
	var wait time.Duration
	x.write, wait = a.writeProof(n, auth.Write, x.ip, func() bool { return a.ownerSession(r, n) })
	if wait > 0 {
		c.Close(websocket.StatusPolicyViolation, "denied")
		return
	}
	// The second password: a room of its own, read only, also on the owner's link.
	roomID, decoy := n.ID, !x.write && n.Password && a.decoyProof(n, auth.Write)
	if decoy {
		roomID, x.admin = decoyRoom(n.ID), false
	}
	if !a.meta(r, x).GatePassed {
		c.Close(websocket.StatusPolicyViolation, "content warning")
		return
	}
	if !(x.write || decoy) || (!x.admin && runBeforeRead(n, time.Now(), x.ip) != nil) {
		c.Close(websocket.StatusPolicyViolation, "denied")
		return
	}
	canWrite := func() bool {
		return !decoy && x.can(modeEdit) && (x.admin || runBeforeWrite(x.note, time.Now(), x.ip) == nil)
	}

	write := canWrite() && (auth.Ed == nil || *auth.Ed)
	p := &livePeer{token: x.link.Token, write: write, saves: write && auth.Ed != nil, admin: x.admin, send: make(chan []byte, 256), cancel: cancel}
	room, others, ok := a.live.join(roomID, p)
	if !ok {
		c.Close(websocket.StatusTryAgainLater, "full")
		return
	}
	// The note or this link can be deleted between the checks above and the
	// join, after any close already ran. Look once more now that we are in.
	if _, _, err := a.noteByLink(x.link.Token); err != nil {
		a.live.leave(roomID, room, p)
		c.Close(websocket.StatusPolicyViolation, "gone")
		return
	}
	defer func() {
		a.live.leave(roomID, room, p)
		room.broadcast(p.id, mustJSON(map[string]any{"t": "leave", "id": p.id}))
	}()
	p.send <- mustJSON(map[string]any{"t": "hello", "id": p.id, "w": p.write, "peers": info(others)})
	room.broadcast(p.id, mustJSON(map[string]any{"t": "join", "id": p.id, "w": p.saves, "c": p.write}))

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-p.send:
				wctx, stop := context.WithTimeout(ctx, liveWriteTTL)
				err := c.Write(wctx, websocket.MessageText, msg)
				stop()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Pings keep proxies (nginx closes idle connections after 60 s) and
	// half-dead mobile connections in check.
	go func() {
		t := time.NewTicker(30 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				pctx, stop := context.WithTimeout(ctx, liveWriteTTL)
				err := c.Ping(pctx)
				stop()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	tokens, last, checked := float64(liveRate), time.Now(), time.Now()
	for {
		_, raw, err := c.Read(ctx)
		if err != nil {
			return
		}
		now := time.Now()
		tokens = min(liveRate, tokens+now.Sub(last).Seconds()*liveRate)
		last = now
		if tokens < 1 {
			continue // over the rate: drop
		}
		tokens--
		var m struct {
			T  string `json:"t"`
			To int    `json:"to"`
			D  string `json:"d"`
		}
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		// A scheduled lock or a freeze can start mid-session.
		if p.write && now.Sub(checked) > liveRecheck {
			checked = now
			if fresh, _, err := a.noteByLink(r.PathValue("token")); err != nil || fresh.Frozen {
				return
			} else {
				x.note = fresh
				still := canWrite()
				room.mu.Lock()
				p.write, p.saves = still, p.saves && still
				room.mu.Unlock()
				if !still {
					deliver(p, mustJSON(map[string]any{"t": "ro"}))
				}
			}
		}
		out := mustJSON(map[string]any{"t": m.T, "from": p.id, "d": m.D})
		switch m.T {
		case "y", "saved":
			if p.write {
				room.broadcast(p.id, out)
			}
		case "aw", "chat", "follow":
			room.broadcast(p.id, out)
		case "need":
			// The oldest writer holds the state; for a writer asking, only one
			// that joined earlier counts, so two newcomers never wait on each
			// other. Nobody: a writer starts from the saved text, a reader waits
			// for a writer to join.
			room.mu.Lock()
			var src *livePeer
			for _, q := range room.list() {
				if q.id != p.id && q.write && (!p.write || q.id < p.id) {
					src = q
					break
				}
			}
			if src != nil {
				deliver(src, out)
			} else {
				deliver(p, mustJSON(map[string]any{"t": "nosync"}))
			}
			room.mu.Unlock()
		case "sync":
			if !p.write {
				continue
			}
			room.mu.Lock()
			if q := room.peers[m.To]; q != nil {
				deliver(q, out)
			}
			room.mu.Unlock()
		}
	}
}
