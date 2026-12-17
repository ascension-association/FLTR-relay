// Package hostopts holds the libp2p options every FLTR host shares: only the
// transports and security FLTR uses.
package hostopts

import (
	"strconv"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/p2p/muxer/yamux"
	libp2ptls "github.com/libp2p/go-libp2p/p2p/security/tls"
	libp2pquic "github.com/libp2p/go-libp2p/p2p/transport/quic"
	"github.com/libp2p/go-libp2p/p2p/transport/tcp"
)

// Base returns the options for QUIC and TCP, both secured with TLS 1.3.
//
// TLS rather than Noise: Go's crypto/tls offers the hybrid X25519MLKEM768 key
// exchange by default, so connections between Go peers are protected against
// recording now and decrypting later with a quantum computer. libp2p's Noise
// handshake is X25519 only. QUIC always uses TLS.
func Base() []libp2p.Option {
	return []libp2p.Option{
		libp2p.Transport(libp2pquic.NewTransport),
		libp2p.Transport(tcp.NewTCPTransport),
		libp2p.Security(libp2ptls.ID, libp2ptls.New),
		libp2p.Muxer(yamux.ID, yamux.DefaultTransport),
	}
}

// ListenAddrs returns QUIC and TCP listen addresses on every IPv4 and IPv6
// address, at port (0 picks a free one).
func ListenAddrs(port int) []string {
	p := strconv.Itoa(port)
	return []string{
		"/ip4/0.0.0.0/udp/" + p + "/quic-v1",
		"/ip6/::/udp/" + p + "/quic-v1",
		"/ip4/0.0.0.0/tcp/" + p,
		"/ip6/::/tcp/" + p,
	}
}
