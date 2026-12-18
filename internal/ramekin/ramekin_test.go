package ramekin

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"testing"
)

func TestGet(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "agent.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/version" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"ramekind":"v0.4.6","release":"0.2.1","channel":"stable","firmware":"1.0.1"}`))
	})}
	go srv.Serve(ln)
	defer srv.Close()

	v, err := Get(context.Background(), sock)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := UserAgent("0.2.1", v), "fltr-relay/0.2.1 firmware/1.0.1 ramekind/v0.4.6"; got != want {
		t.Errorf("UserAgent = %q, want %q", got, want)
	}
}

func TestUserAgentOutsideRamekin(t *testing.T) {
	t.Setenv("RAMEKIN_AGENT_SOCKET", "")
	if _, err := Get(context.Background(), ""); err == nil {
		t.Error("no socket: want an error")
	}
	if got := UserAgent("0.2.1", Versions{}); got != "fltr-relay/0.2.1" {
		t.Errorf("UserAgent = %q", got)
	}
	if got := UserAgent("0.2.1", Versions{Firmware: "1.0.0", FirmwarePending: "1.0.1"}); got != "fltr-relay/0.2.1 firmware/1.0.0 firmware-pending/1.0.1" {
		t.Errorf("UserAgent = %q", got)
	}
}
