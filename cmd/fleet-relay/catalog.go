package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/relay"
)

func catalogCmd(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("catalog requires list, search, hide, show, alias, or unalias")
	}
	switch args[0] {
	case "list":
		return catalogList(args[1:])
	case "search":
		return catalogSearch(args[1:])
	case "hide":
		return catalogHide(args[1:])
	case "show":
		return catalogShow(args[1:])
	case "alias":
		return catalogAlias(args[1:])
	case "unalias":
		return catalogUnalias(args[1:])
	default:
		return fmt.Errorf("unknown catalog command %q", args[0])
	}
}

func catalogFlags(name string, args []string) (path, query, tool, as string, err error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	dbPath := fs.String("db", defaultDB(), "sqlite database path; catalog.json beside it is the default file")
	file := fs.String("file", "", "catalog file")
	q := fs.String("query", "", "text matched against the tool name and description")
	n := fs.String("name", "", "catalog tool name")
	alias := fs.String("as", "", "name the client calls")
	fs.SetOutput(os.Stderr)
	if err = fs.Parse(args); err != nil {
		return "", "", "", "", err
	}
	path = *file
	if path == "" {
		path = relay.DefaultCatalogPath(*dbPath)
	}
	return path, *q, *n, *alias, nil
}

func catalogList(args []string) error {
	path, _, _, _, err := catalogFlags("catalog list", args)
	if err != nil {
		return err
	}
	file, err := relay.LoadCatalogFile(path)
	if err != nil {
		return err
	}
	rows, err := file.Rows()
	if err != nil {
		return err
	}
	for _, row := range rows {
		fmt.Printf("%s\t%s\t%s\t%s\n", row.State, row.Name, row.Target, row.Description)
	}
	return nil
}

func catalogSearch(args []string) error {
	path, query, _, _, err := catalogFlags("catalog search", args)
	if err != nil {
		return err
	}
	if strings.TrimSpace(query) == "" {
		return fmt.Errorf("--query is required")
	}
	file, err := relay.LoadCatalogFile(path)
	if err != nil {
		return err
	}
	rows, err := file.SearchRows(query)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Println("(no tools)")
		return nil
	}
	for _, row := range rows {
		fmt.Printf("%s\t%s\t%s\t%s\n", row.State, row.Name, row.Target, row.Description)
	}
	return nil
}

func catalogHide(args []string) error {
	path, _, name, _, err := catalogFlags("catalog hide", args)
	if err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("--name is required")
	}
	return mutateCatalog(path, func(file *relay.CatalogFile) error {
		return file.HideTool(name)
	})
}

func catalogShow(args []string) error {
	path, _, name, _, err := catalogFlags("catalog show", args)
	if err != nil {
		return err
	}
	if name == "" {
		return fmt.Errorf("--name is required")
	}
	return mutateCatalog(path, func(file *relay.CatalogFile) error {
		return file.ShowTool(name)
	})
}

func catalogAlias(args []string) error {
	path, _, name, as, err := catalogFlags("catalog alias", args)
	if err != nil {
		return err
	}
	if name == "" || as == "" {
		return fmt.Errorf("--name and --as are required")
	}
	return mutateCatalog(path, func(file *relay.CatalogFile) error {
		return file.SetAlias(as, name)
	})
}

func catalogUnalias(args []string) error {
	path, _, _, as, err := catalogFlags("catalog unalias", args)
	if err != nil {
		return err
	}
	if as == "" {
		return fmt.Errorf("--as is required")
	}
	return mutateCatalog(path, func(file *relay.CatalogFile) error {
		return file.ClearAlias(as)
	})
}

func mutateCatalog(path string, edit func(*relay.CatalogFile) error) error {
	file, err := relay.LoadCatalogFile(path)
	if err != nil {
		return err
	}
	if err := edit(&file); err != nil {
		return err
	}
	if err := file.Save(path); err != nil {
		return err
	}
	fmt.Printf("wrote %s\nRestart fleet-relay serve to apply.\n", path)
	return nil
}
