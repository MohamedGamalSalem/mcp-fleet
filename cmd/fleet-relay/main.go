package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/store"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		if err := serve(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "token":
		if err := tokenCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "enroll":
		if err := enrollCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "machine":
		if err := machineCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "version", "--version", "-version":
		fmt.Println(version.Version)
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `mcp-fleet relay %s

Usage:
  fleet-relay serve [--listen 127.0.0.1:8787] [--db data/fleet.db] [--tls-cert file] [--tls-key file]
  fleet-relay token create --name NAME --machines a,b|--machines '*'
  fleet-relay token list
  fleet-relay token revoke --name NAME
  fleet-relay enroll create --name MACHINE [--ttl 15m]
  fleet-relay machine list
  fleet-relay machine revoke --name MACHINE

Environment:
  FLEET_DB   default database path (otherwise ./data/fleet.db)

The relay stores token hashes, machine credentials hashes, and job metadata.
It does not store file contents or command output.
`, version.Version)
}

func defaultDB() string {
	if v := os.Getenv("FLEET_DB"); v != "" {
		return v
	}
	return filepath.Join("data", "fleet.db")
}

func openDB(path string) (*store.Store, error) {
	if path == "" {
		path = defaultDB()
	}
	return store.Open(path)
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fs.String("listen", "127.0.0.1:8787", "listen address")
	dbPath := fs.String("db", defaultDB(), "sqlite database path")
	cert := fs.String("tls-cert", "", "TLS certificate file")
	key := fs.String("tls-key", "", "TLS private key file")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*cert == "") != (*key == "") {
		return fmt.Errorf("tls-cert and tls-key must be set together")
	}
	st, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srv := relay.New(st, log)
	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shctx)
	}()
	if *cert == "" && relay.InsecureListen(*listen) {
		log.Error("TLS is off and the listen address is not loopback. Bearer tokens and enrollment codes will travel in cleartext. Bind to 127.0.0.1 or set --tls-cert and --tls-key. Put a reverse proxy such as Caddy in front before exposing this port.")
	}
	log.Info("relay listening", "addr", *listen, "mcp", "/mcp", "db", *dbPath)
	if *cert != "" {
		err = httpSrv.ListenAndServeTLS(*cert, *key)
	} else {
		err = httpSrv.ListenAndServe()
	}
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func tokenCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("token requires create, list, or revoke")
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("token create", flag.ContinueOnError)
		name := fs.String("name", "", "client name")
		machines := fs.String("machines", "", "comma-separated machine names, or *")
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *name == "" || *machines == "" {
			return fmt.Errorf("--name and --machines are required")
		}
		st, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		raw, tok, err := st.CreateToken(*name, splitList(*machines))
		if err != nil {
			return err
		}
		fmt.Printf("client token: %s\nname: %s\nmachines: %s\n\nThis token is shown once. The relay stores only its SHA-256 hash.\nSend it as: Authorization: Bearer %s\n", raw, tok.Name, strings.Join(tok.Machines, ","), raw)
		return nil
	case "list":
		fs := flag.NewFlagSet("token list", flag.ContinueOnError)
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		st, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		list, err := st.ListTokens()
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println("(no tokens)")
			return nil
		}
		for _, tok := range list {
			state := "active"
			if tok.RevokedAt != nil {
				state = "revoked"
			}
			fmt.Printf("%s\t%s\t%s\t%s\n", tok.Name, state, strings.Join(tok.Machines, ","), tok.ID)
		}
		return nil
	case "revoke":
		fs := flag.NewFlagSet("token revoke", flag.ContinueOnError)
		name := fs.String("name", "", "client name")
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *name == "" {
			return fmt.Errorf("--name is required")
		}
		st, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		if err := st.RevokeToken(*name); err != nil {
			return err
		}
		fmt.Printf("revoked %s\n", *name)
		return nil
	default:
		return fmt.Errorf("unknown token command %q", args[0])
	}
}

func enrollCmd(args []string) error {
	if len(args) == 0 || args[0] != "create" {
		return fmt.Errorf("enroll requires create")
	}
	fs := flag.NewFlagSet("enroll create", flag.ContinueOnError)
	name := fs.String("name", "", "machine name")
	ttl := fs.Duration("ttl", 15*time.Minute, "code lifetime")
	dbPath := fs.String("db", defaultDB(), "sqlite database path")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *name == "" {
		return fmt.Errorf("--name is required")
	}
	st, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	code, err := st.CreateEnrollment(*name, *ttl)
	if err != nil {
		return err
	}
	fmt.Printf("enrollment code: %s\nmachine name: %s\nexpires in: %s\n\nGive this code to: fleet-agent enroll --relay <url> --code %s --name %s\nThe code works once.\n", code, *name, ttl.String(), code, *name)
	return nil
}

func machineCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("machine requires list or revoke")
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("machine list", flag.ContinueOnError)
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		st, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		list, err := st.ListMachines()
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println("(no machines)")
			return nil
		}
		for _, m := range list {
			state := "active"
			if m.RevokedAt != nil {
				state = "revoked"
			}
			seen := ""
			if m.LastSeen != nil {
				seen = m.LastSeen.Format(time.RFC3339)
			}
			fmt.Printf("%s\t%s\t%s/%s\t%s\tlast_seen=%s\n", m.Name, state, m.OS, m.Arch, m.Hostname, seen)
		}
		return nil
	case "revoke":
		fs := flag.NewFlagSet("machine revoke", flag.ContinueOnError)
		name := fs.String("name", "", "machine name")
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *name == "" {
			return fmt.Errorf("--name is required")
		}
		st, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		if err := st.RevokeMachine(*name); err != nil {
			return err
		}
		fmt.Printf("revoked %s\nThe running relay drops the socket on the next heartbeat or tool call.\n", *name)
		return nil
	default:
		return fmt.Errorf("unknown machine command %q", args[0])
	}
}

func splitList(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
