package api

import (
	"encoding/csv"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const exportSrc = "key k1 { algorithm hmac-sha256; secret \"RmFrZVNlY3JldEFBQUFBQUFB\"; }\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 192.0.2.100 192.0.2.200;\n\t}\n\thost pc1 { hardware ethernet 02:00:00:00:00:01; fixed-address 192.0.2.5; }\n}\n" +
	"host pc2 { hardware ethernet 02:00:00:00:00:02; fixed-address 192.0.2.6; }\n" +
	"host laptop { hardware ethernet 02:00:00:00:00:03; fixed-address 192.0.2.7; }\n"

func exportFixture(t *testing.T) *fixture {
	t.Helper()
	f, _ := subnetFixture(t, exportSrc)
	f.byID = true // paths are ids; the legacy name rewrite would take "export" for a name
	f.srv.RegisterKeysZones()
	f.srv.RegisterLeases()
	f.srv.RegisterOptionDefs()
	f.srv.RegisterExport()
	return f
}

func TestExportFormat(t *testing.T) {
	f := exportFixture(t)
	for _, p := range []string{"/v1/reservations/export", "/v1/reservations/export?format=xml"} {
		w := f.do("GET", p, f.authHdr(), "")
		if w.Code != 400 || firstErrCode(t, w) != "invalid_value" {
			t.Errorf("%s: %d %s", p, w.Code, w.Body.String())
		}
	}
	for _, n := range []string{"leases", "option-definitions"} {
		w := f.do("GET", "/v1/"+n+"/export?format=conf", f.authHdr(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), n+" export as csv only") {
			t.Errorf("%s: %d %s", n, w.Code, w.Body.String())
		}
	}
}

func TestExportCSVFiltered(t *testing.T) {
	f := exportFixture(t)
	w := f.do("GET", "/v1/reservations/export?format=csv&q=pc&limit=1&offset=1", f.authHdr(), "")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	cd := w.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, `attachment; filename="mooring-reservations-`) || !strings.HasSuffix(cd, `.csv"`) {
		t.Errorf("disposition %q", cd)
	}
	rows, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows %v %v", rows, err)
	}
	if rows[0][0] != "id" || !slices.Contains(rows[0], "name") || !slices.Contains(rows[0], "mac") || slices.Contains(rows[0], "last_change") {
		t.Errorf("header %v", rows[0])
	}
	if !strings.Contains(w.Body.String(), "\r\n") {
		t.Error("not CRLF")
	}
}

func TestExportCSVFormulaGuard(t *testing.T) {
	if got := csvCell("=1+1"); got != "'=1+1" {
		t.Errorf("string: %q", got)
	}
	for _, s := range []string{"+a", "-a", "@a"} {
		if got := csvCell(s); got != "'"+s {
			t.Errorf("%q -> %q", s, got)
		}
	}
	if got := csvCell(jsonNum("-1")); got != "-1" {
		t.Errorf("number: %q", got)
	}
	if got := csvCell([]any{"=a", "b"}); got != "'=a; b" {
		t.Errorf("array: %q", got)
	}
	for _, s := range []string{"\tx", "\rx"} {
		if got := csvCell(s); got != "'"+s {
			t.Errorf("%q -> %q", s, got)
		}
	}
	if got := csvCell("-5"); got != "-5" {
		t.Errorf("numeric string: %q", got)
	}
	if got := csvCell("-Inf"); got != "'-Inf" {
		t.Errorf("-Inf: %q", got)
	}
	if got := csvCell([]any{"-1", "-a", jsonNum("-2"), "\tz"}); got != "-1; '-a; -2; '\tz" {
		t.Errorf("array items: %q", got)
	}
	if got := csvCell(nil); got != "" {
		t.Errorf("nil: %q", got)
	}
}

func TestExportConfBlocks(t *testing.T) {
	f := exportFixture(t)
	w := f.do("GET", "/v1/subnets/export?format=conf", f.authHdr(), "")
	body := w.Body.String()
	if w.Code != 200 || !strings.HasPrefix(body, "# Mooring export of subnets, draft revision ") || !strings.Contains(body, "\n# filter: none\n") ||
		!strings.Contains(body, "\nsubnet ") || strings.Count(body, "range 192.0.2.100") != 1 || !strings.Contains(body, "# mooring-id: subnet=") {
		t.Fatalf("subnets: %d %s", w.Code, body)
	}
	w = f.do("GET", "/v1/pools/export?format=conf", f.authHdr(), "")
	body = w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "\npool") || strings.Contains(body, "subnet ") {
		t.Fatalf("pools: %d %s", w.Code, body)
	}
}

func TestExportConfMasksSecret(t *testing.T) {
	f := exportFixture(t)
	w := f.do("GET", "/v1/keys/export?format=conf", f.authHdr(), "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "key ") || strings.Contains(w.Body.String(), "RmFrZVNlY3JldEFBQUFBQUFB") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestExportConfDeployedView(t *testing.T) {
	f := exportFixture(t)
	w := f.do("GET", "/v1/reservations/export?format=conf&view=deployed", f.authHdr(), "")
	first, _, _ := strings.Cut(w.Body.String(), "\n")
	if w.Code != 200 || !strings.HasPrefix(first, "# Mooring export of reservations, deployed revision ") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestExportListError(t *testing.T) {
	f := exportFixture(t)
	w := f.do("GET", "/v1/reservations/export?format=csv&origin=bad", f.authHdr(), "")
	if w.Code != 400 || firstErrCode(t, w) != "invalid_value" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestCutBlocks(t *testing.T) {
	m := model.MarkerLine
	text := strings.Join([]string{
		"# top comment",
		"subnet 10.0.0.0 netmask 255.255.255.0",
		"{",
		"\t" + m("subnet=a"),
		"\t# about the pool",
		"\tpool",
		"\t{",
		"\t\t" + m("pool=b"),
		"\t\trange 10.0.0.10 10.0.0.20;",
		"\t}",
		"}",
		"",
		"host h",
		"{",
		"\t" + m("host=c"),
		"}",
		"",
	}, "\n")
	got := cutBlocks([]byte(text), []string{"pool=b", "host=c", "nope=x"})
	want := []string{
		"# about the pool\npool\n{\n\t" + m("pool=b") + "\n\trange 10.0.0.10 10.0.0.20;\n}",
		"host h\n{\n\t" + m("host=c") + "\n}",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	// A selection nested in another is dropped.
	got = cutBlocks([]byte(text), []string{"subnet=a", "pool=b"})
	if len(got) != 1 || !strings.HasPrefix(got[0], "# top comment\nsubnet ") {
		t.Fatalf("nested: %q", got)
	}
}

func jsonNum(s string) json.Number { return json.Number(s) }

func TestExportCSVEmptySelectionKeepsHeader(t *testing.T) {
	f := exportFixture(t)
	w := f.do("GET", "/v1/reservations/export?format=csv&q=no-such-host-zzz", f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	rows, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
	if err != nil || len(rows) != 1 || rows[0][0] != "id" || len(rows[0]) < 2 {
		t.Fatalf("rows %v err %v", rows, err)
	}
}
