// Command venus-agent is the Venus Guard on-site monitoring agent.
//
// Usage:
//
//	venus-agent [run] -config agent.local.json [-token-file FILE]
//	venus-agent enroll -config agent.local.json -code CODE [-force]
//	venus-agent status -config agent.local.json
//	venus-agent install-service -config C:\ProgramData\VenusGuard\agent.local.json [-no-acl]
//	venus-agent uninstall-service
//	venus-agent apply-update -config agent.local.json
//	venus-agent version
//
// With no subcommand the agent runs (compatible with the v0.1 service
// command line `-config X -token-file Y`).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Venusystem/venus-guard/internal/edge"
	"github.com/Venusystem/venus-guard/internal/edge/tokenstore"
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/service"
	"github.com/Venusystem/venus-guard/internal/update"
)

// version is set at build time: -ldflags "-X main.version=1.2.3".
// Release builds use a semantic version; "dev" builds cannot accept
// updates because their version cannot be compared.
var version = "dev"

// defaultConfigPath is %ProgramData%\VenusGuard\agent.local.json on Windows
// (where the installer writes it, so `install-service` needs no flags) and
// agent.local.json in the working directory elsewhere.
func defaultConfigPath() string {
	if runtime.GOOS == "windows" {
		if pd := os.Getenv("ProgramData"); pd != "" {
			return filepath.Join(pd, "VenusGuard", "agent.local.json")
		}
	}
	return "agent.local.json"
}

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage: venus-agent <command> [flags]

commands:
  run                 run the agent (default when no command is given)
  enroll              exchange an enrollment code for an agent identity and token
  status              print local queue depth, last heartbeat and per-device state
  install-service     register the Windows service (run elevated)
  uninstall-service   remove the Windows service (data is kept)
  apply-update        verify and install a staged signed update (service stopped)
  version             print the agent version
