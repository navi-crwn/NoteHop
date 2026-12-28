package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/navi-crwn/NoteHop/internal/client"
)

// The command line on somebody's own machine: "new", "get" (online) and "decrypt" (offline).
// The last two take their input from a file or a pipe as well as from arguments, so
// they chain with "notehop new": notehop new note.md | notehop get

// stdinIsTerminal is true when nothing is piped in; the commands then print
// their usage instead of waiting for typing nobody expects to do.
func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	return err != nil || fi.Mode()&os.ModeCharDevice != 0
}

func cliNew(args []string) {
	os.Exit(runNew(args, os.Stdin, os.Stdout, os.Stderr))
}

func cliGet(args []string) {
	os.Exit(runGet(args, os.Stdin, os.Stdout, os.Stderr, stdinIsTerminal()))
}

func cliDecrypt(args []string) {
	os.Exit(runDecrypt(args, os.Stdin, os.Stdout, os.Stderr, stdinIsTerminal()))
}

// keyArg is the note key from where the caller put it: -key-file, then -key (which shows
// in the process list and in shell history), then the NOTEHOP_KEY environment variable. Empty when none is given. Each may be a bare key or a whole link.
func keyArg(flagKey, keyFile string) (string, error) {
	if keyFile != "" {
		b, err := os.ReadFile(keyFile)
		if err != nil {
			return "", err
		}
		if k := strings.TrimSpace(string(b)); k != "" {
			return k, nil
		}
		return "", fmt.Errorf("%s is empty", keyFile)
	}
	if flagKey != "" {
		return flagKey, nil
	}
	return strings.TrimSpace(os.Getenv("NOTEHOP_KEY")), nil
}

const keyWarning = "the note key: a bare key or the whole link. Visible in the process list and shell history: prefer -key-file or NOTEHOP_KEY"

func printNote(w io.Writer, n client.Note) {
	if n.Title != "" {
		fmt.Fprintf(w, "# %s\n\n", n.Title)
	}
	fmt.Fprint(w, n.Body)
	if !strings.HasSuffix(n.Body, "\n") {
		fmt.Fprintln(w)
	}
}

const maxText = 1 << 20 // what a note can hold on the server, after encryption

// runNew: notehop new [flags] [file]. Encrypts here, then uploads. Returns the exit code.
func runNew(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(stderr)
	server := fs.String("server", env("NOTEHOP_SERVER", "http://127.0.0.1:8080"), "NoteHop address (or NOTEHOP_SERVER)")
	title := fs.String("title", "", "title (default: a leading \"# \" line)")
	mode := fs.String("mode", "read", "link for others: read, edit, append, check or suggest")
	password := fs.String("password", "", "extra password (or NOTEHOP_PASSWORD)")
	expires := fs.Duration("expires", 0, "delete after, e.g. 1h or 168h")
	burn := fs.Int("burn", 0, "self-destruct after this many views")
	public := fs.Bool("public", false, "make a basic note: not encrypted, readable by the server and /raw")
	slug := fs.String("slug", "", "link name for a basic note, e.g. monday-meeting (needs -public)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: notehop new [flags] [file]   (text from stdin without a file)")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	fail := func(v any) int { fmt.Fprintln(stderr, "new:", v); return 1 }
	if fs.NArg() > 1 { // flags after the file name are not read as flags
		return fail(fmt.Sprintf("one file at a time, and options go before it (%q is left over)", fs.Arg(1)))
	}
	in := stdin
	if fs.NArg() > 0 {
		f, err := os.Open(fs.Arg(0))
		if err != nil {
			return fail(err)
		}
		defer f.Close()
		in = f
	}
	raw, err := io.ReadAll(io.LimitReader(in, maxText+1))
	switch {
	case err != nil:
		return fail(err)
	case len(raw) > maxText:
		return fail("the text is too large; a note holds at most 1 MB")
	case !utf8.Valid(raw): // it would be saved with other characters in their place
		return fail("this is not UTF-8 text; convert it first, for example with iconv")
	case strings.TrimSpace(string(raw)) == "" && *title == "":
		return fail("nothing to save: the text is empty")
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
		return fail("a link name is only for a basic note; add -public (an encrypted note keeps the long link)")
	}
	c, err := client.Create(*server, client.Note{Title: t, Body: body}, client.Options{
		Mode: *mode, Password: pw, Public: *public, ExpiresIn: int(expires.Seconds()), MaxViews: *burn, Slug: *slug,
	})
	if err != nil {
		return fail(err)
	}
	fmt.Fprintln(stdout, c.Share)
	fmt.Fprintln(stderr, "admin (keep private):", c.Admin)
	return 0
}

