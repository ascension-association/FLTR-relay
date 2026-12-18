package staticv6

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	write := func(s string) string {
		p := filepath.Join(dir, "ipv6.json")
		os.WriteFile(p, []byte(s), 0o600)
		return p
	}

	if _, ok, err := Load(filepath.Join(dir, "missing.json")); ok || err != nil {
		t.Fatalf("missing file: ok=%v err=%v", ok, err)
	}
	c, ok, err := Load(write(`{"iface":"eth0","address":"2607:5dc0:0:23::358a:4724/64","gateway":"2607:5dc0:0:23::1"}`))
	if !ok || err != nil || c.Iface != "eth0" || c.Address.Bits() != 64 || c.Gateway.String() != "2607:5dc0:0:23::1" {
		t.Fatalf("good file: %+v ok=%v err=%v", c, ok, err)
	}
	for _, bad := range []string{
		`{"iface":"eth0","address":"192.0.2.1/24","gateway":"2607:5dc0:0:23::1"}`,
		`{"iface":"eth0","address":"2607:5dc0:0:23::358a:4724","gateway":"2607:5dc0:0:23::1"}`,
		`{"iface":"eth0","address":"2607:5dc0:0:23::358a:4724/64"}`,
		`{"address":"2607:5dc0:0:23::358a:4724/64","gateway":"2607:5dc0:0:23::1"}`,
		`not json`,
	} {
		if _, ok, err := Load(write(bad)); ok || err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
