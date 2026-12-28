// Command notehop runs the NoteHop server: one binary, one SQLite file.
package main

import (
	"compress/gzip"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/navi-crwn/NoteHop/internal/app"
	"github.com/navi-crwn/NoteHop/internal/client"
	"github.com/navi-crwn/NoteHop/internal/db"
)

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return v
	}
	return def
}

// envList reads "a, b,c" as lowercase names.
// envListOr is envList with a default for an unset variable; set it empty
// ("NOTEHOP_NOTES_CLIENTS=") to turn the list off.
func envListOr(key, def string) []string {
	if _, set := os.LookupEnv(key); !set {
		os.Setenv(key, def)
		defer os.Unsetenv(key)
	}
	return envList(key)
}

// ownSecrets reads HOP_SSO_SECRET_<APP> for each app that has one (32+ chars).
func ownSecrets(apps []string) map[string]string {
	out := map[string]string{}
	for _, app := range apps {
		key := "HOP_SSO_SECRET_" + strings.ToUpper(strings.ReplaceAll(app, "-", "_"))
		if v := os.Getenv(key); len(v) >= 32 {
			out[app] = v
		}
	}
	return out
}

func envList(key string) []string {
	var out []string
	for _, v := range strings.Split(os.Getenv(key), ",") {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// envLinks reads "Name=https://…" pairs, comma separated, for the footer.
// Only http(s) addresses are kept.
func envLinks(key string) []app.Link {
	var out []app.Link
	for _, v := range strings.Split(os.Getenv(key), ",") {
		name, u, ok := strings.Cut(strings.TrimSpace(v), "=")
		name, u = strings.TrimSpace(name), strings.TrimSpace(u)
		if ok && name != "" && (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")) {
			out = append(out, app.Link{Name: name, URL: u})
		}
	}
	return out
}

// envOrigins reads "https://ai.example.com,https://proxy.example.org": bare
// origins only (scheme://host[:port]), so they are safe inside a CSP.
func envOrigins(key string) []string {
	var out []string
	for _, v := range strings.Split(os.Getenv(key), ",") {
		u, err := url.Parse(strings.TrimSpace(v))
		if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.Path == "" && u.RawQuery == "" && u.User == nil &&
			!strings.ContainsAny(u.Host, " ;,'*") {
			out = append(out, u.Scheme+"://"+u.Host)
		}
	}
	return out
}

var providerID = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// envProviders reads "google=Google,github=GitHub": the id the account server
// knows and the name on the button.
func envProviders(key string) []app.Link {
	var out []app.Link
	for _, v := range strings.Split(os.Getenv(key), ",") {
		id, name, ok := strings.Cut(strings.TrimSpace(v), "=")
		id, name = strings.TrimSpace(id), strings.TrimSpace(name)
		if ok && name != "" && providerID.MatchString(id) {
			out = append(out, app.Link{Name: name, URL: id})
		}
	}
	return out
}

func envBool(key string, def bool) bool {
	switch strings.ToLower(os.Getenv(key)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	return def
}

// parseFileTTL reads NOTEHOP_FILE_TTL_HOURS: whole hours, from 1 to 720 (30
// days). Empty means the default (24).
func parseFileTTL(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return app.DefaultFileTTL, nil
	}
	h, err := strconv.Atoi(raw)
	if err != nil || h < int(app.MinFileTTL.Hours()) || h > int(app.MaxFileTTL.Hours()) {
		return app.DefaultFileTTL, fmt.Errorf("NOTEHOP_FILE_TTL_HOURS=%q is not a whole number of hours from 1 to 720; using %d", raw, int(app.DefaultFileTTL.Hours()))
	}
	return time.Duration(h) * time.Hour, nil
}

// parseAccountMB reads NOTEHOP_FILES_ACCOUNT_MB: whole megabytes, 0 = no limit.
// Empty means the default; a negative or non-numeric value is refused (and the
// default used), never read as "no limit".
func parseAccountMB(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return app.DefaultFilesAccountMB, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return app.DefaultFilesAccountMB, fmt.Errorf("NOTEHOP_FILES_ACCOUNT_MB=%q is not a whole number of megabytes (0 = no limit); using %d", raw, app.DefaultFilesAccountMB)
	}
	return n, nil
}

func filesAccountMB() int {
	n, err := parseAccountMB(os.Getenv("NOTEHOP_FILES_ACCOUNT_MB"))
	if err != nil {
		log.Print(err)
	}
	return n
}

func fileTTL() time.Duration {
	d, err := parseFileTTL(os.Getenv("NOTEHOP_FILE_TTL_HOURS"))
	if err != nil {
		log.Print(err)
	}
	return d
}

// version is set at build time: -ldflags "-X main.version=v1.2.3".
var version = "dev"

const usage = `usage: notehop [-addr :8080] [-db notehop.db]   run the server
       notehop COMMAND [options]               each command has -h

Notes, on your own machine:
  new           encrypt a file or stdin and print the link of the new note
  get           download a note and decrypt it here
  decrypt       decrypt a stored note without a connection

On the server:
  backup        copy the database while the server runs
  reports       list what readers reported
  takedown      delete a note with its fixed copies, or one attachment
  rescue-inbox  bring back lost inbox keys from backups

  help          show this text
  -version      print the version
`

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "backup":
			backup(os.Args[2:])
			return
		case "new":
			cliNew(os.Args[2:])
			return
		case "get":
			cliGet(os.Args[2:])
			return
		case "decrypt":
			cliDecrypt(os.Args[2:])
			return
		case "takedown":
			takedown(os.Args[2:])
			return
		case "rescue-inbox":
			rescueInbox(os.Args[2:])
			return
		case "reports":
			reports(os.Args[2:])
			return
		case "help":
			fmt.Print(usage)
			return
		}
	}
	showVersion := flag.Bool("version", false, "print version and exit")
	addr := flag.String("addr", env("NOTEHOP_ADDR", ":8080"), "listen address")
	dbPath := flag.String("db", env("NOTEHOP_DB", "notehop.db"), "SQLite database file")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	if flag.NArg() > 0 { // a mistyped subcommand must not start the server
		fmt.Fprintf(os.Stderr, "notehop: unknown command %q\n\n%s", flag.Arg(0), usage)
		os.Exit(2)
	}
	if *showVersion {
		fmt.Println("notehop", version)
		return
	}

	base := strings.TrimRight(env("NOTEHOP_BASE_URL", ""), "/")
	cfg := app.Config{
		Site:            env("NOTEHOP_SITE", "NoteHop"),
		BaseURL:         base,
		SecureCookies:   envBool("NOTEHOP_SECURE_COOKIES", strings.HasPrefix(base, "https://")),
		TrustProxy:      envBool("NOTEHOP_TRUST_PROXY", false),
		Registration:    envBool("NOTEHOP_REGISTRATION", true),
		SSOURL:          strings.TrimRight(env("NOTEHOP_SSO_URL", ""), "/"),
		SSOSecret:       env("NOTEHOP_SSO_SECRET", ""),
		SSOName:         env("NOTEHOP_SSO_NAME", ""), // empty: app.DefaultSSOName
		SSOClient:       env("NOTEHOP_SSO_CLIENT", "notehop"),
		SSOProviders:    envProviders("NOTEHOP_SSO_PROVIDERS"),
		Links:           envLinks("NOTEHOP_LINKS"),
		ShareURL:        strings.TrimRight(env("NOTEHOP_SHARE_URL", ""), "/"),
		FileMB:          envInt("NOTEHOP_FILE_MB", 20),
		FileTTL:         fileTTL(),
		FilesAccountMB:  filesAccountMB(),
		FilesTotalMB:    envInt("NOTEHOP_FILES_TOTAL_MB", 10240),
		StoragePath:     filepath.Dir(*dbPath),
		MinFreeMB:       envInt("NOTEHOP_MIN_FREE_MB", 1024),
		MinFreePercent:  envInt("NOTEHOP_MIN_FREE_PERCENT", 5),
		FilesPerIPMB:    envInt("NOTEHOP_FILES_IP_MB", 100),
		GuestNotesPerIP: envInt("NOTEHOP_GUEST_NOTES_IP", 200),
		AI:              strings.ToLower(env("NOTEHOP_AI", "on")),
		GitHub:          env("NOTEHOP_GITHUB", "navi-crwn/NoteHop"),
		AIOrigins:       envOrigins("NOTEHOP_AI_ORIGINS"),
		PrivateHooks:    envBool("NOTEHOP_PRIVATE_HOOKS", false),
		TelegramToken:   env("TELEGRAM_BOT_TOKEN", ""),
		Admins:          envList("NOTEHOP_ADMINS"),
		Reserved:        envList("NOTEHOP_RESERVED"),
		Contact:         env("NOTEHOP_CONTACT", ""),
		HopClients:      envList("NOTEHOP_HOP_CLIENTS"),
		NotesClients:    envListOr("NOTEHOP_NOTES_CLIENTS", "biohop"),
		NotesSecrets:    ownSecrets(envListOr("NOTEHOP_NOTES_CLIENTS", "biohop")),
		PickerSecret:    env("HOP_PICKER_SECRET", ""),
		SSHAddr:         env("NOTEHOP_SSH_ADDR", ""),
		Version:         version,
	}
	if cfg.ShareURL != "" && base == "" {
		log.Printf("NOTEHOP_SHARE_URL is ignored: it needs NOTEHOP_BASE_URL for the main site")
	}
	if cfg.SSOURL != "" && !cfg.SSOEnabled() {
		log.Printf("single sign-on is off: it needs NOTEHOP_SSO_SECRET (32+ chars) and NOTEHOP_BASE_URL")
	}

	d, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer d.Close()
	a, err := app.New(cfg, d)
	if err != nil {
		log.Fatalf("app: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go a.Janitor(ctx)
	if err := a.SetupTelegram(ctx); err != nil {
		log.Printf("telegram bot is off: %v", err)
	}
	if sshAddr := cfg.SSHAddr; sshAddr != "" {
		key := env("NOTEHOP_SSH_KEY", filepath.Join(filepath.Dir(*dbPath), "ssh_host_ed25519_key"))
		go func() {
			if err := a.ServeSSH(ctx, sshAddr, key); err != nil {
				log.Printf("ssh: %v", err)
			}
		}()
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		log.Printf("NoteHop %s listening on %s (db %s)", version, *addr, *dbPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	<-ctx.Done()
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
}

// backup copies the live database: notehop backup [-db file] out.db
// Safe while the server runs, so it needs no sqlite3 tool on the server.
func backup(args []string) {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	dbPath := fs.String("db", env("NOTEHOP_DB", "notehop.db"), "SQLite database file")
	fs.Parse(args)
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: notehop backup [-db notehop.db] out.db")
		os.Exit(2)
	}
	if _, err := os.Stat(*dbPath); err != nil {
		log.Fatalf("backup: %v", err)
	}
	d, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer d.Close()
	if err := d.Backup(fs.Arg(0)); err != nil {
		log.Fatalf("backup: %v", err)
	}
}

// cliNew: notehop new [flags] [file] — encrypts here, then uploads.
func cliNew(args []string) {
	fs := flag.NewFlagSet("new", flag.ExitOnError)
	server := fs.String("server", env("NOTEHOP_SERVER", "http://127.0.0.1:8080"), "NoteHop address (or NOTEHOP_SERVER)")
	title := fs.String("title", "", "title (default: a leading \"# \" line)")
	mode := fs.String("mode", "read", "link for others: read, edit, append or check")
	password := fs.String("password", "", "extra password (or NOTEHOP_PASSWORD)")
	expires := fs.Duration("expires", 0, "delete after, e.g. 1h or 168h")
	burn := fs.Int("burn", 0, "self-destruct after this many views")
	public := fs.Bool("public", false, "make a basic note: not encrypted, readable by the server and /raw")
	slug := fs.String("slug", "", "link name for a basic note, e.g. monday-meeting (needs -public)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: notehop new [flags] [file]   (text from stdin without a file)")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	var in io.Reader = os.Stdin
	if fs.NArg() > 0 {
		f, err := os.Open(fs.Arg(0))
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil {
		log.Fatal(err)
	}
	body := strings.TrimRight(string(raw), "\n") + "\n"
	t := *title
	if t == "" && strings.HasPrefix(body, "# ") {
		first, rest, _ := strings.Cut(body, "\n")
		t, body = strings.TrimSpace(first[2:]), strings.TrimLeft(rest, "\n")
	}
	pw := *password
	if pw == "" {
		pw = os.Getenv("NOTEHOP_PASSWORD")
	}
	if *slug != "" && !*public {
		log.Fatal("new: a link name is only for a basic note; add -public (an encrypted note keeps the long link)")
	}
	c, err := client.Create(*server, client.Note{Title: t, Body: body}, client.Options{
		Mode: *mode, Password: pw, Public: *public, ExpiresIn: int(expires.Seconds()), MaxViews: *burn, Slug: *slug,
	})
	if err != nil {
		log.Fatalf("new: %v", err)
	}
	fmt.Println(c.Share)
	fmt.Fprintln(os.Stderr, "admin (keep private):", c.Admin)
}

// takedown removes a reported note (by its link, with or without the #key)
// or an attachment, straight from the database, for the site operator.
func takedown(args []string) {
	fs := flag.NewFlagSet("takedown", flag.ExitOnError)
	dbPath := fs.String("db", env("NOTEHOP_DB", "notehop.db"), "SQLite database file")
	file := fs.Bool("file", false, "the argument is an attachment id (nh-file:ID) instead of a note link")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: notehop takedown [-db notehop.db] https://…/n/TOKEN   (or a bare TOKEN)")
		fmt.Fprintln(os.Stderr, "       notehop takedown [-db notehop.db] -file FILE_ID")
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	d, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer d.Close()
	ref := fs.Arg(0)
	if *file {
		id := strings.TrimPrefix(strings.SplitN(ref, "#", 2)[0], "nh-file:")
		if ok, err := d.DeleteFile(id); err != nil || !ok {
			log.Fatalf("takedown: attachment %q not found (%v)", id, err)
		}
		fmt.Println("attachment deleted:", id)
		return
	}
	token := client.Token(ref)
	n, _, err := d.NoteByLink(token)
	if err != nil {
		log.Fatalf("takedown: no note for %q", token)
	}
	gone, original, err := d.Takedown(n.ID)
	if err != nil {
		log.Fatalf("takedown: %v", err)
	}
	fmt.Printf("note deleted (all its links); its link names are held for a year\n")
	if gone > 1 {
		fmt.Printf("fixed copies deleted with it: %d\n", gone-1)
	}
	if original != "" {
		fmt.Printf("this was a fixed copy; the note it was made from has another text now and is still online: %s\n", original)
	}
}

// reports is for a server without a control center: it lists what readers sent with "Report this note" and marks a report as
// handled. Taking the note down is takedown's work.
func reports(args []string) {
	fs := flag.NewFlagSet("reports", flag.ExitOnError)
	dbPath := fs.String("db", env("NOTEHOP_DB", "notehop.db"), "SQLite database file")
	all := fs.Bool("all", false, "also list the reports that were handled")
	done := fs.Int64("done", 0, "mark the report with this `number` as handled")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: notehop reports [-db notehop.db] [-all]")
		fmt.Fprintln(os.Stderr, "       notehop reports [-db notehop.db] -done NUMBER")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 0 {
		fs.Usage()
		os.Exit(2)
	}
	if _, err := os.Stat(*dbPath); err != nil { // Open would make an empty database here
		log.Fatalf("reports: %v", err)
	}
	d, err := db.Open(*dbPath)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer d.Close()
	if *done != 0 {
		if err := d.SetReportStatus(*done, "resolved"); err != nil {
			log.Fatalf("reports: %d: %v", *done, err)
		}
		fmt.Printf("report %d marked as handled\n", *done)
		return
	}
	if err := listReports(os.Stdout, d, *all); err != nil {
		log.Fatalf("reports: %v", err)
	}
}

// listReports prints the open reports, or all of them, newest first. What the reader wrote is quoted, so it cannot send
// control characters to the terminal.
func listReports(w io.Writer, d *db.DB, all bool) error {
	status, n := "open", 0
	if all {
		status = ""
	}
	for cursor := int64(0); ; {
		page, err := d.Reports(status, cursor, 200)
		if err != nil {
			return err
		}
		for _, r := range page {
			fmt.Fprintf(w, "%d  %s  %s  %s  note %s\n", r.ID, time.Unix(r.Created, 0).UTC().Format("2006-01-02 15:04 UTC"), r.Status, r.Reason, r.Token)
			if r.Note != "" {
				fmt.Fprintf(w, "    %q\n", r.Note)
			}
			cursor = r.ID
		}
		n += len(page)
		if len(page) < 200 {
			break
		}
	}
	if n == 0 {
		fmt.Fprintln(w, "no reports")
		return nil
	}
	fmt.Fprintln(w, "\nDelete a note with: notehop takedown TOKEN. Mark a report as handled with: notehop reports -done NUMBER.")
	return nil
}

// rescueInbox brings back inbox keys from backups (internal/db/rescue.go). The service may keep running.
func rescueInbox(args []string) {
	fs := flag.NewFlagSet("rescue-inbox", flag.ExitOnError)
	dbPath := fs.String("db", env("NOTEHOP_DB", "notehop.db"), "SQLite database file")
	dry := fs.Bool("dry-run", false, "only say what would be brought back; change nothing")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: notehop rescue-inbox [-db notehop.db] [-dry-run] BACKUP.db[.gz] …")
		fmt.Fprintln(os.Stderr, "Up to version 1.7.0, switching a note's inbox off or on again deleted the key to the messages it had.")
		fmt.Fprintln(os.Stderr, "This copies the missing keys from backups made before that. They are locked with the key in each note's")
		fmt.Fprintln(os.Stderr, "link, so no message is read here. Nothing else changes, and a second run finds nothing more to do.")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() == 0 {
		fs.Usage()
		os.Exit(2)
	}
	d, err := db.OpenForRescue(*dbPath, !*dry)
	if err != nil {
		log.Fatalf("rescue-inbox: %s: %v", *dbPath, err)
	}
	ok := rescueAll(os.Stdout, d, fs.Args(), *dry)
	d.Close()
	if !ok {
		os.Exit(1)
	}
}

// rescueAll goes through the backups. One that cannot be read is named and skipped, and the result is false.
func rescueAll(w io.Writer, d *db.DB, paths []string, dry bool) bool {
	ok, what := true, "keys brought back"
	if dry {
		what = "keys that can be brought back"
	}
	for _, path := range paths {
		n, err := rescueFrom(d, path, dry)
		if err != nil {
			fmt.Fprintf(w, "%s: skipped, cannot be read: %v\n", path, err)
			ok = false
			continue
		}
		fmt.Fprintf(w, "%s: %s: %d\n", path, what, n)
	}
	if dry {
		fmt.Fprintln(w, "Dry run: nothing was changed. A key that is in several backups is counted for each of them.")
	}
	notes, messages, err := d.InboxMessagesWithoutKey()
	switch {
	case err != nil:
		fmt.Fprintf(w, "counting what is left: %v\n", err)
		return false
	case messages == 0:
		fmt.Fprintln(w, "No message is known to be without its key.")
	default:
		now := "still"
		if dry {
			now = "now"
		}
		fmt.Fprintf(w, "Messages %s without a key: at least %d (in how many notes: %d). An older backup may have the key. Without one they stay unreadable: the note says so in their place, and its owner can delete them there.\n", now, messages, notes)
	}
	return ok
}

func rescueFrom(d *db.DB, path string, dry bool) (int, error) {
	if !strings.HasSuffix(path, ".gz") {
		return d.RescueInboxKeys(path, dry)
	}
	in, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	z, err := gzip.NewReader(in)
	if err != nil {
		return 0, err
	}
	dir, err := os.MkdirTemp("", "notehop-rescue") // readable by this user only
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	out, err := os.Create(filepath.Join(dir, "backup.db"))
	if err != nil {
		return 0, err
	}
	defer out.Close()
	if _, err := io.Copy(out, z); err != nil {
		return 0, err
	}
	return d.RescueInboxKeys(out.Name(), dry)
}
