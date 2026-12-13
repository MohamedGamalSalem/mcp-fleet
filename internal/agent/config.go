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
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return Config{}, err
	}
	if cfg.RelayURL == "" || cfg.Credential == "" || cfg.Name == "" {
		return Config{}, fmt.Errorf("config %s is missing relay_url, name, or credential", path)
	}
	return cfg, nil
}

// SaveConfig writes cfg. Parent directories are created mode 0700.
func SaveConfig(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0o600)
}
