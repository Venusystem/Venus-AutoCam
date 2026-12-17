package onvif

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// WS-Security UsernameToken Profile 1.0 example-style vector, computed
// independently: SHA1(nonce || created || password), base64.
func TestPasswordDigestVector(t *testing.T) {
	nonce, _ := base64.StdEncoding.DecodeString("LKqI6G/AikKCQrN0zqZFlg==")
	got := PasswordDigest(nonce, "2010-09-16T07:50:45Z", "userpassword")
	if got != "tuOSpGlFlIXsozq4HFNeeGeFLEI=" {
		t.Fatalf("digest = %s", got)
	}
}

type token struct {
	Username string `xml:"Header>Security>UsernameToken>Username"`
	Password string `xml:"Header>Security>UsernameToken>Password"`
	Nonce    string `xml:"Header>Security>UsernameToken>Nonce"`
	Created  string `xml:"Header>Security>UsernameToken>Created"`
}

const fakeTime = "2026-01-10T10:00:00Z"

// soapServer emulates an ONVIF device service that verifies PasswordDigest
// against the expected password and a device clock ~1h ahead of the client.
func soapServer(t *testing.T, password string) *httptest.Server {
	t.Helper()
	deviceNow, _ := time.Parse(time.RFC3339, fakeTime)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/soap+xml")
		body := string(b)
		if strings.Contains(body, "GetSystemDateAndTime") {
			fmt.Fprintf(w, envelope1(`<tds:GetSystemDateAndTimeResponse><tds:SystemDateAndTime><tt:DateTimeType>NTP</tt:DateTimeType><tt:UTCDateTime><tt:Time><tt:Hour>10</tt:Hour><tt:Minute>0</tt:Minute><tt:Second>0</tt:Second></tt:Time><tt:Date><tt:Year>2026</tt:Year><tt:Month>1</tt:Month><tt:Day>10</tt:Day></tt:Date></tt:UTCDateTime></tds:SystemDateAndTime></tds:GetSystemDateAndTimeResponse>`))
			return
		}
		var tok token
		xml.Unmarshal(b, &tok)
		nonce, _ := base64.StdEncoding.DecodeString(tok.Nonce)
		created, err := time.Parse(time.RFC3339, tok.Created)
		skewOK := err == nil && created.Sub(deviceNow).Abs() < 30*time.Second
		if tok.Username != "operator" || PasswordDigest(nonce, tok.Created, password) != tok.Password || !skewOK {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, envelope1(`<s:Fault><s:Code><s:Value>s:Sender</s:Value><s:Subcode><s:Value>ter:NotAuthorized</s:Value></s:Subcode></s:Code><s:Reason><s:Text xml:lang="en">Sender not Authorized</s:Text></s:Reason></s:Fault>`))
			return
		}
		switch {
		case strings.Contains(body, "GetDeviceInformation"):
			fmt.Fprint(w, envelope1(`<tds:GetDeviceInformationResponse><tds:Manufacturer>SIM</tds:Manufacturer><tds:Model>SIM-CAM</tds:Model><tds:FirmwareVersion>1.0</tds:FirmwareVersion><tds:SerialNumber>S1</tds:SerialNumber><tds:HardwareId>H1</tds:HardwareId></tds:GetDeviceInformationResponse>`))
		case strings.Contains(body, "GetServices"):
			fmt.Fprint(w, envelope1(`<tds:GetServicesResponse><tds:Service><tds:Namespace>http://www.onvif.org/ver10/media/wsdl</tds:Namespace><tds:XAddr>http://192.0.2.5/onvif/Media</tds:XAddr><tds:Version><tt:Major>2</tt:Major><tt:Minor>60</tt:Minor></tds:Version></tds:Service></tds:GetServicesResponse>`))
		case strings.Contains(body, "GetCapabilities"):
			fmt.Fprint(w, envelope1(`<tds:GetCapabilitiesResponse><tds:Capabilities><tt:Media><tt:XAddr>http://192.0.2.5/onvif/Media</tt:XAddr></tt:Media></tds:Capabilities></tds:GetCapabilitiesResponse>`))
		}
	}))
}

