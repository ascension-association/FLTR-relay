// Command relaytest measures reaching a home machine through FLTR's relay, as
// a parent's phone would reach the appliance.
//
//	relaytest home -relay <relay address>
//	relaytest away -relay <relay address> -home <peer ID>
//	relaytest check -relay <relay address>
//
// Run home on a computer at home; it prints its peer ID. Run away elsewhere,
// such as on a laptop tethered to a phone's mobile data. A relay address is
// one of the lines the relay prints at startup, ending in /p2p/<peer ID>, or
// /dnsaddr/relay.fltr.us, whose TXT records list every FLTR relay; give
// -relay more than once for more addresses. -transport and -ip keep only the
// relay addresses of one transport and IP version.
//
// check runs both sides in one process for each relay in turn, and exits
// non-zero if any relay doesn't carry a few probes between them, for
// monitoring.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"

	"github.com/ascension-association/FLTR-relay/internal/keyfile"
	"github.com/ascension-association/FLTR-relay/internal/relaytest"
	"github.com/ascension-association/FLTR-relay/internal/version"
)

type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		usage()
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var err error
	switch os.Args[1] {
	case "home":
		err = home(ctx, os.Args[2:])
	case "away":
		err = away(ctx, os.Args[2:])
	case "check":
		err = check(ctx, os.Args[2:])
	case "version", "-version", "--version":
		fmt.Println(version.Version)
	default:
		usage()
	}
	if err != nil {
		log.Fatal(err)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: relaytest home -relay <relay address> [flags]")
	fmt.Fprintln(os.Stderr, "       relaytest away -relay <relay address> -home <peer ID> [flags]")
	fmt.Fprintln(os.Stderr, "       relaytest check -relay <relay address> [flags]")
	os.Exit(2)
}

// relayFlags adds -relay, -transport and -ip to fl, and returns a function
// that resolves them, after fl is parsed, into the relays they name.
func relayFlags(fl *flag.FlagSet) (relays *list, resolve func(context.Context) ([]peer.AddrInfo, error)) {
	relays = &list{}
	fl.Var(relays, "relay", "relay address ending in /p2p/<peer ID>, or /dnsaddr/relay.fltr.us for every FLTR relay (repeatable)")
	transport := fl.String("transport", "", "use only the relays' quic or tcp addresses")
	ip := fl.Int("ip", 0, "use only the relays' IPv4 (4) or IPv6 (6) addresses")
	return relays, func(ctx context.Context) ([]peer.AddrInfo, error) {
		f := relaytest.Filter{Transport: *transport, IP: *ip}
		if err := f.Check(); err != nil {
			return nil, err
		}
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return relaytest.ResolveRelays(rctx, nil, *relays, f)
	}
}

func home(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("home", flag.ExitOnError)
	relays, resolve := relayFlags(fl)
	keyPath := fl.String("key", "relaytest-home.key", "identity key file, created if missing; it keeps the home peer ID the same between runs")
	port := fl.Int("port", 0, "port to listen on (0: any free port)")
	noPunch := fl.Bool("no-holepunch", false, "never try a direct connection")
	_ = fl.Parse(args)
	rs, err := resolve(ctx)
	if err != nil {
		return err
	}
	key, err := keyfile.Load(*keyPath)
	if err != nil {
		return err
	}
	h, err := relaytest.StartHome(relaytest.HomeConfig{Key: key, Relays: rs, Port: *port, Log: log.Printf, NoHolePunch: *noPunch})
	if err != nil {
		return err
	}
	defer h.Close()
	log.Printf("home peer ID %s; waiting for a reservation on %s", h.ID(), relayCount(len(rs)))
	wctx, cancel := context.WithTimeout(ctx, time.Minute)
	circuit, err := relaytest.WaitCircuit(wctx, h, len(rs))
	cancel()
	if err != nil {
		// libp2p lists no relay address for a relay on a private address,
		// such as one on the LAN, though the reservation may still work.
		log.Printf("%v; carrying on (a relay on a private address never shows one)", err)
	}
	for _, a := range circuit {
		log.Printf("reachable at %s/p2p/%s", a, h.ID())
	}
	log.Printf("ready; on the away machine run:\n  relaytest away %s-home %s", relayArgs(*relays), h.ID())
	<-ctx.Done()
	return nil
}

