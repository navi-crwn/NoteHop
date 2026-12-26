package app

import (
	"strings"
	"testing"
)

// Every page footer says the app belongs to HEL.ink, in the reader's language, and links to the hub this NoteHop
// is connected to. Without a hub the name is plain text, never a link to the public site.
func TestFooterPartOfFamily(t *testing.T) {
	e := newRecheckEnv(t) // connected to https://accounts.test
	for lang, want := range map[string]string{"en": "Part of <b>HEL.ink</b>", "de": "Teil von <b>HEL.ink</b>", "id": "Bagian dari <b>HEL.ink</b>"} {
		body, _ := fetch(t, e.srv, "/about?lang="+lang, "en-US,en;q=0.9")
		if !strings.Contains(body, `class="part-of" href="https://accounts.test"`) || !strings.Contains(body, want) {
			t.Fatalf("%s: footer row missing %q or the hub link", lang, want)
		}
		if strings.Contains(body, "Hop Easy Link") || strings.Contains(body, `class="part-of" href="https://hel.ink`) || strings.Contains(body, `href="https://hel.ink/announcements`) {
			t.Fatalf("%s: the old name or a link to the public site is left", lang)
		}
	}
	// the dashboard sidebar: the same row, and Announcements at the hub
	m := e.member("7201", 0)
	if _, _, side := m.c.do("GET", "/dashboard", nil, nil); !strings.Contains(side, `href="https://accounts.test/announcements"`) || !strings.Contains(side, `class="part-of" href="https://accounts.test"`) {
		t.Fatal("dashboard sidebar: Announcements or Part of does not go to the hub")
	}
	srv := newTestApp(t) // no hub
	body, _ := fetch(t, srv, "/about", "en-US,en;q=0.9")
	if !strings.Contains(body, `<span class="part-of">`) || !strings.Contains(body, "Part of <b>HEL.ink</b>") || strings.Contains(body, `class="part-of" href=`) {
		t.Fatal("without a hub: want the name as plain text")
	}
}
