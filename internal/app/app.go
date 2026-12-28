// Package app is NoteHop's HTTP layer: HTML pages, the JSON API and the raw
// endpoint. All note content arrives already encrypted (unless the author
// chose a public note), so handlers deal in opaque strings plus permissions.
package app

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/navi-crwn/NoteHop/internal/db"
	"github.com/navi-crwn/NoteHop/internal/hop"
	"github.com/navi-crwn/NoteHop/internal/i18n"
	"github.com/navi-crwn/NoteHop/web"
)

type Config struct {
	Site            string
	BaseURL         string
	SecureCookies   bool
	TrustProxy      bool
	Registration    bool
	SSOURL          string        // account server for single sign-on; empty turns it off
	SSOSecret       string        // shared with the account server, 32+ characters
	SSOName         string        // shown on the button: "Continue with <name>"
	SSOClient       string        // this app's name at the account server (/sso/<client>)
	SSOProviders    []Link        // extra buttons straight to a provider: Name shown, URL is its id (/sso/<client>/<id>)
	Links           []Link        // related sites in the footer
	ShareURL        string        // optional second domain for share links; needs BaseURL
	FileMB          int           // largest attachment in MB; 0 turns attachments off
	FileTTL         time.Duration // how long an attachment lives; 0 = DefaultFileTTL
	FilesAccountMB  int           // live attachments one signed-in account may hold; 0 = no limit
	FilesTotalMB    int           // shared attachment budget; capped at 10240 MB
	StoragePath     string        // filesystem holding SQLite, including its WAL
	MinFreeMB       int
	MinFreePercent  int
	GuestNotesPerIP int               // notes one address may create without signing in per 24 hours; 0 = no limit
	FilesPerIPMB    int               // attachments one address may upload per 24 hours; 0 = no limit
	AI              string            // writing help: "on" (on-device + own API key), "device" (on-device only), "off"
	GitHub          string            // "owner/name" of the source repository, for the home page's numbers; "-" hides them
	AIOrigins       []string          // extra API origins for "Other" (OpenAI-compatible) providers, e.g. a company proxy
	PrivateHooks    bool              // let Watch webhooks reach private/loopback addresses (and plain http)
	TelegramToken   string            // bot token from @BotFather; empty turns the bot off
	Admins          []string          // usernames given the admin role at start, if those accounts exist (NOTEHOP_ADMINS)
	Reserved        []string          // extra reserved names, e.g. upcoming campaigns
	Contact         string            // shown on /contact: an email address or URL
	HopClients      []string          // apps that may call /hop/* with the SSO secret: the control center and the account server
	NotesClients    []string          // HOP apps that may list a member's public notes (GET /api/v1/me/notes): BioHop's note picker
	NotesSecrets    map[string]string // a notes client's own HOP_SSO_SECRET_<APP>, when the family keeps one secret per app
	PickerSecret    string            // HOP_PICKER_SECRET: verifies picker calls with a secret the hub never uses (32+ chars)
	SSHAddr         string            // where SSH for public notes listens; empty = off (reported to the control center only)
	Version         string            // build version, for /hop/health
}

// Link is a related site shown in the footer (NOTEHOP_LINKS="Name=https://…").
type Link struct{ Name, URL string }

// aiMode is "on", "device" or "off" (anything else: on).
func (c Config) aiMode() string {
	if c.AI == "device" || c.AI == "off" {
		return c.AI
	}
	return "on"
}

// SSOEnabled reports whether single sign-on is configured. It needs the
// public base URL too, because the account server only sends tickets back to
// an exact callback address.
func (c Config) SSOEnabled() bool {
	return c.SSOURL != "" && len(c.SSOSecret) >= 32 && c.BaseURL != ""
}

type App struct {
	cfg       Config
	db        *db.DB
	pages     map[string]*template.Template
	asset     string
	limit     *limiter
	quota     *dayQuota // attachment bytes per address
	guests    *dayQuota // notes created without an account, per address
	mux       *http.ServeMux
	used      usedTickets
	tickets   recoveryTickets
	repoCache repoCache
	live      liveHub
	near      nearbyHub
	watch     watcher
	nonces    hop.Nonces // signed requests from the control center work once
	started   time.Time  // for /hop/health uptime
	settings  sync.Map   // run-time settings from the control center (key → value), mirrors the settings table
	uploadMu  sync.Mutex
	uploadSem chan struct{}  // at most uploadSlots bodies are read at once (memory: one body is up to 20 MB)
	uploadIP  map[string]int // slots held per client address, at most uploadSlotsPerIP each
	uploadIPM sync.Mutex
	pwTries   pwGuards // wrong password proofs on basic notes (pwguess.go)
	news      hubNews  // the family announcement from the hub (hubnews.go)

	reportKeyOnce sync.Once // reportKey is made on first use
	reportKey     []byte
	space         func(string) (int64, int64)
	hubUp         func() bool // is the account server reachable (cached); replaced in tests
}

