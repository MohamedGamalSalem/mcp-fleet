package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// aliasName matches the tool names in Catalog: a short lowercase identifier.
var aliasName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// CatalogFile is the operator's tool catalog. It lives next to the database
// unless serve is given another path. A missing file shows every tool under
// its catalog name.
type CatalogFile struct {
	Hide  []string          `json:"hide,omitempty"`
	Alias map[string]string `json:"alias,omitempty"`
}

// ToolHit is one tool a client can call.
type ToolHit struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	AliasOf     string `json:"alias_of,omitempty"`
}

// CatalogPolicy is a validated catalog. The canonical name is what handlers
// and the audit log use. Aliases are extra names for the same handler.
type CatalogPolicy struct {
	hidden map[string]bool
	alias  map[string]string
}

type offeredTool struct {
	Name        string
	Description string
	Canonical   string
	AliasOf     string
}

// DefaultCatalogPath is catalog.json in the database file's directory.
func DefaultCatalogPath(dbPath string) string {
	return filepath.Join(filepath.Dir(dbPath), "catalog.json")
}

// LoadCatalogFile reads a catalog. A missing file is an empty catalog.
func LoadCatalogFile(path string) (CatalogFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return CatalogFile{}, nil
		}
		return CatalogFile{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var file CatalogFile
	if err := dec.Decode(&file); err != nil {
		return CatalogFile{}, fmt.Errorf("catalog %s: %w", path, err)
	}
	return file, nil
}

