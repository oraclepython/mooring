package catalogue_test

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
	"github.com/oraclepython/mooring/internal/conf/parser"
)

var update = flag.Bool("update", false, "rewrite testdata/corpus/dhcpd-verdicts.golden from the real dhcpd")

var goldenPath = filepath.Join("..", "..", "..", "testdata", "corpus", "dhcpd-verdicts.golden")

// verify writes fixtures to a temporary directory and runs dhcpd -t on them.
func verify(t *testing.T, fxs []catalogue.Fixture) map[string]bool {
	t.Helper()
	dir := t.TempDir()
	for _, fx := range fxs {
		if err := os.WriteFile(filepath.Join(dir, fx.Name+".conf"), []byte(fx.Text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := dhcpdtest.Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestSkeletonsAcceptedByDhcpd checks that every scope skeleton, with no
// statement added, passes dhcpd -t and Check.
func TestSkeletonsAcceptedByDhcpd(t *testing.T) {
	for _, fx := range catalogue.SkeletonFixtures() {
		if !catalogue.MooringAccepts(fx) {
			t.Errorf("%s: Check refuses the bare skeleton", fx.Name)
		}
	}
	if !dhcpdtest.Enabled() {
		t.Skip("set MOORING_DHCPD=1 to run the real dhcpd -t harness")
	}
	got := verify(t, catalogue.SkeletonFixtures())
	for _, fx := range catalogue.SkeletonFixtures() {
		if !got[fx.Name+".conf"] {
			t.Errorf("%s: dhcpd rejects the bare skeleton", fx.Name)
		}
	}
}

// TestCorpusNames checks that fixture names are unique and file-safe.
func TestCorpusNames(t *testing.T) {
	seen := map[string]bool{}
	for _, fx := range catalogue.Corpus() {
		if seen[fx.Name] {
			t.Errorf("duplicate fixture name %s", fx.Name)
		}
		seen[fx.Name] = true
		if strings.ContainsAny(fx.Name, " /\t") {
			t.Errorf("fixture name %q is not file-safe", fx.Name)
		}
	}
}

// goldenText renders verdicts as sorted "<name> accept|reject" lines.
func goldenText(v map[string]bool) string {
	lines := make([]string, 0, len(v))
	for name, ok := range v {
		verdict := "reject"
		if ok {
			verdict = "accept"
		}
		lines = append(lines, name+" "+verdict)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

// readGolden parses the golden file into fixture name -> dhcpd accepted.
func readGolden(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for i, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		name, verdict, ok := strings.Cut(line, " ")
		if !ok || (verdict != "accept" && verdict != "reject") {
			t.Fatalf("golden line %d malformed", i+1)
		}
		out[name] = verdict == "accept"
	}
	return out
}

// TestCorpusAgainstDhcpd runs the whole corpus through the real dhcpd and
// compares the verdicts with the golden file (-update rewrites it).
func TestCorpusAgainstDhcpd(t *testing.T) {
	if !dhcpdtest.Enabled() {
		t.Skip("set MOORING_DHCPD=1 to run the real dhcpd -t harness")
	}
	fxs := catalogue.Corpus()
	raw := verify(t, fxs)
	got := map[string]bool{}
	for _, fx := range fxs {
		ok, present := raw[fx.Name+".conf"]
		if !present {
			t.Fatalf("%s: no dhcpd verdict", fx.Name)
		}
		got[fx.Name] = ok
	}
	text := goldenText(got)
	if *update {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want := readGolden(t)
	for name, ok := range got {
		if w, present := want[name]; !present || w != ok {
			t.Errorf("%s: dhcpd accept=%v, golden accept=%v (present=%v)", name, ok, w, present)
		}
	}
	for name := range want {
		if _, present := got[name]; !present {
			t.Errorf("%s: in golden but not in the corpus", name)
		}
	}
}

// verdict names a boolean accept/refuse result.
func verdict(ok bool) string {
	if ok {
		return "accept"
	}
	return "reject"
}

// excused reports whether Mooring may refuse a fixture dhcpd accepts: every
// finding is about the entry under test and is L2-unsupported (the entry is
// Unsupported) or L2-no-effect (the scope is in the entry's NoEffect).
func excused(fx catalogue.Fixture, e *catalogue.Entry, sc catalogue.Scope) bool {
	if e.Unsupported == "" && e.NoEffect&sc == 0 {
		return false
	}
	f, err := parser.Parse(fx.Text)
	if err != nil {
		return false
	}
	for _, fd := range catalogue.Check(f) {
		if fd.Keyword != e.Keyword || (fd.Scope != sc || (fd.Check != catalogue.CheckUnsupported && fd.Check != catalogue.CheckNoEffect)) {
			return false
		}
	}
	return true
}

// TestCorpusAgreement compares Mooring's verdicts with dhcpd's golden ones
// without Docker: a dhcpd reject must be refused by Mooring, and Mooring may
// refuse a dhcpd accept only for an Unsupported entry or a NoEffect scope.
func TestCorpusAgreement(t *testing.T) {
	golden := readGolden(t)
	fxs := catalogue.Corpus()
	if len(golden) != len(fxs) {
		t.Errorf("golden has %d lines, corpus has %d fixtures; rerun with MOORING_DHCPD=1 -update", len(golden), len(fxs))
	}
	var bad []string
	for _, fx := range fxs {
		dhcpd, present := golden[fx.Name]
		if !present {
			t.Errorf("%s: no golden verdict", fx.Name)
			continue
		}
		mooring := catalogue.MooringAccepts(fx)
		if dhcpd == mooring {
			continue
		}
		if dhcpd {
			e, sc, _ := catalogue.FixtureOrigin(fx.Name)
			if excused(fx, e, sc) {
				continue
			}
		}
		bad = append(bad, fmt.Sprintf("%s: dhcpd %s, mooring %s", fx.Name, verdict(dhcpd), verdict(mooring)))
	}
	for _, b := range bad {
		t.Error(b)
	}
}
