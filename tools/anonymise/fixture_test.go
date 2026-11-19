package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/lexer"
)

// secrets holds values collected from a live file, by category. Values are
// lower case and unquoted. They are never printed.
type secrets struct {
	hosts, macs, ids, txts, keys, comments, domains map[string]bool
}

func lexFile(t *testing.T, path string) []lexer.Token {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	toks, err := lexer.Lex(string(b))
	if err != nil {
		t.Fatalf("%s: %v", filepath.Base(path), err)
	}
	return toks
}

func collect(t *testing.T, path string) secrets {
	s := secrets{map[string]bool{}, map[string]bool{}, map[string]bool{},
		map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}}
	add := func(m map[string]bool, v string) {
		if v = strings.ToLower(unquote(v)); v != "" {
			m[v] = true
		}
	}
	addHost := func(v string) {
		label, _, _ := strings.Cut(unquote(v), ".")
		add(s.hosts, label)
	}
	var secret strings.Builder
	walk(lexFile(t, path), func(_ int, tok lexer.Token, keyword, prev string) {
		if keyword == "secret" && prev != "" {
			// The whole secret: every non-trivia token up to the semicolon.
			switch {
			case tok.Kind == lexer.Semi || tok.Kind == lexer.LBrace || tok.Kind == lexer.RBrace:
				add(s.keys, secret.String())
				secret.Reset()
			case !tok.Kind.IsTrivia():
				secret.WriteString(tok.Text)
			}
			return
		}
		switch {
		case tok.Kind == lexer.Comment:
			if c := strings.Trim(tok.Text, "# \t"); c != "" {
				add(s.comments, c)
			}
		case !isValue(tok):
		case keyword == "host" && prev == "host",
			keyword == "option" && prev == "host-name",
			keyword == "ddns-hostname" && prev == "ddns-hostname":
			addHost(tok.Text)
		case keyword == "hardware" && prev == "ethernet":
			add(s.macs, tok.Text)
		case keyword == "option" && prev == "dhcp-client-identifier":
			add(s.ids, tok.Text)
		case keyword == "ddns-txt" && prev != "":
			add(s.txts, tok.Text)
		case keyword == "option" && prev == "domain-name":
			labels := strings.Split(strings.Trim(unquote(tok.Text), "."), ".")
			if len(labels) >= 2 {
				add(s.domains, strings.Join(labels[len(labels)-2:], "."))
			}
		}
	})
	return s
}

var atomSep = regexp.MustCompile(`[^A-Za-z0-9:-]+`)

// TestFixtureIsAnonymised checks that no host name, MAC, client ID,
// ddns-txt value, secret, comment text or site domain from a live file
// appears in ns10-anon.conf. Failures name the category and fixture line,
// never the value.
func TestFixtureIsAnonymised(t *testing.T) {
	paths, _ := filepath.Glob("../../template/live/*.conf")
	if len(paths) == 0 {
		t.Skip("no live file in template/live")
	}
	fixture := lexFile(t, "../../testdata/conf/ns10-anon.conf")
	for _, path := range paths {
		s := collect(t, path)
		if len(s.hosts) == 0 || len(s.domains) == 0 {
			t.Errorf("%s: collected no host names or no domain", filepath.Base(path))
		}
		for _, tok := range fixture {
			if tok.Kind != lexer.Word && tok.Kind != lexer.String && tok.Kind != lexer.Comment {
				continue
			}
			text := strings.ToLower(unquote(tok.Text))
			fail := func(cat string) {
				t.Errorf("%s: %s value found at fixture line %d", filepath.Base(path), cat, tok.Pos.Line)
			}
			// Whole values (and substrings, for the long ones).
			for v := range s.macs {
				if strings.Contains(text, v) {
					fail("MAC")
				}
			}
			if s.ids[text] {
				fail("client ID")
			}
			for v := range s.keys {
				if len(v) >= 8 && strings.Contains(text, v) {
					fail("secret")
				}
			}
			for v := range s.domains {
				if strings.Contains(text, v) {
					fail("domain")
				}
			}
			for v := range s.comments {
				if len(v) >= 4 && strings.Contains(text, v) {
					fail("comment")
				}
			}
			// Atoms.
			for _, atom := range atomSep.Split(text, -1) {
				if atom == "" {
					continue
				}
				if s.hosts[atom] {
					fail("host name")
				}
				for _, part := range strings.Split(atom, "-") {
					if part != atom && s.hosts[part] {
						fail("host name")
					}
				}
				if s.txts[atom] {
					fail("ddns-txt")
				}
				if s.ids[atom] {
					fail("client ID")
				}
				if s.comments[atom] {
					fail("comment")
				}
			}
		}
	}
}
