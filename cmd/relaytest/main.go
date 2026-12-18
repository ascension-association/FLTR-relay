// Command relaytest measures reaching a home machine through FLTR's relay, as
// a parent's phone would reach the appliance.
//
//	relaytest home -relay <relay address>
//	relaytest away -relay <relay address> -home <peer ID>
//	relaytest check -relay <relay address>
//
// Run home on a computer at home; it prints its peer ID. Run away elsewhere,
// such as on a laptop tethered to a phone's mobile data. A relay address is
// one of the lines the relay prints at startup, ending in /p2p/<peer ID>;
// give -relay more than once for the relay's other addresses.
//
// check runs both sides in one process and exits non-zero if the relay
// doesn't carry a few probes between them, for monitoring.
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

func home(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("home", flag.ExitOnError)
	var relays list
	fl.Var(&relays, "relay", "relay address ending in /p2p/<peer ID> (repeatable)")
	keyPath := fl.String("key", "relaytest-home.key", "identity key file, created if missing; it keeps the home peer ID the same between runs")
	port := fl.Int("port", 0, "port to listen on (0: any free port)")
	noPunch := fl.Bool("no-holepunch", false, "never try a direct connection")
	_ = fl.Parse(args)
	r, err := relaytest.ParseRelay(relays)
	if err != nil {
		return err
	}
	key, err := keyfile.Load(*keyPath)
	if err != nil {
		return err
	}
	h, err := relaytest.StartHome(relaytest.HomeConfig{Key: key, Relay: r, Port: *port, Log: log.Printf, NoHolePunch: *noPunch})
	if err != nil {
		return err
	}
	defer h.Close()
	log.Printf("home peer ID %s; waiting for a reservation on the relay", h.ID())
	wctx, cancel := context.WithTimeout(ctx, time.Minute)
	circuit, err := relaytest.WaitCircuit(wctx, h)
	cancel()
	if err != nil {
		// libp2p lists no relay address for a relay on a private address,
		// such as one on the LAN, though the reservation may still work.
		log.Printf("%v; carrying on (a relay on a private address never shows one)", err)
	}
	for _, a := range circuit {
		log.Printf("reachable at %s/p2p/%s", a, h.ID())
	}
	log.Printf("ready; on the away machine run:\n  relaytest away %s-home %s", relayFlags(relays), h.ID())
	<-ctx.Done()
	return nil
}

func away(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("away", flag.ExitOnError)
	var relays list
	fl.Var(&relays, "relay", "relay address ending in /p2p/<peer ID> (repeatable)")
	homeID := fl.String("home", "", "the home side's peer ID")
	duration := fl.Duration("duration", 2*time.Minute, "how long to keep probing")
	interval := fl.Duration("interval", 5*time.Second, "time between probes")
	port := fl.Int("port", 0, "port to listen on (0: any free port)")
	noPunch := fl.Bool("no-holepunch", false, "never try a direct connection")
	asJSON := fl.Bool("json", false, "print the report as JSON")
	_ = fl.Parse(args)
	r, err := relaytest.ParseRelay(relays)
	if err != nil {
		return err
	}
	hid, err := peer.Decode(*homeID)
	if err != nil {
		return fmt.Errorf("-home: %w", err)
	}
	rep, err := relaytest.RunAway(ctx, relaytest.AwayConfig{
		Relay: r, Home: hid, Duration: *duration, Interval: *interval,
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

// check reserves a slot on the relay as a home side with a fresh key, then
// probes it through the relay as an away side. Hole punching is off, so every
// probe crosses the relay.
func check(ctx context.Context, args []string) error {
	fl := flag.NewFlagSet("check", flag.ExitOnError)
	var relays list
	fl.Var(&relays, "relay", "relay address ending in /p2p/<peer ID> (repeatable)")
	probes := fl.Int("probes", 3, "how many probes must cross the relay")
	_ = fl.Parse(args)
	r, err := relaytest.ParseRelay(relays)
	if err != nil {
		return err
	}
	key, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		return err
	}
	h, err := relaytest.StartHome(relaytest.HomeConfig{Key: key, Relay: r, NoHolePunch: true})
	if err != nil {
		return err
	}
	defer h.Close()
	wctx, cancel := context.WithTimeout(ctx, time.Minute)
	_, err = relaytest.WaitCircuit(wctx, h)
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
		Relay: r, Home: h.ID(), Duration: time.Duration(*probes-1)*interval + interval/2,
		Interval: interval, Log: log.Printf, NoHolePunch: true,
	})
	if err != nil {
		return err
	}
	if rep.Failures > 0 || len(rep.Probes) < *probes {
		return fmt.Errorf("%d of %d probes crossed the relay", len(rep.Probes), *probes)
	}
	m, _ := rep.Median(true)
	log.Printf("ok: %d probes through the relay, median %s", len(rep.Probes), m.Round(time.Millisecond))
	return nil
}

func relayFlags(relays []string) string {
	var b strings.Builder
	for _, r := range relays {
		b.WriteString("-relay " + r + " ")
	}
	return b.String()
}
