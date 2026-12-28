package app

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/navi-crwn/NoteHop/web"
)

// dashboard.js had one shape of bug in thirteen places: everything hung on the
// vault having opened the row (`r.k`), so a note without a readable owner blob
// had no name, no link, no export and a "Delete Untitled" dialog. These are the
// fallbacks that replaced it; the test keeps them from being "simplified" away.
func TestDashboardScriptKeepsItsFallbacks(t *testing.T) {
	b, err := fs.ReadFile(web.Static, "static/js/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for what, want := range map[string]string{
		"a row is named from the server when the vault can't":   "r.title || r.n.title",
		"a nameless basic note is shown by its address":         "if (!r.n.encrypted) return '/' + r.n.token;",
		"the three locked states are told apart":                "why: 'nokey'",
		"a closed vault is its own state":                       "why: 'closed'",
		"a vault that opens nothing is its own state":           "why: 'mismatch'",
		"a basic note links without a key":                      "r.n.encrypted ? null : NH.noteURL(r.n.token, {})",
		"the delete dialog never says Untitled for a named row": "title: name(r) || '/' + n.token",
		"search also matches the address":                       "r.n.token.toLowerCase().indexOf(q)",
		"an empty result says so":                               "dash.no_results",
		"export counts what it leaves out":                      "dash.export_skipped",
		"export explains a fully locked account":                "dash.export_locked",
		"a dead note leaves the claim offer":                    "x.status === 404",
		"keys of owned notes can be sealed later":               "dash.reseal",
		"the vault can be locked again without signing out":     "NH.store.del('nh_vault')",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("dashboard.js: %s (missing %q)", what, want)
		}
	}
	if strings.Contains(js, "r.title || NH.t('common.untitled') }))") {
		t.Error("dashboard.js: the delete dialog is back to the vault-only title")
	}
}

// My notes lists encrypted notes too, so an account whose notes are all encrypted is never told to
// "write the first one", and Export takes the encrypted notes the vault can open.
func TestDashboardIsOneList(t *testing.T) {
	b, err := fs.ReadFile(web.Static, "static/js/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for what, want := range map[string]string{
		"My notes keeps every row":                "rows = basicView ? r : enc;",
		"a locked vault is counted, not hidden":   "dash.locked_count",
		"encrypted rows carry a lock":             "NH.icon('lock', 'lock-ico')",
		"the list can be sorted":                  "nh_dash_sort",
		"export says how to include locked notes": "dash.export_skipped_locked",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("dashboard.js: %s (missing %q)", what, want)
		}
	}
	for _, gone := range []string{"!x.n.encrypted; }) : enc", "dash.basic_empty", "dash.basic_vault_hint"} {
		if strings.Contains(js, gone) {
			t.Errorf("dashboard.js still splits basic notes from encrypted ones (%q)", gone)
		}
	}
}

