package edge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"text/tabwriter"
	"time"

	"github.com/Venusystem/venus-guard/internal/edge/tokenstore"
	"github.com/Venusystem/venus-guard/internal/model"
)

// PrintStatus writes a local, secret-free status report: identity, queue
// depth, last heartbeat/flush results and per-device check state.
func PrintStatus(ctx context.Context, c model.Config, w io.Writer) error {
	if _, e := os.Stat(c.Database); errors.Is(e, os.ErrNotExist) {
		return fmt.Errorf("no local database at %s (agent never started or enrolled)", c.Database)
	}
	store, e := OpenStore(ctx, c.Database)
	if e != nil {
		return e
	}
	defer store.Close()

	get := func(k string) string {
		v, _ := store.Get(ctx, k)
		if v == "" {
			return "-"
		}
		return v
	}
	version, _ := store.SchemaVersion(ctx)
	depth, e := store.Depth(ctx)
	if e != nil {
		return e
	}
	fmt.Fprintf(w, "Database:          %s (schema v%d)\n", c.Database, version)
	fmt.Fprintf(w, "Agent ID:          %s\n", get(kvAgentID))
	fmt.Fprintf(w, "Enrolled at:       %s\n", get(kvEnrolledAt))
	fmt.Fprintf(w, "Token stored:      %s\n", tokenPresence(TokenPath(c)))
	fmt.Fprintf(w, "Token rotated at:  %s\n", get(kvTokenRotated))
	fmt.Fprintf(w, "Queue depth:       %d events\n", depth)
	if at, ok, _ := store.OldestPending(ctx); ok {
		fmt.Fprintf(w, "Oldest queued:     %s (%s ago)\n", at.UTC().Format(time.RFC3339), time.Since(at).Round(time.Second))
	}
	fmt.Fprintf(w, "Compacted total:   %s\n", get(kvCompacted))
	fmt.Fprintf(w, "Last heartbeat:    %s  result: %s\n", get(kvHeartbeatAt), get(kvHeartbeatRes))
	fmt.Fprintf(w, "Last heartbeat OK: %s\n", get(kvHeartbeatOKAt))
	fmt.Fprintf(w, "Last delivery:     %s  result: %s\n", get(kvFlushAt), get(kvFlushRes))
	if v := get(kvStagedUpdate); v != "-" {
		fmt.Fprintf(w, "Staged update:     %s\n", v)
	}

	rows, e := store.States(ctx)
	if e != nil {
		return e
	}
	names := map[string]model.Device{}
	for _, d := range c.Devices {
		names[d.ID] = d
	}
	fmt.Fprintln(w)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DEVICE\tNAME\tKIND\tCHECK\tSTATUS\tSINCE\tLAST CHECK\tDETAIL")
	for _, r := range rows {
		d := names[r.DeviceID]
		name, kind := d.Name, d.Kind
		if name == "" {
			name, kind = "(not in config)", "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.DeviceID, name, kind, r.CheckID, r.State.Status, dash(r.LastChangedAt), dash(r.LastCheckedAt), r.Detail)
	}
	return tw.Flush()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	if t, e := time.Parse(time.RFC3339Nano, s); e == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return s
}

// tokenPresence reports which token files exist, never their content.
func tokenPresence(path string) string {
	set := tokenstore.Open(path)
	var out string
	for _, s := range []struct {
		name  string
		store tokenstore.Store
	}{{"main", set.Main}, {"pending-rotation", set.Pending}, {"enrollment-handoff", set.Import}} {
		if _, e := os.Stat(s.store.Path()); e == nil {
			if out != "" {
				out += ", "
			}
			out += s.name
		}
	}
	if out == "" {
		return "no (" + path + ")"
	}
	return "yes: " + out + " (" + path + ")"
}
