package catalogue_test

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/parser"
	"github.com/oraclepython/mooring/internal/conf/semantic"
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

// excused reports whether Mooring may refuse fixture fx, which dhcpd accepts.
// Every finding must be about the statement under test (keyword and scope) and
// be one of the checks the fixture's excuse allows:
//
//   - statement family: L2-unsupported for an Unsupported entry, L2-no-effect
//     in a scope in the entry's NoEffect (as leg 2); pexpr: family: the same,
//     and L2-unsupported for an entry with ExprUnsupported (a parameter dhcpd
//     computes at startup, Controller Ruling F1);
//   - option and value families: L3-no-effect in a scope in the option's
//     NoEffect, or for a server option in its parameter's NoEffect (leg 3
//     notes §3 item 2: same no-effect rules as the plain form). This covers
//     dhcp-message-type and dhcp-lease-time, which are NoEffect everywhere;
//   - expression families (leg 4: expr:, type:, body:, pair:, case:), on the
//     fixture's keyword under test (its entry's, or Origin.Keyword):
//     L4-no-meaning whose message cites its source ("source:" in it, or a
//     fixed message with a Finding.Source); L4-unsupported for execute
//     (Dan, leg-4 notes §2 item 1) and log (fatal, …) (controller ruling 4);
//     L2-no-effect for return outside a define (common/execute.c:63,
//     281-291);
//   - RedefineBuiltinFixture: L3-definition. Registry policy settled with Dan:
//     Mooring refuses to redefine a built-in option unless the definition is
//     identical, although dhcpd accepts it (docs/design/leg-03-catalogue-options.md
//     §3 item 1, server/confpars.c:745-756).
func excused(fx catalogue.Fixture, o catalogue.Origin) bool {
	var kw string
	allowed := map[catalogue.CheckID]bool{}
	switch {
	case o.Entry != nil:
		kw = o.Entry.Keyword
		if o.Entry.Unsupported != "" || (o.Entry.ExprUnsupported != "" && strings.HasPrefix(fx.Name, "pexpr:")) {
			allowed[catalogue.CheckUnsupported] = true
		}
		if o.Entry.NoEffect&o.Scope != 0 {
			allowed[catalogue.CheckNoEffect] = true
		}
	case o.Option != nil:
		kw = "option " + o.Option.Name
		if o.Option.Space != "dhcp" {
			kw = "option " + o.Option.Space + "." + o.Option.Name
		}
		noEffect := o.Option.NoEffect
		if o.Option.Space == "server" {
			if pe, n, ok := catalogue.Lookup([]string{o.Option.Name}, false); ok && n == 1 && pe.Kind == catalogue.Parameter {
				noEffect |= pe.NoEffect
			}
		}
		if noEffect&o.Scope != 0 {
			allowed[catalogue.CheckOptionNoEffect] = true
		}
	case fx.Name == catalogue.RedefineBuiltinFixture:
		kw = "option"
		allowed[catalogue.CheckDefinition] = true
	}
	leg4 := isExprFamily(fx.Name)
	if o.Keyword != "" {
		kw = o.Keyword
	}
	if len(allowed) == 0 && !leg4 {
		return false
	}
	f, err := parser.Parse(fx.Text)
	if err != nil {
		return false
	}
	fds := catalogue.Check(f)
	// In an executable body a parameter is checked as its server option
	// (common/parse.c:2714-2727), so its findings are the L3 forms of the
	// entry's own excuses, under "supersede server.NAME".
	var param string
	paramAllowed := map[catalogue.CheckID]bool{}
	if leg4 && o.Entry != nil && o.Entry.Kind == catalogue.Parameter {
		param = "supersede server." + o.Entry.Keyword
		paramAllowed[catalogue.CheckOptionUnsupported] = allowed[catalogue.CheckUnsupported]
		paramAllowed[catalogue.CheckOptionNoEffect] = allowed[catalogue.CheckNoEffect]
	}
	for _, fd := range fds {
		if fd.Scope != o.Scope {
			return false
		}
		switch {
		case param != "" && fd.Keyword == param:
			if !paramAllowed[fd.Check] {
				return false
			}
		case fd.Keyword != kw:
			return false
		case !allowed[fd.Check] && !(leg4 && leg4Excused(fd)):
			return false
		}
	}
	return len(fds) > 0
}

// exprFamilies are the name prefixes of the leg-4 fixture families.
var exprFamilies = []string{"expr:", "type:", "body:", "pair:", "case:"}

