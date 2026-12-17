package relaytest

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestParseRelay(t *testing.T) {
	const id = "12D3KooWDpJ7As7BWAwRMfu1VU2WCqNjvq387JEYKDBj4kx6nXTN"
	info, err := ParseRelay([]string{"/ip4/192.0.2.1/udp/4001/quic-v1/p2p/" + id, "/ip6/2001:db8::1/tcp/4001/p2p/" + id})
	if err != nil {
		t.Fatal(err)
	}
	if info.ID.String() != id || len(info.Addrs) != 2 {
		t.Errorf("got %v", info)
	}
	if _, err := ParseRelay([]string{"/ip4/192.0.2.1/tcp/4001"}); err == nil {
		t.Error("accepted an address without /p2p/")
	}
	if _, err := ParseRelay(nil); err == nil {
		t.Error("accepted no address")
	}
}

func TestReport(t *testing.T) {
	r := Report{
		RelayConnect: 120 * time.Millisecond,
		Probes: []ProbeResult{
			{RTT: 90 * time.Millisecond, Path: "relayed quic/ip4"},
			{RTT: 70 * time.Millisecond, Path: "relayed quic/ip4"},
			{RTT: 80 * time.Millisecond, Path: "relayed quic/ip4"},
			{RTT: 20 * time.Millisecond, Path: "direct quic/ip6"},
		},
	}
	if m, n := r.Median(true); m != 80*time.Millisecond || n != 3 {
		t.Errorf("relayed median %s of %d, want 80ms of 3", m, n)
	}
	if m, n := r.Median(false); m != 20*time.Millisecond || n != 1 {
		t.Errorf("direct median %s of %d, want 20ms of 1", m, n)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"relay_connect_ms":120`) || strings.Contains(string(b), "direct_after") {
		t.Errorf("JSON %s", b)
	}
}
