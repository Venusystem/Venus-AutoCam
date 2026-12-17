package checks

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Venusystem/venus-guard/internal/model"
)

const soapEnv = `<?xml version="1.0"?><s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:tds="http://www.onvif.org/ver10/device/wsdl" xmlns:ter="http://www.onvif.org/ver10/error"><s:Body>%s</s:Body></s:Envelope>`

func TestONVIFCheck(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		switch {
		case strings.Contains(body, "GetSystemDateAndTime"):
			w.WriteHeader(http.StatusBadRequest) // some devices refuse; check must continue
		case strings.Contains(body, "<wsse:Username>good</wsse:Username>"):
			io.WriteString(w, strings.Replace(soapEnv, "%s", `<tds:GetDeviceInformationResponse><tds:Manufacturer>SIM</tds:Manufacturer><tds:Model>SIM-CAM</tds:Model></tds:GetDeviceInformationResponse>`, 1))
		default:
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, strings.Replace(soapEnv, "%s", `<s:Fault><s:Code><s:Value>s:Sender</s:Value><s:Subcode><s:Value>ter:NotAuthorized</s:Value></s:Subcode></s:Code></s:Fault>`, 1))
		}
	}))
	defer srv.Close()
	host, p, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(p)
	c := model.Check{Type: model.CheckONVIF, Port: port}
	d := model.Device{ID: "cam", Kind: "camera", Address: host, CredentialRef: "cam"}

	good := Adapter{Creds: mapCreds{"cam": {Username: "good", Password: "x"}}}
	if r := good.Probe(context.Background(), d, c); r.Status != model.Pass || !strings.Contains(r.Detail, "SIM-CAM") {
		t.Fatalf("%+v", r)
	}
	bad := Adapter{Creds: mapCreds{"cam": {Username: "bad", Password: "x"}}}
	if r := bad.Probe(context.Background(), d, c); r.Status != model.Unknown || !strings.Contains(r.Detail, "authentication") {
		t.Fatalf("%+v", r)
	}
	d.CredentialRef = ""
	if r := good.Probe(context.Background(), d, c); r.Status != model.Unknown {
		t.Fatalf("%+v", r)
	}
}