// isExprFamily reports whether name is a leg-4 fixture.
func isExprFamily(name string) bool {
	for _, p := range exprFamilies {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// leg4Excused reports whether fd is one of the leg-4 refusals of a
// statement dhcpd accepts (see excused).
func leg4Excused(fd catalogue.Finding) bool {
	switch fd.Check {
	case catalogue.CheckNoMeaning:
		return fd.Source != "" || strings.Contains(fd.Msg, "source: ")
	case catalogue.CheckExprUnsupported:
		return catalogue.Leg4Unsupported[fd.Msg]
	case catalogue.CheckNoEffect:
		return fd.Keyword == "return" && fd.Msg == catalogue.MsgReturn
	}
	return false
}

// TestCorpusCoversExpressions checks that every expression catalogue entry
// has an expr: fixture.
func TestCorpusCoversExpressions(t *testing.T) {
	have := map[string]bool{}
	for _, fx := range catalogue.Corpus() {
		if o, _ := catalogue.FixtureOrigin(fx.Name); strings.HasPrefix(fx.Name, "expr:") {
			have[o.Func] = true
		}
	}
	for _, n := range expr.Names() {
		if !have[n] {
			t.Errorf("%s: no expr: fixture", n)
		}
	}
}

// semPrefix starts the names of the semantic family (leg 5b).
const semPrefix = "sem:"

// semCheck returns the check a sem:<check>:<case> fixture is about.
func semCheck(name string) semantic.CheckID {
	c, _, _ := strings.Cut(strings.TrimPrefix(name, semPrefix), ":")
	return semantic.CheckID(c)
}

// silentFailure are the checks whose findings Mooring refuses although
// dhcpd accepts the file, because the configuration fails silently (Dan's
// principle, leg-5b notes §2; each check's Source cites why dhcpd accepts
// it). A sem: fixture of one of these that dhcpd accepts is excused when
// every error finding is of that check.
var silentFailure = map[semantic.CheckID]bool{
	semantic.CheckHostOutside: true, semantic.CheckDupHostNameCase: true, semantic.CheckDupFixedAddress: true,
	semantic.CheckDupClientID: true, semantic.CheckDupMAC: true, semantic.CheckHostNoIdentity: true,
	semantic.CheckSubnetOverlap: true, semantic.CheckDDNSZone: true,
	semantic.CheckGlobalOnly: true, semantic.CheckContradiction: true, semantic.CheckGroupHostsNoEffect: true,
	semantic.CheckAuthoritativeGroup: true, semantic.CheckSubnetGroupShare: true,
}

// checkerRefs are the checker findings that already refuse an undeclared
// reference before the semantic pass runs: the catalogue checker resolves
// an executable add's class itself (L4-unknown-class, common/parse.c:2158-2161).
var checkerRefs = map[catalogue.CheckID]semantic.CheckID{catalogue.CheckUnknownClass: semantic.CheckRefClass}

// semVerdict judges a sem: fixture the way Mooring treats a file: import
// (checker, model, semantic analysis), with any error-severity finding a
// refusal. It returns the check of the refusal: the SemanticError's when
// import refuses for a semantic finding, the semantic check a checker
// refusal stands for (checkerRefs), else the single check of every error
// finding ("" when they differ or import refuses for another reason);
// accept is true with no refusal at all.
func semVerdict(fx catalogue.Fixture) (accept bool, check semantic.CheckID) {
	_, rep, err := model.FromFile(fx.Text)
	if err != nil {
		var se *model.SemanticError
		if errors.As(err, &se) {
			return false, se.Findings[0].Check
		}
		if f, perr := parser.Parse(fx.Text); perr == nil {
			if fds := catalogue.Check(f); len(fds) == 1 {
				return false, checkerRefs[fds[0].Check]
			}
		}
		return false, ""
	}
	accept = true
	for _, f := range rep.Semantic {
		if f.Severity != semantic.Error {
			continue
		}
		if accept {
			check = f.Check
		} else if f.Check != check {
			check = ""
		}
		accept = false
	}
	return accept, check
}

// semWarnings returns the checks of the Warning-severity findings of the
// import report of fx, nil when import fails.
func semWarnings(fx catalogue.Fixture) []semantic.CheckID {
	_, rep, err := model.FromFile(fx.Text)
	if err != nil {
		return nil
	}
	var out []semantic.CheckID
	for _, f := range rep.Semantic {
		if f.Severity == semantic.Warning {
			out = append(out, f.Check)
		}
	}
	return out
}

// semWarn names the accepted sem: fixtures whose own check is a Warning.
var semWarn = map[string]bool{
	"sem:S-ddns-client-name:exposed":   true,
	"sem:S-define-hex-param:ab":        true,
	"sem:S-define-unbound-read:px":     true,
	"sem:S-dup-group-name:dup":         true,
	"sem:S-id-shadow:embedded-warning": true,
	"sem:S-key-algorithm:in-group":     true,
	"sem:S-key-algorithm:unknown":      true,
	"sem:S-subclass-dead:match-if":     true,
}

// TestSemCorpus checks each sem: fixture's own intent without Docker: a
// rejected fixture is refused by import for its named check, which dhcpd
// refuses; an accepted twin imports with no error finding; a silent-failure
// fixture is refused for its named check only.
func TestSemCorpus(t *testing.T) {
	golden := readGolden(t)
	n := 0
	for _, fx := range catalogue.Corpus() {
		if !strings.HasPrefix(fx.Name, semPrefix) {
			continue
		}
		n++
		want := semCheck(fx.Name)
		accept, check := semVerdict(fx)
		switch {
		case !golden[fx.Name]:
			if accept || check != want || !semantic.DhcpdRefuses(want) {
				t.Errorf("%s: dhcpd rejects; mooring accept=%v check %q", fx.Name, accept, check)
			}
		case accept:
			warned := slices.Contains(semWarnings(fx), want)
			if semWarn[fx.Name] && !warned {
				t.Errorf("%s: expected warning %s", fx.Name, want)
			} else if !semWarn[fx.Name] && warned {
				t.Errorf("%s: unexpected warning %s; add it to semWarn if intended", fx.Name, want)
			}
		case silentFailure[want] && check == want && !semantic.DhcpdRefuses(want):
		default:
			t.Errorf("%s: dhcpd accepts; mooring refuses for %q", fx.Name, check)
		}
	}
	if n == 0 {
		t.Error("no sem: fixtures")
	}
}

// TestCorpusAgreement compares Mooring's verdicts with dhcpd's golden ones
// without Docker: a dhcpd reject must be refused by Mooring, and Mooring may
// refuse a dhcpd accept only as excused allows (Unsupported, NoEffect, the
// built-in redefinition policy, or a cited L4-no-meaning; for a sem:
// fixture, judged by semVerdict, a silent-failure check, keyed by check ID).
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
		if strings.HasPrefix(fx.Name, semPrefix) {
			mooring, check := semVerdict(fx)
			if dhcpd != mooring && !(dhcpd && silentFailure[check] && check == semCheck(fx.Name)) {
				bad = append(bad, fmt.Sprintf("%s: dhcpd %s, mooring %s", fx.Name, verdict(dhcpd), verdict(mooring)))
			}
			continue
		}
		mooring := catalogue.MooringAccepts(fx)
		if dhcpd == mooring {
			continue
		}
		if dhcpd {
			o, _ := catalogue.FixtureOrigin(fx.Name)
			if excused(fx, o) {
				continue
			}
		}
		bad = append(bad, fmt.Sprintf("%s: dhcpd %s, mooring %s", fx.Name, verdict(dhcpd), verdict(mooring)))
	}
	for _, b := range bad {
		t.Error(b)
	}
}

