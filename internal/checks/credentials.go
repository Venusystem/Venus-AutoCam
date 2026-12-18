package checks

import (
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/vault"
)

// CredentialSource resolves a device CredentialRef to a credential. Lookup
// must not log the credential. A false result means "unavailable" (missing
// entry, vault error or tamper); checks report that as UNKNOWN.
type CredentialSource interface {
	Lookup(ref string) (vault.Credential, bool)
}

// credentialErrSource is implemented by sources that can say why a lookup
// failed, so the UNKNOWN detail tells a technician what to fix.
type credentialErrSource interface {
	LookupErr(ref string) (vault.Credential, error)
}

// VaultSource adapts a vault.Store to a CredentialSource.
func VaultSource(s vault.Store) CredentialSource { return vaultSource{s} }

type vaultSource struct{ s vault.Store }

func (v vaultSource) Lookup(ref string) (vault.Credential, bool) {
	c, err := v.s.Get(ref)
	return c, err == nil
}

func (v vaultSource) LookupErr(ref string) (vault.Credential, error) { return v.s.Get(ref) }

// credentialProblems logs each unusable reference once per process (never the
// credential itself), so the agent log explains a wall of UNKNOWN results.
var credentialProblems sync.Map

func credentialDetail(ref string, err error) string {
	var detail string
	switch {
	case errors.Is(err, vault.ErrNotFound):
		detail = fmt.Sprintf("No credential stored for %q; add it with `discover vault -set %s`", ref, ref)
	case errors.Is(err, vault.ErrTampered):
		detail = fmt.Sprintf("Credential %q cannot be decrypted on this computer/account; store it again with `discover vault -set %s`", ref, ref)
	default:
		detail = "Credential vault unreadable; see agent log"
	}
	if _, seen := credentialProblems.LoadOrStore(ref, true); !seen {
		log.Printf("credential %q unavailable: %v", ref, err)
	}
	return detail
}

// DeviceDirectory resolves device IDs, used to find a camera's parent NVR.
type DeviceDirectory interface {
	Device(id string) (model.Device, bool)
}

// DeviceMap is a DeviceDirectory over a map keyed by device ID.
type DeviceMap map[string]model.Device

// Device implements DeviceDirectory.
func (m DeviceMap) Device(id string) (model.Device, bool) {
	d, ok := m[id]
	return d, ok
}

// NewDeviceMap indexes devices by ID.
func NewDeviceMap(devices []model.Device) DeviceMap {
	m := DeviceMap{}
	for _, d := range devices {
		m[d.ID] = d
	}
	return m
}

// credentialFor returns the credential for a device. ok=false with a non-empty
// detail means a credential was configured but is unavailable.
func (a Adapter) credentialFor(d model.Device) (cred *vault.Credential, detail string) {
	if d.CredentialRef == "" {
		return nil, ""
	}
	if a.Creds == nil {
		return nil, "Credential vault not configured"
	}
	if es, ok := a.Creds.(credentialErrSource); ok {
		c, err := es.LookupErr(d.CredentialRef)
		if err != nil {
			return nil, credentialDetail(d.CredentialRef, err)
		}
		credentialProblems.Delete(d.CredentialRef)
		return &c, ""
	}
	c, ok := a.Creds.Lookup(d.CredentialRef)
	if !ok {
		return nil, "Credential unavailable in vault"
	}
	return &c, ""
}
