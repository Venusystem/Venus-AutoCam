package hikvision

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TrackID returns the main-stream recording track for an NVR channel
// (channel*100 + 1, e.g. channel 3 -> 301), the convention in Hikvision docs.
func TrackID(channel int) string { return strconv.Itoa(channel*100 + 1) }

// TimeMode controls how search times are rendered and interpreted. Hikvision
// firmware is inconsistent: some devices treat "...Z" times as UTC, others as
// device-local wall clock (while still printing "Z"). This is UNVERIFIED on real
// hardware; configure per site after testing.
type TimeMode struct {
	// LocalOffset, when non-nil, means the device uses local wall-clock time at
	// this fixed UTC offset despite the "Z" suffix.
	LocalOffset *time.Location
}

func (m TimeMode) format(t time.Time) string {
	if m.LocalOffset != nil {
		return t.In(m.LocalOffset).Format("2006-01-02T15:04:05") + "Z"
	}
	return t.UTC().Format(searchTimeLayoutUTC)
}

// parse accepts RFC 3339 times; a trailing "Z" is reinterpreted as local wall
// clock when LocalOffset is set. Explicit numeric offsets are always honoured.
func (m TimeMode) parse(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if m.LocalOffset != nil && strings.HasSuffix(s, "Z") {
		return time.ParseInLocation("2006-01-02T15:04:05", strings.TrimSuffix(s, "Z"), m.LocalOffset)
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	// Some firmware omits the zone designator entirely; treat as UTC unless a
	// local offset is configured.
	loc := time.UTC
	if m.LocalOffset != nil {
		loc = m.LocalOffset
	}
	return time.ParseInLocation("2006-01-02T15:04:05", s, loc)
}

// ParseOffset parses "+03:00", "-05:30" or "Z" into a fixed zone.
func ParseOffset(s string) (*time.Location, error) {
	if s == "" || s == "Z" || s == "+00:00" {
		return time.UTC, nil
	}
	t, err := time.Parse("-07:00", s)
	if err != nil {
		return nil, fmt.Errorf("hikvision: invalid offset %q", s)
	}
	_, off := t.Zone()
	return time.FixedZone(s, off), nil
}

type cmSearchDescription struct {
	XMLName       xml.Name `xml:"CMSearchDescription"`
	Version       string   `xml:"version,attr"`
	Xmlns         string   `xml:"xmlns,attr"`
	SearchID      string   `xml:"searchID"`
	TrackIDs      []string `xml:"trackIDList>trackID"`
	Start         string   `xml:"timeSpanList>timeSpan>startTime"`
	End           string   `xml:"timeSpanList>timeSpan>endTime"`
	MaxResults    int      `xml:"maxResults"`
	Position      int      `xml:"searchResultPostion"` // sic: Hikvision's spelling
	MetadataDescr string   `xml:"metadataList>metadataDescriptor"`
}

// BuildSearch renders a CMSearchDescription for one track and time span.
func BuildSearch(searchID, track string, start, end time.Time, position int, mode TimeMode) ([]byte, error) {
	d := cmSearchDescription{
		Version:       "1.0",
		Xmlns:         "http://www.hikvision.com/ver20/XMLSchema",
		SearchID:      searchID,
		TrackIDs:      []string{track},
		Start:         mode.format(start),
		End:           mode.format(end),
		MaxResults:    maxSearchResults,
		Position:      position,
		MetadataDescr: defaultSearchMeta,
	}
	b, err := xml.Marshal(d)
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), b...), nil
}

// SearchMatch is one recorded segment.
type SearchMatch struct {
	TrackID string `xml:"trackID"`
	Start   string `xml:"timeSpan>startTime"`
	End     string `xml:"timeSpan>endTime"`
}

// SearchResult is a CMSearchResult document. Real firmware uses
// <searchMatchItem>; the RaCM specification example uses <matchElement>.
type SearchResult struct {
	XMLName       xml.Name
	ResponseOK    string        `xml:"responseStatus"`
	StatusString  string        `xml:"responseStatusStrg"`
	NumOfMatches  int           `xml:"numOfMatches"`
	Items         []SearchMatch `xml:"matchList>searchMatchItem"`
	SpecItems     []SearchMatch `xml:"matchList>matchElement"`
}

// Matches returns all segments regardless of element naming.
func (r SearchResult) Matches() []SearchMatch {
	return append(append([]SearchMatch(nil), r.Items...), r.SpecItems...)
}

// More reports whether the device has further result pages.
func (r SearchResult) More() bool { return strings.EqualFold(strings.TrimSpace(r.StatusString), "MORE") }

// NoMatches reports the documented "NO MATCHES" outcome.
func (r SearchResult) NoMatches() bool {
	return strings.EqualFold(strings.TrimSpace(r.StatusString), "NO MATCHES")
}

// InvalidTrack reports the documented "INVALID TRACK ID" outcome.
func (r SearchResult) InvalidTrack() bool {
	return strings.EqualFold(strings.TrimSpace(r.StatusString), "INVALID TRACK ID")
}

// ParseSearchResult decodes a CMSearchResult.
func ParseSearchResult(b []byte) (SearchResult, error) {
	var r SearchResult
	if err := xml.Unmarshal(b, &r); err != nil {
		return r, fmt.Errorf("hikvision: search result: %w", err)
	}
	if r.XMLName.Local != "CMSearchResult" {
		return r, fmt.Errorf("hikvision: unexpected search document <%s>", r.XMLName.Local)
	}
	return r, nil
}

// RecordingQuery describes a freshness check for one channel.
type RecordingQuery struct {
	Channel   int
	Freshness time.Duration // a segment must end within this window
	Mode      TimeMode
	Now       time.Time
}

// RecordingEvidence summarises what a search found.
type RecordingEvidence struct {
	Segments  int
	LatestEnd time.Time
	Fresh     bool
	// Outcome is "ok", "no-matches" or "invalid-track".
	Outcome string
}

// SearchRecordings queries the device for segments on the channel's main
// track overlapping [Now-Freshness, Now], paging at most maxSearchPages.
func (c *Client) SearchRecordings(ctx context.Context, q RecordingQuery) (RecordingEvidence, error) {
	start, end := q.Now.Add(-q.Freshness), q.Now
	idb := make([]byte, 16)
	rand.Read(idb)
	searchID := strings.ToUpper(hex.EncodeToString(idb))
	ev := RecordingEvidence{Outcome: "ok"}
	position := 0
	for page := 0; page < maxSearchPages; page++ {
		body, err := BuildSearch(searchID, TrackID(q.Channel), start, end, position, q.Mode)
		if err != nil {
			return ev, err
		}
		resp, err := c.Post(ctx, PathContentSearch, body)
		if err != nil {
			return ev, err
		}
		r, err := ParseSearchResult(resp)
		if err != nil {
			return ev, err
		}
		switch {
		case r.InvalidTrack():
			ev.Outcome = "invalid-track"
			return ev, nil
		case r.NoMatches():
			if ev.Segments == 0 {
				ev.Outcome = "no-matches"
			}
			return ev, nil
		}
		matches := r.Matches()
		for _, m := range matches {
			ev.Segments++
			t, err := q.Mode.parse(m.End)
			if err != nil {
				continue
			}
			if t.After(ev.LatestEnd) {
				ev.LatestEnd = t
			}
			if !t.Before(start) {
				ev.Fresh = true
			}
		}
		if ev.Fresh || !r.More() || len(matches) == 0 {
			break
		}
		position += len(matches)
	}
	if ev.Segments == 0 {
		ev.Outcome = "no-matches"
	}
	return ev, nil
}
