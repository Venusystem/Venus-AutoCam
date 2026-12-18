package vault

import (
	"crypto/sha1"
	"encoding/binary"
	"strconv"
	"strings"
	"unicode/utf16"
)

// ServiceName is the agent's Windows service; it must equal service.Name
// (checked by a test in cmd/agent). Its virtual account may read the vault.
const ServiceName = "VenusGuardAgent"

// ServiceAccountSID returns the SID of NT SERVICE\VenusGuardAgent.
func ServiceAccountSID() string { return serviceSID(ServiceName) }

// serviceSID derives a per-service SID the way Windows does (as shown by
// `sc showsid`): S-1-5-80 followed by the SHA-1 of the upper-cased service
// name in UTF-16LE, read as five little-endian 32-bit sub-authorities. It is
// computable before the service exists, so a vault written before
// install-service already grants the service read access.
func serviceSID(name string) string {
	u := utf16.Encode([]rune(strings.ToUpper(name)))
	b := make([]byte, 2*len(u))
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[2*i:], c)
	}
	h := sha1.Sum(b)
	var sb strings.Builder
	sb.WriteString("S-1-5-80")
	for i := 0; i < 5; i++ {
		sb.WriteString("-")
		sb.WriteString(strconv.FormatUint(uint64(binary.LittleEndian.Uint32(h[4*i:])), 10))
	}
	return sb.String()
}