func envelope1(body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:tt="http://www.onvif.org/ver10/schema" xmlns:ter="http://www.onvif.org/ver10/error"><s:Body>` + body + `</s:Body></s:Envelope>`
}

func newClient(srv *httptest.Server, password string) *Client {
	clientNow := time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC) // device is 1h ahead
	return &Client{Endpoint: srv.URL + "/onvif/device_service", HTTP: srv.Client(), Username: "operator", Password: password, now: func() time.Time { return clientNow }}
}

func TestAuthenticatedDeviceInformation(t *testing.T) {
	srv := soapServer(t, "test-only-pass")
	defer srv.Close()
	c := newClient(srv, "test-only-pass")
	ctx := context.Background()
	// Without time sync the Created timestamp is 1h off and must be rejected.
	if _, err := c.GetDeviceInformation(ctx); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("expected skew rejection, got %v", err)
	}
	off, err := c.SyncTime(ctx)
	if err != nil || off != time.Hour {
		t.Fatalf("offset %v err %v", off, err)
	}
	info, err := c.GetDeviceInformation(ctx)
	if err != nil || info.Model != "SIM-CAM" || info.Manufacturer != "SIM" {
		t.Fatalf("%+v %v", info, err)
	}
	svcs, err := c.GetServices(ctx)
	if err != nil || len(svcs) != 1 || svcs[0].Major != 2 || !strings.HasSuffix(svcs[0].XAddr, "/onvif/Media") {
		t.Fatalf("%+v %v", svcs, err)
	}
	caps, err := c.GetCapabilities(ctx)
	if err != nil || caps.Media == "" {
		t.Fatalf("%+v %v", caps, err)
	}
}

func TestWrongPasswordNotAuthorized(t *testing.T) {
	srv := soapServer(t, "test-only-pass")
	defer srv.Close()
	c := newClient(srv, "wrong")
	c.SyncTime(context.Background())
	if _, err := c.GetDeviceInformation(context.Background()); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("err = %v", err)
	}
}

const probeMatchXML = `<?xml version="1.0" encoding="UTF-8"?>
<SOAP-ENV:Envelope xmlns:SOAP-ENV="http://www.w3.org/2003/05/soap-envelope" xmlns:wsa="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery" xmlns:dn="http://www.onvif.org/ver10/network/wsdl">
<SOAP-ENV:Header><wsa:RelatesTo>urn:uuid:%s</wsa:RelatesTo></SOAP-ENV:Header>
<SOAP-ENV:Body><d:ProbeMatches><d:ProbeMatch>
<wsa:EndpointReference><wsa:Address>urn:uuid:00000000-0000-0000-0000-00005e005301</wsa:Address></wsa:EndpointReference>
<d:Types>dn:NetworkVideoTransmitter tds:Device</d:Types>
<d:Scopes>onvif://www.onvif.org/type/video_encoder onvif://www.onvif.org/name/SIM</d:Scopes>
<d:XAddrs>http://192.0.2.5/onvif/device_service http://[2001:db8::5]/onvif/device_service</d:XAddrs>
<d:MetadataVersion>10</d:MetadataVersion>
</d:ProbeMatch></d:ProbeMatches></SOAP-ENV:Body></SOAP-ENV:Envelope>`

func TestDiscoverUnicastResponder(t *testing.T) {
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		buf := make([]byte, 8192)
		n, from, err := pc.ReadFromUDP(buf)
		if err != nil {
			return
		}
		var probe struct {
			MessageID string `xml:"Header>MessageID"`
			Types     string `xml:"Body>Probe>Types"`
		}
		xml.Unmarshal(buf[:n], &probe)
		if probe.Types != "dn:NetworkVideoTransmitter" {
			return
		}
		id := strings.TrimPrefix(probe.MessageID, "urn:uuid:")
		pc.WriteToUDP([]byte("garbage"), from)
		pc.WriteToUDP([]byte(fmt.Sprintf(probeMatchXML, "someone-else")), from)
		reply := []byte(fmt.Sprintf(probeMatchXML, id))
		pc.WriteToUDP(reply, from)
		pc.WriteToUDP(reply, from) // duplicate is de-duplicated
	}()
	matches, err := Discover(context.Background(), pc.LocalAddr().String(), 500*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || len(matches[0].XAddrs) != 2 || matches[0].XAddrs[0] != "http://192.0.2.5/onvif/device_service" || matches[0].From != "127.0.0.1" {
		t.Fatalf("%+v", matches)
	}
	if _, err := Discover(context.Background(), "", 0); err == nil {
		t.Fatal("zero timeout accepted")
	}
}
