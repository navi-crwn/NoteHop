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
