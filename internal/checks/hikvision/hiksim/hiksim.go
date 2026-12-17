// Package hiksim is a fake Hikvision ISAPI recorder for tests and the local
// simulator. Its XML mirrors the synthetic fixtures in ../testdata, which are
// modelled on published documentation, not captured from devices.
package hiksim

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Venusystem/venus-guard/internal/checks/httpdigest"
)

// Channel is the simulated state of one NVR IP channel.
type Channel struct {
	Online       bool   `json:"online"`
	DetectResult string `json:"detect_result"`
	Recording    bool   `json:"recording"`
}

// Device is a simulated NVR. Zero value is not usable; call New.
type Device struct {
	mu         sync.Mutex
	model      string
	deviceType string
	channels   map[int]*Channel
	hddStatus  string
	search     string // "ok" or "unsupported"
	verifier   *httpdigest.Verifier
	now        func() time.Time
}

// Options configures a simulated device.
type Options struct {
	Channels   int
	Model      string
	DeviceType string
	// Username/Password enable Digest protection of the ISAPI endpoints.
	Username, Password string
	Now                func() time.Time
}

// New creates a device with all channels online and recording and healthy disks.
func New(o Options) *Device {
	if o.Channels <= 0 {
		o.Channels = 4
	}
	if o.Model == "" {
		o.Model = "SIM-NVR"
	}
	if o.DeviceType == "" {
		o.DeviceType = "NVR"
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	d := &Device{model: o.Model, deviceType: o.DeviceType, channels: map[int]*Channel{}, hddStatus: "ok", search: "ok", now: o.Now}
	for i := 1; i <= o.Channels; i++ {
		d.channels[i] = &Channel{Online: true, DetectResult: "connect", Recording: true}
	}
	if o.Username != "" {
		d.verifier = &httpdigest.Verifier{Realm: "venus-simulator", Username: o.Username, Password: o.Password}
	}
	return d
}

// Verifier exposes the Digest verifier (nil when unauthenticated).
func (d *Device) Verifier() *httpdigest.Verifier { return d.verifier }

// SetChannel changes one channel's state; unknown channels are created.
func (d *Device) SetChannel(n int, online, recording bool, detect string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if detect == "" {
		detect = "connect"
		if !online {
			detect = "ipcDisconnect"
		}
	}
	d.channels[n] = &Channel{Online: online, DetectResult: detect, Recording: recording}
}

// SetHDD sets the status reported for disk 1 (e.g. "ok", "error", "unformatted").
func (d *Device) SetHDD(status string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hddStatus = status
}

// SetSearchSupported toggles whether /ISAPI/ContentMgmt/search answers notSupport.
func (d *Device) SetSearchSupported(ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.search = "ok"
	if !ok {
		d.search = "unsupported"
	}
}

// Snapshot returns a copy of the state for the control endpoint.
func (d *Device) Snapshot() map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	chans := map[string]Channel{}
	for n, c := range d.channels {
		chans[strconv.Itoa(n)] = *c
	}
	return map[string]any{"channels": chans, "hdd": d.hddStatus, "search": d.search}
}

// Handler serves the emulated ISAPI endpoints, Digest-protected when configured.
func (d *Device) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("/ISAPI/System/deviceInfo", d.deviceInfo)
	m.HandleFunc("/ISAPI/ContentMgmt/InputProxy/channels/status", d.channelStatus)
	m.HandleFunc("/ISAPI/ContentMgmt/InputProxy/channels", d.channelList)
	m.HandleFunc("/ISAPI/ContentMgmt/Storage/hdd", d.hdd)
	m.HandleFunc("/ISAPI/ContentMgmt/search", d.searchHandler)
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeStatus(w, http.StatusNotFound, r.URL.Path, "notSupport")
	})
	if d.verifier != nil {
		return d.verifier.Wrap(m)
	}
	return m
}

const ns = `xmlns="http://www.hikvision.com/ver20/XMLSchema"`

func writeXML(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/xml; charset=UTF-8")
	io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?>`+"\n"+body)
}

func writeStatus(w http.ResponseWriter, code int, url, sub string) {
	w.Header().Set("Content-Type", "application/xml; charset=UTF-8")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><ResponseStatus version="1.0" %s><requestURL>%s</requestURL><statusCode>4</statusCode><statusString>Invalid Operation</statusString><subStatusCode>%s</subStatusCode></ResponseStatus>`, ns, xmlEscape(url), sub)
}

func xmlEscape(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (d *Device) sortedChannels() []int {
	ids := make([]int, 0, len(d.channels))
	for n := range d.channels {
		ids = append(ids, n)
	}
	sort.Ints(ids)
	return ids
}

func (d *Device) deviceInfo(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	writeXML(w, fmt.Sprintf(`<DeviceInfo version="2.0" %s><deviceName>Venus Simulator</deviceName><model>%s</model><serialNumber>SIM0000000001</serialNumber><firmwareVersion>V0.0.0-sim</firmwareVersion><deviceType>%s</deviceType></DeviceInfo>`, ns, xmlEscape(d.model), xmlEscape(d.deviceType)))
}

func (d *Device) channelStatus(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, `<InputProxyChannelStatusList version="2.0" %s>`, ns)
	for _, n := range d.sortedChannels() {
		c := d.channels[n]
		fmt.Fprintf(&b, `<InputProxyChannelStatus><id>%d</id><sourceInputPortDescriptor><proxyProtocol>HIKVISION</proxyProtocol><ipAddress>192.0.2.%d</ipAddress></sourceInputPortDescriptor><online>%t</online><chanDetectResult>%s</chanDetectResult></InputProxyChannelStatus>`, n, 10+n, c.Online, xmlEscape(c.DetectResult))
	}
	b.WriteString(`</InputProxyChannelStatusList>`)
	writeXML(w, b.String())
}

