// Command relay runs FLTR's libp2p circuit relay: it lets a parent's phone
// reach the family's appliance when neither can reach the other directly.
//
// It keeps no logs on disk. Every -stats interval, and on SIGUSR1, it prints
// its counters to standard output.
//
// With -ipv6-config, it also gives the machine a static IPv6 address from
// that file, for hosts that assign static IPv6 and send no router
// advertisements. On a ramekin relay the file is /data/ipv6.json, so each
// relay keeps its own address while running the same release.
//
// With -ipv4-config, it makes sure that file holds the machine's IPv4 setup,
// saving the running one if the file is missing. gokrazy's network setup
// reads it at boot: on a ramekin relay it is /data/ipv4.json, which the
// firmware names, so each relay keeps its own IPv4 address too.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ascension-association/FLTR-relay/internal/hostopts"
	"github.com/ascension-association/FLTR-relay/internal/keyfile"
	"github.com/ascension-association/FLTR-relay/internal/ramekin"
	"github.com/ascension-association/FLTR-relay/internal/relay"
	"github.com/ascension-association/FLTR-relay/internal/staticv4"
	"github.com/ascension-association/FLTR-relay/internal/staticv6"
	"github.com/ascension-association/FLTR-relay/internal/version"
)

func main() {
	log.SetFlags(0)
	res := relay.DefaultResources()
	keyPath := flag.String("key", "relay.key", "identity key file, created if missing; it fixes the relay's peer ID")
	port := flag.Int("port", 4001, "port for QUIC (UDP) and TCP, on every IPv4 and IPv6 address")
	listen := flag.String("listen", "", "comma-separated multiaddrs to listen on, in place of -port")
	announce := flag.String("announce", "", "comma-separated multiaddrs to tell peers, in place of the listening addresses")
	flag.DurationVar(&res.Limit.Duration, "circuit-duration", res.Limit.Duration, "longest a relayed connection lasts before it is reset")
	flag.Int64Var(&res.Limit.Data, "circuit-data", res.Limit.Data, "most bytes relayed each way on one connection before it is reset")
	flag.IntVar(&res.MaxReservations, "max-reservations", res.MaxReservations, "most peers holding a reservation at once")
	flag.IntVar(&res.MaxReservationsPerIP, "max-reservations-per-ip", res.MaxReservationsPerIP, "most reservations from one IP address")
	flag.IntVar(&res.MaxCircuits, "max-circuits", res.MaxCircuits, "most relayed connections open to one peer")
	ipv6Config := flag.String("ipv6-config", "", "JSON file with a static IPv6 address to set: {\"iface\", \"address\", \"gateway\"}; a missing file leaves IPv6 alone")
	ipv4Config := flag.String("ipv4-config", "", "JSON file gokrazy reads its static IPv4 setup from at boot; if missing or invalid, the running setup is saved there")
	ipv4Iface := flag.String("ipv4-iface", "eth0", "interface whose IPv4 setup -ipv4-config saves")
	statsEvery := flag.Duration("stats", 10*time.Minute, "how often to print counters (0: only on SIGUSR1)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Version)
		return
	}

	if *ipv6Config != "" {
		c, ok, err := staticv6.Load(*ipv6Config)
		switch {
		case err != nil:
			log.Fatal(err)
		case ok:
			go staticv6.Keep(context.Background(), c, 30*time.Second, log.Printf)
		default:
			log.Printf("no %s; IPv6 left as the system set it", *ipv6Config)
		}
	}

	// Whether this relay's IPv4 setup is saved for the next boot, for peers
	// to read in the user agent: firmware that reads it must not reach a
	// relay without it.
	ipv4State := ""
	if *ipv4Config != "" {
		ipv4State = "ipv4-config/ok"
		msg, err := staticv4.Ensure(*ipv4Config, *ipv4Iface, "/proc/net/route", "/etc/resolv.conf")
		if err != nil {
			ipv4State, msg = "ipv4-config/missing", err.Error()
		}
		log.Print(msg)
	}

	key, err := keyfile.Load(*keyPath)
	if err != nil {
		log.Fatal(err)
	}
	// What the device runs, for peers to read in the user agent (relaytest
	// check prints it): the relay's API is on loopback only.
	agent := "fltr-relay/" + version.Version
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if v, err := ramekin.Get(ctx, ""); err != nil {
		log.Printf("versions from ramekind: %v", err)
	} else {
		agent = ramekin.UserAgent(version.Version, v)
	}
	cancel()
	if ipv4State != "" {
		agent += " " + ipv4State
	}
	addrs := hostopts.ListenAddrs(*port)
	if *listen != "" {
		addrs = split(*listen)
	}
	s, err := relay.New(relay.Config{
		Key:       key,
		Listen:    addrs,
		Announce:  split(*announce),
		Resources: res,
		UserAgent: agent,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()

	log.Printf("%s, peer ID %s", agent, s.Host.ID())
	log.Printf("circuits: %s and %d bytes each way", res.Limit.Duration, res.Limit.Data)
	for _, a := range s.Addrs() {
		log.Printf("address %s", a)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR1)
	var tick <-chan time.Time
	if *statsEvery > 0 {
		t := time.NewTicker(*statsEvery)
		defer t.Stop()
		tick = t.C
	}
	for {
		select {
		case <-tick:
			log.Print(s.Stats.Snapshot())
		case got := <-sig:
			log.Print(s.Stats.Snapshot())
			if got != syscall.SIGUSR1 {
				return
			}
		}
	}
}

func split(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}
