package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

type Device struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ParentID string `json:"parent_id,omitempty"`
	Kind     string `json:"kind"`
	Profile  string `json:"profile"`
	Address  string `json:"address"`
	RTSP     string `json:"rtsp,omitempty"`
	// CredentialRef names an entry in the local credential vault (DPAPI on Windows).
	// Credentials themselves never appear in config, events, logs or the cloud.
	CredentialRef string `json:"credential_ref,omitempty"`
	// Channel is the NVR channel number for cameras recorded by a parent NVR.
	Channel int `json:"channel,omitempty"`
}
type Check struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Interval   int    `json:"interval_seconds"`
	Timeout    int    `json:"timeout_seconds"`
	Failures   int    `json:"failure_threshold"`
	Recoveries int    `json:"recovery_threshold"`
	Port       int    `json:"port,omitempty"`
	Path       string `json:"path,omitempty"`
	Enabled    bool   `json:"enabled"`
	// ViaParent marks a check that is answered by the camera's parent NVR
	// rather than the camera itself. Check types in viaParentTypes are
	// always treated as routed via the parent.
	ViaParent bool `json:"via_parent,omitempty"`
}

// viaParentTypes are check types whose answer comes from the parent NVR
// (channel status, recording search, video-loss), not the camera's own address.
var viaParentTypes = map[string]bool{
	CheckHikChannel: true,
	CheckRecording:  true,
	CheckVideoLoss:  true,
}

// RoutesViaParent reports whether the check depends on the parent NVR being reachable.
func (c Check) RoutesViaParent() bool {
	return c.ViaParent || viaParentTypes[c.Type]
}

type Profile struct {
	ID           string  `json:"id"`
	Manufacturer string  `json:"manufacturer"`
	Checks       []Check `json:"checks"`
}
type Config struct {
	CloudURL     string   `json:"cloud_url"`
	ProfilesFile string   `json:"profiles_file"`
	Database     string   `json:"database"`
	FFprobe      string   `json:"ffprobe"`
	Devices      []Device `json:"devices"`

	// Lanes sizes the scheduler's bounded worker pools. Zero means default.
	Lanes Lanes `json:"lanes,omitempty"`
	// OutboxMaxRows caps the local event buffer; above it, superseded
	// UNKNOWN/PASS transitions are compacted away. Zero means 200000.
	OutboxMaxRows int `json:"outbox_max_rows,omitempty"`
	// TokenPath is where the protected agent token is stored. Empty means
	// next to the database (DPAPI-protected on Windows, 0600 file elsewhere).
	TokenPath string `json:"token_path,omitempty"`
	// ParentCheckID names the NVR check whose FAIL state marks cameras'
	// via-NVR checks UNKNOWN. Empty means "connectivity".
	ParentCheckID string `json:"parent_check_id,omitempty"`
	// UpdatePublicKey is a base64 ed25519 key used only when no key was
	// compiled into the binary.
	UpdatePublicKey string `json:"update_public_key,omitempty"`
	// UpdateCheckMinutes is the update poll interval. Zero means 360; negative disables.
	UpdateCheckMinutes int `json:"update_check_minutes,omitempty"`
	// VaultPath is the local device credential vault (internal/vault).
	// Empty means vault.json next to the database.
	VaultPath string `json:"vault_path,omitempty"`
	// FFmpeg is the ffmpeg binary used by frozen-video checks.
	FFmpeg string `json:"ffmpeg,omitempty"`
	// DeviceTLS sets per-device HTTPS trust (keyed by device ID); a device
	// listed here is contacted over HTTPS.
	DeviceTLS map[string]DeviceTLS `json:"device_tls,omitempty"`
	// LogFile enables a size-capped rotating log file. LogMaxBytes defaults to 10 MiB.
	LogFile     string `json:"log_file,omitempty"`
	LogMaxBytes int64  `json:"log_max_bytes,omitempty"`
}

// DeviceTLS is a device's HTTPS trust policy: a CA bundle and/or a
// SHA-256 pin of the leaf certificate.
type DeviceTLS struct {
	CAFile    string `json:"ca_file,omitempty"`
	PinSHA256 string `json:"pin_sha256,omitempty"`
}

// Lanes is the number of concurrent workers per scheduler lane.
type Lanes struct {
	TCP   int `json:"tcp,omitempty"`
	API   int `json:"api,omitempty"`
	Video int `json:"video,omitempty"`
}
type Result struct {
	Status string
	Detail string
}

const (
	Pass        = "PASS"
	Fail        = "FAIL"
	Unknown     = "UNKNOWN"
	Unsupported = "NOT_SUPPORTED"
)

type State struct {
	Status     string `json:"status"`
	Failures   int    `json:"failures"`
	Recoveries int    `json:"recoveries"`
}

func (s State) Apply(r Result, c Check) State {
	switch r.Status {
	case Pass:
		s.Failures = 0
		s.Recoveries++
		if s.Recoveries >= c.Recoveries || s.Status == Pass {
			s.Status = Pass
		}
	case Fail:
		s.Recoveries = 0
		s.Failures++
		if s.Failures >= c.Failures {
			s.Status = Fail
		}
	default:
		s.Recoveries = 0
		s.Failures = 0
		s.Status = r.Status
	}
	if s.Status == "" {
		s.Status = Unknown
	}
	return s
}

type Event struct {
	Seq      int64     `json:"seq"`
	DeviceID string    `json:"device_id"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	ParentID string    `json:"parent_id,omitempty"`
	CheckID  string    `json:"check_id"`
	Status   string    `json:"status"`
	Detail   string    `json:"detail"`
	At       time.Time `json:"at"`
}

func Load(path string, v any) error {
	b, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}
func Validate(c Config, profiles []Profile) error {
	ids := map[string]Device{}
	ps := map[string]bool{}
	for _, p := range profiles {
		if p.ID == "" || ps[p.ID] {
			return errors.New("invalid or duplicate profile")
		}
		ps[p.ID] = true
		checks := map[string]bool{}
		for _, x := range p.Checks {
			if x.ID == "" || checks[x.ID] || x.Interval < 1 || x.Timeout < 1 || x.Failures < 1 || x.Recoveries < 1 {
				return fmt.Errorf("invalid check in %s", p.ID)
			}
			checks[x.ID] = true
		}
	}
	for _, d := range c.Devices {
		if d.ID == "" || d.Name == "" || d.Address == "" || !ps[d.Profile] || ids[d.ID].ID != "" {
			return errors.New("invalid device or profile")
		}
		if d.Kind != "camera" && d.Kind != "nvr" {
			return errors.New("kind must be camera or nvr")
		}
		ids[d.ID] = d
	}
	for _, d := range c.Devices {
		if d.ParentID != "" && (d.Kind != "camera" || ids[d.ParentID].Kind != "nvr") {
			return errors.New("parent must be an NVR")
		}
	}
	if c.Database == "" || c.CloudURL == "" {
		return errors.New("database and cloud_url required")
	}
	if c.Lanes.TCP < 0 || c.Lanes.API < 0 || c.Lanes.Video < 0 {
		return errors.New("lane sizes must not be negative")
	}
	if c.OutboxMaxRows < 0 || c.LogMaxBytes < 0 {
		return errors.New("outbox_max_rows and log_max_bytes must not be negative")
	}
	return nil
}
