//go:build !windows

package vault

// Open opens the platform default vault. On non-Windows platforms this is the
// AES-256-GCM development vault with its key stored next to it in path+".key".
func Open(path string) (Store, error) {
	return OpenAES(path, path+".key")
}

// DefaultScheme names the scheme Open uses on this platform.
const DefaultScheme = aesScheme