// DefaultSSOName is the account server's name on the sign-in button when NOTEHOP_SSO_NAME is not set. NoteHop signs
// people in through a HOP ID hub, and the other HOP apps say "Continue with HOP ID" too; the bare word "SSO" meant
// nothing to people.
const DefaultSSOName = "HOP ID"

func New(cfg Config, d *db.DB) (*App, error) {
	if cfg.FilesTotalMB <= 0 || cfg.FilesTotalMB > 10240 {
		cfg.FilesTotalMB = 10240
	}
	if cfg.FileTTL < MinFileTTL || cfg.FileTTL > MaxFileTTL {
		cfg.FileTTL = DefaultFileTTL
	}
	if cfg.FilesAccountMB < 0 { // nonsense is not "no limit": that is 0
		cfg.FilesAccountMB = DefaultFilesAccountMB
	}
	if cfg.FileMB > MaxFileMB {
		cfg.FileMB = MaxFileMB
	}
	if cfg.StoragePath == "" {
		cfg.StoragePath = "."
	}
	if cfg.Site == "" {
		cfg.Site = "NoteHop"
	}
	if strings.TrimSpace(cfg.SSOName) == "" {
		cfg.SSOName = DefaultSSOName
	}
	if len(cfg.HopClients) == 0 {
		cfg.HopClients = []string{"imperium", "helink"} // the control center and the account server
	}
	a := &App{cfg: cfg, db: d, limit: newLimiter(), quota: &dayQuota{m: map[string]*dayUse{}}, guests: &dayQuota{m: map[string]*dayUse{}}, used: usedTickets{m: map[string]int64{}}, tickets: recoveryTickets{m: map[string]recoveryTicket{}}, uploadSem: make(chan struct{}, uploadSlots)}
	a.space = diskSpace
	a.hubUp = newHubProbe(cfg.SSOURL).Up
	if err := a.loadTemplates(); err != nil {
		return nil, err
	}
	a.asset = assetVersion()
	a.started = time.Now()
	if err := a.SeedAdmins(); err != nil {
		return nil, err
	}
	a.loadSettings()
	a.routes()
	return a, nil
}

// SeedAdmins gives the NOTEHOP_ADMINS usernames the admin role if their
// accounts existed when the name was first listed (db.SeedAdmins). An account
// that registers a listed name later stays an ordinary user.
func (a *App) SeedAdmins() error {
	unclaimed, err := a.db.SeedAdmins(a.cfg.Admins)
	for _, name := range unclaimed {
		log.Printf("NOTEHOP_ADMINS: no account was named %q when it was first listed, so it grants nothing; create the account first, then list a name nobody has listed before", name)
	}
	return err
}

func (a *App) Handler() http.Handler { return a.secure(a.recoverer(a.shareGate(a.mux))) }

