package main

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/Venusystem/venus-guard/internal/model"
	"github.com/Venusystem/venus-guard/internal/vault"
)

var (
	requiredColumns = []string{"id", "name", "kind", "parent_id", "profile", "address", "channel", "credential_ref"}
	idPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	hostPattern     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,62})(\.[A-Za-z0-9]([A-Za-z0-9-]{0,62}))*$`)
)

const maxImportRows = 5000

func runImport(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	csvPath := fs.String("csv", "", "CSV file: id,name,kind,parent_id,profile,address,channel,credential_ref[,rtsp]")
	profilesPath := fs.String("profiles", "", "optional profiles.json to validate profile IDs")
	out := fs.String("out", "", "write JSON here instead of stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *csvPath == "" {
		return errors.New("import requires -csv")
	}
	f, err := os.Open(*csvPath)
	if err != nil {
		return err
	}
	defer f.Close()
	var profiles map[string]bool
	if *profilesPath != "" {
		var ps []model.Profile
		if err := model.Load(*profilesPath, &ps); err != nil {
			return fmt.Errorf("profiles: %w", err)
		}
		profiles = map[string]bool{}
		for _, p := range ps {
			profiles[p.ID] = true
		}
	}
	devices, err := importCSV(f, profiles)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(struct {
		Devices []model.Device `json:"devices"`
	}{devices}, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if *out != "" {
		return os.WriteFile(*out, b, 0o644)
	}
	_, err = stdout.Write(b)
	return err
}

// ValidationError lists every problem found, with CSV line numbers.
type ValidationError struct{ Problems []string }

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%d validation problem(s):\n  %s", len(e.Problems), strings.Join(e.Problems, "\n  "))
}

// importCSV parses and validates rows. profiles may be nil to skip profile checks.
func importCSV(r io.Reader, profiles map[string]bool) ([]model.Device, error) {
	cr := csv.NewReader(r)
	cr.TrimLeadingSpace = true
	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("read header: %w", err)
	}
	col := map[string]int{}
	for i, h := range header {
		col[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))] = i
	}
	for _, c := range requiredColumns {
		if _, ok := col[c]; !ok {
			return nil, fmt.Errorf("missing column %q", c)
		}
	}
	rtspCol, hasRTSP := col["rtsp"]
	get := func(rec []string, name string) string { return strings.TrimSpace(rec[col[name]]) }

	var devices []model.Device
	var problems []string
	lines := map[string]int{}
	for {
		rec, err := cr.Read()
		if err == io.EOF {
			break
		}
		line, _ := cr.FieldPos(0)
		if err != nil {
			problems = append(problems, fmt.Sprintf("line %d: %v", line, err))
			continue
		}
		if len(devices) >= maxImportRows {
			return nil, fmt.Errorf("more than %d rows", maxImportRows)
		}
		bad := func(format string, a ...any) {
			problems = append(problems, fmt.Sprintf("line %d: ", line)+fmt.Sprintf(format, a...))
		}
		d := model.Device{
			ID: get(rec, "id"), Name: get(rec, "name"), Kind: strings.ToLower(get(rec, "kind")),
			ParentID: get(rec, "parent_id"), Profile: get(rec, "profile"), Address: get(rec, "address"),
			CredentialRef: get(rec, "credential_ref"),
		}
		if hasRTSP {
			d.RTSP = strings.TrimSpace(rec[rtspCol])
		}
		if !idPattern.MatchString(d.ID) {
			bad("invalid id %q", d.ID)
		} else if prev, dup := lines[d.ID]; dup {
			bad("duplicate id %q (first on line %d)", d.ID, prev)
		} else {
			lines[d.ID] = line
		}
		if d.Name == "" || len(d.Name) > 128 {
			bad("name required (max 128 characters)")
		}
		if d.Kind != "camera" && d.Kind != "nvr" {
			bad("kind must be camera or nvr")
		}
		if d.Profile == "" || (profiles != nil && !profiles[d.Profile]) {
			bad("unknown profile %q", d.Profile)
		}
		if net.ParseIP(d.Address) == nil && !hostPattern.MatchString(d.Address) {
			bad("invalid address %q", d.Address)
		}
		if d.CredentialRef != "" && !vault.ValidRef(d.CredentialRef) {
			bad("invalid credential_ref")
		}
		if ch := get(rec, "channel"); ch != "" {
			n, err := strconv.Atoi(ch)
			if err != nil || n < 1 || n > 512 {
				bad("channel must be 1-512")
			}
			d.Channel = n
		}
		if d.Kind == "nvr" && (d.ParentID != "" || d.Channel != 0) {
			bad("an nvr cannot have parent_id or channel")
		}
		if d.ParentID != "" && d.Channel == 0 {
			bad("camera with parent_id needs a channel")
		}
		if d.RTSP != "" {
			if u, err := url.Parse(d.RTSP); err != nil || u.Scheme != "rtsp" || u.Host == "" || u.User != nil {
				bad("rtsp must be an rtsp:// URL without credentials")
			}
		}
		devices = append(devices, d)
	}
	kinds := map[string]string{}
	for _, d := range devices {
		kinds[d.ID] = d.Kind
	}
	channels := map[string]string{}
	for _, d := range devices {
		if d.ParentID == "" {
			continue
		}
		if kinds[d.ParentID] != "nvr" {
			problems = append(problems, fmt.Sprintf("line %d: parent_id %q is not an nvr in this file", lines[d.ID], d.ParentID))
		}
		key := d.ParentID + "#" + strconv.Itoa(d.Channel)
		if other, dup := channels[key]; dup {
			problems = append(problems, fmt.Sprintf("line %d: channel %d of %s already used by %s", lines[d.ID], d.Channel, d.ParentID, other))
		}
		channels[key] = d.ID
	}
	if len(problems) > 0 {
		return nil, &ValidationError{Problems: problems}
	}
	return devices, nil
}
