// Command relay runs FLTR's libp2p circuit relay: it lets a parent's phone
// reach the family's appliance when neither can reach the other directly.
//
// It keeps no logs on disk. Every -stats interval, and on SIGUSR1, it prints
// its counters to standard output.
package main

import (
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
	"github.com/ascension-association/FLTR-relay/internal/relay"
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
	statsEvery := flag.Duration("stats", 10*time.Minute, "how often to print counters (0: only on SIGUSR1)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.Version)
		return
	}

	key, err := keyfile.Load(*keyPath)
	if err != nil {
		log.Fatal(err)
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
		UserAgent: "fltr-relay/" + version.Version,
	})
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()

	log.Printf("fltr-relay %s, peer ID %s", version.Version, s.Host.ID())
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
