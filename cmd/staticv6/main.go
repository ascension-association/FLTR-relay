// Command staticv6 gives a gokrazy machine a static IPv6 address and
// default route (see package staticv6). The relay does the same itself from
// /data/ipv6.json; this command is for machines that run something else.
//
//	staticv6 -iface eth0 -addr 2607:5dc0:0:23::358a:4724/64 -gateway 2607:5dc0:0:23::1
package main

import (
	"context"
	"flag"
	"log"
	"net/netip"
	"time"

	"github.com/ascension-association/FLTR-relay/internal/staticv6"
)

func main() {
	iface := flag.String("iface", "eth0", "network interface")
	addrFlag := flag.String("addr", "", "IPv6 address with prefix length, e.g. 2001:db8::2/64")
	gwFlag := flag.String("gateway", "", "IPv6 default gateway")
	every := flag.Duration("every", 30*time.Second, "how often to check the address and route")
	flag.Parse()
	log.SetFlags(0)
	c := staticv6.Config{Iface: *iface}
	c.Address, _ = netip.ParsePrefix(*addrFlag)
	c.Gateway, _ = netip.ParseAddr(*gwFlag)
	if err := c.Check(); err != nil {
		log.Fatal(err)
	}
	staticv6.Keep(context.Background(), c, *every, log.Printf)
}
