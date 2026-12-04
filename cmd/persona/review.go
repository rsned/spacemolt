package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/review"
)

// runReview implements: persona review [--addr 127.0.0.1:8095] [--root data]
// [--pilots a,b]. The page has no authentication.
func runReview(args []string) int {
	fs := flag.NewFlagSet("review", flag.ContinueOnError)
	fs.Usage = func() {
		_, _ = fmt.Fprint(fs.Output(), `usage: persona review [--addr host:port] [--root dir] [--pilots a,b]

Serves the decision review and label page. It listens on loopback by default;
to expose it on the LAN use --addr :8095. There is NO authentication: anyone
who can reach the port can read the logs and add labels.

Requests are refused (421) unless the Host header is an IP address, localhost,
or a name given with --allow-host (repeatable or comma-separated). When
reaching the page by hostname over the LAN, add that name, e.g.
--addr :8095 --allow-host mybox.lan
`)
		fs.PrintDefaults()
	}
	addr := fs.String("addr", "127.0.0.1:8095", "listen address (use :8095 to expose on the LAN; no authentication)")
	root := fs.String("root", "data", "data directory (agents under <root>/agents)")
	pilotList := fs.String("pilots", "", "comma-separated pilots to review (default: every agent with a persona-decisions directory)")
	var allow hostList
	fs.Var(&allow, "allow-host", "extra Host name to accept besides IPs and localhost (repeatable or comma-separated)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	agents := filepath.Join(*root, "agents")
	pilots := splitPilots(*pilotList)
	if len(pilots) == 0 {
		pilots = discoverPilots(agents)
	}
	if len(pilots) == 0 {
		fmt.Fprintf(os.Stderr, "persona: no pilots with %s under %s\n", declog.DecisionsDir, agents)
		return 1
	}
	logger := log.New(os.Stderr, "", log.LstdFlags)
	srv := &http.Server{
		Addr:              *addr,
		Handler:           review.NewServerWithHosts(agents, pilots, allow),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logger.Printf("persona: review page on http://%s (%d pilots, no authentication)", *addr, len(pilots))
	select {
	case err := <-errc:
		fmt.Fprintln(os.Stderr, "persona:", err)
		return 1
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(os.Stderr, "persona:", err)
		return 1
	}
	logger.Printf("persona: review stopped")
	return 0
}

func splitPilots(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func discoverPilots(agentsDir string) []string {
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if st, err := os.Stat(filepath.Join(agentsDir, e.Name(), declog.DecisionsDir)); err == nil && st.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// hostList is a repeatable, comma-separated flag.
type hostList []string

func (h *hostList) String() string { return strings.Join(*h, ",") }

func (h *hostList) Set(v string) error {
	*h = append(*h, splitPilots(v)...)
	return nil
}
