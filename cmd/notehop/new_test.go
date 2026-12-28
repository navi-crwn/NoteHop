package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runNewWith(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := runNew(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestNewSaysWhatIsWrong(t *testing.T) {
	srv, d := testServer(t)
	for _, c := range []struct {
		name, text, want string
		args             []string
	}{
		{"empty text", "", "nothing to save", nil},
		{"only blank lines", " \n\n", "nothing to save", nil},
		{"another encoding", "caf\xe9\n", "not UTF-8", nil},
		{"larger than a note can be", strings.Repeat("a", 1<<20+1), "too large", nil},
		{"a basic note that is too large once it is packed", strings.Repeat("a", 1<<20), "too large", []string{"-public"}},
		{"an option after the file name", "", `"-title" is left over`, []string{"note.md", "-title", "x"}},
	} {
		code, out, e := runNewWith(t, c.text, append([]string{"-server", srv.URL}, c.args...)...)
		if code == 0 || out != "" || !strings.Contains(e, c.want) {
			t.Errorf("%s: %d %q %q", c.name, code, out, e)
		}
	}
	var n int
	if d.QueryRow(`SELECT COUNT(*) FROM notes`).Scan(&n); n != 0 {
		t.Errorf("%d notes were made", n)
	}
	if _, _, e := runNewWith(t, "", "-h"); !strings.Contains(e, "suggest") {
		t.Error("-h does not name the mode suggest")
	}
	for _, args := range [][]string{{"-mode", "suggest"}, {"-public"}, {"-title", "Only a title"}} {
		if code, out, e := runNewWith(t, "isi é 日本\n", append([]string{"-server", srv.URL}, args...)...); code != 0 || !strings.Contains(out, srv.URL) {
			t.Errorf("%v: %d %q %q", args, code, out, e)
		}
	}
	if code, _, e := runNewWith(t, "", "-server", srv.URL, "-title", "Only a title"); code != 0 {
		t.Errorf("a title and no text: %q", e)
	}
}

// A command that works on the server's database must not make one in the folder it happens to run in.
func TestNoDatabaseHere(t *testing.T) {
	if os.Getenv("NOTEHOP_TEST_MAIN") != "" {
		os.Args = append([]string{"notehop"}, strings.Fields(os.Getenv("NOTEHOP_TEST_MAIN"))...)
		main()
		return
	}
	for _, cmd := range []string{"takedown abcdefghjk", "takedown -file abc", "reports", "backup out.db", "rescue-inbox old.db"} {
		dir := t.TempDir()
		c := exec.Command(os.Args[0], "-test.run=TestNoDatabaseHere")
		c.Dir, c.Env = dir, append(os.Environ(), "NOTEHOP_TEST_MAIN="+cmd, "NOTEHOP_DB=")
		out, err := c.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "notehop.db") || strings.Contains(string(out), "no note for") {
			t.Errorf("%s: %v %s", cmd, err, out)
		}
		if left, _ := filepath.Glob(dir + "/*"); len(left) != 0 {
			t.Errorf("%s left %v", cmd, left)
		}
	}
}
