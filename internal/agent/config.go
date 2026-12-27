package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// Config is the on-disk agent configuration. The machine credential is a
// secret; the file is written with mode 0600.
type Config struct {
	RelayURL               string   `json:"relay_url"`
	Name                   string   `json:"name"`
	MachineID              string   `json:"machine_id"`
	Credential             string   `json:"credential"`
	AllowedRoots           []string `json:"allowed_roots"`
	Denylist               []string `json:"denylist,omitempty"`
	ReadOnly               bool     `json:"read_only,omitempty"`
	RequireApproval        bool     `json:"require_approval"`
	DisableDefaultDenylist bool     `json:"disable_default_denylist,omitempty"`
	TLSCert                string   `json:"tls_cert,omitempty"`
	TLSKey                 string   `json:"tls_key,omitempty"`
	TLSCA                  string   `json:"tls_ca,omitempty"`
	// DockerSandbox runs run_command and start_job in a container.
	DockerSandbox bool   `json:"docker_sandbox,omitempty"`
	DockerImage   string `json:"docker_image,omitempty"`
	DockerNetwork string `json:"docker_network,omitempty"`
	// KeepAwake nil means on. Set false to let the machine sleep during jobs.
	KeepAwake *bool `json:"keep_awake,omitempty"`
	// BrowserOrigins is the allow-list of http/https origins for the browser tool.
	// Empty disables the browser tool. Separate from allowed_roots.
	BrowserOrigins []string `json:"browser_origins,omitempty"`
	// ComputerUse enables desktop screenshots and input events on macOS and Windows.
	// Off by default.
	ComputerUse bool `json:"computer_use,omitempty"`
	// ReportSystem enables non-identifying system telemetry on heartbeats.
	ReportSystem bool `json:"report_system,omitempty"`
	// DashboardTerminal requires a local, explicit --dashboard-terminal for
	// each run. Neither a pairing response nor a config edit can turn it on.
	DashboardTerminal bool `json:"-"`
	// StatusPath is where the process writes connection status for the tray.
	// It is not stored in the config file.
	StatusPath string `json:"-"`
}

func (c Config) docker(roots []string) (*Docker, error) {
	if !c.DockerSandbox {
		return nil, nil
	}
	image := c.DockerImage
	if image == "" {
		image = defaultDockerImage
	}
	network := c.DockerNetwork
	if network == "" {
		network = "none"
	}
	d := &Docker{Image: image, Network: network, Roots: roots}
	if err := d.validate(); err != nil {
		return nil, err
	}
	return d, nil
}

// KeepAwakeEnabled reports whether jobs and commands should hold a sleep lock.
// The default is on when the config omits the field.
func (c Config) KeepAwakeEnabled() bool {
	if c.KeepAwake == nil {
		return true
	}
	return *c.KeepAwake
}

// DefaultConfigPath is $XDG config / Library / AppData plus mcp-fleet/agent.json.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "mcp-fleet", "agent.json"), nil
}

// LoadConfig reads a config file.
func LoadConfig(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return parseConfig(path, b)
}

func parseConfig(path string, b []byte) (Config, error) {
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, err
	}
	if cfg.RelayURL == "" || cfg.Credential == "" || cfg.Name == "" {
		return Config{}, fmt.Errorf("config %s is missing relay_url, name, or credential", path)
	}
	return cfg, nil
}

// SaveConfig writes a complete replacement in the same directory so a failed
// write cannot truncate an existing identity.
func SaveConfig(path string, cfg Config) error {
	return saveJSON(path, cfg, false)
}

// SaveNewConfig fails if another enrollment created the file while we waited.
func SaveNewConfig(path string, cfg Config) error {
	return saveJSON(path, cfg, true)
}

// SetReportSystem edits only the requested field, including on configurations
// from newer versions which have keys this agent does not know.
func SetReportSystem(path string, enabled bool) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if _, err := parseConfig(path, b); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	fields["report_system"] = json.RawMessage(fmt.Sprint(enabled))
	return saveJSON(path, fields, false)
}

func saveJSON(path string, value any, exclusive bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if !exclusive {
		// Follow an existing config symlink as os.WriteFile did.
		if target, err := filepath.EvalSymlinks(path); err == nil {
			path = target
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".agent-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if exclusive {
		return os.Link(tmp.Name(), path)
	}
	return os.Rename(tmp.Name(), path)
}
