package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/onvif"
	"github.com/Venusystem/venus-guard/internal/model"
)

// Report is the JSON document printed by a scan.
type Report struct {
	GeneratedAt time.Time      `json:"generated_at"`
	ONVIF       []onvif.Match  `json:"onvif,omitempty"`
	Candidates  []Candidate    `json:"candidates,omitempty"`
	Devices     []model.Device `json:"devices,omitempty"`
	Notes       []string       `json:"notes,omitempty"`
}

// Candidate is one host with at least one open port.
type Candidate struct {
	Address   string     `json:"address"`
	OpenPorts []int      `json:"open_ports"`
	ISAPI     *ISAPIInfo `json:"isapi,omitempty"`
	Error     string     `json:"isapi_error,omitempty"`
}

// ISAPIInfo summarises deviceInfo (no credentials).
type ISAPIInfo struct {
	Model      string `json:"model"`
	Firmware   string `json:"firmware"`
	DeviceType string `json:"device_type"`
	Serial     string `json:"serial"`
	Channels   int    `json:"channels,omitempty"`
}

const maxPrefixBits = 22 // at most 1024 addresses

func discoverONVIF(ctx context.Context, timeout time.Duration) ([]onvif.Match, error) {
	return onvif.Discover(ctx, "", timeout)
}

// isPrivate accepts RFC 1918, loopback, link-local and CGNAT (RFC 6598) space.
func isPrivate(a netip.Addr) bool {
	cgnat := netip.MustParsePrefix("100.64.0.0/10")
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || cgnat.Contains(a)
}

// expandCIDR validates the range and returns its host addresses (network and
// broadcast addresses excluded for prefixes shorter than /31).
func expandCIDR(cidr string, allowPublic bool) ([]netip.Addr, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(cidr))
	if err != nil {
		return nil, fmt.Errorf("invalid CIDR: %w", err)
	}
	if !p.Addr().Is4() {
		return nil, fmt.Errorf("only IPv4 ranges are supported")
	}
	if p.Bits() < maxPrefixBits {
		return nil, fmt.Errorf("range too large: /%d (maximum /%d)", p.Bits(), maxPrefixBits)
	}
	p = p.Masked()
	var hosts []netip.Addr
	for a := p.Addr(); p.Contains(a); a = a.Next() {
		hosts = append(hosts, a)
	}
	if !allowPublic {
		for _, a := range []netip.Addr{hosts[0], hosts[len(hosts)-1]} {
			if !isPrivate(a) {
				return nil, fmt.Errorf("%s is not a private range; use -allow-public only for networks you are authorised to scan", p)
			}
		}
	}
	if p.Bits() < 31 && len(hosts) > 2 {
		hosts = hosts[1 : len(hosts)-1]
	}
	return hosts, nil
}

func parsePorts(s string) ([]int, error) {
	seen := map[int]bool{}
	var out []int
	for _, f := range strings.Split(s, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(f))
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("invalid port %q", f)
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	if len(out) == 0 || len(out) > 16 {
		return nil, fmt.Errorf("specify 1-16 ports")
	}
	sort.Ints(out)
	return out, nil
}

// scan dials every host:port with bounded concurrency and returns hosts with
// at least one open port, sorted by address.
func scan(ctx context.Context, hosts []netip.Addr, ports []int, concurrency int, timeout time.Duration) []Candidate {
	type job struct {
		host netip.Addr
		port int
	}
	jobs := make(chan job)
	var mu sync.Mutex
	open := map[netip.Addr][]int{}
	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := net.Dialer{Timeout: timeout}
			for j := range jobs {
				conn, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(j.host, uint16(j.port)).String())
				if err != nil {
					continue
				}
				conn.Close()
				mu.Lock()
				open[j.host] = append(open[j.host], j.port)
				mu.Unlock()
			}
		}()
	}
feed:
	for _, h := range hosts {
		for _, p := range ports {
			select {
			case jobs <- job{h, p}:
			case <-ctx.Done():
				break feed
			}
		}
	}
	close(jobs)
	wg.Wait()
	var out []Candidate
	for h, ps := range open {
		sort.Ints(ps)
		out = append(out, Candidate{Address: h.String(), OpenPorts: ps})
	}
	sort.Slice(out, func(i, j int) bool {
		return netip.MustParseAddr(out[i].Address).Less(netip.MustParseAddr(out[j].Address))
	})
	return out
}