// Deleting a note from its page goes back to My notes (or the device list) with Undo, and the server delete
// waits for the Undo window but still goes out if the page is left.
func TestDeleteOffersUndo(t *testing.T) {
	read := func(name string) string {
		b, err := fs.ReadFile(web.Static, "static/js/"+name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	note, app, dash := read("note.js"), read("app.js"), read("dashboard.js")
	if strings.Contains(note, "NH.recent.remove(token);\n        location.href = '/';") {
		t.Error("note.js: deleting still lands on the home page")
	}
	if !strings.Contains(note, "NH.deleteLater({ token: token, headers: headers(), title: currentTitle() }, document.body.dataset.user ? '/dashboard' : '/new')") {
		t.Error("note.js: delete does not hand over to My notes with Undo")
	}
	for what, want := range map[string]string{
		"an Undo button":                           "NH.t('undo.btn')",
		"leaving the page still deletes":           "keepalive: true",
		"the note page's own leave is a hand-over": "!handingOff",
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js: %s (missing %q)", what, want)
		}
	}
	if !strings.Contains(dash, "waiting.indexOf(r.n.token) === -1") || !strings.Contains(dash, "NH.deleteLater(") {
		t.Error("dashboard.js: a deleted row is not hidden while Undo is offered")
	}
}

// Side by side is not offered below 900 px, so a window that becomes narrow after loading drops to Write.
func TestEditorLeavesSideBySideWhenNarrow(t *testing.T) {
	b, err := fs.ReadFile(web.Static, "static/js/editor.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	if !strings.Contains(js, "window.addEventListener('resize'") || !strings.Contains(js, "if (root.dataset.view !== 'split' || innerWidth >= 900) return;") {
		t.Error("editor.js: Side by side stays on after the window gets narrow")
	}
	css, err := fs.ReadFile(web.Static, "static/css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), "mask-image: linear-gradient(to right, #000 calc(100% - 36px), transparent)") {
		t.Error("app.css: the starters row on phones has no fade to show it scrolls")
	}
}

// The owner opens their own note the way readers see it, with an Edit button that reloads into the editor.
func TestOwnerReadsFirst(t *testing.T) {
	b, err := fs.ReadFile(web.Static, "static/js/note.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for what, want := range map[string]string{
		"the owner starts in the readers' mode": "S.mode = m.mode;\n      $('#act-edit').classList.remove('hide');",
		"a new note still opens in the editor":  "!isNew && !editNow",
		"Edit reloads into the editor":          "sessionStorage.setItem('nh_edit', token);",
		"Edit in My notes is the editor":        "var editNow = wantsEdit;",
		"the wish is not kept in the address":   "frag.delete('edit');",
		"a renamed note stays in the editor":    "edit: S.mode === 'edit' && A ? '1' : ''",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("note.js: %s (missing %q)", what, want)
		}
	}
	if b, err = fs.ReadFile(web.Static, "static/js/dashboard.js"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"{ k: r.k, a: r.a, edit: '1' }", "{ k: k, a: admin, edit: '1' }"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("dashboard.js: Edit opens the reading view (missing %q)", want)
		}
	}
	tpl, err := fs.ReadFile(web.Templates, "templates/note.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tpl), `id="act-edit"`) || !strings.Contains(string(tpl), `data-for="act-edit"`) {
		t.Error("note.html: no Edit button in the bar and the phone dock")
	}
}

// The note bar (and the phone dock) has a QR code button for the link the page was opened with. The code carries the
// note key when there is one, never the owner key, so scanning it gives what the link gives and nothing more.
func TestNoteBarHasQR(t *testing.T) {
	tpl, err := fs.ReadFile(web.Templates, "templates/note.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`id="act-qr"`, `data-for="act-qr"`, `aria-label="{{.L.T "note.qr"}}"`, `id="qr-dlg"`, `/static/vendor/qrcode.js`} {
		if !strings.Contains(string(tpl), want) {
			t.Errorf("note.html: missing %s", want)
		}
	}
	b, err := fs.ReadFile(web.Static, "static/js/note.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	if !strings.Contains(js, "$('#act-qr').addEventListener('click', function () { showQR(shareURL(token), NH.modeInfo[S.mode].label); });") {
		t.Error("note.js: the QR button does not show the page's own link")
	}
	if !strings.Contains(js, "function shareURL(t) { return NH.noteURL(t, { k: K }); }") {
		t.Error("note.js: shareURL must carry only the note key")
	}
}

// An export carries each note's folder and tags, so importing it puts them back; a file that is not JSON,
// or a row that is not an object, gets the plain "not a NoteHop export" answer instead of a parser message.
func TestDashboardImportKeepsLabels(t *testing.T) {
	b, err := fs.ReadFile(web.Static, "static/js/dashboard.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for what, want := range map[string]string{
		"imported notes get their folder and tags back": "{ action: 'label', tokens: [], folder: folder, add_tags: tags }).tokens.push(made.token)",
		"a file that is not JSON is a wrong file":       "try { data = JSON.parse(txt); } catch (e) { data = null; }",
		"rows that are not objects are skipped":         "if (!n || typeof n !== 'object') { failed++; return count; }",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("dashboard.js: %s (missing %q)", what, want)
		}
	}
}
