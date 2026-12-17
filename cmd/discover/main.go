// Command discover finds candidate cameras/NVRs on networks you are
// AUTHORISED to scan and produces agent configuration fragments.
//
//	discover -onvif [-timeout 3s]
//	discover -cidr 192.168.1.0/24 -ports 80,443,554,8000 [-concurrency 64] [-allow-public]
//	         [-probe-isapi -credential-ref REF -vault PATH [-isapi-port 80] [-isapi-scheme http]]
//	discover import -csv devices.csv [-profiles metadata/profiles.json] [-out devices.json]
//	discover vault -vault PATH (-list | -delete REF | -set REF -user NAME < password)
//
// Output is JSON on stdout. Credentials are never printed.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "discover:", err)
		os.Exit(1)
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "import":
			return runImport(args[1:], stdout)
		case "vault":
			return runVault(args[1:], stdin, stdout, stderr)
		}
	}
	return runScan(args, stdout, stderr)
}

func runScan(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("discover", flag.ContinueOnError)
	fs.SetOutput(stderr)
	onvifFlag := fs.Bool("onvif", false, "send one WS-Discovery probe on the local network")
	timeout := fs.Duration("timeout", 3*time.Second, "WS-Discovery listen time / overall bound")
	cidr := fs.String("cidr", "", "IPv4 range to TCP-scan (max /22)")
	ports := fs.String("ports", "80,443,554,8000", "comma-separated TCP ports (max 16)")
	concurrency := fs.Int("concurrency", 64, "parallel TCP dials (1-256)")
	dialTimeout := fs.Duration("dial-timeout", 800*time.Millisecond, "per-connection timeout")
	allowPublic := fs.Bool("allow-public", false, "permit scanning non-private address ranges (you must be authorised)")
	probeISAPI := fs.Bool("probe-isapi", false, "query ISAPI deviceInfo/channels on hosts with the ISAPI port open")
	credRef := fs.String("credential-ref", "", "vault reference used for ISAPI probing")
	vaultPath := fs.String("vault", "", "vault file for -credential-ref")
	isapiPort := fs.Int("isapi-port", 80, "ISAPI port")
	isapiScheme := fs.String("isapi-scheme", "http", "http or https (https uses system roots; device certificates must verify)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*onvifFlag && *cidr == "" {
		fs.Usage()
		return fmt.Errorf("specify -onvif and/or -cidr")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report := Report{GeneratedAt: time.Now().UTC()}
	if *onvifFlag {
		matches, err := discoverONVIF(ctx, *timeout)
		if err != nil {
			return err
		}
		report.ONVIF = matches
	}
	if *cidr != "" {
		hosts, err := expandCIDR(*cidr, *allowPublic)
		if err != nil {
			return err
		}
		portList, err := parsePorts(*ports)
		if err != nil {
			return err
		}
		if *concurrency < 1 || *concurrency > 256 {
			return fmt.Errorf("-concurrency must be 1-256")
		}
		report.Candidates = scan(ctx, hosts, portList, *concurrency, *dialTimeout)
		if *probeISAPI {
			if *credRef == "" || *vaultPath == "" {
				return fmt.Errorf("-probe-isapi requires -credential-ref and -vault")
			}
			p, err := newISAPIProber(*vaultPath, *credRef, *isapiScheme, *isapiPort)
			if err != nil {
				return err
			}
			p.enrich(ctx, &report)
		}
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}