// Janitor is the background worker: once a minute it deletes expired notes
// and sessions and runs the jobs of note features, until ctx ends.
func (a *App) Janitor(ctx context.Context) {
	go a.runWatch(ctx)
	// Reports stored before the scrub knew a spelling; a clean row is not written.
	if n, err := a.db.RewriteReportNotes(scrubKeyFragments); err != nil {
		log.Printf("janitor: %v", err)
	} else if n > 0 {
		log.Printf("janitor: removed note keys from %d report(s)", n)
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if n, err := a.db.Sweep(); err != nil {
			log.Printf("janitor: %v", err)
		} else if n > 0 {
			log.Printf("janitor: removed %d expired note(s)", n)
		}
		a.dropGoneRooms()
		a.limit.gc()
		a.runJobs(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// dropGoneRooms disconnects live peers whose note was deleted or has expired.
// Deletes inside this process call it right away; the janitor calls it every
// minute, which is also how expiry and a CLI takedown (another process) reach
// peers that are already connected.
func (a *App) dropGoneRooms() {
	a.live.dropGone(func(id int64) bool {
		n, err := a.db.NoteByID(id)
		if err != nil {
			return errors.Is(err, db.ErrNotFound)
		}
		return n.Expires > 0 && n.Expires <= time.Now().Unix()
	})
}

func (a *App) routes() {
	m := http.NewServeMux()
	static, _ := fs.Sub(web.Static, "static")
	files := http.FileServer(http.FS(static))
	m.Handle("GET /static/", http.StripPrefix("/static/", cacheForever(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// No list of the files in a folder.
		if info, err := fs.Stat(static, cmp.Or(strings.Trim(r.URL.Path, "/"), ".")); err == nil && info.IsDir() {
			w.Header().Del("Cache-Control")
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}))))
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	m.HandleFunc("GET /{$}", a.page("home", "home.title", "meta.desc_home"))
	m.HandleFunc("GET /new", a.page("new", "nav.new", "meta.desc_new"))
	m.HandleFunc("GET /secret", a.presetPage("secret"))   // the new-note form, set to read once and a short life
	m.HandleFunc("GET /embargo", a.presetPage("embargo")) // the new-note form, set to open at a date
	m.HandleFunc("GET /about", a.page("about", "title.about", "meta.desc_about"))
	m.HandleFunc("GET /login", a.page("login", "title.login", ""))
	m.HandleFunc("GET /register", a.page("register", "title.register", ""))
	m.HandleFunc("GET /diff", a.page("diff", "diffpage.title", "meta.desc_diff"))
	m.HandleFunc("GET /nearby", a.page("nearby", "nearby.title", "meta.desc_nearby"))
	m.HandleFunc("GET /faq", a.page("faq", "faq.title", "meta.desc_faq"))
	m.HandleFunc("GET /help", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/faq", http.StatusMovedPermanently) })
	m.HandleFunc("GET /contact", a.page("contact", "contact.title", "meta.desc_contact"))
	m.HandleFunc("GET /features", a.page("features", "features.title", "meta.desc_features"))
	m.HandleFunc("GET /status", a.statusPage)
	m.HandleFunc("GET /changelog", a.changelog)
	m.HandleFunc("GET /terms", a.page("terms", "terms.title", "meta.desc_terms"))
	m.HandleFunc("GET /privacy", a.page("privacy", "privacy.title", "meta.desc_privacy"))
	m.HandleFunc("GET /offline", a.page("offline", "offline.title", "offline.lead"))
	m.HandleFunc("GET /robots.txt", a.robots)
	m.HandleFunc("GET /sitemap.xml", a.sitemap)
	m.HandleFunc("GET /sw.js", a.serviceWorker)
	m.HandleFunc("GET /manifest.webmanifest", a.manifest)
	m.HandleFunc("GET /api/nearby", a.apiNearby)
	m.HandleFunc("GET /i18n/{lang}", a.catalogJS)
	m.HandleFunc("GET /render/mermaid", mermaidFrame)
	m.HandleFunc("GET /run", runFrame)
	m.HandleFunc("GET /api/repo", a.apiRepo)
	m.HandleFunc("GET /dashboard", a.dashboardPage)
	m.HandleFunc("GET /vault", a.vaultPage)
	m.HandleFunc("GET /security", a.securityPage)
	m.HandleFunc("GET /recover", a.recoverPage)
	m.HandleFunc("GET /auth/sso", a.ssoStart)
	m.HandleFunc("GET /auth/sso/callback", a.ssoCallback)
	m.HandleFunc("GET /auth/sso/logout", a.ssoLogout)
	m.HandleFunc("GET /n/{token}", a.oldNoteLink)
	m.HandleFunc("GET /raw/{token}", a.raw)
	m.HandleFunc("POST /gate/{token}", a.gateConfirm)
	m.HandleFunc("GET /mock/{token}", a.mock)
	m.HandleFunc("GET /mock/{token}/{path...}", a.mock)
	m.HandleFunc("OPTIONS /mock/{token}/{path...}", a.mock)
	m.HandleFunc("GET /{at}", a.profileOrNote) // /@name, or a note at /TOKEN

	m.HandleFunc("POST /api/notes", a.apiCreate)
	m.HandleFunc("GET /api/n/{token}", a.apiMeta)
	m.HandleFunc("POST /api/n/{token}/open", a.apiOpen)
	m.HandleFunc("PUT /api/n/{token}", a.apiSave)
	m.HandleFunc("DELETE /api/n/{token}", a.apiDelete)
	m.HandleFunc("POST /api/n/{token}/entries", a.apiAddEntry)
	m.HandleFunc("DELETE /api/n/{token}/entries/{id}", a.apiDeleteEntry)
	m.HandleFunc("POST /api/n/{token}/checks", a.apiCheck)
	m.HandleFunc("POST /api/n/{token}/freeze", a.apiFreeze)
	m.HandleFunc("POST /api/n/{token}/config", a.apiConfig)
	m.HandleFunc("GET /api/n/{token}/versions", a.apiVersions)
	m.HandleFunc("GET /api/n/{token}/versions/{v}", a.apiVersion)
	m.HandleFunc("POST /api/n/{token}/suggestions", a.apiSuggest)
	m.HandleFunc("GET /api/n/{token}/suggestions", a.apiSuggestions)
	m.HandleFunc("DELETE /api/n/{token}/suggestions/{id}", a.apiDeleteSuggestion)
	m.HandleFunc("POST /api/n/{token}/signatures", a.apiSign)
	m.HandleFunc("POST /api/n/{token}/votes", a.apiVote)
	m.HandleFunc("POST /api/n/{token}/claim", a.apiClaim)
	m.HandleFunc("PUT /api/n/{token}/decoy", a.apiSetDecoy)
	m.HandleFunc("DELETE /api/n/{token}/decoy", a.apiDeleteDecoy)
	m.HandleFunc("POST /api/n/{token}/burns", a.apiAddBurn)
	m.HandleFunc("POST /api/n/{token}/burns/{id}/reveal", a.apiRevealBurn)
	m.HandleFunc("GET /api/n/{token}/live", a.apiLive)
	m.HandleFunc("POST /api/n/{token}/inbox", a.apiInboxOn)
	m.HandleFunc("DELETE /api/n/{token}/inbox", a.apiInboxOff)
	m.HandleFunc("POST /api/n/{token}/inbox/keys", a.apiInboxKey)
	m.HandleFunc("POST /in/{inbox}", a.apiInbox)
	m.HandleFunc("POST /api/telegram/{secret}", a.apiTelegram)
	m.HandleFunc("POST /api/files", a.apiUpload)
	m.HandleFunc("POST /api/n/{token}/files", a.apiUpload)
	m.HandleFunc("GET /api/files/status", a.apiFileStatus)
	m.HandleFunc("GET /api/files/{id}", a.apiFile)
	m.HandleFunc("GET /api/margins/{ref}", a.apiMargin)
	m.HandleFunc("PUT /api/margins/{ref}", a.apiMargin)
	m.HandleFunc("POST /api/n/{token}/links", a.apiAddLink)
	m.HandleFunc("PUT /api/n/{token}/links/{link}", a.apiRenameLink)
	m.HandleFunc("DELETE /api/n/{token}/links/{link}", a.apiDeleteLink)
	m.HandleFunc("POST /api/n/{token}/convert", a.apiConvert)

	m.HandleFunc("POST /api/register", a.apiRegister)
	m.HandleFunc("POST /api/login", a.apiLogin)
	m.HandleFunc("POST /api/logout", a.apiLogout)
	m.HandleFunc("GET /api/me", a.apiMe)
	m.HandleFunc("GET /api/me/notes", a.apiMyNotes)
	m.HandleFunc("POST /api/me/reminders/dismiss", a.apiDismissReminder) // reminder cards (reminders.go)
	m.HandleFunc("GET /api/v1/me/notes", a.apiMyNotesForApp)             // signed, server to server (mynotes.go)
	m.HandleFunc("POST /api/vault", a.apiVault)
	m.HandleFunc("POST /api/me/recovery", a.apiSetRecovery)
	m.HandleFunc("POST /api/me/link-hopid", a.apiLinkHopID) // "Link my HOP ID" (linkhopid.go)
	m.HandleFunc("POST /api/me/link-hopid/cancel", a.apiLinkCancel)
	m.HandleFunc("POST /api/me/secret", a.apiChangeSecret)
	m.HandleFunc("GET /api/me/vault/reset", a.apiResetPreview) // reset vault (vaultreset.go)
	m.HandleFunc("POST /api/me/vault/reset", a.apiResetVault)
	m.HandleFunc("POST /api/me/notes/bulk", a.apiBulk)                 // folders, tags and bulk delete (labels.go)
	m.HandleFunc("POST /api/me/notes/{token}/takeover", a.apiTakeover) // new editing keys for a basic note (takeover.go)
	m.HandleFunc("POST /api/recover", a.apiRecover)
	m.HandleFunc("POST /api/recover/finish", a.apiRecoverFinish)
	m.HandleFunc("POST /api/n/{token}/report", a.apiReport)
	a.hopRoutes(m)

	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { a.notFound(w, r) })
	a.mux = m
}

// ---------- pages ----------

type pageData struct {
	RecoverSalts  string // /recover for a HOP ID account: what its codes may have been made with, as JSON
	RecoverLegacy bool   // a username is among them
	RecoverUnsure bool   // and it is not certain which
	Warning       string
	WarningReason string
	GatePassed    bool
	Encrypted     bool
	Site          string
	Feedback      string     // the Feedback link for this screen; empty without a hub address
	FeedbackHub   string     // the hub address behind it, for the Privacy sentence
	LinkOffer     bool       // security page: a password account that can link a HOP ID (linkhopid.go)
	LinkPending   *linkClaim // the HOP ID it brought back from the hub, waiting for the password
	HubHome       string     // the HOP ID hub's address (NOTEHOP_SSO_URL), for "Part of HEL.ink" and Announcements; empty without one
	Preset        string     // /secret or /embargo: the new-note form opens with this preset chosen
	Title         string
	Desc          string
	Path          string
	Asset         string
	User          *db.User
	Was           string // names the account had before: a browser may still keep the vault key under one of them
	Stale         bool   // a HOP ID session the account server has not vouched for lately: the page may re-check once
	Reg           bool
	NoIndex       bool
	Alternates    []langLink     // that page in each language (hreflang)
	Canonical     string         // an indexable page's own address (pages.go); empty on every other page
	WebApp        map[string]any // home page: structured data for search engines
	Token         string
	Mode          string
	SSO           bool // show "Continue with <SSOName>"
	SSOName       string
	Hub           string   // the account server, when SSO is on: the family sidebar opens other apps through its launcher
	SSOVia        []Link   // provider buttons, from NOTEHOP_SSO_PROVIDERS
	AI            string   // writing help mode (Config.AI), for the editor
	AICustom      bool     // operator allowed extra AI origins
	Repo          string   // source repository (Config.GitHub), empty when hidden
	TourGroups    []string // home page feature tour: groups, and the items in each
	TourItems     []int
	TourLinks     map[string]string // tour item text key (home.f_<group>_<n>) → the page it links to
	Links         []Link            // related sites, from NOTEHOP_LINKS
	Next          string            // where to go after signing in
	Msg           string            // error page text; empty means "note not found"
	Fault         bool              // the error page for a server fault (500)
	Origin        string            // scheme://host for absolute OpenGraph URLs
	Main          string            // main site, for admin links
	Share         string            // share domain, for links handed to readers (may be empty)
	LinkHost      string            // host of reader links, shown before a link name
	L             i18n.Locale
	Langs         []i18n.Lang
	Clipper       template.URL // bookmarklet for the about page
	Profile       []profileNote
	Contact       string       // operator contact for /contact
	ContactHref   string       // mailto: for an address, the URL otherwise
	HopFonts      *familyAsset // HOP family stylesheet on hel.ink, with its SRI hash
	HopUI         *hopUIAssets // shared dialogs and reminder cards on hel.ink (nil: native dialogs)
	HopFamily     []familyApp  // the other public HOP apps
	HopPublicApps []familyApp
	Back          bool            // inner page: show "Back to NoteHop"
	UI            string          // "clean" when the optional Clean style is on (cookie hop_ui), else empty
	Dash          bool            // the signed-in dashboard shell (sidebar, settings-type top bar)
	MiniFoot      bool            // a working page: one line of footer instead of the columns
	Reminders     map[string]bool // reminder cards due on the dashboard, by key (reminders.go)
	Announce      string          // the notice at the top of the dashboard home (hop.go), "" when there is none
	AnnounceID    string          // a short fingerprint of it: hiding one notice does not hide the next
	HubNews       *hubItem        // the family announcement under it (hubnews.go), nil when there is none
	DashView      string          // "vault" on the encrypted-notes view of the dashboard, "" (basic notes) otherwise
	Status        *liveStatus     // /status only
	Changelog     *changePage
}

func (a *App) loadTemplates() error {
	a.pages = map[string]*template.Template{}
	for _, name := range []string{"home", "new", "note", "about", "login", "register", "dashboard", "vault", "security", "recover", "diff", "nearby", "profile", "offline", "faq", "contact", "terms", "privacy", "error", "features", "status", "changelog"} {
		t, err := template.New(name).Funcs(template.FuncMap{"hubMark": hubMark, "hostOf": hostOf, "partOf": partOf}).ParseFS(web.Templates, "templates/base.html", "templates/icons.html", "templates/"+name+".html")
		if err != nil {
			return err
		}
		a.pages[name] = t
	}
	return nil
}

func (a *App) render(w http.ResponseWriter, r *http.Request, status int, name string, d pageData) {
	d.Site, d.Path, d.Asset, d.Reg = a.cfg.Site, r.URL.Path, a.asset, a.registration()
	d.L, d.Langs = a.locale(w, r), i18n.Langs
	d.SSO, d.SSOName, d.Links = a.cfg.SSOEnabled(), a.cfg.SSOName, a.cfg.Links
	d.AI, d.AICustom, d.Repo = a.cfg.aiMode(), len(a.cfg.AIOrigins) > 0, a.cfg.repo()
	if d.User == nil {
		u, fresh := a.sessionState(r)
		if fresh {
			d.User = u
		} else if u != nil && d.SSO {
			// sessionState already trusts a stale session while the account server is down or cooling
			d.Stale = true
		}
	}
	if d.User != nil && d.User.SSOID != "" {
		d.Was = strings.Join(a.db.OldNames(d.User.ID), " ")
	}
	// In the shell the sidebar is the way back, so those pages have no "Back to NoteHop" row.
	d.Dash = d.User != nil && dashPages[name]
	d.UI = uiStyle(r)
	d.Back = backPages[name] && !d.Dash
	d.MiniFoot = miniFootPages[name]
	if name == "home" || name == "features" {
		d.TourGroups, d.TourItems = []string{"share", "private", "together", "blocks", "dev", "web"}, []int{1, 2, 3, 4, 5, 6}
		d.TourLinks = tourLinks
	}
	if d.SSO {
		d.SSOVia = a.cfg.SSOProviders
		d.Hub = strings.TrimRight(a.cfg.SSOURL, "/")
	}
	d.FeedbackHub = a.cfg.SSOURL
	d.HubHome = strings.TrimRight(a.cfg.SSOURL, "/")
	d.Feedback = feedbackURL(a.cfg.SSOURL, name, a.cfg.Version)
	d.Origin = a.origin(r)
	// Only an indexable page that rendered as itself may be listed; anything else says so twice (header and tag).
	d.NoIndex = d.NoIndex || status != http.StatusOK || !indexablePage[r.URL.Path]
	if d.NoIndex {
		w.Header().Set("X-Robots-Tag", noIndex)
	} else {
		d.Canonical, d.Alternates = a.canonical(r)
		if name == "home" {
			d.WebApp = a.webApp(r, d.L)
		}
	}
	d.Main, d.Share = a.cfg.BaseURL, a.shareURL()
	d.LinkHost = strings.TrimPrefix(strings.TrimPrefix(cmp.Or(d.Share, d.Origin), "https://"), "http://")
	d.HopFonts, d.HopFamily = hopFonts(), hopFamily("notehop")
	d.HopUI = hopUI()
	d.HopPublicApps = hopFamily("")
	d.Contact = a.cfg.Contact
	if d.Contact != "" {
		d.ContactHref = d.Contact
		if !strings.HasPrefix(d.Contact, "http://") && !strings.HasPrefix(d.Contact, "https://") {
			d.ContactHref = "mailto:" + d.Contact
		}
	}
	d.Clipper = clipper(d.Origin)
	if d.Next == "" {
		d.Next = safeNext(r.URL.Query().Get("next"))
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// Render to memory first: a template error halfway must not leave the reader with half a page and a 200.
	var buf bytes.Buffer
	if err := a.pages[name].ExecuteTemplate(&buf, "base", d); err != nil {
		log.Printf("render %s: %v", name, err)
		w.Header().Del("Cache-Control")
		if name == "error" {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		a.serverError(w, r)
		return
	}
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// page serves a static page; title and desc are catalog keys.
func (a *App) page(name, title, desc string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := a.locale(w, r)
		d := pageData{}
		if title != "" {
			d.Title = l.T(title)
		}
		if desc != "" {
			d.Desc = l.T(desc)
		}
		a.render(w, r, http.StatusOK, name, d)
	}
}

// presetPage is the new-note form with one preset already chosen (/secret,
// /embargo). It is the same page as /new, only opened with settings the form
// already has, so there is no new note type: the preset name is only a hint
// to the page script, and the server stores nothing different.
// tourLinks are the home page tour items that open a ready-made page. The key is the
// item's own text key, so a link follows its text if the tour is reordered or renumbered.
var tourLinks = map[string]string{
	"home.f_private_1": "/secret",  // "Delete after reading"
	"home.f_private_2": "/embargo", // "Time capsule"
}

func (a *App) presetPage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := a.locale(w, r)
		a.render(w, r, http.StatusOK, "new", pageData{Title: l.T(name + ".title"), Desc: l.T(name + ".desc"), Preset: name})
	}
}

func (a *App) dashboardPage(w http.ResponseWriter, r *http.Request) {
	u := a.accountPage(w, r)
	if u == nil {
		return
	}
	due := map[string]bool{remindRecovery: a.reminderDue(u, remindRecovery, a.recoveryStatus(u).Left == 0, time.Now())}
	d := pageData{Title: a.locale(w, r).T("title.dashboard"), User: u, NoIndex: true, Reminders: due}
	d.Announce, d.AnnounceID = a.announcement(), a.announcementID()
	// The family announcement: a closed one stays away for seven days (the reminder mechanism, key ann-<id>); a
	// critical one cannot be closed and always shows.
	if it := a.hubAnnouncement(time.Now()); it != nil && (!it.Closable || a.reminderDue(u, reminderAnnPrefix+it.ID, true, time.Now())) {
		d.HubNews = it
	}
	if r.URL.Query().Get("view") == "vault" {
		d.DashView = "vault"
	}
	a.render(w, r, http.StatusOK, "dashboard", d)
}

// profileOrNote serves /@name as a profile and /TOKEN as a note page. Site
// pages (/new, /faq…) have their own routes, which win.
func (a *App) profileOrNote(w http.ResponseWriter, r *http.Request) {
	at := r.PathValue("at")
	if strings.HasPrefix(at, "@") || !shortName(at) {
		a.profile(w, r)
		return
	}
	a.notePage(w, r, at)
}

func (a *App) notePage(w http.ResponseWriter, r *http.Request, tok string) {
	n, l, err := a.noteByLink(tok)
	if err != nil {
		a.notFound(w, r)
		return
	}
	title, desc := previewText(n, a.locale(w, r))
	// Chat apps only want the preview card; they get it without the app.
	if isPreviewBot(r.UserAgent()) {
		a.preview(w, r, title, desc)
		return
	}
	// The page is only a shell: content is fetched (and, for burn notes,
	// counted) by script after the reader confirms, so link previews from
	// chat apps never use up a view.
	a.render(w, r, http.StatusOK, "note", pageData{Title: title, Desc: desc, Token: tok, Mode: l.Mode, NoIndex: true,
		Warning: n.ContentWarning, WarningReason: n.WarningReason, GatePassed: !n.HasWarning() || a.hasGatePassed(r, tok), Encrypted: n.Encrypted})
}

// origin is the public scheme://host, for absolute URLs in OpenGraph tags.
func (a *App) origin(r *http.Request) string {
	if a.cfg.BaseURL != "" {
		return a.cfg.BaseURL
	}
	scheme := "http"
	if r.TLS != nil || (a.cfg.TrustProxy && r.Header.Get("X-Forwarded-Proto") == "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		apiErr(w, http.StatusNotFound, "err.not_found")
		return
	}
	a.render(w, r, http.StatusNotFound, "error", pageData{Title: a.locale(w, r).T("title.not_found"), NoIndex: true})
}

func cacheForever(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=300")
		}
		h.ServeHTTP(w, r)
	})
}

