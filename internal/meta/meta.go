// Package meta holds platform metadata: permissions, roles, menus, monitoring
// policies (severity, confirmation, escalation, rate limits, templates,
// retention) and subscription packages. Defaults are embedded; administrators
// publish new versions which are validated before activation.
package meta

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Venusystem/venus-guard/internal/model"
)

//go:embed defaults/*.json
var defaults embed.FS

// Kinds that can be versioned through the admin API.
const (
	KindPermissions = "permissions"
	KindPolicies    = "policies"
	KindProfiles    = "profiles"
)

var Severities = []string{"critical", "major", "minor", "info"}

type Permission struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type RoleTemplate struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

type MenuItem struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Icon       string `json:"icon"`
	Permission string `json:"permission"`
}

type Permissions struct {
	Version     int            `json:"version"`
	Permissions []Permission   `json:"permissions"`
	Roles       []RoleTemplate `json:"roles"`
	Menu        []MenuItem     `json:"menu"`
}

type SeverityRule struct {
	Kind     string `json:"kind,omitempty"`
	CheckID  string `json:"check_id"`
	Severity string `json:"severity"`
}

type EscalationStep struct {
	Level        int `json:"level"`
	AfterMinutes int `json:"after_minutes"`
}

type Template struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type Policies struct {
	Version               int `json:"version"`
	HeartbeatStaleSeconds int `json:"heartbeat_stale_seconds"`
	Severity              struct {
		Default string         `json:"default"`
		Rules   []SeverityRule `json:"rules"`
	} `json:"severity"`
	ConfirmAfterSeconds map[string]int      `json:"confirm_after_seconds"`
	RecoveryHoldSeconds int                 `json:"recovery_hold_seconds"`
	Escalation          []EscalationStep    `json:"escalation"`
	RateLimits          map[string]int      `json:"rate_limits"`
	Retention           map[string]int      `json:"retention"`
	Templates           map[string]Template `json:"templates"`
}

type Limits struct {
	Cameras            int      `json:"cameras"`
	NVRs               int      `json:"nvrs"`
	Sites              int      `json:"sites"`
	Users              int      `json:"users"`
	SMSMonthly         int      `json:"sms_monthly"`
	MinIntervalSeconds int      `json:"min_interval_seconds"`
	RetentionDays      int      `json:"retention_days"`
	Reports            bool     `json:"reports"`
	Features           []string `json:"features"`
}

type Package struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Limits Limits `json:"limits"`
}

func decodeStrict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("trailing data")
	}
	return nil
}

func DefaultPermissions() Permissions {
	var p Permissions
	b, _ := defaults.ReadFile("defaults/permissions.json")
	if err := ParsePermissions(b, &p); err != nil {
		panic("embedded permissions invalid: " + err.Error())
	}
	return p
}

func DefaultPolicies() Policies {
	var p Policies
	b, _ := defaults.ReadFile("defaults/policies.json")
	if err := ParsePolicies(b, &p); err != nil {
		panic("embedded policies invalid: " + err.Error())
	}
	return p
}

