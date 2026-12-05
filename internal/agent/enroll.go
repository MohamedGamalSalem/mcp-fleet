package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"
)

// EnrollRemote exchanges a one-time code for a machine credential.
func EnrollRemote(ctx context.Context, relay, code, name string) (machineID, credential string, err error) {
	return EnrollRemoteClient(ctx, relay, code, name, nil)
}

// EnrollRemoteClient is EnrollRemote with the HTTP client the agent uses
// for a private CA or a client certificate. A nil client uses the default.
func EnrollRemoteClient(ctx context.Context, relay, code, name string, client *http.Client) (machineID, credential string, err error) {
	relay = strings.TrimRight(relay, "/")
	host, _ := os.Hostname()
	body, err := json.Marshal(map[string]string{
		"code":     code,
		"name":     name,
		"hostname": host,
		"os":       runtime.GOOS,
		"arch":     runtime.GOARCH,
	})
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, relay+"/api/v1/enroll", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	} else if client.Timeout == 0 {
		clone := *client
		clone.Timeout = 30 * time.Second
		client = &clone
	}
	res, err := client.Do(req)
	if err != nil {
		return "", "", err
	}
	defer res.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if err != nil {
		return "", "", err
	}
	if res.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("enrollment rejected (%s)", res.Status)
	}
	var out struct {
		MachineID  string `json:"machine_id"`
		Credential string `json:"credential"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return "", "", err
	}
	if out.Credential == "" || out.MachineID == "" {
		return "", "", fmt.Errorf("enrollment response was incomplete")
	}
	return out.MachineID, out.Credential, nil
}
