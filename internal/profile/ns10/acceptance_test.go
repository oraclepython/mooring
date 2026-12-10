package ns10

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
)

func errorCount(rep *model.ImportReport) int {
	n := 0
	for _, f := range rep.Semantic {
		if f.Severity == model.SeverityError {
			n++
		}
	}
	return n
}

// TestNS10Acceptance: the ns10 profile's findings on the anonymised ns10
// copy (hosts renamed so the ads pairs show) match dhcpres's behaviour.
func TestNS10Acceptance(t *testing.T) {
	read := func(name string) string {
		b, err := os.ReadFile("../../../testdata/conf/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	_, baseRep, err := model.FromFile(read("ns10-anon.conf"))
	if err != nil {
		t.Fatal(err)
	}
	m, rep, err := model.FromFile(read("ns10-anon-pairs.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if errorCount(rep) > errorCount(baseRep) {
		t.Errorf("variant has %d Error findings, ns10-anon has %d", errorCount(rep), errorCount(baseRep))
	}
	m.Profiles = map[string]json.RawMessage{Name: json.RawMessage(read("ns10-anon-pairs.profile.json"))}
	fs, err := Check(m)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, f := range fs {
		k := string(f.Check)
		if k != "ns10-twin-alone" {
			k += " " + f.ID[strings.LastIndex(f.ID, " ")+1:]
		}
		got[k]++
	}
	want := map[string]int{
		"ns10-pair mac":      10,
		"ns10-pair base-dns": 1,
		"ns10-pair ads-dns":  1,
		"ns10-twin-alone":    1,
		"ns10-dns vlan":      12,
		// DNS lifecycle warnings (leg 15a): keys are check + last word of the id.
		"ns10-client-updates ns10-client-updates:global": 1,
		"ns10-dyn-name-missing pool#0":                   2,
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: got %d, want %d", k, got[k], n)
		}
	}
	for k, n := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("unexpected %s: %d", k, n)
		}
	}

	_, _, hosts := semantic.Places(m)
	names := map[string]bool{}
	for _, h := range hosts {
		names[h.Host.Name] = true
	}
	pairs, lone := 0, []string{}
	for n := range names {
		if base, ok := strings.CutSuffix(n, "ads"); ok {
			if names[base] {
				pairs++
			} else {
				lone = append(lone, n)
			}
		}
	}
	if pairs != 25 {
		t.Errorf("pairs: got %d, want 25", pairs)
	}
	if len(lone) != 1 || lone[0] != "host006ads" {
		t.Errorf("lone ads hosts: %v, want [host006ads]", lone)
	}
}
