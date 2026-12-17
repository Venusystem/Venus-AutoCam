// Local-only mock. Stop this process to simulate a recorder or camera outage.
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"
)

func main() {
	addr := flag.String("listen", "127.0.0.1:8081", "local mock listener")
	flag.Parse()
	m := http.NewServeMux()
	m.HandleFunc("/ISAPI/System/deviceInfo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, `<DeviceInfo><model>SIM-HIKVISION</model></DeviceInfo>`)
	})
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	log.Printf("Simulator listening on %s", *addr)
	log.Fatal((&http.Server{Addr: *addr, Handler: m, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}
