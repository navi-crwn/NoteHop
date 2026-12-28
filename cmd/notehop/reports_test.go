package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/navi-crwn/NoteHop/internal/db"
)

// A server without a control center reads its reports here.
func TestListReports(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "notehop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	list := func(all bool) string {
		t.Helper()
		var out bytes.Buffer
		if err := listReports(&out, d, all); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := list(false); got != "no reports\n" {
		t.Fatalf("empty: %q", got)
	}
	for i := 0; i < 201; i++ { // more than one page
		if err := d.AddReport(&db.Report{NoteID: 1, Token: "monday-meeting", Reason: "spam", Note: "look\x1b[2J", IPHash: "secret-hash"}); err != nil {
			t.Fatal(err)
		}
	}
	got := list(false)
	if n := strings.Count(got, "spam  note monday-meeting"); n != 201 {
		t.Fatalf("listed %d of 201", n)
	}
	if strings.Contains(got, "\x1b") || strings.Contains(got, "secret-hash") || !strings.Contains(got, `"look\x1b[2J"`) {
		t.Fatalf("control characters or the address hash in the list: %.300q", got)
	}
	if err := d.SetReportStatus(7, "resolved"); err != nil {
		t.Fatal(err)
	}
	if got := list(false); strings.Count(got, "\n7  ") != 0 {
		t.Fatal("a handled report is still in the list")
	}
	if got := list(true); !regexp.MustCompile(`(?m)^7  .*  resolved  `).MatchString(got) {
		t.Fatal("-all leaves out the handled report")
	}
}

// Every command main knows is in the text of "notehop help".
func TestUsageNamesEveryCommand(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)[strings.Index(string(src), "func main()"):]
	body = body[:strings.Index(body, "showVersion")]
	cases := regexp.MustCompile(`case "([a-z-]+)"`).FindAllStringSubmatch(body, -1)
	if len(cases) < 8 {
		t.Fatalf("found only %d commands in main", len(cases))
	}
	for _, m := range cases {
		if !strings.Contains(usage, "\n  "+m[1]+" ") {
			t.Errorf("%s is missing in the help", m[1])
		}
	}
}
