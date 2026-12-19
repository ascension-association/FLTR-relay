package relaytest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

const (
	idLA      = "12D3KooWR7gedpitda16WRhgbLBWqM5XHrmz8EzBLScJSSrrxo8V"
	idToronto = "12D3KooWPeCxdWa4STFL8ai3vzScakiaJ32BjAreLrHg4YLH5YjL"
)

// fakeDNS answers /dnsaddr/relay.fltr.us with both relays' addresses, the
// way the TXT records do, and /dnsaddr/nested.example with a pointer to it.
type fakeDNS struct{}

func (fakeDNS) Resolve(_ context.Context, a ma.Multiaddr) ([]ma.Multiaddr, error) {
	var out []string
	switch {
	case strings.HasPrefix(a.String(), "/dnsaddr/relay.fltr.us"):
		for _, s := range []string{
			"/ip4/192.3.216.149/udp/4001/quic-v1/p2p/" + idLA,
			"/ip4/192.3.216.149/tcp/4001/p2p/" + idLA,
			"/ip6/2607:5dc0:0:23::358a:4724/udp/4001/quic-v1/p2p/" + idLA,
			"/ip4/96.44.136.39/udp/4001/quic-v1/p2p/" + idToronto,
			"/ip6/2605:6f08:2000:b::7350:85e5/tcp/4001/p2p/" + idToronto,
		} {
			// As madns does, a trailing /p2p/<peer ID> keeps that relay only.
			if strings.Contains(a.String(), "/p2p/") && !strings.HasSuffix(s, a.String()[strings.Index(a.String(), "/p2p/"):]) {
				continue
			}
			out = append(out, s)
		}
	case a.String() == "/dnsaddr/nested.example":
		out = []string{"/dnsaddr/relay.fltr.us"}
	case a.String() == "/dnsaddr/empty.example":
	default:
		return nil, errors.New("no such name")
	}
	var mas []ma.Multiaddr
	for _, s := range out {
		mas = append(mas, ma.StringCast(s))
	}
	return mas, nil
}

func TestResolveRelays(t *testing.T) {
	ctx := context.Background()
	count := func(rs []peer.AddrInfo) string {
		var parts []string
		for _, r := range rs {
			parts = append(parts, fmt.Sprintf("%s:%d", r.ID.String()[len(r.ID.String())-4:], len(r.Addrs)))
		}
		return strings.Join(parts, " ")
	}
	for _, tc := range []struct {
		addrs []string
		f     Filter
		want  string
	}{
		{[]string{"/dnsaddr/relay.fltr.us"}, Filter{}, "xo8V:3 5YjL:2"},
		{[]string{"/dnsaddr/nested.example"}, Filter{}, "xo8V:3 5YjL:2"},
		{[]string{"/dnsaddr/relay.fltr.us/p2p/" + idToronto}, Filter{}, "5YjL:2"},
		{[]string{"/dnsaddr/relay.fltr.us"}, Filter{Transport: "quic"}, "xo8V:2 5YjL:1"},
		{[]string{"/dnsaddr/relay.fltr.us"}, Filter{IP: 6}, "xo8V:1 5YjL:1"},
		{[]string{"/ip4/192.0.2.1/udp/4001/quic-v1/p2p/" + idLA, "/ip6/2001:db8::1/tcp/4001/p2p/" + idLA}, Filter{}, "xo8V:2"},
	} {
		got, err := ResolveRelays(ctx, fakeDNS{}, tc.addrs, tc.f)
		if err != nil || count(got) != tc.want {
			t.Errorf("%v %v: got %q, %v; want %q", tc.addrs, tc.f, count(got), err, tc.want)
		}
	}
	for _, bad := range []struct {
		addrs []string
		f     Filter
	}{
		{nil, Filter{}},
		{[]string{"/ip4/192.0.2.1/tcp/4001"}, Filter{}},
		{[]string{"/dnsaddr/empty.example"}, Filter{}},
		{[]string{"/dnsaddr/missing.example"}, Filter{}},
		// Toronto has no TCP over IPv4 in the fake records.
		{[]string{"/dnsaddr/relay.fltr.us"}, Filter{Transport: "tcp", IP: 4}},
	} {
		if got, err := ResolveRelays(ctx, fakeDNS{}, bad.addrs, bad.f); err == nil {
			t.Errorf("%v %v: accepted, got %q", bad.addrs, bad.f, count(got))
		}
	}
}

func TestCircuitAddrs(t *testing.T) {
	rs, err := ResolveRelays(context.Background(), fakeDNS{}, []string{"/dnsaddr/relay.fltr.us"}, Filter{IP: 4})
	if err != nil {
		t.Fatal(err)
	}
	home, _ := peer.Decode("12D3KooWDpJ7As7BWAwRMfu1VU2WCqNjvq387JEYKDBj4kx6nXTN")
	got := CircuitAddrs(rs, home)
	want := "/ip4/96.44.136.39/udp/4001/quic-v1/p2p/" + idToronto + "/p2p-circuit"
	if got.ID != home || len(got.Addrs) != 3 || got.Addrs[2].String() != want {
		t.Errorf("got %v", got)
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
