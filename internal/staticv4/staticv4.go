// Package staticv4 saves a machine's running IPv4 setup to a file that
// gokrazy's network setup reads at boot (its dhcp program's
// -static_network_config flag takes a file as well as inline JSON). A relay
// that already has its address keeps it in its own /perm, so one firmware
// image serves relays with different addresses.
package staticv4

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// DefaultDNS are Safe Surfer's resolvers, as on the appliance, used when
// resolv.conf names no IPv4 server.
var DefaultDNS = []net.IP{net.IPv4(4, 150, 168, 57).To4(), net.IPv4(104, 197, 28, 121).To4()}

// Lease is the part of gokrazy's dhcp4.Lease that a static setup uses, with
// the same JSON field names.
type Lease struct {
	IP      net.IP
	Netmask net.IPMask
	Router  net.IP
	DNS     []net.IP
}

// Check reports whether l is complete: an IPv4 address, netmask and router
// on the same network, and at least one DNS server.
func (l Lease) Check() error {
	if l.IP.To4() == nil {
		return fmt.Errorf("IP: want an IPv4 address, got %v", l.IP)
	}
	if ones, bits := l.Netmask.Size(); bits != 32 || ones == 0 {
		return fmt.Errorf("Netmask: want an IPv4 netmask, got %v", l.Netmask)
	}
	if l.Router.To4() == nil {
		return fmt.Errorf("Router: want an IPv4 address, got %v", l.Router)
	}
	if !l.IP.Mask(l.Netmask).Equal(l.Router.Mask(l.Netmask)) {
		return fmt.Errorf("Router %v is not on %v/%d", l.Router, l.IP, mustOnes(l.Netmask))
	}
	if len(l.DNS) == 0 {
		return errors.New("DNS: none")
	}
	return nil
}

func mustOnes(m net.IPMask) int { ones, _ := m.Size(); return ones }

// Load reads a Lease from path. A missing file returns ok false and no error.
func Load(path string) (l Lease, ok bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, false, nil
	}
	if err != nil {
		return l, false, err
	}
	if err := json.Unmarshal(b, &l); err != nil {
		return l, false, fmt.Errorf("%s: %w", path, err)
	}
	if err := l.Check(); err != nil {
		return l, false, fmt.Errorf("%s: %w", path, err)
	}
	return l, true, nil
}

// Running reads iface's IPv4 address and netmask, the IPv4 default route
// through it (from routeFile, normally /proc/net/route) and the IPv4 DNS
// servers in resolvConf, falling back to DefaultDNS.
func Running(iface, routeFile, resolvConf string) (Lease, error) {
	var l Lease
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return l, err
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return l, err
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
			l.IP, l.Netmask = n.IP.To4(), n.Mask
			break
		}
	}
	if l.IP == nil {
		return l, fmt.Errorf("%s has no IPv4 address", iface)
	}
	if l.Router, err = defaultRoute(iface, routeFile); err != nil {
		return l, err
	}
	l.DNS = nameservers(resolvConf)
	if len(l.DNS) == 0 {
		l.DNS = DefaultDNS
	}
	return l, l.Check()
}

// defaultRoute finds iface's IPv4 default gateway in a /proc/net/route
// table, whose addresses are hex in the kernel's (little-endian) byte order.
func defaultRoute(iface, routeFile string) (net.IP, error) {
	f, err := os.Open(routeFile)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		fs := strings.Fields(s.Text())
		if len(fs) < 3 || fs[0] != iface || fs[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(fs[2])
		if err != nil || len(b) != 4 {
			continue
		}
		gw := make(net.IP, 4)
		binary.BigEndian.PutUint32(gw, binary.LittleEndian.Uint32(b))
		if !gw.Equal(net.IPv4zero) {
			return gw, nil
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("no IPv4 default route through %s", iface)
}

func nameservers(resolvConf string) []net.IP {
	b, err := os.ReadFile(resolvConf)
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, line := range strings.Split(string(b), "\n") {
		fs := strings.Fields(line)
		if len(fs) >= 2 && fs[0] == "nameserver" {
			if ip := net.ParseIP(fs[1]).To4(); ip != nil {
				out = append(out, ip)
			}
		}
	}
	return out
}

// Save writes l to path, through a temporary file renamed into place, so a
// crash never leaves a partial file for the next boot.
func Save(path string, l Lease) error {
	if err := l.Check(); err != nil {
		return err
	}
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".ipv4-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Ensure makes sure path holds a usable IPv4 setup: it keeps a valid file,
// and otherwise (missing, or one gokrazy would fail on) saves iface's
// running setup, which is working since the relay is running. It reports
// what it did.
func Ensure(path, iface, routeFile, resolvConf string) (string, error) {
	l, ok, loadErr := Load(path)
	if ok {
		return fmt.Sprintf("IPv4: %s has %v/%d via %v", path, l.IP, mustOnes(l.Netmask), l.Router), nil
	}
	why := "no " + path
	if loadErr != nil {
		why = loadErr.Error()
	}
	l, err := Running(iface, routeFile, resolvConf)
	if err != nil {
		return "", fmt.Errorf("IPv4: %s, and can't read the running setup: %w", why, err)
	}
	if err := Save(path, l); err != nil {
		return "", fmt.Errorf("IPv4: %s, and saving it failed: %w", why, err)
	}
	return fmt.Sprintf("IPv4: %s; saved %v/%d via %v", why, l.IP, mustOnes(l.Netmask), l.Router), nil
}
