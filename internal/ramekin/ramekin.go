// Package ramekin asks ramekind, over the agent socket in the relay's
// container, what the device runs (ramekind v0.4.6 and later).
package ramekin

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

// Versions is ramekind's answer to GET /v1/version.
type Versions struct {
	Ramekind        string `json:"ramekind"`
	Release         string `json:"release"`
	Channel         string `json:"channel"`
	Firmware        string `json:"firmware"`
	FirmwarePending string `json:"firmware_pending"`
}

// Get asks the agent socket at path ($RAMEKIN_AGENT_SOCKET when ""), trying
// a few times while ramekind starts. It fails outside ramekin, or on an
// older ramekind.
func Get(ctx context.Context, path string) (Versions, error) {
	if path == "" {
		path = os.Getenv("RAMEKIN_AGENT_SOCKET")
	}
	if path == "" {
		return Versions{}, fmt.Errorf("not running under ramekin (no RAMEKIN_AGENT_SOCKET)")
	}
	c := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}},
	}
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return Versions{}, ctx.Err()
			case <-time.After(time.Second):
			}
		}
		var v Versions
		if v, err = get(ctx, c); err == nil {
			return v, nil
		}
	}
	return Versions{}, err
}

func get(ctx context.Context, c *http.Client) (Versions, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://agent/v1/version", nil)
	if err != nil {
		return Versions{}, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return Versions{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Versions{}, fmt.Errorf("agent socket: %s", resp.Status)
	}
	var v Versions
	return v, json.NewDecoder(resp.Body).Decode(&v)
}

// UserAgent is the relay's libp2p user agent: "fltr-relay/<version>", then
// the firmware and ramekind the device runs, as far as v says, e.g.
// "fltr-relay/0.2.1 firmware/1.0.1 ramekind/v0.4.6".
func UserAgent(relayVersion string, v Versions) string {
	parts := []string{"fltr-relay/" + relayVersion}
	if v.Firmware != "" {
		parts = append(parts, "firmware/"+v.Firmware)
	}
	if v.FirmwarePending != "" {
		parts = append(parts, "firmware-pending/"+v.FirmwarePending)
	}
	if v.Ramekind != "" {
		parts = append(parts, "ramekind/"+v.Ramekind)
	}
	return strings.Join(parts, " ")
}
