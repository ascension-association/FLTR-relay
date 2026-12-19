// Package relaytest measures what a parent's phone would see reaching the
// appliance through a relay: the home side stands in for the appliance, the
// away side for the phone.
package relaytest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/host/autorelay"
	"github.com/libp2p/go-libp2p/p2p/protocol/holepunch"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/ascension-association/FLTR-relay/internal/hostopts"
	"github.com/ascension-association/FLTR-relay/internal/probe"
)

// Logf prints a progress line.
type Logf func(format string, args ...any)

// HomeConfig sets up the home side.
type HomeConfig struct {
	Key crypto.PrivKey
	// Relays to hold a reservation on: every one of them, as the appliance
	// would, so the home side stays reachable if one relay is down.
	Relays []peer.AddrInfo
	// Port to listen on (0: any free port).
	Port int
	Log  Logf
	// NoHolePunch keeps every connection relayed (for tests).
	NoHolePunch bool
}

// StartHome starts the home side: it holds a reservation on each relay and
// answers probes.
func StartHome(cfg HomeConfig) (host.Host, error) {
	opts := append(hostopts.Base(),
		libp2p.Identity(cfg.Key),
		libp2p.ListenAddrStrings(hostopts.ListenAddrs(cfg.Port)...),
		// Behave like an appliance behind a home router: rely on the relay.
		libp2p.ForceReachabilityPrivate(),
		libp2p.EnableAutoRelayWithStaticRelays(cfg.Relays, autorelay.WithBootDelay(0), autorelay.WithNumRelays(len(cfg.Relays))),
		libp2p.DisableMetrics(),
	)
	if !cfg.NoHolePunch {
		opts = append(opts, libp2p.EnableHolePunching(holepunch.WithTracer(tracer{cfg.Log})))
	}
	h, err := libp2p.New(opts...)
	if err != nil {
		return nil, err
	}
	probe.Serve(h)
	relays := map[peer.ID]bool{}
	for _, r := range cfg.Relays {
		relays[r.ID] = true
	}
	if cfg.Log != nil {
		h.Network().Notify(&network.NotifyBundle{
			ConnectedF: func(_ network.Network, c network.Conn) {
				if !relays[c.RemotePeer()] {
					cfg.Log("connection from %s: %s", short(c.RemotePeer()), probe.PathOf(c))
				}
			},
		})
	}
	return h, nil
}

// WaitCircuit waits until h has relay addresses through want relays, and
// returns its relay addresses. When ctx ends first, it returns those it has,
// with an error if there are none.
func WaitCircuit(ctx context.Context, h host.Host, want int) ([]ma.Multiaddr, error) {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		var circuit []ma.Multiaddr
		through := map[string]bool{}
		for _, a := range h.Addrs() {
			if _, err := a.ValueForProtocol(ma.P_CIRCUIT); err == nil {
				circuit = append(circuit, a)
				if id, err := a.ValueForProtocol(ma.P_P2P); err == nil {
					through[id] = true
				}
			}
		}
		if len(through) >= want {
			return circuit, nil
		}
		select {
		case <-ctx.Done():
			if len(circuit) > 0 {
				return circuit, nil
			}
			return nil, fmt.Errorf("no reservation on a relay: %w", ctx.Err())
		case <-t.C:
		}
	}
}

type tracer struct{ log Logf }

func (t tracer) Trace(e *holepunch.Event) {
	if t.log == nil {
		return
	}
	switch evt := e.Evt.(type) {
	case *holepunch.StartHolePunchEvt:
		t.log("hole punch with %s: starting, round trip through relay %s", short(e.Remote), evt.RTT.Round(time.Millisecond))
	case *holepunch.EndHolePunchEvt:
		if evt.Success {
			t.log("hole punch with %s: succeeded after %s", short(e.Remote), evt.EllapsedTime.Round(time.Millisecond))
		} else {
			t.log("hole punch with %s: failed after %s: %s", short(e.Remote), evt.EllapsedTime.Round(time.Millisecond), evt.Error)
		}
	case *holepunch.DirectDialEvt:
		if evt.Success {
			t.log("direct dial to %s: succeeded after %s", short(e.Remote), evt.EllapsedTime.Round(time.Millisecond))
		}
	}
}

func short(p peer.ID) string {
	s := p.String()
	if len(s) > 12 {
		return "…" + s[len(s)-8:]
	}
	return s
}

// AwayConfig sets up the away side.
type AwayConfig struct {
	// Relays the home side may hold a reservation on: the away side tries
	// to reach it through any of them.
	Relays []peer.AddrInfo
	Home   peer.ID
	// Duration is how long to keep probing; Interval is the time between
	// probes.
	Duration, Interval time.Duration
	Port               int
	Log                Logf
	NoHolePunch        bool
}

// Report is what the away side measured.
type Report struct {
	// RelayConnect is how long connecting to the first relay took.
	RelayConnect time.Duration
	// HomeConnect is how long the relayed connection to home took after that.
	HomeConnect time.Duration
	// DirectAfter is how long after HomeConnect a direct connection appeared;
	// zero if none did.
	DirectAfter time.Duration
	DirectPath  string
	Probes      []ProbeResult
	Failures    int
}

// ProbeResult is one probe.
type ProbeResult struct {
	At   time.Duration // since HomeConnect
	RTT  time.Duration
	Path string
}