// assetVersion fingerprints the embedded static files and catalogs for
// cache busting.
func assetVersion() string {
	h := sha256.New()
	for _, src := range []struct {
		fsys fs.FS
		dir  string
	}{{web.Static, "static"}, {web.I18n, "i18n"}} {
		_ = fs.WalkDir(src.fsys, src.dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := fs.ReadFile(src.fsys, p)
				h.Write([]byte(p))
				h.Write(b)
			}
			return nil
		})
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}

// ---------- language ----------

// langCookie is the family language cookie (shared on .hel.ink, plain text, read by scripts too);
// oldLangCookie is the one this app used before and is still read, once, to carry a choice over.
const langCookie = "hop_lang"
const oldLangCookie = "nh_lang"

// onFamilyHost says whether the request came in on hel.ink or a subdomain: only then do the family
// cookies carry Domain=.hel.ink. Self-hosted copies and localhost keep them host-only.
func onFamilyHost(r *http.Request) bool {
	h := r.Host
	if i := strings.LastIndexByte(h, ':'); i >= 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	h = strings.ToLower(h)
	return h == "hel.ink" || strings.HasSuffix(h, ".hel.ink")
}

// setLangCookie writes hop_lang once per response, however many times the page asks for its locale.
func (a *App) setLangCookie(w http.ResponseWriter, r *http.Request, code string) {
	for _, v := range w.Header().Values("Set-Cookie") {
		if strings.HasPrefix(v, langCookie+"=") {
			return
		}
	}
	c := &http.Cookie{Name: langCookie, Value: code, Path: "/", MaxAge: 365 * 24 * 3600, Secure: a.cfg.SecureCookies, SameSite: http.SameSiteLaxMode}
	if onFamilyHost(r) {
		c.Domain, c.Secure = ".hel.ink", true
	}
	http.SetCookie(w, c)
}

