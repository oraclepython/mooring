package parser

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/cst"
)

var update = flag.Bool("update", false, "rewrite golden files")

const fixtureDir = "../../../testdata/conf"

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtureDir, name+".conf"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// checkFixture checks the round trip and exactly-once attachment for
// testdata/conf/<name>.conf and compares the Comments lines with
// <name>.comments.golden (rewritten with -update).
func checkFixture(t *testing.T, name string) {
	t.Helper()
	src := readFixture(t, name)
	f := mustParse(t, src)
	if got := cst.Print(f); got != src {
		t.Errorf("%s: round trip differs", name)
	}
	if msg := exactlyOnce(src, f); msg != "" {
		t.Errorf("%s: %s", name, msg)
	}
	var lines []string
	for _, a := range cst.Comments(f) {
		lines = append(lines, a.String())
	}
	got := strings.Join(lines, "\n") + "\n"
	golden := filepath.Join(fixtureDir, name+".comments.golden")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s: comments differ from golden\ngot:\n%s\nwant:\n%s", name, got, want)
	}
}

func TestFixtureFeatures(t *testing.T) { checkFixture(t, "features") }

func TestFixtureNS10(t *testing.T) { checkFixture(t, "ns10-anon") }

func TestFixtureCRLF(t *testing.T) {
	src := readFixture(t, "crlf")
	if !strings.Contains(src, "\r\n") {
		t.Fatal("crlf.conf has no CRLF")
	}
	f := mustParse(t, src)
	if cst.Print(f) != src {
		t.Error("round trip differs")
	}
	if msg := exactlyOnce(src, f); msg != "" {
		t.Error(msg)
	}
	cs := cst.Comments(f)
	if len(cs) == 0 {
		t.Fatal("no comments")
	}
	for _, a := range cs {
		if strings.HasSuffix(a.Comment.Text, "\r") {
			t.Errorf("comment %q ends in CR", a.Comment.Text)
		}
	}
}

func TestRoundTripNoFinalNewline(t *testing.T) {
	src := strings.TrimSuffix(readFixture(t, "features"), "\n")
	if cst.Print(mustParse(t, src)) != src {
		t.Error("round trip differs")
	}
}
