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
	return nil
}
