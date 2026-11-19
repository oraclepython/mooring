package dhcpdtest_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/dhcpdtest"
)

func TestRealFilesAcceptedByDhcpd(t *testing.T) {
	if !dhcpdtest.Enabled() {
		t.Skip("set MOORING_DHCPD=1 to run the real dhcpd -t harness")
	}
	dir := t.TempDir()
	for _, name := range []string{"ns10-anon.conf", "features.conf"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "conf", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.conf"), []byte("host h { authoritative; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := dhcpdtest.Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"ns10-anon.conf": true, "features.conf": true, "broken.conf": false}
	for k, w := range want {
		if g, ok := got[k]; !ok || g != w {
			t.Errorf("%s: accepted=%v (present=%v), want %v", k, g, ok, w)
		}
	}
}
