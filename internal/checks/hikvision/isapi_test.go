package hikvision

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Venusystem/venus-guard/internal/model"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseDeviceInfo(t *testing.T) {
	nvr, err := ParseDeviceInfo(fixture(t, "deviceinfo_nvr.xml"))
	if err != nil || nvr.Model != "DS-7608NI-K2/8P" || nvr.FirmwareVersion != "V4.30.085" || !nvr.IsRecorder() {
		t.Fatalf("nvr: %+v %v", nvr, err)
	}
	cam, err := ParseDeviceInfo(fixture(t, "deviceinfo_camera.xml"))
	if err != nil || cam.DeviceType != "IPCamera" || cam.IsRecorder() {
		t.Fatalf("camera: %+v %v", cam, err)
	}
	if _, err := ParseDeviceInfo(fixture(t, "hdd_ok.xml")); err == nil {
		t.Fatal("wrong document accepted")
	}
	r := InterpretDeviceInfo(nvr)
	if r.Status != model.Pass || strings.Contains(r.Detail, nvr.SerialNumber) {
		t.Fatalf("device info result %+v", r)
	}
}

func TestChannelStatus(t *testing.T) {
	l, err := ParseChannelStatus(fixture(t, "channel_status.xml"))
	if err != nil || len(l.Channels) != 4 {
		t.Fatalf("%+v %v", l, err)
	}
	cases := []struct {
		ch     int
		status string
		detail string
	}{
		{1, model.Pass, "online"},
		{2, model.Fail, "network unreachable"},
		{3, model.Fail, "credentials"},
		{4, model.Pass, "online"},
		{9, model.Unknown, "not configured"},
	}
	for _, c := range cases {
		r := InterpretChannel(l, c.ch)
		if r.Status != c.status || !strings.Contains(r.Detail, c.detail) {
			t.Errorf("channel %d: %+v", c.ch, r)
		}
	}
	if r := InterpretChannelSummary(l, true); r.Status != model.Fail || !strings.Contains(r.Detail, "2 of 4 channels offline: 2, 3") {
		t.Errorf("summary: %+v", r)
	}
	if r := InterpretChannelSummary(l, false); r.Status != model.Pass {
		t.Errorf("informational summary: %+v", r)
	}
	if r := InterpretChannelSummary(ChannelStatusList{}, true); r.Status != model.Unknown {
		t.Errorf("empty summary: %+v", r)
	}
}

func TestInputChannels(t *testing.T) {
	l, err := ParseInputChannels(fixture(t, "input_channels.xml"))
	if err != nil || len(l.Channels) != 2 || l.Channels[1].Name != "Car park" || l.Channels[0].IPAddress != "192.0.2.11" {
		t.Fatalf("%+v %v", l, err)
	}
}

func TestHDD(t *testing.T) {
	cases := map[string]string{
		"hdd_ok.xml":          model.Pass,
		"hdd_error.xml":       model.Fail,
		"hdd_unformatted.xml": model.Fail, // fault outranks transient formatting
	}
	for name, want := range cases {
		l, err := ParseHDDList(fixture(t, name))
		if err != nil {
			t.Fatal(err)
		}
		if r := InterpretHDD(l); r.Status != want {
			t.Errorf("%s: %+v", name, r)
		}
	}
	l, _ := ParseHDDList(fixture(t, "hdd_ok.xml"))
	if r := InterpretHDD(l); !strings.Contains(r.Detail, "2 disk(s) healthy") {
		t.Errorf("detail %q", r.Detail)
	}
	transient := HDDList{Disks: []HDD{{ID: "1", Status: "formating"}}}
	if r := InterpretHDD(transient); r.Status != model.Unknown {
		t.Errorf("transient: %+v", r)
	}
	odd := HDDList{Disks: []HDD{{ID: "1", Status: "weird"}}}
	if r := InterpretHDD(odd); r.Status != model.Unknown {
		t.Errorf("undocumented: %+v", r)
	}
	if r := InterpretHDD(HDDList{}); r.Status != model.Unknown {
		t.Errorf("no disks: %+v", r)
	}
}

func TestSearchParsing(t *testing.T) {
	r, err := ParseSearchResult(fixture(t, "search_match.xml"))
	if err != nil || len(r.Matches()) != 2 || r.More() || r.NoMatches() {
		t.Fatalf("%+v %v", r, err)
	}
	spec, err := ParseSearchResult(fixture(t, "search_spec_matchelement.xml"))
	if err != nil || len(spec.Matches()) != 1 || spec.Matches()[0].TrackID != "301" {
		t.Fatalf("spec form: %+v %v", spec, err)
	}
	none, err := ParseSearchResult(fixture(t, "search_nomatch.xml"))
	if err != nil || !none.NoMatches() {
		t.Fatalf("no matches: %+v %v", none, err)
	}
}

func TestBuildSearch(t *testing.T) {
	start := time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)
	b, err := BuildSearch("ID1", TrackID(3), start, start.Add(10*time.Minute), 0, TimeMode{})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"<trackID>301</trackID>", "<startTime>2026-01-10T09:00:00Z</startTime>", "<endTime>2026-01-10T09:10:00Z</endTime>", "<searchResultPostion>0</searchResultPostion>", "<maxResults>50</maxResults>"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
	plus3, _ := ParseOffset("+03:00")
	b, _ = BuildSearch("ID1", "101", start, start, 0, TimeMode{LocalOffset: plus3})
	if !strings.Contains(string(b), "<startTime>2026-01-10T12:00:00Z</startTime>") {
		t.Errorf("local-time mode: %s", b)
	}
}

func TestTimeMode(t *testing.T) {
	plus3, _ := ParseOffset("+03:00")
	m := TimeMode{LocalOffset: plus3}
	got, err := m.parse("2026-01-10T12:00:00Z")
	if err != nil || !got.Equal(time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("local Z: %v %v", got, err)
	}
	got, _ = m.parse("2026-01-10T12:00:00+01:00")
	if !got.Equal(time.Date(2026, 1, 10, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("explicit offset: %v", got)
	}
	got, _ = TimeMode{}.parse("2026-01-10T12:00:00")
	if !got.Equal(time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("zoneless: %v", got)
	}
	if _, err := ParseOffset("3h"); err == nil {
		t.Fatal("bad offset accepted")
	}
}

func TestInterpretRecording(t *testing.T) {
	end := time.Date(2026, 1, 10, 9, 58, 0, 0, time.UTC)
	if r := InterpretRecording(RecordingEvidence{Outcome: "ok", Segments: 1, LatestEnd: end, Fresh: true}, 1, 10*time.Minute); r.Status != model.Pass {
		t.Error(r)
	}
	if r := InterpretRecording(RecordingEvidence{Outcome: "no-matches"}, 1, 10*time.Minute); r.Status != model.Fail {
		t.Error(r)
	}
	if r := InterpretRecording(RecordingEvidence{Outcome: "ok", Segments: 1, LatestEnd: end}, 1, 10*time.Minute); r.Status != model.Fail {
		t.Error(r)
	}
	if r := InterpretRecording(RecordingEvidence{Outcome: "invalid-track"}, 1, 10*time.Minute); r.Status != model.Unknown {
		t.Error(r)
	}
}
