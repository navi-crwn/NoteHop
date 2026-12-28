package client

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
)

// What an open request returns besides the text: ticks set through a checklist link and the lines added below the
// note. /raw, "ssh get", "notehop get" and "notehop decrypt" all print a note with both, as the page shows it.

var taskRe = regexp.MustCompile(`^(\s*(?:[-*+]|\d+[.)])\s+)\[([ xX])\]`)

// ApplyChecks writes checkbox overrides back into markdown. Tasks are counted
// in document order outside fenced code, the same way the browser numbers them.
func ApplyChecks(md string, checks map[string]bool) string {
	if len(checks) == 0 {
		return md
	}
	lines := strings.Split(md, "\n")
	fence, i := "", 0
	for k, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			if fence == "" {
				fence = t[:3]
			} else if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		if m := taskRe.FindStringSubmatchIndex(line); m != nil {
			if c, ok := checks[strconv.Itoa(i)]; ok {
				mark := " "
				if c {
					mark = "x"
				}
				lines[k] = line[:m[4]] + mark + line[m[5]:]
			}
			i++
		}
	}
	return strings.Join(lines, "\n")
}

// Opened is the answer of an open request, or the same parts read from the database.
type Opened struct {
	Content  string          `json:"content"`
	Checks   map[string]bool `json:"checks"`
	Entries  []Entry         `json:"entries"`
	InboxKey string          `json:"inbox_key"` // sealed private key of the inbox
	InboxOld []string        `json:"inbox_old"` // and of the pairs it had before
}

type Entry struct {
	Content string `json:"content"`
}

// Note puts the parts together. key is the note's AES key, nil for a basic note. A line that does not open is left out.
func (o Opened) Note(key []byte) (Note, error) {
	var n Note
	if err := o.decode(key, o.Content, &n); err != nil {
		return Note{}, err
	}
	n.Body = ApplyChecks(n.Body, o.Checks)
	var lines strings.Builder
	for _, e := range o.Entries {
		var en Note
		if strings.HasPrefix(e.Content, "x1.") {
			if !o.inbox(key, e.Content, &en) {
				continue
			}
		} else if o.decode(key, e.Content, &en) != nil {
			continue
		}
		lines.WriteString(strings.TrimRight(en.Body, "\n") + "\n")
	}
	if lines.Len() > 0 {
		if !strings.HasSuffix(n.Body, "\n") {
			n.Body += "\n"
		}
		n.Body += "\n" + lines.String()
	}
	return n, nil
}

func (o Opened) decode(key []byte, s string, v any) error {
	plain := []byte(s)
	if key != nil {
		var err error
		if plain, err = Open(key, s); err != nil {
			return err
		}
	}
	return json.Unmarshal(plain, v)
}

// inbox opens a message from the inbox with whichever of the note's inbox keys fits.
func (o Opened) inbox(key []byte, content string, v any) bool {
	for _, sealed := range append([]string{o.InboxKey}, o.InboxOld...) {
		var k struct {
			JWK struct{ D string } `json:"jwk"`
		}
		if sealed == "" || o.decode(key, sealed, &k) != nil {
			continue
		}
		if plain, err := OpenInbox(k.JWK.D, content); err == nil {
			return json.Unmarshal(plain, v) == nil
		}
	}
	return false
}

// OpenInbox mirrors NHC.inboxOpen: content is "x1.<ephemeral public key>.<iv ‖ ciphertext>", d the private scalar of
// the inbox's P-256 key (the "d" of its JWK).
func OpenInbox(d, content string) ([]byte, error) {
	p := strings.Split(content, ".")
	if len(p) != 3 {
		return nil, errors.New("not an inbox message")
	}
	raw, err := b64.DecodeString(d)
	if err != nil {
		return nil, err
	}
	priv, err := ecdh.P256().NewPrivateKey(raw)
	if err != nil {
		return nil, err
	}
	eph, err := b64.DecodeString(p[1])
	if err != nil {
		return nil, err
	}
	pub, err := ecdh.P256().NewPublicKey(eph)
	if err != nil {
		return nil, err
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, shared, nil, "notehop/inbox", 32)
	if err != nil {
		return nil, err
	}
	return Open(key, p[2])
}