// runGet: notehop get [flags] [link]. Without an argument the link (or "ID KEY")
// is the first line of standard input. Returns the exit code.
func runGet(args []string, stdin io.Reader, stdout, stderr io.Writer, terminal bool) int {
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	fs.SetOutput(stderr)
	password := fs.String("password", "", "the note's password (or NOTEHOP_PASSWORD)")
	server := fs.String("server", env("NOTEHOP_SERVER", "http://127.0.0.1:8080"), "NoteHop address for a bare note id (or NOTEHOP_SERVER)")
	key := fs.String("key", "", keyWarning+" (for an id without #k=…)")
	keyFile := fs.String("key-file", "", "read the note key (or whole link) from this file; NOTEHOP_KEY works too")
	accept := fs.Bool("accept-warning", false, "open a note with a content warning (18+ or sensitive)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: notehop get [flags] < link.txt          (link, or \"TOKEN KEY\", from stdin)")
		fmt.Fprintln(stderr, "       notehop get [flags] -key-file FILE TOKEN   (or NOTEHOP_KEY=… notehop get TOKEN)")
		fmt.Fprintln(stderr, "       notehop get [flags] 'https://…/TOKEN#k=…'  (the key is then on the command line)")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	k, err := keyArg(*key, *keyFile)
	if err != nil {
		fmt.Fprintln(stderr, "get:", err)
		return 1
	}
	var ref string
	switch fs.NArg() {
	case 0:
		if terminal {
			fs.Usage()
			return 2
		}
		raw, err := io.ReadAll(io.LimitReader(stdin, 8<<10))
		if err != nil {
			fmt.Fprintln(stderr, "get:", err)
			return 1
		}
		f := strings.Fields(string(raw))
		if len(f) == 0 {
			fmt.Fprintln(stderr, "get: nothing on stdin (expected a note link, or \"TOKEN KEY\")")
			return 2
		}
		ref = f[0]
		if len(f) > 1 && k == "" {
			k = f[1]
		}
	case 1:
		ref = fs.Arg(0)
	default:
		fs.Usage()
		return 2
	}
	link := ref
	if !strings.Contains(ref, "://") {
		if strings.Contains(ref, "/") { // note.example.com/TOKEN#k=…
			link = "https://" + ref
		} else { // a bare id: it lives on -server
			link = strings.TrimRight(*server, "/") + "/" + client.Token(ref) + fragmentOf(ref)
		}
	}
	// A key given by flag or file always wins; one from NOTEHOP_KEY only fills in a link that has none.
	if explicit := *key != "" || *keyFile != ""; k != "" && (explicit || !strings.Contains(link, "#k=")) {
		base, _, _ := strings.Cut(link, "#")
		link = base + "#k=" + client.KeyFrom(k)
	}
	pw := *password
	if pw == "" {
		pw = os.Getenv("NOTEHOP_PASSWORD")
	}
	n, err := client.Get(link, pw, *accept)
	if err != nil {
		fmt.Fprintln(stderr, "get:", err)
		return 1
	}
	printNote(stdout, n)
	return 0
}

func fragmentOf(ref string) string {
	if _, f, ok := strings.Cut(ref, "#"); ok {
		return "#" + f
	}
	return ""
}

// runDecrypt: notehop decrypt -key KEY [-password p -salt s] [file]. Reads the
// stored payload (the sealed text, or the JSON of an open request) from the
// file or standard input and prints the note. Offline: it never connects.
func runDecrypt(args []string, stdin io.Reader, stdout, stderr io.Writer, terminal bool) int {
	fs := flag.NewFlagSet("decrypt", flag.ContinueOnError)
	fs.SetOutput(stderr)
	key := fs.String("key", "", keyWarning)
	keyFile := fs.String("key-file", "", "read the note key (or whole link) from this file; NOTEHOP_KEY works too")
	password := fs.String("password", "", "the note's password, if it has one (or NOTEHOP_PASSWORD)")
	salt := fs.String("salt", "", "the note's salt, from its metadata; needed with a password")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: notehop decrypt -key-file key.txt [file]   (payload from stdin without a file)")
		fmt.Fprintln(stderr, "       NOTEHOP_KEY='https://…/TOKEN#k=…' notehop decrypt [file]")
		fmt.Fprintln(stderr, "Works offline, with the same format the web app writes.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	k, err := keyArg(*key, *keyFile)
	if err != nil {
		fmt.Fprintln(stderr, "decrypt:", err)
		return 1
	}
	if k == "" || fs.NArg() > 1 {
		fs.Usage()
		return 2
	}
	var in io.Reader = stdin
	if fs.NArg() == 1 && fs.Arg(0) != "-" {
		f, err := os.Open(fs.Arg(0))
		if err != nil {
			fmt.Fprintln(stderr, "decrypt:", err)
			return 1
		}
		defer f.Close()
		in = f
	} else if fs.NArg() == 0 && terminal {
		fs.Usage()
		return 2
	}
	raw, err := io.ReadAll(io.LimitReader(in, 16<<20))
	if err != nil {
		fmt.Fprintln(stderr, "decrypt:", err)
		return 1
	}
	pw := *password
	if pw == "" {
		pw = os.Getenv("NOTEHOP_PASSWORD")
	}
	n, err := client.Decrypt(string(raw), k, pw, *salt)
	if err != nil {
		fmt.Fprintln(stderr, "decrypt:", err)
		return 1
	}
	printNote(stdout, n)
	return 0
}
