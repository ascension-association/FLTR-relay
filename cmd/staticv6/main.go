// Command staticv6 gives a gokrazy machine a static IPv6 address and
// default route, which gokrazy's own network setup can't: it does static
// IPv4 (dhcp -static_network_config) and IPv6 only from router
// advertisements. Hosts such as RackNerd assign static IPv6 and want router
// advertisements ignored, so staticv6 turns off accept_ra and autoconf on
// the interface, then adds the address and the route. Until that works it
// retries every second; then it checks them every 30 seconds, since a link
// that goes down and up loses them.
//
//	staticv6 -iface eth0 -addr 2607:5dc0:0:23::358a:4724/64 -gateway 2607:5dc0:0:23::1
package main

import (
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func main() {
	iface := flag.String("iface", "eth0", "network interface")
	addrFlag := flag.String("addr", "", "IPv6 address with prefix length, e.g. 2001:db8::2/64")
	gwFlag := flag.String("gateway", "", "IPv6 default gateway")
	every := flag.Duration("every", 30*time.Second, "how often to check the address and route")
	flag.Parse()
	log.SetFlags(0)
	pfx, err := netip.ParsePrefix(*addrFlag)
	if err != nil || !pfx.Addr().Is6() || pfx.Addr().Is4In6() {
		log.Fatalf("-addr: want an IPv6 address with prefix length, got %q", *addrFlag)
	}
	gw, err := netip.ParseAddr(*gwFlag)
	if err != nil || !gw.Is6() || gw.Is4In6() {
		log.Fatalf("-gateway: want an IPv6 address, got %q", *gwFlag)
	}

	last := ""
	for {
		msg := "configured " + pfx.String() + " via " + gw.String() + " on " + *iface
		wait := *every
		if err := ensure(*iface, pfx, gw); err != nil {
			msg = err.Error()
			wait = time.Second // at boot, the link comes up a moment later
		}
		if msg != last { // log changes, not every check
			log.Print(msg)
			last = msg
		}
		time.Sleep(wait)
	}
}

// ensure sets the sysctls, address and default route, leaving any already
// there.
func ensure(iface string, pfx netip.Prefix, gw netip.Addr) error {
	for _, k := range []string{"accept_ra", "autoconf"} {
		for _, dev := range []string{"all", "default", iface} {
			p := "/proc/sys/net/ipv6/conf/" + dev + "/" + k
			if err := os.WriteFile(p, []byte("0\n"), 0o644); err != nil {
				return fmt.Errorf("setting %s: %w", p, err)
			}
		}
	}
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return err
	}
	if ifi.Flags&net.FlagUp == 0 {
		return fmt.Errorf("%s is down; waiting", iface)
	}
	idx := uint32(ifi.Index)

	// RTM_NEWADDR: ifaddrmsg, IFA_ADDRESS, IFA_FLAGS (no duplicate address
	// detection: the host assigned the address, and DAD would hold it
	// unusable for a second or two).
	am := make([]byte, unix.SizeofIfAddrmsg)
	am[0] = unix.AF_INET6
	am[1] = byte(pfx.Bits())
	am[3] = unix.RT_SCOPE_UNIVERSE
	binary.NativeEndian.PutUint32(am[4:], idx)
	a16 := pfx.Addr().As16()
	am = appendAttr(am, unix.IFA_ADDRESS, a16[:])
	am = appendAttr(am, unix.IFA_FLAGS, u32(unix.IFA_F_NODAD|unix.IFA_F_PERMANENT))
	if err := request(unix.RTM_NEWADDR, am); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("adding %s to %s: %w", pfx, iface, err)
	}

	// RTM_NEWROUTE: rtmsg for ::/0 in the main table, RTA_GATEWAY, RTA_OIF.
	rm := make([]byte, unix.SizeofRtMsg)
	rm[0] = unix.AF_INET6
	rm[4] = unix.RT_TABLE_MAIN
	rm[5] = unix.RTPROT_STATIC
	rm[6] = unix.RT_SCOPE_UNIVERSE
	rm[7] = unix.RTN_UNICAST
	g16 := gw.As16()
	rm = appendAttr(rm, unix.RTA_GATEWAY, g16[:])
	rm = appendAttr(rm, unix.RTA_OIF, u32(idx))
	if err := request(unix.RTM_NEWROUTE, rm); err != nil && !errors.Is(err, unix.EEXIST) {
		return fmt.Errorf("adding the default route via %s: %w", gw, err)
	}
	return nil
}

func u32(v uint32) []byte { return binary.NativeEndian.AppendUint32(nil, v) }

// appendAttr appends a netlink attribute, padded to 4 bytes.
func appendAttr(b []byte, typ uint16, data []byte) []byte {
	b = binary.NativeEndian.AppendUint16(b, uint16(unix.SizeofRtAttr+len(data)))
	b = binary.NativeEndian.AppendUint16(b, typ)
	b = append(b, data...)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

// request sends one rtnetlink message that creates something (failing with
// EEXIST if it's there) and returns the kernel's answer.
func request(typ uint16, body []byte) error {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Bind(fd, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	msg := make([]byte, unix.SizeofNlMsghdr, unix.SizeofNlMsghdr+len(body))
	binary.NativeEndian.PutUint32(msg[0:], uint32(unix.SizeofNlMsghdr+len(body)))
	binary.NativeEndian.PutUint16(msg[4:], typ)
	binary.NativeEndian.PutUint16(msg[6:], unix.NLM_F_REQUEST|unix.NLM_F_ACK|unix.NLM_F_CREATE|unix.NLM_F_EXCL)
	binary.NativeEndian.PutUint32(msg[8:], 1) // sequence
	msg = append(msg, body...)
	if err := unix.Sendto(fd, msg, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return err
	}
	buf := make([]byte, 4096)
	for {
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			return err
		}
		msgs, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.Header.Type != unix.NLMSG_ERROR {
				continue
			}
			if len(m.Data) < 4 {
				return errors.New("short netlink answer")
			}
			if code := int32(binary.NativeEndian.Uint32(m.Data)); code != 0 {
				return unix.Errno(-code)
			}
			return nil
		}
	}
}