// valueTokens lexes an option value the way the checker sees it.
func valueTokens(t *testing.T, v string) []lexer.Token {
	t.Helper()
	f, err := parser.Parse("option x " + v + ";")
	if err != nil {
		t.Fatalf("value %q does not parse", v)
	}
	return f.Items[0].(*cst.Statement).Words()[2:]
}

// TestSampleValue checks that, for every built-in format, FormatGrammar
// accepts SampleValue and refuses the corpus's bad value.
func TestSampleValue(t *testing.T) {
	known := func(string) bool { return true }
	seen := map[string]bool{}
	for _, sp := range catalogue.BuiltinSpaces() {
		for _, o := range catalogue.BuiltinOptions(sp.Name) {
			if o.Format == "" || seen[o.Format] {
				continue
			}
			seen[o.Format] = true
			g, err := catalogue.FormatGrammar(o.Format, known)
			if err != nil {
				t.Errorf("format %q: %v", o.Format, err)
				continue
			}
			if v := catalogue.SampleValue(o.Format); g(valueTokens(t, v)) != nil {
				t.Errorf("format %q: sample %q refused", o.Format, v)
			}
			if v := catalogue.BadValue(o.Format); g(valueTokens(t, v)) == nil {
				t.Errorf("format %q: bad value %q accepted", o.Format, v)
			}
		}
	}
}