// Save writes the catalog atomically and keeps it private to the owner.
func (f CatalogFile) Save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(f.normalized(), "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".catalog-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// Active reports whether the file hides or renames anything.
func (f CatalogFile) Active() bool {
	return len(f.Hide) > 0 || len(f.Alias) > 0
}

// Policy validates the file and returns the view the server registers.
func (f CatalogFile) Policy() (CatalogPolicy, error) {
	known := catalogByName()
	hidden := map[string]bool{}
	for _, name := range f.Hide {
		name = strings.TrimSpace(name)
		if _, ok := known[name]; !ok {
			return CatalogPolicy{}, fmt.Errorf("cannot hide unknown tool %q", name)
		}
		if hidden[name] {
			return CatalogPolicy{}, fmt.Errorf("tool %q is hidden more than once", name)
		}
		hidden[name] = true
	}
	alias := map[string]string{}
	for name, target := range f.Alias {
		name = strings.TrimSpace(name)
		target = strings.TrimSpace(target)
		if !aliasName.MatchString(name) {
			return CatalogPolicy{}, fmt.Errorf("alias %q must match %s", name, aliasName.String())
		}
		if _, ok := known[name]; ok {
			return CatalogPolicy{}, fmt.Errorf("alias %q is already a tool name", name)
		}
		if _, ok := known[target]; !ok {
			return CatalogPolicy{}, fmt.Errorf("alias %q targets unknown tool %q", name, target)
		}
		if prev, ok := alias[name]; ok && prev != target {
			return CatalogPolicy{}, fmt.Errorf("alias %q is already used", name)
		}
		alias[name] = target
	}
	return CatalogPolicy{hidden: hidden, alias: alias}, nil
}

func (f CatalogFile) normalized() CatalogFile {
	out := CatalogFile{}
	seen := map[string]bool{}
	for _, name := range f.Hide {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out.Hide = append(out.Hide, name)
	}
	sort.Strings(out.Hide)
	if len(f.Alias) > 0 {
		out.Alias = map[string]string{}
		for name, target := range f.Alias {
			out.Alias[strings.TrimSpace(name)] = strings.TrimSpace(target)
		}
	}
	return out
}

func (p CatalogPolicy) canonical(name string) string {
	if target, ok := p.alias[name]; ok {
		return target
	}
	return name
}

func (p CatalogPolicy) offered() []offeredTool {
	var out []offeredTool
	for _, doc := range Catalog() {
		if !p.hidden[doc.Name] {
			out = append(out, offeredTool{
				Name:        doc.Name,
				Description: doc.Description,
				Canonical:   doc.Name,
			})
		}
		var aliases []string
		for alias, target := range p.alias {
			if target == doc.Name {
				aliases = append(aliases, alias)
			}
		}
		sort.Strings(aliases)
		for _, alias := range aliases {
			out = append(out, offeredTool{
				Name:        alias,
				Description: "Alias of " + doc.Name + ". " + doc.Description,
				Canonical:   doc.Name,
				AliasOf:     doc.Name,
			})
		}
	}
	return out
}

func (p CatalogPolicy) search(query string) []ToolHit {
	q := strings.ToLower(strings.TrimSpace(query))
	var hits []ToolHit
	for _, tool := range p.offered() {
		blob := strings.ToLower(tool.Name + " " + tool.Description + " " + tool.Canonical)
		if q != "" && !strings.Contains(blob, q) {
			continue
		}
		hits = append(hits, ToolHit{
			Name:        tool.Name,
			Description: tool.Description,
			AliasOf:     tool.AliasOf,
		})
	}
	return hits
}

// HideTool records a catalog tool as hidden.
func (f *CatalogFile) HideTool(name string) error {
	name = strings.TrimSpace(name)
	for _, have := range f.Hide {
		if strings.TrimSpace(have) == name {
			return f.check()
		}
	}
	prev := append([]string(nil), f.Hide...)
	f.Hide = append(f.Hide, name)
	if err := f.check(); err != nil {
		f.Hide = prev
		return err
	}
	return nil
}

// ShowTool removes a tool from the hidden list.
func (f *CatalogFile) ShowTool(name string) error {
	name = strings.TrimSpace(name)
	var next []string
	found := false
	for _, have := range f.Hide {
		if strings.TrimSpace(have) == name {
			found = true
			continue
		}
		next = append(next, have)
	}
	if !found {
		return fmt.Errorf("tool %q is not hidden", name)
	}
	f.Hide = next
	return f.check()
}

// SetAlias makes as call the same handler as the catalog tool target.
func (f *CatalogFile) SetAlias(as, target string) error {
	if f.Alias == nil {
		f.Alias = map[string]string{}
	}
	as = strings.TrimSpace(as)
	prev, had := f.Alias[as]
	f.Alias[as] = strings.TrimSpace(target)
	if err := f.check(); err != nil {
		if had {
			f.Alias[as] = prev
		} else {
			delete(f.Alias, as)
		}
		if len(f.Alias) == 0 {
			f.Alias = nil
		}
		return err
	}
	return nil
}

// ClearAlias removes one alias.
func (f *CatalogFile) ClearAlias(as string) error {
	as = strings.TrimSpace(as)
	if _, ok := f.Alias[as]; !ok {
		return fmt.Errorf("alias %q is not set", as)
	}
	delete(f.Alias, as)
	if len(f.Alias) == 0 {
		f.Alias = nil
	}
	return f.check()
}

func (f CatalogFile) check() error {
	_, err := f.Policy()
	return err
}

// CatalogRows is the operator view, including hidden tools.
func (f CatalogFile) Rows() ([]CatalogRow, error) {
	policy, err := f.Policy()
	if err != nil {
		return nil, err
	}
	var rows []CatalogRow
	for _, doc := range Catalog() {
		state := "visible"
		if policy.hidden[doc.Name] {
			state = "hidden"
		}
		rows = append(rows, CatalogRow{
			State:       state,
			Name:        doc.Name,
			Description: doc.Description,
		})
		var aliases []string
		for alias, target := range policy.alias {
			if target == doc.Name {
				aliases = append(aliases, alias)
			}
		}
		sort.Strings(aliases)
		for _, alias := range aliases {
			rows = append(rows, CatalogRow{
				State:       "alias",
				Name:        alias,
				Target:      doc.Name,
				Description: doc.Description,
			})
		}
	}
	return rows, nil
}

// CatalogRow is one line of `fleet-relay catalog list`.
type CatalogRow struct {
	State       string
	Name        string
	Target      string
	Description string
}

// SearchRows is the operator search. Hidden tools are included.
func (f CatalogFile) SearchRows(query string) ([]CatalogRow, error) {
	rows, err := f.Rows()
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return rows, nil
	}
	var out []CatalogRow
	for _, row := range rows {
		blob := strings.ToLower(row.Name + " " + row.Target + " " + row.Description)
		if strings.Contains(blob, q) {
			out = append(out, row)
		}
	}
	return out, nil
}
