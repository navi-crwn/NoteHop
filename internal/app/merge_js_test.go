package app

import (
	"io/fs"
	"os/exec"
	"strings"
	"testing"

	"github.com/navi-crwn/NoteHop/web"
)

// Text written in a tab without a connection and what the others wrote meanwhile are put together; nothing is lost.
func TestMergeKeepsBothTexts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	if out, err := exec.Command(node, "../../scripts/check-merge.js").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// The live room uses it when a tab comes back, and for a version that was saved outside the room.
// The browser check is scripts/e2e-offline.js.
func TestLiveRoomMergesOnReturn(t *testing.T) {
	read := func(name string) string {
		b, err := fs.ReadFile(web.Static, "static/js/"+name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	live, note := read("live.js"), read("note.js")
	for what, ok := range map[string]bool{
		"live.js: a returning tab merges its text":                  strings.Contains(live, "if (state) N.joined(version, last.title, last.body);"),
		"live.js: text saved elsewhere is taken in by one tab only": strings.Contains(live, "if (leader() === me && N.editor() && o.behind > S.version) N.catchUp();"),
		"live.js: the shared text says which version it has":        strings.Contains(live, "v: S.version }, to);"),
		"live.js: unsaved text is not left to the clipboard":        !strings.Contains(live, "draft_copied"),
		"note.js: a version saved elsewhere is merged, not skipped": strings.Contains(note, "takeIn(data.version, d.note)") && strings.Contains(note, "takeIn(d.version, r.note)"),
	} {
		if !ok {
			t.Error(what)
		}
	}
}
