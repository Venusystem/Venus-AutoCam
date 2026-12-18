package checks

import (
	"errors"
	"strings"
	"testing"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/vault"
)

type errVault struct{ err error }

func (e errVault) Get(string) (vault.Credential, error) { return vault.Credential{}, e.err }
func (errVault) Put(string, vault.Credential) error     { return nil }
func (errVault) Delete(string) error                    { return nil }
func (errVault) List() ([]string, error)                { return nil, nil }

// A technician must be able to tell "never stored" from "stored for another
// account/computer" (the Windows service-account case) from the UNKNOWN detail.
func TestCredentialDetailExplainsTheProblem(t *testing.T) {
	cases := map[error]string{
		vault.ErrNotFound:        "No credential stored",
		vault.ErrTampered:        "cannot be decrypted on this computer/account",
		errors.New("disk error"): "vault unreadable",
	}
	for err, want := range cases {
		a := Adapter{Creds: VaultSource(errVault{err})}
		_, detail := a.credentialFor(model.Device{ID: "d", CredentialRef: "nvr-" + want[:3]})
		if !strings.Contains(detail, want) {
			t.Errorf("%v: detail %q, want %q", err, detail, want)
		}
		if strings.Contains(detail, "pw") {
			t.Errorf("detail must not contain secrets: %q", detail)
		}
	}
}
