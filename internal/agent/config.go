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
	// DockerSandbox runs run_command and start_job in a container.
	DockerSandbox bool   `json:"docker_sandbox,omitempty"`
	DockerImage   string `json:"docker_image,omitempty"`
	DockerNetwork string `json:"docker_network,omitempty"`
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