// locale is the reader's language. The order of precedence is:
//  1. explicit ?lang= query (remembered in a cookie),
//  2. the family cookie hop_lang from a previous choice,
//  3. the old nh_lang cookie (and hop_lang is written from it),
//  4. English (the anonymous default; Accept-Language is not used).
//
// Explicit choices must be a supported language code. Invalid values fall
// back to English, and they do not overwrite a previously valid cookie.
func (a *App) locale(w http.ResponseWriter, r *http.Request) i18n.Locale {
	if q, ok := i18n.Resolve(r.URL.Query().Get("lang")); ok {
		a.setLangCookie(w, r, q)
		return i18n.Locale{Lang: i18n.Get(q)}
	}
	code := i18n.Default
	found := false
	if c, err := r.Cookie(langCookie); err == nil {
		if resolved, ok := i18n.Resolve(c.Value); ok {
			code, found = resolved, true
		}
	}
	if !found {
		if c, err := r.Cookie(oldLangCookie); err == nil {
			if resolved, ok := i18n.Resolve(c.Value); ok {
				code = resolved
				if _, err := r.Cookie(langCookie); err != nil {
					a.setLangCookie(w, r, resolved)
				}
			}
		}
	}
	w.Header().Add("Vary", "Cookie")
	return i18n.Locale{Lang: i18n.Get(code)}
}