// MarshalJSON writes durations in milliseconds.
func (r Report) MarshalJSON() ([]byte, error) {
	type probeJSON struct {
		AtMS  float64 `json:"at_ms"`
		RTTMS float64 `json:"rtt_ms"`
		Path  string  `json:"path"`
	}
	out := struct {
		RelayConnectMS float64     `json:"relay_connect_ms"`
		HomeConnectMS  float64     `json:"home_connect_ms"`
		DirectAfterMS  float64     `json:"direct_after_ms,omitempty"`
		DirectPath     string      `json:"direct_path,omitempty"`
		Probes         []probeJSON `json:"probes"`
		Failures       int         `json:"failures"`
	}{
		RelayConnectMS: msOf(r.RelayConnect),
		HomeConnectMS:  msOf(r.HomeConnect),
		DirectAfterMS:  msOf(r.DirectAfter),
		DirectPath:     r.DirectPath,
		Failures:       r.Failures,
		Probes:         []probeJSON{},
	}
	for _, p := range r.Probes {
		out.Probes = append(out.Probes, probeJSON{msOf(p.At), msOf(p.RTT), p.Path})
	}
	return json.Marshal(out)
}

func msOf(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// Median returns the median round trip of the probes whose path is relayed
// (relayed true) or direct, and how many there were.
func (r Report) Median(relayed bool) (time.Duration, int) {
	var rtts []time.Duration
	for _, p := range r.Probes {
		if (len(p.Path) >= 7 && p.Path[:7] == "relayed") == relayed {
			rtts = append(rtts, p.RTT)
		}
	}
	if len(rtts) == 0 {
		return 0, 0
	}
	slices.Sort(rtts)
	return rtts[len(rtts)/2], len(rtts)
}

// RunAway connects to home through a relay and probes it until the
// duration is up or ctx ends.
func RunAway(ctx context.Context, cfg AwayConfig) (Report, error) {
	logf := cfg.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	opts := append(hostopts.Base(),
		libp2p.ListenAddrStrings(hostopts.ListenAddrs(cfg.Port)...),
		// Behave like a phone on mobile data.
		libp2p.ForceReachabilityPrivate(),
		libp2p.DisableMetrics(),
	)
	if !cfg.NoHolePunch {
		opts = append(opts, libp2p.EnableHolePunching())
	}
	h, err := libp2p.New(opts...)
	if err != nil {
		return Report{}, err
	}
	defer h.Close()

	var (
		mu       sync.Mutex
		homeAt   time.Time
		directAt time.Time
		direct   string
	)
	h.Network().Notify(&network.NotifyBundle{
		ConnectedF: func(_ network.Network, c network.Conn) {
			if c.RemotePeer() != cfg.Home {
				return
			}
			p := probe.PathOf(c)
			mu.Lock()
			defer mu.Unlock()
			if !p.Relayed && directAt.IsZero() && !homeAt.IsZero() {
				directAt, direct = time.Now(), p.String()
				logf("direct connection: %s, %s after the relayed one", direct, directAt.Sub(homeAt).Round(time.Millisecond))
			}
		},
	})

	var rep Report
	start := time.Now()
	var reached []peer.AddrInfo
	var errs []error
	for _, r := range cfg.Relays {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := h.Connect(cctx, r)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("relay %s: %w", short(r.ID), err))
			logf("can't reach relay %s: %v", short(r.ID), err)
			continue
		}
		if len(reached) == 0 {
			rep.RelayConnect = time.Since(start)
			logf("connected to relay %s in %s", short(r.ID), rep.RelayConnect.Round(time.Millisecond))
		}
		reached = append(reached, r)
	}
	if len(reached) == 0 {
		return rep, fmt.Errorf("connect to relay: %w", errors.Join(errs...))
	}

	home := CircuitAddrs(reached, cfg.Home)
	start = time.Now()
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = h.Connect(network.WithAllowLimitedConn(cctx, "relaytest"), home)
	cancel()
	if err != nil {
		return rep, fmt.Errorf("connect to home through the relay: %w", err)
	}
	mu.Lock()
	homeAt = time.Now()
	mu.Unlock()
	rep.HomeConnect = homeAt.Sub(start)
	logf("connected to home through the relay in %s", rep.HomeConnect.Round(time.Millisecond))

	finish := func() Report {
		mu.Lock()
		defer mu.Unlock()
		if !directAt.IsZero() {
			rep.DirectAfter = directAt.Sub(homeAt)
			rep.DirectPath = direct
		}
		return rep
	}

	end := time.After(cfg.Duration)
	tick := time.NewTicker(cfg.Interval)
	defer tick.Stop()
	for {
		pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		res, err := probe.Send(pctx, h, cfg.Home)
		cancel()
		at := time.Since(homeAt)
		if err != nil {
			rep.Failures++
			logf("probe at %s failed: %v", at.Round(time.Second), err)
			// A relayed connection is reset at its time or data limit; dial again.
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			if err := h.Connect(network.WithAllowLimitedConn(cctx, "relaytest"), home); err != nil {
				logf("reconnect failed: %v", err)
			}
			cancel()
		} else {
			rep.Probes = append(rep.Probes, ProbeResult{At: at, RTT: res.RTT, Path: res.Path.String()})
			logf("probe at %s: %s over %s", at.Round(time.Second), res.RTT.Round(time.Millisecond), res.Path)
		}
		select {
		case <-ctx.Done():
			return finish(), nil
		case <-end:
			return finish(), nil
		case <-tick.C:
		}
	}
}
