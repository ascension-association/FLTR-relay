package staticv4

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAndSave(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ipv4.json")
	if _, ok, err := Load(p); ok || err != nil {
		t.Fatalf("missing file: ok=%v err=%v", ok, err)
	}

	l := Lease{
		IP:      net.IPv4(96, 44, 136, 39).To4(),
		Netmask: net.CIDRMask(24, 32),
		Router:  net.IPv4(96, 44, 136, 1).To4(),
		DNS:     DefaultDNS,
	}
	if err := Save(p, l); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	// The format gokrazy's dhcp reads, as in the relay's firmware config.
	want := `{"IP":"96.44.136.39","Netmask":"////AA==","Router":"96.44.136.1","DNS":["4.150.168.57","104.197.28.121"]}`
	if got := strings.TrimSpace(string(b)); got != want {
		t.Fatalf("saved %s, want %s", got, want)
	}
	got, ok, err := Load(p)
	if !ok || err != nil || !got.IP.Equal(l.IP) || !got.Router.Equal(l.Router) || mustOnes(got.Netmask) != 24 {
		t.Fatalf("load: %+v ok=%v err=%v", got, ok, err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}

	for _, bad := range []string{
		`{"IP":"96.44.136.39","Netmask":"////AA==","Router":"96.44.137.1","DNS":["4.150.168.57"]}`,
		`{"IP":"96.44.136.39","Netmask":"////AA==","Router":"96.44.136.1"}`,
		`{"IP":"96.44.136.39","Router":"96.44.136.1","DNS":["4.150.168.57"]}`,
		`{"IP":"2001:db8::2","Netmask":"////AA==","Router":"96.44.136.1","DNS":["4.150.168.57"]}`,
		`not json`,
	} {
		os.WriteFile(p, []byte(bad), 0o644)
		if _, ok, err := Load(p); ok || err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestDefaultRoute(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "route")
	os.WriteFile(p, []byte(`Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
eth0	0088EF60	00000000	0001	0	0	0	00FFFFFF	0	0	0
eth1	00000000	0101A8C0	0003	0	0	0	00000000	0	0	0
eth0	00000000	018BD8C0	0003	0	0	0	00000000	0	0	0
`), 0o644)
	gw, err := defaultRoute("eth0", p)
	if err != nil || gw.String() != "192.216.139.1" {
		t.Fatalf("got %v, %v", gw, err)
	}
	if _, err := defaultRoute("eth2", p); err == nil {
		t.Error("found a route for eth2")
	}
}

func TestNameservers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "resolv.conf")
	os.WriteFile(p, []byte("# x\nnameserver 2001:4860::8888\nnameserver 4.150.168.57\nsearch lan\n"), 0o644)
	ns := nameservers(p)
	if len(ns) != 1 || ns[0].String() != "4.150.168.57" {
		t.Fatalf("got %v", ns)
	}
}
