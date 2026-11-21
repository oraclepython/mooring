package render_test

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

func global(items ...model.GlobalItem) *model.Model {
	return &model.Model{Version: model.ModelVersion, Global: &model.Global{Body: items}}
}

// TestMalformedModelsError: hand-built models with missing parts make
// Render and Diff return errors, never panic.
func TestMalformedModelsError(t *testing.T) {
	var deep expr.Node = &expr.OptionRef{Name: "host-name"}
	for range 5000 {
		deep = &expr.Not{X: deep}
	}
	sw := &model.Switch{Expr: &expr.OptionRef{Name: "host-name"},
		Body: []model.SwitchItem{&model.SwitchDefault{}, (*model.Break)(nil)}}
	for name, m := range map[string]*model.Model{
		"typed nil item":      global((*model.Param)(nil)),
		"nil interface item":  global(nil),
		"nil item in switch":  global(sw),
		"nil binary operand":  global(&model.If{Cond: &expr.Binary{Op: "=", L: &expr.OptionRef{Name: "host-name"}}}),
		"nil paren operand":   global(&model.If{Cond: &expr.Paren{}}),
		"5000 deep not":       global(&model.If{Cond: deep}),
		"typed nil case expr": global(&model.Switch{Expr: &expr.OptionRef{Name: "host-name"}, Body: []model.SwitchItem{&model.Case{Value: (*expr.Literal)(nil)}}}),
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic: %v", r)
				}
			}()
			if _, err := render.Render(m); err == nil {
				t.Error("Render accepted")
			}
			if _, err := render.SelfCheck(m); err == nil {
				t.Error("SelfCheck accepted")
			}
			if _, err := equiv.Diff(m, global()); err == nil {
				t.Error("Diff accepted")
			}
			if _, err := equiv.Diff(global(), m); err == nil {
				t.Error("Diff (b side) accepted")
			}
		})
	}
}

// TestNameQuotingPerRegion: host and zone names are bare host names only
// (a clear render error otherwise); group and key names are quoted when
// dhcpd would not read them bare.
func TestNameQuotingPerRegion(t *testing.T) {
	for name, m := range map[string]*model.Model{
		"quoted host": global(&model.Host{Name: "my host"}),
		"zone":        global(&model.Zone{Name: "a_b.example."}),
	} {
		if _, err := render.Render(m); err == nil || !strings.Contains(err.Error(), "bare host name") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	for want, m := range map[string]*model.Model{
		"group \"123\"\n{\n}\n": global(&model.Group{Name: "123"}),
		"group \"a.b\"\n{\n}\n": global(&model.Group{Name: "a.b"}),
		"group lab\n{\n}\n":     global(&model.Group{Name: "lab"}),
		// A shared network needs a subnet (S-sharednet-empty).
		"shared-network \"a_b\"": global(&model.SharedNetwork{Name: "a_b", Body: []model.SharedNetworkItem{
			&model.Subnet{Network: netip.MustParseAddr("192.0.2.0"), Netmask: netip.MustParseAddr("255.255.255.0")}}}),
	} {
		out, err := render.SelfCheck(m)
		if err != nil {
			t.Errorf("%q: %v", want, err)
			continue
		}
		if !strings.HasPrefix(string(out), want) {
			t.Errorf("got %q, want prefix %q", out, want)
		}
	}
}

// TestHostTrailingDot: parse_host_name accepts a trailing dot
// (common/parse.c:224-243), so a host named "printer." round-trips.
func TestHostTrailingDot(t *testing.T) {
	m, _, err := model.FromFile("host printer. { }\n")
	if err != nil {
		t.Fatal(err)
	}
	out, err := render.SelfCheck(m)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(out), "host printer.\n") {
		t.Errorf("got %q", out)
	}
}
