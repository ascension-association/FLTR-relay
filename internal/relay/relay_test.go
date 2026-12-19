package relay_test

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"

	"github.com/ascension-association/FLTR-relay/internal/relay"
	"github.com/ascension-association/FLTR-relay/internal/relaytest"
)

func newKey(t *testing.T) crypto.PrivKey {
	t.Helper()
	k, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// TestRelayedProbes runs a relay, a home side holding a reservation on it and
// an away side that reaches home only through it, all on loopback.
func TestRelayedProbes(t *testing.T) {
	for _, transport := range []string{"/ip4/127.0.0.1/udp/0/quic-v1", "/ip4/127.0.0.1/tcp/0"} {
		t.Run(transport, func(t *testing.T) {
			s, err := relay.New(relay.Config{
				Key:       newKey(t),
				Listen:    []string{transport},
				Resources: relay.DefaultResources(),
				UserAgent: "fltr-relay/test",
			})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			info := peer.AddrInfo{ID: s.Host.ID(), Addrs: s.Host.Addrs()}

			h, err := relaytest.StartHome(relaytest.HomeConfig{Key: newKey(t), Relays: []peer.AddrInfo{info}, NoHolePunch: true, Log: t.Logf})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			waitReservation(t, ctx, s)

			rep, err := relaytest.RunAway(ctx, relaytest.AwayConfig{
				Relays: []peer.AddrInfo{info}, Home: h.ID(), Duration: 500 * time.Millisecond, Interval: 100 * time.Millisecond,
				NoHolePunch: true, Log: t.Logf,
			})
			if err != nil {
				t.Fatal(err)
			}
			if rep.Failures != 0 || len(rep.Probes) == 0 {
				t.Fatalf("got %d probes and %d failures, want probes and no failures", len(rep.Probes), rep.Failures)
			}
			for _, p := range rep.Probes {
				if p.Path[:7] != "relayed" {
					t.Errorf("probe went %s, want relayed", p.Path)
				}
			}
			snap := s.Stats.Snapshot()
			if snap.ReservationsMade != 1 || snap.CircuitsMade == 0 || snap.Bytes == 0 {
				t.Errorf("stats: %s; want one reservation, a circuit and bytes relayed", snap)
			}
		})
	}
}

// TestCircuitLimit checks that a relayed connection is cut at its data limit.
func TestCircuitLimit(t *testing.T) {
	res := relay.DefaultResources()
	res.Limit.Data = 2048 // less than one probe response
	s, err := relay.New(relay.Config{Key: newKey(t), Listen: []string{"/ip4/127.0.0.1/tcp/0"}, Resources: res})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	info := peer.AddrInfo{ID: s.Host.ID(), Addrs: s.Host.Addrs()}
	h, err := relaytest.StartHome(relaytest.HomeConfig{Key: newKey(t), Relays: []peer.AddrInfo{info}, NoHolePunch: true})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	waitReservation(t, ctx, s)
	rep, err := relaytest.RunAway(ctx, relaytest.AwayConfig{
		Relays: []peer.AddrInfo{info}, Home: h.ID(), Duration: 300 * time.Millisecond, Interval: 100 * time.Millisecond, NoHolePunch: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Probes) != 0 || rep.Failures == 0 {
		t.Fatalf("got %d probes and %d failures, want every probe cut off", len(rep.Probes), rep.Failures)
	}
}

// waitReservation waits for the relay to hold a reservation. (On loopback the
// home side never lists a relay address: libp2p's autorelay drops a relay's
// private addresses. The reservation works all the same.)
func waitReservation(t *testing.T, ctx context.Context, s *relay.Server) {
	t.Helper()
	for s.Stats.Snapshot().Reservations == 0 {
		select {
		case <-ctx.Done():
			t.Fatal("no reservation on the relay")
		case <-time.After(50 * time.Millisecond):
		}
	}
}
