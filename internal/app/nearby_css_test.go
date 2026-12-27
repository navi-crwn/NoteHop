package app

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/navi-crwn/NoteHop/web"
)

// A device name can be 40 characters without a space; on a phone it has to wrap
// instead of pushing the Nearby devices page wider than the screen.
func TestNearbyLongDeviceNamesWrap(t *testing.T) {
	b, err := fs.ReadFile(web.Static, "static/css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, want := range []string{
		".nearby-who b { overflow-wrap: anywhere; }",
		"#nb-name { overflow-wrap: anywhere;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css: missing %q", want)
		}
	}
}

// The folder and tag dialog: the Tags view hides the folder field (a .field is display: grid, which beats the
// hidden attribute on its own), and long folder or tag names stay inside a phone screen.
func TestLabelDialogAndLongLabels(t *testing.T) {
	b, err := fs.ReadFile(web.Static, "static/css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(b)
	for _, want := range []string{
		"#label-dlg [hidden] { display: none; }",
		"#label-have-list .check-row { min-width: 0; overflow-wrap: anywhere; }",
		".dash-tools .sort select { max-width: 100%;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css: missing %q", want)
		}
	}
}