`)
}

func realMain(args []string, stdout, stderr io.Writer) int {
	cmd := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var e error
	switch cmd {
	case "run":
		e = cmdRun(args, stderr)
	case "enroll":
		e = cmdEnroll(args, stdout, stderr)
	case "status":
		e = cmdStatus(args, stdout, stderr)
	case "install-service":
		e = cmdInstall(args, stdout, stderr)
	case "uninstall-service":
		e = cmdUninstall(args, stdout, stderr)
	case "apply-update":
		e = cmdApplyUpdate(args, stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, version)
	case "help", "-h", "--help":
		usage(stdout)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n", cmd)
		usage(stderr)
		return 2
	}
	if e == nil {
		return 0
	}
	if errors.Is(e, flag.ErrHelp) {
		return 2
	}
	var xe *service.ExitError
	if errors.As(e, &xe) {
		log.Print(xe.Error())
		return xe.Code
	}
	fmt.Fprintf(stderr, "venus-agent %s: %v\n", cmd, e)
	return 1
}

func newFlags(name string, stderr io.Writer) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := fs.String("config", defaultConfigPath(), "configuration path")
	return fs, cfg
}

// loadConfig reads and validates the config and profiles, resolving
// relative paths against the config file's directory.
func loadConfig(path string) (model.Config, []model.Profile, error) {
	var c model.Config
	var p []model.Profile
	abs, e := filepath.Abs(path)
	if e != nil {
		return c, nil, e
	}
	if e = model.Load(abs, &c); e != nil {
		return c, nil, e
	}
	base := filepath.Dir(abs)
	for _, f := range []*string{&c.ProfilesFile, &c.Database, &c.TokenPath, &c.LogFile, &c.VaultPath} {
		if *f != "" && *f != ":memory:" && !filepath.IsAbs(*f) {
			*f = filepath.Join(base, *f)
		}
	}
	for id, t := range c.DeviceTLS {
		if t.CAFile != "" && !filepath.IsAbs(t.CAFile) {
			t.CAFile = filepath.Join(base, t.CAFile)
			c.DeviceTLS[id] = t
		}
	}
	if e = model.Load(c.ProfilesFile, &p); e != nil {
		return c, nil, e
	}
	if e = model.Validate(c, p); e != nil {
		return c, nil, e
	}
	return c, p, nil
}

func setupLogging(c model.Config) (io.Closer, error) {
	path := c.LogFile
	if path == "" && service.IsService() {
		// The SCM discards stderr; default to a capped file next to the database.
		path = filepath.Join(filepath.Dir(c.Database), "logs", "agent.log")
	}
	if path == "" {
		return nil, nil
	}
	rf, e := service.OpenRotatingFile(path, c.LogMaxBytes, 5)
	if e != nil {
		return nil, e
	}
	log.SetOutput(fileFirst{file: rf, console: os.Stderr})
	return rf, nil
}

// fileFirst writes every log line to the file, then best-effort to the
// console. io.MultiWriter stops at the first failing writer, and under the
// Windows SCM stderr is not a valid handle, so with MultiWriter(stderr, file)
// the service log stayed empty (found in the Windows end-to-end run).
type fileFirst struct {
	file    io.Writer
	console io.Writer
}

func (w fileFirst) Write(p []byte) (int, error) {
	n, err := w.file.Write(p)
	_, _ = w.console.Write(p)
	return n, err
}

func cmdRun(args []string, stderr io.Writer) error {
	fs, cfgPath := newFlags("run", stderr)
	tokenFile := fs.String("token-file", "", "development/legacy fallback: file holding the agent token")
	if e := fs.Parse(args); e != nil {
		return e
	}
	c, p, e := loadConfig(*cfgPath)
	if e != nil {
		return e
	}
	if closer, e := setupLogging(c); e != nil {
		return fmt.Errorf("open log file: %w", e)
	} else if closer != nil {
		defer closer.Close()
	}

	// Fallbacks are used only when no enrolled token is stored.
	fallback := strings.TrimSpace(os.Getenv("VENUS_AGENT_TOKEN"))
	if *tokenFile != "" {
		b, e := os.ReadFile(*tokenFile)
		if e != nil {
			return errors.New("cannot read agent token file")
		}
		fallback = strings.TrimSpace(string(b))
	}
	creds, e := edge.LoadCredentials(tokenstore.Open(edge.TokenPath(c)), fallback)
	if e != nil {
		return e
	}

	pub, e := update.ResolvePublicKey(c.UpdatePublicKey)
	if e != nil {
		log.Printf("signed updates disabled: %v", e)
		pub = nil
	}
	exe, _ := os.Executable()
	log.Printf("venus-agent %s starting: %d devices", version, len(c.Devices))
	return service.Run(func(ctx context.Context) error {
		e := edge.Run(ctx, c, p, edge.Options{
			Version:         version,
			Credentials:     creds,
			UpdatePublicKey: pub,
			ExePath:         exe,
		})
		if errors.Is(e, update.ErrStaged) {
			return &service.ExitError{Code: update.ExitCodeUpdateStaged, Err: e}
		}
		return e
	})
}

func cmdEnroll(args []string, stdout, stderr io.Writer) error {
	fs, cfgPath := newFlags("enroll", stderr)
	code := fs.String("code", "", "single-use enrollment code (or env VENUS_ENROLL_CODE)")
	force := fs.Bool("force", false, "replace an existing agent identity")
	host := fs.String("hostname", "", "hostname to report (default: this computer's name)")
	if e := fs.Parse(args); e != nil {
		return e
	}
	if *code == "" {
		*code = os.Getenv("VENUS_ENROLL_CODE")
	}
	c, _, e := loadConfig(*cfgPath)
	if e != nil {
		return e
	}
	id, e := edge.Enroll(context.Background(), c, *code, edge.EnrollOptions{Version: version, Hostname: *host, Force: *force})
	if e != nil {
		return e
	}
	fmt.Fprintf(stdout, "Enrolled as agent %s. Token stored under %s (not displayed).\n", id, filepath.Dir(edge.TokenPath(c)))
	return nil
}

func cmdStatus(args []string, stdout, stderr io.Writer) error {
	fs, cfgPath := newFlags("status", stderr)
	if e := fs.Parse(args); e != nil {
		return e
	}
	c, _, e := loadConfig(*cfgPath)
	if e != nil {
		return e
	}
	fmt.Fprintf(stdout, "Agent version:     %s\n", version)
	return edge.PrintStatus(context.Background(), c, stdout)
}

func cmdInstall(args []string, stdout, stderr io.Writer) error {
	fs, cfgPath := newFlags("install-service", stderr)
	noACL := fs.Bool("no-acl", false, "do not change the data directory ACL")
	if e := fs.Parse(args); e != nil {
		return e
	}
	abs, e := filepath.Abs(*cfgPath)
	if e != nil {
		return e
	}
	if _, _, e = loadConfig(abs); e != nil {
		return fmt.Errorf("refusing to install with invalid configuration: %w", e)
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	if e = service.Install(service.InstallOptions{
		ExePath: exe,
		Args:    []string{"run", "-config", abs},
		DataDir: filepath.Dir(abs),
		SkipACL: *noACL,
	}); e != nil {
		return e
	}
	fmt.Fprintf(stdout, "Service %s installed (automatic, delayed start; account NT SERVICE\\%s).\n", service.Name, service.Name)
	fmt.Fprintln(stdout, "Enroll with `venus-agent enroll -config ... -code ...` if not done yet, then start it with: sc.exe start "+service.Name)
	return nil
}

func cmdUninstall(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("uninstall-service", flag.ContinueOnError)
	fs.SetOutput(stderr)
	if e := fs.Parse(args); e != nil {
		return e
	}
	if e := service.Uninstall(); e != nil {
		return e
	}
	fmt.Fprintf(stdout, "Service %s removed. Configuration, database and tokens were kept.\n", service.Name)
	return nil
}

func cmdApplyUpdate(args []string, stdout, stderr io.Writer) error {
	fs, cfgPath := newFlags("apply-update", stderr)
	if e := fs.Parse(args); e != nil {
		return e
	}
	c, _, e := loadConfig(*cfgPath)
	if e != nil {
		return e
	}
	pub, e := update.ResolvePublicKey(c.UpdatePublicKey)
	if e != nil {
		return e
	}
	if pub == nil {
		return errors.New("no update public key compiled in or configured")
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	v, e := update.ApplyStaged(exe, pub, version)
	if e != nil {
		return e
	}
	fmt.Fprintf(stdout, "Installed verified update %s; previous binary kept as %s.old. Start the service to run it.\n", v, filepath.Base(exe))
	return nil
}
