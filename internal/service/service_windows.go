//go:build windows

package service

import (
	"context"
	"errors"
	"os"
	"os/signal"

	"golang.org/x/sys/windows/svc"
)

type handler struct{ fn func(context.Context) error }

// exitStatus maps fn's error to (serviceSpecific, exitCode) for the SCM.
// A non-zero code makes the SCM apply the configured recovery actions
// (Install enables them for non-crash failures too).
func exitStatus(e error) (bool, uint32) {
	if e == nil {
		return false, 0
	}
	var xe *ExitError
	if errors.As(e, &xe) {
		return true, uint32(xe.Code)
	}
	return false, 1
}

func (h handler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	status <- svc.Status{State: svc.StartPending}
	done := make(chan error, 1)
	go func() { done <- h.fn(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case e := <-done:
			return exitStatus(e)
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				return exitStatus(<-done)
			}
		}
	}
}

// IsService reports whether the process was started by the SCM.
func IsService() bool {
	yes, e := svc.IsWindowsService()
	return e == nil && yes
}

// Run runs fn under the SCM when started as a service, else in the
// foreground until Ctrl+C.
func Run(fn func(context.Context) error) error {
	if IsService() {
		var runErr error
		e := svc.Run(Name, handler{func(ctx context.Context) error {
			runErr = fn(ctx)
			return runErr
		}})
		if e != nil {
			return e
		}
		return runErr
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return fn(ctx)
}