// catalogJS hands the browser scripts their text: GET /i18n/en.js sets
// window.NH_I18N. A script file (not inline) because of the CSP.
func (a *App) catalogJS(w http.ResponseWriter, r *http.Request) {
	code, ok := i18n.Resolve(strings.TrimSuffix(r.PathValue("lang"), ".js"))
	if !ok {
		a.notFound(w, r)
		return
	}
	b, _ := json.Marshal(i18n.Catalog(code))
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	if r.URL.RawQuery != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	fmt.Fprintf(w, "window.NH_I18N=%s;window.NH_LANG=%q;\n", b, code)
}

// clipper is the web clipper bookmarklet: it opens a new note with the page
// title, address and selected text in the #fragment, which browsers never
// send to the server.
func clipper(origin string) template.URL {
	js := `javascript:(function(){var d={t:document.title,u:location.href,s:String(getSelection())};` +
		`window.open(` + strconv.Quote(origin+"/new#clip=") + `+encodeURIComponent(JSON.stringify(d)))})()`
	return template.URL(js)
}

// mermaidFrame is the sandboxed page that draws diagrams. It gets its own
// CSP: Mermaid needs inline styles, which the note page forbids. It's framed
// with sandbox="allow-scripts" (an opaque origin), so it can't touch the note
// page, cookies or storage, and it has no network access beyond our scripts.
func mermaidFrame(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; img-src data:; font-src 'self'; frame-ancestors 'self'")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "public, max-age=3600")
	io.WriteString(w, `<!doctype html><meta charset="utf-8"><meta name="robots" content="noindex, nofollow"><title>Mermaid</title>`+
		`<script src="/static/vendor/mermaid.min.js"></script><script src="/static/js/mermaid-frame.js"></script>`)
}

