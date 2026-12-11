package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/oraclepython/mooring/internal/api"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/dnsrec"
	"github.com/oraclepython/mooring/internal/store"
)

// dnsProbe tries an AXFR of every zone block of the applied config with the
// zone's key, to learn whether the primary allows it. Read-only; it prints
// one outcome line per zone and never a record or a secret.
func dnsProbe(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	data := "/data"
	if v := getenv("MOORING_DATA"); v != "" {
		data = v
	}
	fs := flag.NewFlagSet("dns-probe", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&data, "data", data, "data directory (MOORING_DATA)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("unexpected argument " + fs.Arg(0))
	}
	pc, err := api.LoadConfig(nil, func(k string) string {
		if k == "MOORING_DNS_PORT" {
			return getenv(k)
		}
		return ""
	})
	if err != nil {
		return err
	}
	port := pc.DNSPort
	st, err := store.Open(ctx, data)
	if err != nil {
		return err
	}
	defer st.Close()
	d, err := st.Draft(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("nothing imported: import a dhcpd.conf first")
	}
	if err != nil {
		return err
	}
	rev, err := st.Revision(ctx, d.BaseID)
	if err != nil {
		return err
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		return fmt.Errorf("decode applied config: %w", err)
	}
	zones := semantic.DNSZones(m)
	if len(zones) == 0 {
		_, err := fmt.Fprintln(stdout, "no zone blocks in the applied config")
		return err
	}
	failed := 0
	for _, z := range zones {
		var outcome string
		key, err := dnsrec.ZoneKey(m, z.KeyName)
		if err == nil {
			c := &dnsclient.Client{Server: z.Primary, Port: port, Key: key, Timeout: 10 * time.Second}
			var recs []dnsclient.Record
			if recs, err = c.Transfer(ctx, z.Name); err == nil {
				var a, ptr int
				for _, r := range recs {
					if r.Type == "A" {
						a++
					} else if r.Type == "PTR" {
						ptr++
					}
				}
				outcome = fmt.Sprintf("ok, %d A, %d PTR", a, ptr)
			}
		}
		if err != nil {
			failed++
			outcome = err.Error()
		}
		if _, werr := fmt.Fprintf(stdout, "zone %s server %s: %s\n", z.Name, z.Primary, outcome); werr != nil {
			return werr
		}
	}
	if failed > 0 {
		return fmt.Errorf("dns-probe: %d of %d zones failed", failed, len(zones))
	}
	return nil
}
