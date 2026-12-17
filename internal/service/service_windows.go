//go:build windows

package service

import (
	"context"
	"golang.org/x/sys/windows/svc"
	"os"
	"os/signal"
)

type handler struct{ fn func(context.Context) error }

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
			if e != nil {
				return false, 1
			}
			return false, 0
		case r := <-req:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				if <-done != nil {
					return false, 1
				}
				return false, 0
			}
		}
	}
}
func Run(fn func(context.Context) error) error {
	yes, e := svc.IsWindowsService()
	if e != nil {
		return e
	}
	if yes {
		return svc.Run("VenusGuardAgent", handler{fn})
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return fn(ctx)
}
