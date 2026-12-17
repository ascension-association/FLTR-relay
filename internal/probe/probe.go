// Package probe is relaytest's stand-in for an API call: the away side sends a
// small request and the home side answers with a response about the size of
// one of the appliance's JSON replies.
package probe

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	ma "github.com/multiformats/go-multiaddr"
)

// ID is the probe protocol.
const ID protocol.ID = "/fltr/relaytest/1.0.0"

const (
	// RequestSize is what the away side sends, about a small API request.
	RequestSize = 512
	// ResponseSize is what the home side answers, about an API reply.
	ResponseSize = 4096
)

// Serve answers probes on h.
func Serve(h host.Host) {
	h.SetStreamHandler(ID, func(s network.Stream) {
		defer s.Close()
		_ = s.SetDeadline(time.Now().Add(30 * time.Second))
		n, err := io.Copy(io.Discard, io.LimitReader(s, RequestSize+1))
		if err != nil || n != RequestSize {
			_ = s.Reset()
			return
		}
		if _, err := s.Write(make([]byte, ResponseSize)); err != nil {
			_ = s.Reset()
		}
	})
}

// Result is one probe's outcome.
type Result struct {
	RTT  time.Duration
	Path Path
}

// Send runs one probe to p over whichever connection libp2p picks (a direct
// one when there is one, else the relayed one).
func Send(ctx context.Context, h host.Host, p peer.ID) (Result, error) {
	ctx = network.WithAllowLimitedConn(ctx, "relaytest")
	start := time.Now()
	s, err := h.NewStream(ctx, p, ID)
	if err != nil {
		return Result{}, err
	}
	defer s.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = s.SetDeadline(dl)
	}
	if _, err := s.Write(make([]byte, RequestSize)); err != nil {
		_ = s.Reset()
		return Result{}, err
	}
	if err := s.CloseWrite(); err != nil {
		_ = s.Reset()
		return Result{}, err
	}
	n, err := io.Copy(io.Discard, s)
	if err != nil {
		return Result{}, err
	}
	if n != ResponseSize {
		return Result{}, fmt.Errorf("probe: got %d bytes, want %d", n, ResponseSize)
	}
	return Result{RTT: time.Since(start), Path: PathOf(s.Conn())}, nil
}

// Path says how a connection reaches its peer.
type Path struct {
	Relayed   bool
	Family    string // "ip4" or "ip6"
	Transport string // "quic" or "tcp"
}

func (p Path) String() string {
	kind := "direct"
	if p.Relayed {
		kind = "relayed"
	}
	return kind + " " + p.Transport + "/" + p.Family
}

// PathOf describes c.
func PathOf(c network.Conn) Path {
	a := c.RemoteMultiaddr()
	p := Path{Relayed: c.Stat().Limited || isCircuit(a), Family: "?", Transport: "?"}
	ma.ForEach(a, func(c ma.Component) bool {
		switch c.Protocol().Code {
		case ma.P_IP4:
			p.Family = "ip4"
		case ma.P_IP6:
			p.Family = "ip6"
		case ma.P_QUIC_V1:
			p.Transport = "quic"
		case ma.P_TCP:
			if p.Transport == "?" {
				p.Transport = "tcp"
			}
		}
		// Stop at the circuit: what follows is the far side.
		return c.Protocol().Code != ma.P_CIRCUIT
	})
	return p
}

func isCircuit(a ma.Multiaddr) bool {
	_, err := a.ValueForProtocol(ma.P_CIRCUIT)
	return err == nil
}

// DirectConn returns a direct (not relayed) connection to p, if there is one.
func DirectConn(h host.Host, p peer.ID) (network.Conn, bool) {
	for _, c := range h.Network().ConnsToPeer(p) {
		if !PathOf(c).Relayed {
			return c, true
		}
	}
	return nil, false
}
