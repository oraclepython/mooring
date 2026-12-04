package render_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// TestSelfCheckPasses: the fixtures render, re-import and compare equal.
func TestSelfCheckPasses(t *testing.T) {
	for _, name := range fixtures {
		m, _ := importFixture(t, name)
		out, err := render.SelfCheck(m)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := mustRender(t, m); !bytes.Equal(out, want) {
			t.Errorf("%s: SelfCheck bytes differ from Render", name)
		}
	}
}

// TestSelfCheckCatchesRendererBug: a corrupted render is reported with the
// first changed path and kind, and no values.
func TestSelfCheckCatchesRendererBug(t *testing.T) {
	m, _ := importFixture(t, "ns10-anon.conf")
	defer render.SetRenderHook(func(b []byte) []byte {
		return bytes.Replace(b, []byte("max-lease-time"), []byte("min-lease-time"), 1)
	})()
	out, err := render.SelfCheck(m)
	if err == nil {
		t.Fatalf("want an error, got %d bytes", len(out))
	}
	if out != nil {
		t.Error("bytes returned with an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "self-check") || !strings.Contains(msg, "first at") {
		t.Errorf("error does not name self-check and the first path: %v", err)
	}
	if strings.Contains(msg, "min-lease-time") {
		t.Errorf("error quotes the corrupted value: %v", err)
	}
	if errors.Is(err, render.ErrReimport) {
		t.Errorf("a renderer defect is classified as a re-import refusal: %v", err)
	}
}

// TestSelfCheckReimportRefusal: a model whose rendering the importer
// refuses gives ErrReimport, naming the check but not the rendered
// position or text.
func TestSelfCheckReimportRefusal(t *testing.T) {
	m, _, err := model.FromFile("default-lease-time 1;\n")
	if err != nil {
		t.Fatal(err)
	}
	m.Global.Body[0].(*model.Param).Args = []model.Value{model.Text("secretish")}
	_, err = render.SelfCheck(m)
	if !errors.Is(err, render.ErrReimport) {
		t.Fatalf("want ErrReimport, got %v", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "L2-args") || strings.Contains(msg, "line") || strings.Contains(msg, "secretish") {
		t.Errorf("message: %v", err)
	}
}

// TestByteIdenticalSecondRender: render(import(render(import(x)))) equals
// render(import(x)).
func TestByteIdenticalSecondRender(t *testing.T) {
	for _, name := range fixtures {
		m, _ := importFixture(t, name)
		first := mustRender(t, m)
		m2, _, err := model.FromFile(string(first))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if second := mustRender(t, m2); !bytes.Equal(first, second) {
			t.Errorf("%s: second render differs", name)
		}
	}
}

// TestLiveModelRoundTrip runs the self-check on the gitignored live copies
// of ns10's dhcpd.conf. It reports only the base name and the self-check
// error (first path and kind); never content: the raw file holds the TSIG
// secret.
func TestLiveModelRoundTrip(t *testing.T) {
	paths, err := filepath.Glob("../../../template/live/*.conf")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Skip("no live file in template/live")
	}
	n := 0
	for _, path := range paths {
		name := filepath.Base(path)
		// The sanitizer's placeholder makes the TSIG secret invalid base64, so
		// import refuses it; the leg-1 CST round trip still covers sanitized copies.
		if strings.Contains(name, ".sanitized.") {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: read failed", name)
		}
		m, _, err := model.FromFile(string(b))
		if err != nil {
			t.Errorf("%s: import: %v", name, err)
			continue
		}
		first, err := render.SelfCheck(m)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		m2, _, err := model.FromFile(string(first))
		if err != nil {
			t.Errorf("%s: re-import: %v", name, err)
			continue
		}
		second, err := render.Render(m2)
		if err != nil || !bytes.Equal(first, second) {
			t.Errorf("%s: second render is not byte-identical (%d vs %d bytes)", name, len(first), len(second))
		}
		n++
	}
	if n == 0 {
		t.Skip("only sanitized live copies present")
	}
	t.Logf("%d live file(s) round-tripped", n)
}

// TestSelfCheckedRendersAcceptedByDhcpd: with MOORING_DHCPD=1 the
// self-checked renders pass the real dhcpd -t.
func TestSelfCheckedRendersAcceptedByDhcpd(t *testing.T) {
	if !dhcpdtest.Enabled() {
		t.Skip("set MOORING_DHCPD=1 to run the real dhcpd -t harness")
	}
	dir := t.TempDir()
	for _, name := range fixtures {
		m, _ := importFixture(t, name)
		out, err := render.SelfCheck(m)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), out, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := dhcpdtest.Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range fixtures {
		if !got[name] {
			t.Errorf("%s: self-checked render rejected by dhcpd -t", name)
		}
	}
}

const structBase = `# before a
host a
{
	fixed-address 10.0.0.5;
}

# free note

host b
{
	fixed-address 10.0.0.6;
}
`

func structModel(t *testing.T, src string) *model.Model {
	t.Helper()
	m, _, err := model.FromFile(src)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestCompareStructure: comment-only differences pass, a configuration
// difference does not, and Compare still reports the comment difference.
func TestCompareStructure(t *testing.T) {
	base := structModel(t, structBase)

	beforeText := structModel(t, strings.Replace(structBase, "# before a", "# other words", 1))
	if err := render.CompareStructure(base, beforeText); err != nil {
		t.Errorf("before-comment text: %v", err)
	}
	if err := render.Compare(base, beforeText); err == nil {
		t.Error("Compare accepted a before-comment difference")
	}

	freeMoved := structModel(t, `# before a
host a
{
	fixed-address 10.0.0.5;
}

host b
{
	fixed-address 10.0.0.6;
}

# free note changed
`)
	if err := render.CompareStructure(base, freeMoved); err != nil {
		t.Errorf("free comment moved: %v", err)
	}

	fixed := structModel(t, strings.Replace(structBase, "10.0.0.6", "10.0.0.7", 1))
	err := render.CompareStructure(base, fixed)
	if err == nil || !strings.Contains(err.Error(), "structural change") {
		t.Errorf("fixed-address difference: got %v", err)
	}
}

func TestSelfCheckRecoversIDs(t *testing.T) {
	m := markerFixture(t)
	if _, err := render.SelfCheck(m); err != nil {
		t.Fatal(err)
	}
	defer render.SetRenderHook(func(b []byte) []byte {
		i := bytes.Index(b, []byte("# mooring-id: pool="))
		j := i + bytes.IndexByte(b[i:], '\n') + 1
		return append(b[:i:i], b[j:]...)
	})()
	_, err := render.SelfCheck(m)
	if err == nil || !strings.Contains(err.Error(), "id not recovered") {
		t.Fatalf("err = %v", err)
	}
}
