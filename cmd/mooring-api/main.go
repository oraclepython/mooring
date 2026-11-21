// Command mooring-api runs the Mooring API server and manages its bearer
// token.
//
// Usage:
//
//	mooring-api serve [-listen addr] [-data dir] [-tls-hosts h1,h2]
//	mooring-api token create [-data dir]
//
// Settings fall back to MOORING_LISTEN, MOORING_DATA and MOORING_TLS_HOSTS,
// then to ":8443" and "/data". serve logs JSON to stdout, including the
// listen address and the certificate fingerprint for clients to pin.
// token create prints the new token, once, as the only line on stdout; its
// log goes to stderr.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/api"
	_ "github.com/oraclepython/mooring/internal/conf/semantic" // registers the import analyzer
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

const usage = "usage: mooring-api serve [flags] | mooring-api token create [flags]"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mooring-api:", err)
		os.Exit(1)
	}
}

// run dispatches the subcommand in args until ctx is done.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	switch {
	case len(args) >= 1 && args[0] == "serve":
		return serve(ctx, args[1:], getenv, stdout)
	case len(args) >= 2 && args[0] == "token" && args[1] == "create":
		return tokenCreate(ctx, args[2:], getenv, stdout, stderr)
	}
	return errors.New(usage)
}

func tokenCreate(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	cfg, err := api.LoadConfig(args, getenv)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	id, tok, err := st.TokenCreate(ctx)
	if err != nil {
		return err
	}
	slog.New(slog.NewJSONHandler(stderr, nil)).Info("token created", "token_id", id)
	_, err = fmt.Fprintln(stdout, tok)
	return err
}

func serve(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	cfg, err := api.LoadConfig(args, getenv)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stdout, nil))
	st, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	cert, fingerprint, err := api.EnsureCert(cfg.DataDir, cfg.TLSHosts)
	if err != nil {
		return err
	}
	for _, w := range api.CheckCert(cfg.DataDir, cert, cfg.TLSHosts, time.Now()) {
		log.Warn("tls: " + w)
	}
	handler := api.NewServer(cfg, st, &draft.Pipeline{Store: st}, log)
	handler.RegisterRead()
	handler.RegisterGlobal()
	handler.RegisterReservations()
	handler.RegisterBatch()
	handler.RegisterOpenAPI()
	srv := &http.Server{
		Handler:           handler,
		TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          api.ErrorLog(log),
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	log.Info("listening", "addr", ln.Addr().String(), "fingerprint", fingerprint)
	errc := make(chan error, 1)
	go func() { errc <- srv.ServeTLS(ln, "", "") }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("stopped")
	return nil
}
