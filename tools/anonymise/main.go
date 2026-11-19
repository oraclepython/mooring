// Command anonymise writes an anonymised copy of a dhcpd.conf for use as a
// test fixture.
//
// Usage:
//
//	go run ./tools/anonymise -domain <site domain> <in> <out>
//
// It re-parses its output and checks the round trip before writing, and
// exits non-zero without writing on any failure. It never prints file
// content.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/oraclepython/mooring/internal/conf/cst"
	"github.com/oraclepython/mooring/internal/conf/parser"
)

func main() {
	domain := flag.String("domain", "", "site domain to replace with example.net (required)")
	flag.Parse()
	if *domain == "" || flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: anonymise -domain <site domain> <in> <out>")
		os.Exit(2)
	}
	if err := run(*domain, flag.Arg(0), flag.Arg(1)); err != nil {
		fmt.Fprintln(os.Stderr, "anonymise:", err)
		os.Exit(1)
	}
}

func run(domain, in, out string) error {
	b, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	anon, err := Anonymise(string(b), domain)
	if err != nil {
		return fmt.Errorf("input: %w", err)
	}
	f, err := parser.Parse(anon)
	if err != nil {
		return fmt.Errorf("output does not parse: %w", err)
	}
	if cst.Print(f) != anon {
		return fmt.Errorf("output does not round-trip")
	}
	return os.WriteFile(out, []byte(anon), 0o644)
}
