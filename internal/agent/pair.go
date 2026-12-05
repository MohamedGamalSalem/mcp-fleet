package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/MohamedGamalSalem/mcp-fleet/internal/auth"
)

// BeginPair asks the relay to remember a new device token hash and returns
// the one-time code to show the owner. The raw token stays in cred.
func BeginPair(ctx context.Context, relay, name string, client *http.Client) (code, cred string, err error) {
	code, _, err = auth.NewEnrollmentCode()
	if err != nil {
		return "", "", err
	}
	cred, sum, err := auth.NewSecret("fmc_")
	if err != nil {
		return "", "", err
	}
	host, _ := os.Hostname()
	body, err := json.Marshal(map[string]string{
		"name":            name,
		"code":            code,
		"credential_hash": base64.StdEncoding.EncodeToString(sum),
		"hostname":        host,
		"os":              runtime.GOOS,
		"arch":            runtime.GOARCH,
	})
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(relay, "/")+"/api/v1/pair", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := pairClient(client).Do(req)
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	if res.StatusCode != http.StatusCreated {
		return "", "", fmt.Errorf("pairing rejected (%s)", res.Status)
	}
	return code, cred, nil
}

// WaitPair polls until the owner approves code or ctx ends.
func WaitPair(ctx context.Context, relay, code string, client *http.Client) (machineID string, err error) {
	url := strings.TrimRight(relay, "/") + "/api/v1/pair?code=" + code
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "", err
		}
		res, err := pairClient(client).Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
		} else {
			payload, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				var out struct {
					Status    string `json:"status"`
					MachineID string `json:"machine_id"`
				}
				if err := json.Unmarshal(payload, &out); err != nil {
					return "", err
				}
				switch out.Status {
				case "approved":
					if out.MachineID == "" {
						return "", fmt.Errorf("pairing response was incomplete")
					}
					return out.MachineID, nil
				case "expired":
					return "", fmt.Errorf("pairing code expired")
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}

func pairClient(client *http.Client) *http.Client {
	if client == nil {
		return &http.Client{Timeout: 15 * time.Second}
	}
	if client.Timeout == 0 {
		clone := *client
		clone.Timeout = 15 * time.Second
		return &clone
	}
	return client
}
