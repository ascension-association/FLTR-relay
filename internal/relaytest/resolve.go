package relaytest

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
	madns "github.com/multiformats/go-multiaddr-dns"
)

// Filter keeps the relay addresses of one transport and IP version, to test
// one path at a time. Its zero value keeps every address.
type Filter struct {
	Transport string // "quic", "tcp" or "" (any)
	IP        int    // 4, 6 or 0 (any)
}

// Check reports whether f's settings are valid.
func (f Filter) Check() error {
	switch f.Transport {
	case "", "quic", "tcp":
	default:
		return fmt.Errorf("transport %q: want quic or tcp", f.Transport)
	}
	switch f.IP {
	case 0, 4, 6:
	default:
		return fmt.Errorf("IP version %d: want 4 or 6", f.IP)
	}
	return nil
}

// Keep reports whether a passes f.
func (f Filter) Keep(a ma.Multiaddr) bool {
	has := func(code int) bool { _, err := a.ValueForProtocol(code); return err == nil }
	switch f.Transport {
	case "quic":
		if !has(ma.P_QUIC_V1) {
			return false
		}
	case "tcp":
		if !has(ma.P_TCP) {
			return false
		}
	}
	switch f.IP {
	case 4:
		return has(ma.P_IP4)
	case 6:
		return has(ma.P_IP6)
	}
	return true
}

func (f Filter) String() string {
	var parts []string
	if f.Transport != "" {
		parts = append(parts, strings.ToUpper(f.Transport))
	}
	if f.IP != 0 {
		parts = append(parts, fmt.Sprintf("IPv%d", f.IP))
	}
	return strings.Join(parts, " over ")
}

// Resolver looks up DNS names in relay addresses. madns.DefaultResolver uses
// net.DefaultResolver, which the Android build points at working servers.
type Resolver interface {
	Resolve(ctx context.Context, a ma.Multiaddr) ([]ma.Multiaddr, error)
}

// ResolveRelays turns relay addresses into the relays they name, in the
// order first seen. Each address ends in /p2p/<peer ID>, or is a /dnsaddr/
// name whose TXT records list relay addresses (FLTR lists every relay under
// /dnsaddr/relay.fltr.us). DNS names are resolved here rather than by
// libp2p, so the addresses a relayed connection goes through are IP
// addresses, which f then filters. A nil r uses madns.DefaultResolver.
func ResolveRelays(ctx context.Context, r Resolver, addrs []string, f Filter) ([]peer.AddrInfo, error) {
	if r == nil {
		r = madns.DefaultResolver
	}
	if len(addrs) == 0 {
		return nil, errors.New("no relay address given")
	}
	var resolved []ma.Multiaddr
	for _, s := range addrs {
		a, err := ma.NewMultiaddr(s)
		if err != nil {
			return nil, fmt.Errorf("relay address %q: %w", s, err)
		}
		out, err := resolve(ctx, r, a, 0)
		if err != nil {
			return nil, fmt.Errorf("relay address %s: %w", s, err)
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("relay address %s: resolves to nothing", s)
		}
		resolved = append(resolved, out...)
	}

	var relays []peer.AddrInfo
	index := map[peer.ID]int{}
	for _, a := range resolved {
		info, err := peer.AddrInfoFromP2pAddr(a)
		if err != nil {
			return nil, fmt.Errorf("relay address %s: want it to end in /p2p/<peer ID>", a)
		}
		i, ok := index[info.ID]
		if !ok {
			i = len(relays)
			index[info.ID] = i
			relays = append(relays, peer.AddrInfo{ID: info.ID})
		}
		for _, x := range info.Addrs {
			if f.Keep(x) {
				relays[i].Addrs = append(relays[i].Addrs, x)
			}
		}
	}
	for _, rl := range relays {
		if len(rl.Addrs) == 0 {
			return nil, fmt.Errorf("relay %s has no %s address", rl.ID, f)
		}
	}
	return relays, nil
}

// resolve resolves a's DNS names until none are left; a /dnsaddr/ record
// may name another.
func resolve(ctx context.Context, r Resolver, a ma.Multiaddr, depth int) ([]ma.Multiaddr, error) {
	if !hasDNS(a) {
		return []ma.Multiaddr{a}, nil
	}
	if depth >= 4 {
		return nil, errors.New("DNS names nested too deep")
	}
	next, err := r.Resolve(ctx, a)
	if err != nil {
		return nil, err
	}
	var out []ma.Multiaddr
	for _, n := range next {
		more, err := resolve(ctx, r, n, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

func hasDNS(a ma.Multiaddr) bool {
	for _, c := range a {
		switch c.Protocol().Code {
		case ma.P_DNS, ma.P_DNS4, ma.P_DNS6, ma.P_DNSADDR:
			return true
		}
	}
	return false
}

// CircuitAddrs returns the addresses that reach target through each relay.
func CircuitAddrs(relays []peer.AddrInfo, target peer.ID) peer.AddrInfo {
	out := peer.AddrInfo{ID: target}
	for _, r := range relays {
		circuit := ma.StringCast("/p2p/" + r.ID.String() + "/p2p-circuit")
		for _, a := range r.Addrs {
			out.Addrs = append(out.Addrs, a.Encapsulate(circuit))
		}
	}
	return out
}
