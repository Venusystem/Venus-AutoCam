package checks

import (
	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/vault"
)

// CredentialSource resolves a device CredentialRef to a credential. Lookup
// must not log the credential. A false result means "unavailable" (missing
// entry, vault error or tamper); checks report that as UNKNOWN.
type CredentialSource interface {
	Lookup(ref string) (vault.Credential, bool)
}

// VaultSource adapts a vault.Store to a CredentialSource.
func VaultSource(s vault.Store) CredentialSource { return vaultSource{s} }

type vaultSource struct{ s vault.Store }

func (v vaultSource) Lookup(ref string) (vault.Credential, bool) {
	c, err := v.s.Get(ref)
	return c, err == nil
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
	c, ok := a.Creds.Lookup(d.CredentialRef)
	if !ok {
		return nil, "Credential unavailable in vault"
	}
	return &c, ""
}