// runCSP is the policy of the frame that runs a web note's code (web.js). The
// code may run its own inline scripts and styles, but it can't load anything
// from elsewhere, connect anywhere, submit forms or embed frames. The frame is
// sandboxed without allow-same-origin, so it can't reach the note page,
// cookies or storage either.
const runCSP = "default-src 'none'; script-src 'self' 'unsafe-inline' 'unsafe-eval'; style-src 'unsafe-inline'; img-src data: blob:; " +
	"font-src data:; media-src data: blob:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-src 'none'; worker-src 'none'; frame-ancestors 'self'"

// runFrame is that frame's empty page: run-frame.js receives the page to run
// from the note page and writes it in. Each run loads a fresh frame.
func runFrame(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", runCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	io.WriteString(w, `<!doctype html><meta charset="utf-8"><meta name="robots" content="noindex, nofollow"><title>Run</title><script src="/static/js/run-frame.js"></script>`)
}

// serviceWorker serves the worker from the site root (so it may control every
// page) with this build's asset version, which renames its cache.
func (a *App) serviceWorker(w http.ResponseWriter, r *http.Request) {
	b, err := fs.ReadFile(web.Static, "static/js/sw.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Write(bytes.ReplaceAll(b, []byte("__VERSION__"), []byte(a.asset)))
}

func (a *App) manifest(w http.ResponseWriter, r *http.Request) {
	b, err := fs.ReadFile(web.Static, "static/manifest.webmanifest")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(b)
}

// uiStyle reads the family cookie hop_ui (written by the hub's settings, shared on .hel.ink): "clean" turns the
// optional Clean style on, anything else keeps the original HOP look.
func uiStyle(r *http.Request) string {
	if c, err := r.Cookie("hop_ui"); err == nil && c.Value == "clean" {
		return "clean"
	}
	return ""
}
