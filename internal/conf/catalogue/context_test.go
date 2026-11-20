package catalogue_test

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/expr"
)

// TestBodyContext checks the exported expression context map.
func TestBodyContext(t *testing.T) {
	g := catalogue.DeclContext(catalogue.Subnet)
	if g.Exec || g.Flags != expr.Packet|expr.Lease || g.Scope != catalogue.Subnet {
		t.Fatalf("DeclContext = %+v", g)
	}
	body := func(parent catalogue.Context, header string) catalogue.Context {
		return catalogue.BodyContext(parent, words(t, header))
	}
	exp := body(g, "on expiry")
	if !exp.Exec || exp.Flags != expr.Lease || exp.Scope != catalogue.Subnet {
		t.Errorf("on expiry = %+v", exp)
	}
	if c := body(g, "on commit or expiry"); c.Flags != expr.Packet|expr.Lease {
		t.Errorf("on commit or expiry = %+v", c)
	}
	if c := body(exp, "if exists host-name"); !c.Exec || c.Flags != expr.Lease {
		t.Errorf("if in on expiry = %+v", c)
	}
	def := body(catalogue.DeclContext(catalogue.Global), "define f(x)")
	if !def.InDefine || def.Flags != expr.Packet|expr.Lease {
		t.Errorf("define = %+v", def)
	}
	if c := body(def, "else"); !c.InDefine {
		t.Errorf("else in define = %+v", c)
	}
	if c := body(def, "on release"); c.InDefine || c.Flags != expr.Packet|expr.Lease {
		t.Errorf("on in define = %+v", c)
	}
	sw := body(g, "switch (option host-name)")
	if sw.Switch != expr.Data || !sw.Exec {
		t.Errorf("data switch = %+v", sw)
	}
	if c := body(g, "switch (extract-int(option host-name, 8))"); c.Switch != expr.Numeric {
		t.Errorf("numeric switch = %+v", c)
	}
	if c := body(sw, "if exists host-name"); c.Switch != 0 {
		t.Errorf("if in switch = %+v", c)
	}
	if c := body(exp, "host h"); c != catalogue.DeclContext(catalogue.Host) {
		t.Errorf("host = %+v", c)
	}
	if c := catalogue.BodyContext(catalogue.Context{Scope: catalogue.Group}, words(t, "if a")); c.Flags != expr.Packet|expr.Lease {
		t.Errorf("zero parent flags = %+v", c)
	}
}

// TestSplitLabel checks every label spelling.
func TestSplitLabel(t *testing.T) {
	cases := []struct {
		src         string
		label, rest int
		ok          bool
	}{
		{`case 1: break;`, 2, 2, true},
		{`case 1 : break;`, 3, 2, true},
		{`case "a": case "b": x;`, 3, 5, true},
		{`default: break;`, 1, 2, true},
		{`default : break;`, 2, 2, true},
		{`DEFAULT: x;`, 1, 2, true},
		{`case 1`, 2, 0, true},
		{`default x;`, 0, 0, false},
		{`option x "a";`, 0, 0, false},
	}
	for _, c := range cases {
		label, rest, ok := catalogue.SplitLabel(words(t, c.src))
		if ok != c.ok || len(label) != c.label || len(rest) != c.rest {
			t.Errorf("%q: %d %d %v", c.src, len(label), len(rest), ok)
		}
	}
}

// TestCheckStatementSwitch checks a label and statement of a switch body
// through CheckStatement.
func TestCheckStatementSwitch(t *testing.T) {
	c := catalogue.NewChecker()
	g := catalogue.DeclContext(catalogue.Subnet)
	data := catalogue.BodyContext(g, words(t, "switch (option host-name)"))
	num := catalogue.BodyContext(g, words(t, "switch (extract-int(option host-name, 8))"))
	stmt := firstWords(t, `case "a": option domain-name "x";`)
	if fs := c.CheckStatement(stmt, false, data); len(fs) != 0 {
		t.Errorf("data switch: %v", fs)
	}
	fs := c.CheckStatement(stmt, false, num)
	if len(fs) != 1 || fs[0].Check != catalogue.CheckNoMeaning || fs[0].Msg != msgCaseType || fs[0].Source == "" {
		t.Errorf("numeric switch: %+v", fs)
	}
	if fs := c.CheckStatement(firstWords(t, `default: break;`), false, data); len(fs) != 0 {
		t.Errorf("default: %v", fs)
	}
	// Outside a switch a label is refused.
	if fs := c.CheckStatement(stmt, false, catalogue.BodyContext(g, words(t, "if exists host-name"))); len(fs) == 0 {
		t.Error("label outside a switch accepted")
	}
}

// TestLabelEndsNonSwitchBody checks a label with no statement as the last
// item of a body that is not a switch: the parser keeps it, dhcpd rejects
// it (probed: both fail dhcpd -t), and the checker refuses it.
func TestLabelEndsNonSwitchBody(t *testing.T) {
	for _, src := range []string{"if exists host-name {\ncase 1:\n}\n", "group {\ndefault:\n}\n"} {
		if fs := findings(t, src); len(fs) == 0 {
			t.Errorf("%q: no finding", src)
		}
	}
}
