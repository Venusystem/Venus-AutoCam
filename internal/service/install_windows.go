//go:build windows

package service

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// InstallOptions configures Install.
type InstallOptions struct {
	// ExePath is the absolute path of venus-agent.exe.
	ExePath string
	// Args are passed to the service on start, e.g. run -config <path>.
	Args []string
	// DataDir (config, database, token, logs) gets a protected ACL:
	// SYSTEM and Administrators full control, the service's virtual
	// account modify. Inheritance from the parent is removed.
	DataDir string
	// SkipACL leaves DataDir permissions unchanged.
	SkipACL bool
}

// VirtualAccount is the per-service virtual account the agent runs as.
const VirtualAccount = `NT SERVICE\` + Name

// Install registers the service: automatic (delayed) start, running as the
// NT SERVICE\VenusGuardAgent virtual account (no password, no interactive
// logon, own DPAPI profile), with recovery actions restart after 10s, 30s
// and 60s and a failure-count reset after one day. Recovery also applies to
// non-crash failures (non-zero exit codes such as the update-staged code).
func Install(o InstallOptions) error {
	if o.ExePath == "" {
		return errors.New("executable path required")
	}
	m, e := mgr.Connect()
	if e != nil {
		return fmt.Errorf("connect to service manager (run elevated): %w", e)
	}
	defer m.Disconnect()
	if s, e := m.OpenService(Name); e == nil {
		s.Close()
		return fmt.Errorf("service %s already exists; run uninstall-service first", Name)
	}
	s, e := m.CreateService(Name, o.ExePath, mgr.Config{
		DisplayName:      DisplayName,
		Description:      Description,
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: true,
		ErrorControl:     mgr.ErrorNormal,
		ServiceStartName: VirtualAccount,
		SidType:          windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}, o.Args...)
	if e != nil {
		return fmt.Errorf("create service: %w", e)
	}
	defer s.Close()
	actions := []mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 10 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
	}
	if e = s.SetRecoveryActions(actions, uint32((24 * time.Hour).Seconds())); e != nil {
		return fmt.Errorf("set recovery actions: %w", e)
	}
	if e = s.SetRecoveryActionsOnNonCrashFailures(true); e != nil {
		return fmt.Errorf("enable recovery on non-crash failures: %w", e)
	}
	if o.DataDir != "" && !o.SkipACL {
		if e = protectDataDir(o.DataDir); e != nil {
			return fmt.Errorf("service created, but setting ACL on %s failed: %w", o.DataDir, e)
		}
	}
	return nil
}

// protectDataDir replaces the directory DACL (inherited by children):
// SYSTEM and Administrators full control, the service SID modify.
func protectDataDir(dir string) error {
	sid, _, _, e := windows.LookupSID("", VirtualAccount)
	if e != nil {
		return fmt.Errorf("look up %s: %w", VirtualAccount, e)
	}
	sddl := "D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;" + sid.String() + ")"
	sd, e := windows.SecurityDescriptorFromString(sddl)
	if e != nil {
		return e
	}
	dacl, _, e := sd.DACL()
	if e != nil {
		return e
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// Uninstall stops (best effort, up to 30s) and deletes the service. Data,
// configuration, the database and tokens are left in place.
func Uninstall() error {
	m, e := mgr.Connect()
	if e != nil {
		return fmt.Errorf("connect to service manager (run elevated): %w", e)
	}
	defer m.Disconnect()
	s, e := m.OpenService(Name)
	if e != nil {
		return fmt.Errorf("service %s not installed: %w", Name, e)
	}
	defer s.Close()
	if st, e := s.Control(svc.Stop); e == nil {
		deadline := time.Now().Add(30 * time.Second)
		for st.State != svc.Stopped && time.Now().Before(deadline) {
			time.Sleep(500 * time.Millisecond)
			if st, e = s.Query(); e != nil {
				break
			}
		}
	}
	if e = s.Delete(); e != nil {
		return fmt.Errorf("delete service: %w", e)
	}
	return nil
}
