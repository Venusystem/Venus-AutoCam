// Package service runs the agent as a Windows service (or in the foreground
// elsewhere), installs/uninstalls the service, and provides size-capped
// rotating file logging.
package service

import "fmt"

// Name is the Windows service name; the virtual account is NT SERVICE\<Name>.
const Name = "VenusGuardAgent"

// DisplayName and Description are shown in services.msc.
const (
	DisplayName = "Venus Guard Agent"
	Description = "Monitors CCTV cameras and recorders and reports health to Venus Guard cloud."
)

// ExitError asks Run to stop with a specific exit code (a service-specific
// exit code under the Windows service manager).
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return fmt.Sprintf("%v (exit code %d)", e.Err, e.Code) }
func (e *ExitError) Unwrap() error { return e.Err }
