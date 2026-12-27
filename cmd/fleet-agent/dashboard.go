package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/desktop"
)

func dashboard(args []string, in io.Reader, out io.Writer, open func(string) error) error {
	fs := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	config := fs.String("config", "", "agent configuration path")
	relay := fs.String("relay", "", "trusted HTTPS relay address")
	printOnly := fs.Bool("print", false, "print the address instead of opening a browser")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 || (*config != "" && *relay != "") {
		return errors.New("usage: fleet-agent dashboard [--config PATH | --relay URL] [--print]")
	}
	address := *relay
	if address == "" {
		path, err := configPath(*config)
		if err != nil {
			return err
		}
		file, err := os.Open(path)
		if err == nil {
			defer file.Close()
			var cfg struct {
				RelayURL string `json:"relay_url"`
			}
			if json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&cfg) != nil || cfg.RelayURL == "" {
				return errors.New("could not read the saved relay address. Use --relay with your dashboard URL")
			}
			address = cfg.RelayURL
		} else if *config != "" || *printOnly || (!os.IsNotExist(err) && !os.IsPermission(err)) {
			return errors.New("no readable agent settings. Use --relay with your dashboard URL")
		} else {
			fmt.Fprintln(out, "Fleet Dashboard opens your existing relay. Bookmark the page to skip this prompt next time.")
			fmt.Fprint(out, "Paste your trusted HTTPS dashboard or MCP address and press Enter: ")
			scanner := bufio.NewScanner(in)
			if !scanner.Scan() {
				return errors.New("no dashboard address entered")
			}
			address = scanner.Text()
		}
	}
	target, err := desktop.DashboardURL(address)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, target)
	if *printOnly {
		return nil
	}
	if err = open(target); err != nil {
		return errors.New("open the address above in a browser connected to your private network")
	}
	return nil
}
