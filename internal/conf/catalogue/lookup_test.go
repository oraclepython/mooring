package catalogue_test

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/parser"
)

func TestLookupLongestPrefix(t *testing.T) {
	keyS := &catalogue.Entry{Keyword: "key", Form: catalogue.Statement}
	keyB := &catalogue.Entry{Keyword: "key", Form: catalogue.Block}
	defer catalogue.SetTestTable(
		&catalogue.Entry{Keyword: "allow"},
		&catalogue.Entry{Keyword: "allow unknown-clients"},
		&catalogue.Entry{Keyword: "failover peer"},
		&catalogue.Entry{Keyword: "not authoritative"},
		keyS, keyB,
	)()
	tests := []struct {
		words []string
		block bool
		want  string
		n     int
		ok    bool
	}{
		{[]string{"allow", "unknown-clients"}, false, "allow unknown-clients", 2, true},
		{[]string{"allow", "bootp"}, false, "allow", 1, true},
		{[]string{"failover", "peer", `"p"`}, false, "failover peer", 2, true},
		{[]string{"nonsense"}, false, "", 0, false},
	}
	for _, tc := range tests {
		e, n, ok := catalogue.Lookup(tc.words, tc.block)
		if ok != tc.ok || n != tc.n || (ok && e.Keyword != tc.want) {
			t.Errorf("Lookup(%q) = %v,%d,%v", tc.words, e, n, ok)
		}
	}
	s, _, ok1 := catalogue.Lookup([]string{"key", "k"}, false)
	b, _, ok2 := catalogue.Lookup([]string{"key", "k"}, true)
	if !ok1 || !ok2 || s != keyS || b != keyB || s == b {
		t.Errorf("key forms: %v %v", s, b)
	}
	if _, _, ok := catalogue.Lookup([]string{"allow"}, true); ok {
		t.Error("statement entry matched as block")
	}
	es := catalogue.Entries()
	for i := 1; i < len(es); i++ {
		if es[i-1].Keyword > es[i].Keyword {
			t.Error("Entries not sorted")
		}
	}
}

func TestRegisterDuplicatePanics(t *testing.T) {
	defer catalogue.SetTestTable(&catalogue.Entry{Keyword: "x"})()
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	catalogue.SetTestTable(&catalogue.Entry{Keyword: "x"}, &catalogue.Entry{Keyword: "x"})
}

func TestBlockScope(t *testing.T) {
	f, err := parser.Parse("subnet 192.0.2.0 netmask 255.255.255.0 { }\nfailover peer \"p\" { }\nif a = b { }\nfrobnicate { }\ndefine f(x) { }\n")
	if err != nil {
		t.Fatal(err)
	}
	var bs []*cst.Block
	for _, it := range f.Items {
		if b, ok := it.(*cst.Block); ok {
			bs = append(bs, b)
		}
	}
	if len(bs) != 5 {
		t.Fatalf("blocks = %d", len(bs))
	}
	if s, d, ok := catalogue.BlockScope(bs[0]); s != catalogue.Subnet || d || !ok {
		t.Errorf("subnet: %v %v %v", s, d, ok)
	}
	if s, d, ok := catalogue.BlockScope(bs[1]); s != catalogue.FailoverPeer || d || !ok {
		t.Errorf("failover: %v %v %v", s, d, ok)
	}
	if _, d, ok := catalogue.BlockScope(bs[2]); !d || !ok {
		t.Errorf("if: %v %v", d, ok)
	}
	if _, _, ok := catalogue.BlockScope(bs[3]); ok {
		t.Error("frobnicate ok")
	}
	if _, x, ok := catalogue.BlockScope(bs[4]); !x || !ok {
		t.Errorf("define: %v %v", x, ok)
	}
}

func TestScopeString(t *testing.T) {
	if got := (catalogue.Subnet | catalogue.Pool).String(); got != "subnet, pool" {
		t.Errorf("got %q", got)
	}
	if got := catalogue.FailoverPeer.String(); got != "failover-peer" {
		t.Errorf("got %q", got)
	}
}
