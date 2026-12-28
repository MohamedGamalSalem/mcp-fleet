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

	"github.com/MohamedGamalSalem/mcp-fleet/internal/desktop"
	"github.com/MohamedGamalSalem/mcp-fleet/internal/oauth"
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
	case "install":
		if len(os.Args) > 3 || (len(os.Args) == 3 && os.Args[2] != "--open") {
			fmt.Fprintln(os.Stderr, "usage: fleet-relay install [--open]")
			os.Exit(2)
		}
		dir, err := desktop.Install()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Could not install Fleet: %v\nYou can still use Start Fleet from the extracted folder.\n", err)
			os.Exit(1)
		}
		fmt.Printf("Fleet installed for this user in %s\nOpen Start Fleet next time.\n", dir)
		if len(os.Args) == 3 {
			if err := quickstart([]string{"--open"}); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	case "quickstart":
		if err := quickstart(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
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
	case "devices":
		if err := devicesCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "machine":
		if err := machineCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "oauth":
		if err := oauthCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "audit":
		if err := auditCmd(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "catalog":
		if err := catalogCmd(os.Args[2:]); err != nil {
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
  fleet-relay install [--open]
  fleet-relay quickstart [--open] [--root DIR] [--port 8787] [--report-system]
  fleet-relay serve [--listen 127.0.0.1:8787] [--db data/fleet.db] [--catalog data/catalog.json] [--public-url https://host] [--tls-cert file] [--tls-key file] [--client-ca file] [--allow CIDR]
  fleet-relay token create --name NAME --machines a,b|--machines '*' [--ttl 24h] [--grant machine=read,git]
  fleet-relay token list
  fleet-relay token revoke --name NAME
  fleet-relay enroll create --name MACHINE [--ttl 15m]
  fleet-relay machine list
  fleet-relay machine revoke --name MACHINE
  fleet-relay devices list
  fleet-relay devices approve CODE
  fleet-relay devices revoke --name MACHINE
  fleet-relay oauth code [--ttl 15m] [--db PATH]
  fleet-relay oauth client list
  fleet-relay oauth client revoke --id CLIENT
  fleet-relay oauth grant list
  fleet-relay oauth grant revoke --id TOKEN_ID
  fleet-relay audit list [--limit 50] [--tool NAME] [--machine NAME]
  fleet-relay catalog list [--file data/catalog.json]
  fleet-relay catalog search --query TEXT [--file data/catalog.json]
  fleet-relay catalog hide --name TOOL [--file data/catalog.json]
  fleet-relay catalog show --name TOOL [--file data/catalog.json]
  fleet-relay catalog alias --name TOOL --as ALIAS [--file data/catalog.json]
  fleet-relay catalog unalias --as ALIAS [--file data/catalog.json]

Quickstart runs a read-only agent and relay together on this computer.
Start with the sample folder or choose one existing project with --root.

Environment:
  FLEET_DB   default database path (otherwise ./data/fleet.db)

Without --db or FLEET_DB, oauth code first checks the running Linux
fleet-relay.service. Run it as the service user.

The relay stores token hashes, machine credentials hashes, job metadata, and a
redacted audit log of tool calls. It does not store file contents, command
output, or raw tokens.

catalog.json next to the database hides tools and adds aliases. Restart serve
after changing it. search_tools is what a client calls. catalog search also
lists hidden tools. An alias is audited under the catalog tool it calls.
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
	clientCA := fs.String("client-ca", "", "PEM CA that must sign the client certificate")
	publicURL := fs.String("public-url", "", "origin clients use, such as https://fleet.example.com")
	var allow []string
	fs.Func("allow", "source IP or CIDR that may connect (repeatable; omit to allow every source)", func(v string) error {
		allow = append(allow, v)
		return nil
	})
	catalogPath := fs.String("catalog", "", "tool catalog file; default is catalog.json next to the database")
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if (*cert == "") != (*key == "") {
		return fmt.Errorf("tls-cert and tls-key must be set together")
	}
	if *clientCA != "" && *cert == "" {
		return fmt.Errorf("client-ca requires tls-cert and tls-key")
	}
	st, err := openDB(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	catPath := *catalogPath
	if catPath == "" {
		catPath = relay.DefaultCatalogPath(*dbPath)
	}
	catalogFile, err := relay.LoadCatalogFile(catPath)
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	srv, err := relay.NewWithCatalog(st, log, catalogFile)
	if err != nil {
		return err
	}
	if catalogFile.Active() {
		log.Info("tool catalog", "path", catPath, "hidden", len(catalogFile.Hide), "aliases", len(catalogFile.Alias))
	}
	srv.PublicURL = strings.TrimRight(*publicURL, "/")
	allowed, err := relay.ParseAllowList(allow)
	if err != nil {
		return err
	}
	srv.Allow = allowed
	tlsCfg, err := relay.ServerTLS(*cert, *key, *clientCA)
	if err != nil {
		return err
	}
	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         tlsCfg,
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
	if len(allow) > 0 {
		log.Info("source allow list", "entries", strings.Join(allow, ","))
	}
	if *clientCA != "" {
		log.Info("client certificates required", "ca", *clientCA)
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
		ttl := fs.Duration("ttl", 0, "optional lifetime; 0 means no expiry")
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		var grants []string
		fs.Func("grant", "machine=read,write,shell,git,transfer,browser,computer (repeatable; omit for every capability)", func(v string) error {
			grants = append(grants, v)
			return nil
		})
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
		caps := map[string][]string{}
		for _, spec := range grants {
			machine, list, err := oauth.ParseGrantSpec(spec)
			if err != nil {
				return err
			}
			caps[machine] = list
		}
		capsJSON, err := oauth.GrantsJSON(caps)
		if err != nil {
			return err
		}
		raw, tok, err := st.CreateTokenGrants(*name, splitList(*machines), *ttl, capsJSON)
		if err != nil {
			return err
		}
		fmt.Printf("client token: %s\nname: %s\nmachines: %s\n", raw, tok.Name, strings.Join(tok.Machines, ","))
		if tok.ExpiresAt != nil {
			fmt.Printf("expires: %s\n", tok.ExpiresAt.Format(time.RFC3339))
		}
		if tok.Capabilities != "" {
			fmt.Printf("capabilities: %s\n", tok.Capabilities)
		} else {
			fmt.Printf("capabilities: all\n")
		}
		fmt.Printf("\nThis token is shown once. The relay stores only its SHA-256 hash.\nSend it as: Authorization: Bearer %s\n", raw)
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

func devicesCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("devices requires list, approve, or revoke")
	}
	switch args[0] {
	case "list":
		return machineCmd(append([]string{"list"}, args[1:]...))
	case "revoke":
		return machineCmd(append([]string{"revoke"}, args[1:]...))
	case "approve":
		fs := flag.NewFlagSet("devices approve", flag.ContinueOnError)
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return fmt.Errorf("devices approve requires the pairing code")
		}
		st, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		id, err := st.ApprovePairing(fs.Arg(0))
		if err != nil {
			return err
		}
		fmt.Printf("approved %s\n", id)
		return nil
	default:
		return fmt.Errorf("unknown devices command %q", args[0])
	}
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
		fmt.Printf("revoked %s\nThe running relay drops the socket within a second.\n", *name)
		return nil
	default:
		return fmt.Errorf("unknown machine command %q", args[0])
	}
}

func openApprovalDB(path string) (*store.Store, error) {
	if path == "" {
		path = os.Getenv("FLEET_DB")
	}
	if path != "" {
		return openDB(path)
	}
	path, err := serviceDB()
	if err != nil {
		return nil, err
	}
	if path == "" {
		path = defaultDB()
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("cannot find the relay database: %w. Specify --db or set FLEET_DB", err)
	}
	return openDB(path)
}

func oauthCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("oauth requires code, client, or grant")
	}
	switch args[0] {
	case "code":
		fs := flag.NewFlagSet("oauth code", flag.ContinueOnError)
		ttl := fs.Duration("ttl", 15*time.Minute, "code lifetime")
		dbPath := fs.String("db", "", "sqlite database path (overrides FLEET_DB and service discovery)")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		st, err := openApprovalDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		code, err := st.CreateApproval(*ttl)
		if err != nil {
			return err
		}
		fmt.Printf("approval code: %s\nexpires in: %s\n\nType this code on the relay's approval page. It works once.\n", code, ttl.String())
		return nil
	case "client":
		return oauthClientCmd(args[1:])
	case "grant":
		return oauthGrantCmd(args[1:])
	default:
		return fmt.Errorf("unknown oauth command %q", args[0])
	}
}

func oauthClientCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("oauth client requires list or revoke")
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("oauth client list", flag.ContinueOnError)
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
		list, err := st.ListOAuthClients()
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println("(no oauth clients)")
			return nil
		}
		for _, c := range list {
			state := "active"
			if c.RevokedAt != nil {
				state = "revoked"
			}
			fmt.Printf("%s\t%s\t%s\t%s\n", c.ID, state, c.Name, strings.Join(c.Redirects, ","))
		}
		return nil
	case "revoke":
		fs := flag.NewFlagSet("oauth client revoke", flag.ContinueOnError)
		id := fs.String("id", "", "client id")
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id == "" {
			return fmt.Errorf("--id is required")
		}
		st, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		if err := st.RevokeOAuthClient(*id); err != nil {
			return err
		}
		fmt.Printf("revoked client %s and its grants\n", *id)
		return nil
	default:
		return fmt.Errorf("unknown oauth client command %q", args[0])
	}
}

func oauthGrantCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("oauth grant requires list or revoke")
	}
	switch args[0] {
	case "list":
		fs := flag.NewFlagSet("oauth grant list", flag.ContinueOnError)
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
		list, err := st.ListGrants()
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println("(no oauth grants)")
			return nil
		}
		for _, tok := range list {
			state := "active"
			if tok.RevokedAt != nil {
				state = "revoked"
			}
			exp := ""
			if tok.ExpiresAt != nil {
				exp = tok.ExpiresAt.Format(time.RFC3339)
			}
			fmt.Printf("%s\t%s\t%s\t%s\texpires=%s\tcaps=%s\n", tok.ID, state, tok.ClientID, strings.Join(tok.Machines, ","), exp, tok.Capabilities)
		}
		return nil
	case "revoke":
		fs := flag.NewFlagSet("oauth grant revoke", flag.ContinueOnError)
		id := fs.String("id", "", "access token id")
		dbPath := fs.String("db", defaultDB(), "sqlite database path")
		fs.SetOutput(os.Stderr)
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *id == "" {
			return fmt.Errorf("--id is required")
		}
		st, err := openDB(*dbPath)
		if err != nil {
			return err
		}
		defer st.Close()
		if err := st.RevokeGrant(*id); err != nil {
			return err
		}
		fmt.Printf("revoked grant %s\n", *id)
		return nil
	default:
		return fmt.Errorf("unknown oauth grant command %q", args[0])
	}
}

func auditCmd(args []string) error {
	if len(args) == 0 || args[0] != "list" {
		return fmt.Errorf("audit requires list")
	}
	fs := flag.NewFlagSet("audit list", flag.ContinueOnError)
	limit := fs.Int("limit", 50, "maximum rows, newest first")
	tool := fs.String("tool", "", "tool name")
	machine := fs.String("machine", "", "machine name")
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
	list, err := st.ListAudit(store.AuditFilter{Tool: *tool, Machine: *machine, Limit: *limit})
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Println("(no audit events)")
		return nil
	}
	for _, ev := range list {
		state := "ok"
		if !ev.OK {
			state = "error=" + ev.Error
		}
		fmt.Printf("%s\ttoken=%s\tmachine=%s\ttool=%s\t%s\targs=%s\n",
			ev.CreatedAt.UTC().Format(time.RFC3339), ev.TokenName, ev.Machine, ev.Tool, state, ev.Args)
	}
	return nil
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