func DefaultPackages() []Package {
	var p []Package
	b, _ := defaults.ReadFile("defaults/packages.json")
	if err := decodeStrict(b, &p); err != nil {
		panic(err)
	}
	for _, x := range p {
		if err := ValidatePackage(x); err != nil {
			panic(err)
		}
	}
	return p
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

func ValidID(s string) bool { return idPattern.MatchString(s) }

func ParsePermissions(b []byte, p *Permissions) error {
	if err := decodeStrict(b, p); err != nil {
		return fmt.Errorf("permissions: %w", err)
	}
	if p.Version < 1 {
		return errors.New("permissions: version must be >= 1")
	}
	known := map[string]bool{}
	for _, x := range p.Permissions {
		if !ValidID(x.ID) || known[x.ID] || x.Label == "" {
			return fmt.Errorf("permissions: invalid or duplicate permission %q", x.ID)
		}
		known[x.ID] = true
	}
	roles := map[string]bool{}
	for _, r := range p.Roles {
		if !ValidID(r.ID) || roles[r.ID] || r.Name == "" {
			return fmt.Errorf("permissions: invalid role %q", r.ID)
		}
		roles[r.ID] = true
		for _, x := range r.Permissions {
			if x != "*" && !known[x] {
				return fmt.Errorf("permissions: role %s references unknown permission %q", r.ID, x)
			}
		}
	}
	if !roles["company_admin"] {
		return errors.New("permissions: company_admin role is required")
	}
	menus := map[string]bool{}
	for _, m := range p.Menu {
		if !ValidID(m.ID) || menus[m.ID] || m.Label == "" || !known[m.Permission] {
			return fmt.Errorf("permissions: invalid menu item %q", m.ID)
		}
		menus[m.ID] = true
	}
	return nil
}

func validSeverity(s string) bool {
	for _, x := range Severities {
		if x == s {
			return true
		}
	}
	return false
}

func ParsePolicies(b []byte, p *Policies) error {
	if err := decodeStrict(b, p); err != nil {
		return fmt.Errorf("policies: %w", err)
	}
	if p.Version < 1 {
		return errors.New("policies: version must be >= 1")
	}
	if p.HeartbeatStaleSeconds < 60 || p.HeartbeatStaleSeconds > 3600 {
		return errors.New("policies: heartbeat_stale_seconds must be 60..3600")
	}
	if !validSeverity(p.Severity.Default) {
		return errors.New("policies: invalid default severity")
	}
	for _, r := range p.Severity.Rules {
		if r.CheckID == "" || !validSeverity(r.Severity) || (r.Kind != "" && r.Kind != "camera" && r.Kind != "nvr") {
			return fmt.Errorf("policies: invalid severity rule %+v", r)
		}
	}
	for _, s := range Severities {
		v, ok := p.ConfirmAfterSeconds[s]
		if !ok || v < 0 || v > 3600 {
			return fmt.Errorf("policies: confirm_after_seconds.%s must be 0..3600", s)
		}
	}
	if p.RecoveryHoldSeconds < 0 || p.RecoveryHoldSeconds > 3600 {
		return errors.New("policies: recovery_hold_seconds must be 0..3600")
	}
	if err := ValidateEscalation(p.Escalation); err != nil {
		return err
	}
	for _, k := range []string{"sms_per_hour", "email_per_hour"} {
		if p.RateLimits[k] < 1 {
			return fmt.Errorf("policies: rate_limits.%s must be >= 1", k)
		}
	}
	if p.Retention["audit_days"] < 365 || p.Retention["minimum_days"] < 1 {
		return errors.New("policies: retention.audit_days >= 365 and minimum_days >= 1 required")
	}
	for _, k := range []string{"opened", "recovered", "escalation", "digest", "account"} {
		t, ok := p.Templates[k]
		if !ok || t.Subject == "" || t.Body == "" || strings.ContainsAny(t.Subject, "\r\n") {
			return fmt.Errorf("policies: template %q missing or invalid", k)
		}
	}
	return nil
}

func ValidateEscalation(steps []EscalationStep) error {
	last := 1
	prevAfter := 0
	for _, s := range steps {
		if s.Level != last+1 || s.Level > 5 || s.AfterMinutes <= prevAfter || s.AfterMinutes > 7*24*60 {
			return errors.New("escalation: levels must be consecutive from 2 (max 5) with increasing after_minutes")
		}
		last, prevAfter = s.Level, s.AfterMinutes
	}
	return nil
}

func ValidatePackage(p Package) error {
	l := p.Limits
	if !ValidID(p.ID) || p.Name == "" {
		return errors.New("package: invalid id or name")
	}
	if l.Cameras < 1 || l.NVRs < 0 || l.Sites < 1 || l.Users < 1 || l.SMSMonthly < 0 {
		return errors.New("package: limits must be positive")
	}
	if l.MinIntervalSeconds < 5 || l.RetentionDays < 7 {
		return errors.New("package: min_interval_seconds >= 5 and retention_days >= 7 required")
	}
	return nil
}

// ValidateProfiles validates device profile metadata using the agent's rules.
func ValidateProfiles(b []byte) error {
	var p []model.Profile
	if err := json.Unmarshal(b, &p); err != nil {
		return fmt.Errorf("profiles: %w", err)
	}
	if len(p) == 0 {
		return errors.New("profiles: empty")
	}
	return model.Validate(model.Config{Database: "x", CloudURL: "https://x"}, p)
}

// Validate checks a document of the given kind.
func Validate(kind string, b []byte) error {
	switch kind {
	case KindPermissions:
		var p Permissions
		return ParsePermissions(b, &p)
	case KindPolicies:
		var p Policies
		return ParsePolicies(b, &p)
	case KindProfiles:
		return ValidateProfiles(b)
	}
	return fmt.Errorf("unknown metadata kind %q", kind)
}

func Checksum(b []byte) string {
	var buf bytes.Buffer
	if json.Compact(&buf, b) != nil {
		buf.Reset()
		buf.Write(b)
	}
	h := sha256.Sum256(buf.Bytes())
	return hex.EncodeToString(h[:])
}

// SeverityFor resolves incident severity: the most specific matching rule wins.
func (p Policies) SeverityFor(kind, checkID string) string {
	best := ""
	for _, r := range p.Severity.Rules {
		if r.CheckID != checkID {
			continue
		}
		if r.Kind == kind {
			return r.Severity
		}
		if r.Kind == "" && best == "" {
			best = r.Severity
		}
	}
	if best != "" {
		return best
	}
	return p.Severity.Default
}

// Render substitutes {{name}} placeholders. Unknown placeholders are left visible.
func Render(t string, vars map[string]string) string {
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys)*2)
	for _, k := range keys {
		pairs = append(pairs, "{{"+k+"}}", vars[k])
	}
	return strings.NewReplacer(pairs...).Replace(t)
}

// Expand resolves "*" to every permission.
func (p Permissions) Expand(perms []string) []string {
	for _, x := range perms {
		if x == "*" {
			all := make([]string, 0, len(p.Permissions))
			for _, y := range p.Permissions {
				all = append(all, y.ID)
			}
			return all
		}
	}
	return perms
}

func (p Permissions) Known(id string) bool {
	for _, x := range p.Permissions {
		if x.ID == id {
			return true
		}
	}
	return false
}
