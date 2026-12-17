// Command simulator is a local-only device mock for exercising the agent
// pipeline without hardware.
//
//	-listen      127.0.0.1:8081  legacy unauthenticated deviceInfo mock ("simulator" profile)
//	-hik-listen  127.0.0.1:8082  Digest-protected Hikvision ISAPI recorder emulation
//	                             ("simulator-hikvision" profiles) with a fault-injection
//	                             endpoint at /control (see internal/checks/hikvision/hiksim)
//
// Stop the process to simulate an outage. Fault examples:
//
//	curl -X POST 'http://127.0.0.1:8082/control?channel=3&state=offline'
//	curl -X POST 'http://127.0.0.1:8082/control?channel=2&recording=off'
//	curl -X POST 'http://127.0.0.1:8082/control?hdd=error'
//	curl -X POST 'http://127.0.0.1:8082/control?search=unsupported'
//	curl 'http://127.0.0.1:8082/control'
//
// The ISAPI password comes from VENUS_SIM_PASSWORD or is generated at start.
// Store it for the agent with: discover vault -vault <file> -set sim-nvr -user <user>
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/hikvision/hiksim"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8081", "legacy unauthenticated mock listener")
	hikAddr := flag.String("hik-listen", "127.0.0.1:8082", "Digest-protected ISAPI emulation listener (empty to disable)")
	channels := flag.Int("channels", 4, "number of simulated NVR channels")
	user := flag.String("user", "admin", "ISAPI Digest username")
	allowRemote := flag.Bool("allow-remote", false, "permit non-loopback listen addresses")
	flag.Parse()
	for _, a := range []string{*addr, *hikAddr} {
		if a != "" && !*allowRemote && !isLoopback(a) {
			log.Fatalf("refusing non-loopback listen address %s (use -allow-remote)", a)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	servers := []*http.Server{{Addr: *addr, Handler: legacyHandler(), ReadHeaderTimeout: 5 * time.Second}}
	if *hikAddr != "" {
		password := os.Getenv("VENUS_SIM_PASSWORD")
		if password == "" {
			password = randomPassword()
			// Simulator-only credential, printed so a developer can load it into a vault.
			fmt.Fprintf(os.Stderr, "simulator ISAPI credential: user=%s password=%s\n", *user, password)
		}
		dev := hiksim.New(hiksim.Options{Channels: *channels, Username: *user, Password: password})
		servers = append(servers, &http.Server{Addr: *hikAddr, Handler: hikHandler(dev), ReadHeaderTimeout: 5 * time.Second})
	}
	errs := make(chan error, len(servers))
	for _, s := range servers {
		log.Printf("Simulator listening on %s", s.Addr)
		go func(s *http.Server) { errs <- s.ListenAndServe() }(s)
	}
	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, s := range servers {
		s.Shutdown(shutdown)
	}
}

// legacyHandler preserves the original unauthenticated mock used by the
// "simulator" profile.
func legacyHandler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/ISAPI/System/deviceInfo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<DeviceInfo><model>SIM-HIKVISION</model></DeviceInfo>`)
	})
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	return m
}

// hikHandler serves the emulated recorder plus the unauthenticated, loopback
// control endpoint.
func hikHandler(dev *hiksim.Device) http.Handler {
	m := http.NewServeMux()
	m.Handle("/control", dev.ControlHandler())
	m.Handle("/", dev.Handler())
	return m
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func randomPassword() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		log.Fatal(err)
	}
	return hex.EncodeToString(b)
}
