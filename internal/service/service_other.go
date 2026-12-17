//go:build !windows

package service

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// Run runs fn in the foreground until SIGINT/SIGTERM.
func Run(fn func(context.Context) error) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return fn(ctx)
}

// IsService reports whether the process runs under a service manager.
func IsService() bool { return false }

// InstallOptions configures Install.
type InstallOptions struct {
	ExePath   string
	Args      []string
	DataDir   string
	SkipACL   bool
	StartType string
}

var errWindowsOnly = errors.New("service installation is only supported on Windows")

// Install registers the Windows service. Not supported on this platform.
func Install(InstallOptions) error { return errWindowsOnly }

// Uninstall removes the Windows service. Not supported on this platform.
func Uninstall() error { return errWindowsOnly }
