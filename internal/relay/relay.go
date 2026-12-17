// Package relay runs a libp2p circuit relay v2: it forwards encrypted streams
// between peers that can't reach each other directly, such as a parent's
// phone on mobile data and the appliance at home. It holds no content and
// keeps no logs; its only state is its key and counters in memory.
package relay

import (
	"fmt"
	"time"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/net/connmgr"
	relayv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/ascension-association/FLTR-relay/internal/hostopts"
)

// Config is a relay's setup.
type Config struct {
	// Key is the relay's identity; its public key is the peer ID.
	Key crypto.PrivKey
	// Listen lists the multiaddrs to listen on.
	Listen []string
	// Announce, if set, replaces the addresses the relay tells peers about,
	// for a server whose public address isn't on its interfaces.
	Announce []string
	// Resources limits reservations and relayed connections.
	Resources relayv2.Resources
	// UserAgent is sent to peers in identify.
	UserAgent string
}

// DefaultResources are relayv2's defaults with a longer, larger limit per
// relayed connection: 10 minutes and 1 MiB each way, enough for a parent's
// app session of API calls. relayv2's own 2 minutes and 128 KiB suit only a
// hole-punching handshake.
func DefaultResources() relayv2.Resources {
	r := relayv2.DefaultResources()
	r.Limit = &relayv2.RelayLimit{Duration: 10 * time.Minute, Data: 1 << 20}
	return r
}

// Server is a running relay.
type Server struct {
	Host  host.Host
	Stats *Stats
	relay *relayv2.Relay
}

// New starts a relay.
func New(cfg Config) (*Server, error) {
	// Room for every reservation holder and its circuits, so the connection
	// manager never trims a peer that holds a reservation.
	low := 2 * cfg.Resources.MaxReservations
	cm, err := connmgr.NewConnManager(low, low+low/2, connmgr.WithGracePeriod(time.Minute))
	if err != nil {
		return nil, err
	}
	opts := append(hostopts.Base(),
		libp2p.Identity(cfg.Key),
		libp2p.ListenAddrStrings(cfg.Listen...),
		libp2p.ConnectionManager(cm),
		libp2p.UserAgent(cfg.UserAgent),
		// The relay serves circuits; it never dials through one.
		libp2p.DisableRelay(),
		// Public server: no UPnP or NAT port mapping.
		libp2p.ForceReachabilityPublic(),
		libp2p.DisableMetrics(),
	)
	if len(cfg.Announce) > 0 {
		var announce []ma.Multiaddr
		for _, s := range cfg.Announce {
			a, err := ma.NewMultiaddr(s)
			if err != nil {
				return nil, fmt.Errorf("announce address %q: %w", s, err)
			}
			announce = append(announce, a)
		}
		opts = append(opts, libp2p.AddrsFactory(func([]ma.Multiaddr) []ma.Multiaddr { return announce }))
	}
	h, err := libp2p.New(opts...)
	if err != nil {
		return nil, err
	}
	stats := &Stats{started: time.Now()}
	r, err := relayv2.New(h,
		relayv2.WithResources(cfg.Resources),
		relayv2.WithMetricsTracer(stats),
	)
	if err != nil {
		h.Close()
		return nil, err
	}
	return &Server{Host: h, Stats: stats, relay: r}, nil
}

// Addrs returns the relay's full addresses, each ending in /p2p/<peer ID>,
// as clients are given them.
func (s *Server) Addrs() []ma.Multiaddr {
	addrs, err := peer.AddrInfoToP2pAddrs(&peer.AddrInfo{ID: s.Host.ID(), Addrs: s.Host.Addrs()})
	if err != nil {
		return nil
	}
	return addrs
}

// Close stops the relay.
func (s *Server) Close() error {
	s.relay.Close()
	return s.Host.Close()
}