func away(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("away", flag.ExitOnError)
	_, resolve := relayFlags(fl)
	homeID := fl.String("home", "", "the home side's peer ID")
	duration := fl.Duration("duration", 2*time.Minute, "how long to keep probing")
	interval := fl.Duration("interval", 5*time.Second, "time between probes")
	port := fl.Int("port", 0, "port to listen on (0: any free port)")
	noPunch := fl.Bool("no-holepunch", false, "never try a direct connection")
	asJSON := fl.Bool("json", false, "print the report as JSON")
	_ = fl.Parse(args)
	rs, err := resolve(ctx)
	if err != nil {
		return err
	}
	hid, err := peer.Decode(*homeID)
	if err != nil {
		return fmt.Errorf("-home: %w", err)
	}
	rep, err := relaytest.RunAway(ctx, relaytest.AwayConfig{
		Relays: rs, Home: hid, Duration: *duration, Interval: *interval,
		Port: *port, Log: log.Printf, NoHolePunch: *noPunch,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(rep)
	}
	ms := func(d time.Duration) string { return d.Round(time.Millisecond).String() }
	fmt.Println()
	fmt.Printf("relay connect:   %s\n", ms(rep.RelayConnect))
	fmt.Printf("home connect:    %s (through the relay)\n", ms(rep.HomeConnect))
	if rep.DirectAfter > 0 {
		fmt.Printf("direct:          %s after that, %s\n", ms(rep.DirectAfter), rep.DirectPath)
	} else {
		fmt.Printf("direct:          none, stayed relayed\n")
	}
	if m, n := rep.Median(true); n > 0 {
		fmt.Printf("relayed probes:  %d, median %s\n", n, ms(m))
	}
	if m, n := rep.Median(false); n > 0 {
		fmt.Printf("direct probes:   %d, median %s\n", n, ms(m))
	}
	fmt.Printf("failed probes:   %d\n", rep.Failures)
	return nil
}

// check checks each relay in turn: it reserves a slot on the relay as a home
// side with a fresh key, then probes it through the relay as an away side.
// Hole punching is off, so every probe crosses the relay.
func check(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("check", flag.ExitOnError)
	_, resolve := relayFlags(fl)
	probes := fl.Int("probes", 3, "how many probes must cross each relay")
	minRelays := fl.Int("min-relays", 1, "fail if the relay addresses name fewer relays than this")
	_ = fl.Parse(args)
	rs, err := resolve(ctx)
	if err != nil {
		return err
	}
	if len(rs) < *minRelays {
		return fmt.Errorf("the relay addresses name %s, want at least %d", relayCount(len(rs)), *minRelays)
	}
	var failed []string
	for _, r := range rs {
		name := describe(r)
		if len(rs) > 1 {
			log.Printf("relay %s", name)
		}
		if err := checkOne(ctx, r, *probes); err != nil {
			log.Printf("FAIL: %v", err)
			failed = append(failed, name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d of %s failed: %s", len(failed), relayCount(len(rs)), strings.Join(failed, ", "))
	}
	if len(rs) > 1 {
		log.Printf("ok: all %d relays", len(rs))
	}
	return nil
}

func checkOne(ctx context.Context, r peer.AddrInfo, probes int) error {
	key, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		return err
	}
	relays := []peer.AddrInfo{r}
	h, err := relaytest.StartHome(relaytest.HomeConfig{Key: key, Relays: relays, NoHolePunch: true})
	if err != nil {
		return err
	}
	defer h.Close()
	wctx, cancel := context.WithTimeout(ctx, time.Minute)
	_, err = relaytest.WaitCircuit(wctx, h, 1)
	cancel()
	if err != nil {
		return err
	}
	log.Printf("reservation on the relay")
	// The relay says what it runs in its user agent (release, firmware, ramekind).
	if av, err := h.Peerstore().Get(r.ID, "AgentVersion"); err == nil {
		log.Printf("relay runs %v", av)
	}
	const interval = 2 * time.Second
	rep, err := relaytest.RunAway(ctx, relaytest.AwayConfig{
		Relays: relays, Home: h.ID(), Duration: time.Duration(probes-1)*interval + interval/2,
		Interval: interval, Log: log.Printf, NoHolePunch: true,
	})
	if err != nil {
		return err
	}
	if rep.Failures > 0 || len(rep.Probes) < probes {
		return fmt.Errorf("%d of %d probes crossed the relay", len(rep.Probes), probes)
	}
	m, _ := rep.Median(true)
	log.Printf("ok: %d probes through the relay, median %s", len(rep.Probes), m.Round(time.Millisecond))
	return nil
}

// describe names a relay by its peer ID's end and its first IP address.
func describe(r peer.AddrInfo) string {
	id := r.ID.String()
	name := "…" + id[len(id)-8:]
	for _, a := range r.Addrs {
		for _, code := range []int{ma.P_IP4, ma.P_IP6} {
			if ip, err := a.ValueForProtocol(code); err == nil {
				return name + " at " + ip
			}
		}
	}
	return name
}

func relayCount(n int) string {
	if n == 1 {
		return "1 relay"
	}
	return fmt.Sprintf("%d relays", n)
}

func relayArgs(relays []string) string {
	var b strings.Builder
	for _, r := range relays {
		b.WriteString("-relay " + r + " ")
	}
	return b.String()
}