func (d *Device) channelList(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, `<InputProxyChannelList version="2.0" %s>`, ns)
	for _, n := range d.sortedChannels() {
		fmt.Fprintf(&b, `<InputProxyChannel><id>%d</id><name>Camera %02d</name><sourceInputPortDescriptor><ipAddress>192.0.2.%d</ipAddress></sourceInputPortDescriptor></InputProxyChannel>`, n, n, 10+n)
	}
	b.WriteString(`</InputProxyChannelList>`)
	writeXML(w, b.String())
}

func (d *Device) hdd(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	writeXML(w, fmt.Sprintf(`<hddList version="1.0" %s><hdd><id>1</id><hddName>hdd1</hddName><hddType>SATA</hddType><status>%s</status><capacity>1907729</capacity><freeSpace>0</freeSpace><property>RW</property></hdd></hddList>`, ns, xmlEscape(d.hddStatus)))
}

type searchRequest struct {
	Tracks []string `xml:"trackIDList>trackID"`
	Start  string   `xml:"timeSpanList>timeSpan>startTime"`
	End    string   `xml:"timeSpanList>timeSpan>endTime"`
}

func (d *Device) searchHandler(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.search == "unsupported" {
		writeStatus(w, http.StatusForbidden, r.URL.Path, "notSupport")
		return
	}
	if r.Method != http.MethodPost {
		writeStatus(w, http.StatusMethodNotAllowed, r.URL.Path, "invalidOperation")
		return
	}
	var q searchRequest
	if err := xml.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&q); err != nil || len(q.Tracks) != 1 {
		writeStatus(w, http.StatusBadRequest, r.URL.Path, "badXmlContent")
		return
	}
	track, err := strconv.Atoi(q.Tracks[0])
	ch := d.channels[track/100]
	if err != nil || track%100 != 1 || ch == nil {
		writeXML(w, fmt.Sprintf(`<CMSearchResult version="1.0" %s><responseStatus>false</responseStatus><responseStatusStrg>INVALID TRACK ID</responseStatusStrg><numOfMatches>0</numOfMatches></CMSearchResult>`, ns))
		return
	}
	if !ch.Recording || !ch.Online {
		writeXML(w, fmt.Sprintf(`<CMSearchResult version="1.0" %s><responseStatus>false</responseStatus><responseStatusStrg>NO MATCHES</responseStatusStrg><numOfMatches>0</numOfMatches></CMSearchResult>`, ns))
		return
	}
	now := d.now().UTC()
	start := now.Add(-30 * time.Minute).Format("2006-01-02T15:04:05Z")
	end := now.Add(-5 * time.Second).Format("2006-01-02T15:04:05Z")
	writeXML(w, fmt.Sprintf(`<CMSearchResult version="1.0" %s><responseStatus>true</responseStatus><responseStatusStrg>OK</responseStatusStrg><numOfMatches>1</numOfMatches><matchList><searchMatchItem><trackID>%d</trackID><timeSpan><startTime>%s</startTime><endTime>%s</endTime></timeSpan></searchMatchItem></matchList></CMSearchResult>`, ns, track, start, end))
}

// ControlHandler serves the local fault-injection endpoint:
//
//	GET  /control                                  -> JSON state
//	POST /control?channel=3&state=offline[&reason=netUnreachable]
//	POST /control?channel=3&state=online
//	POST /control?channel=3&recording=off|on
//	POST /control?hdd=error|ok|unformatted|smartFailed|idle
//	POST /control?search=unsupported|ok
func (d *Device) ControlHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			if err := d.applyControl(r); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		} else if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		writeJSON(w, d.Snapshot())
	})
}

func (d *Device) applyControl(r *http.Request) error {
	q := r.URL.Query()
	if v := q.Get("hdd"); v != "" {
		d.SetHDD(v)
	}
	if v := q.Get("search"); v != "" {
		d.SetSearchSupported(v != "unsupported")
	}
	if v := q.Get("channel"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 256 {
			return fmt.Errorf("invalid channel")
		}
		d.mu.Lock()
		cur := Channel{Online: true, Recording: true}
		if c := d.channels[n]; c != nil {
			cur = *c
		}
		d.mu.Unlock()
		switch q.Get("state") {
		case "offline":
			cur.Online = false
		case "online":
			cur.Online = true
		case "":
		default:
			return fmt.Errorf("state must be online or offline")
		}
		switch q.Get("recording") {
		case "off":
			cur.Recording = false
		case "on":
			cur.Recording = true
		case "":
		default:
			return fmt.Errorf("recording must be on or off")
		}
		d.SetChannel(n, cur.Online, cur.Recording, q.Get("reason"))
	}
	return nil
}
