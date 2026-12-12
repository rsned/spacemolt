package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
)

// With the port already bound, serve must fail before building the handler
// (which is where every module mounts and opens its databases).
func TestServe_PortTakenDoesNotMount(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck

	built := false
	err = serve(context.Background(), ln.Addr().String(), func(context.Context) (http.Handler, func() error) {
		built = true
		return http.NotFoundHandler(), func() error { return nil }
	})
	if err == nil {
		t.Fatal("serve succeeded on a taken port")
	}
	if built {
		t.Fatal("handler was built (modules mounted) although the port was taken")
	}
	for _, want := range []string{ln.Addr().String(), "in use", "-addr", "dashboard.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestServe_ServesAndShutsDown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	closed := make(chan struct{})
	done := make(chan error, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		done <- serveOn(ctx, ln, func(context.Context) (http.Handler, func() error) {
			return http.NotFoundHandler(), func() error { close(closed); return nil }
		})
	}()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serveOn: %v", err)
	}
	<-closed
}

func TestDefaults_MarketCraftDisabled(t *testing.T) {
	cfg := dashboardDefaults()
	for id, ent := range cfg.Modules {
		want := id != "market" && id != "craft"
		if ent.Enabled != want {
			t.Errorf("module %s enabled = %v, want %v", id, ent.Enabled, want)
		}
	}
	for _, id := range []string{"lines", "stations", "overmind", "market", "craft"} {
		if _, ok := cfg.Modules[id]; !ok {
			t.Errorf("module %s missing from defaults", id)
		}
	}
}

func TestDefaults_ResourcesEnabled(t *testing.T) {
	ent, ok := dashboardDefaults().Modules["resources"]
	if !ok || !ent.Enabled {
		t.Fatalf("resources default = %+v, present %v", ent, ok)
	}
}
