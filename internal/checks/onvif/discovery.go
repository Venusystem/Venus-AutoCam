package onvif

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// MulticastAddr is the WS-Discovery IPv4 multicast group and port.
const MulticastAddr = "239.255.255.250:3702"

const maxDiscovered = 1024

// Match is one WS-Discovery ProbeMatch.
type Match struct {
	EndpointRef string   `json:"endpoint_ref"`
	XAddrs      []string `json:"xaddrs"`
	Types       []string `json:"types"`
	Scopes      []string `json:"scopes"`
	From        string   `json:"from"`
}

func uuidV4() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// probeMessage builds a WS-Discovery (2005/04) Probe for ONVIF
// NetworkVideoTransmitter devices.
func probeMessage(messageID string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?>` +
		`<s:Envelope xmlns:s="http://www.w3.org/2003/05/soap-envelope" xmlns:a="http://schemas.xmlsoap.org/ws/2004/08/addressing" xmlns:d="http://schemas.xmlsoap.org/ws/2005/04/discovery" xmlns:dn="http://www.onvif.org/ver10/network/wsdl">` +
		`<s:Header><a:Action s:mustUnderstand="1">http://schemas.xmlsoap.org/ws/2005/04/discovery/Probe</a:Action>` +
		`<a:MessageID>urn:uuid:` + messageID + `</a:MessageID>` +
		`<a:ReplyTo><a:Address>http://schemas.xmlsoap.org/ws/2004/08/addressing/role/anonymous</a:Address></a:ReplyTo>` +
		`<a:To s:mustUnderstand="1">urn:schemas-xmlsoap-org:ws:2005:04:discovery</a:To></s:Header>` +
		`<s:Body><d:Probe><d:Types>dn:NetworkVideoTransmitter</d:Types></d:Probe></s:Body></s:Envelope>`)
}

type probeMatches struct {
	RelatesTo string `xml:"Header>RelatesTo"`
	Matches   []struct {
		Address string `xml:"EndpointReference>Address"`
		Types   string `xml:"Types"`
		Scopes  string `xml:"Scopes"`
		XAddrs  string `xml:"XAddrs"`
	} `xml:"Body>ProbeMatches>ProbeMatch"`
}

// ParseProbeMatches decodes a ProbeMatches datagram. When messageID is not
// empty, replies whose RelatesTo does not reference it are rejected.
func ParseProbeMatches(b []byte, messageID string) ([]Match, error) {
	var pm probeMatches
	if err := xml.Unmarshal(b, &pm); err != nil {
		return nil, err
	}
	if messageID != "" && pm.RelatesTo != "" && !strings.Contains(pm.RelatesTo, messageID) {
		return nil, errors.New("onvif: reply to another probe")
	}
	var out []Match
	for _, m := range pm.Matches {
		out = append(out, Match{
			EndpointRef: strings.TrimSpace(m.Address),
			XAddrs:      strings.Fields(m.XAddrs),
			Types:       strings.Fields(m.Types),
			Scopes:      strings.Fields(m.Scopes),
		})
	}
	return out, nil
}

// Discover sends one WS-Discovery Probe to target (MulticastAddr when empty)
// and collects ProbeMatches until timeout or ctx expiry. Results are
// de-duplicated by endpoint reference. Use only on networks you are authorised
// to scan.
func Discover(ctx context.Context, target string, timeout time.Duration) ([]Match, error) {
	if target == "" {
		target = MulticastAddr
	}
	if timeout <= 0 || timeout > time.Minute {
		return nil, fmt.Errorf("onvif: discovery timeout must be within (0, 1m]")
	}
	dst, err := net.ResolveUDPAddr("udp4", target)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	id := uuidV4()
	if _, err := conn.WriteToUDP(probeMessage(id), dst); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetReadDeadline(deadline)
	seen := map[string]bool{}
	var out []Match
	buf := make([]byte, 64<<10)
	for len(out) < maxDiscovered {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				break
			}
			return out, err
		}
		matches, err := ParseProbeMatches(buf[:n], id)
		if err != nil {
			continue // ignore malformed or unrelated datagrams
		}
		for _, m := range matches {
			key := m.EndpointRef + "|" + strings.Join(m.XAddrs, " ")
			if seen[key] {
				continue
			}
			seen[key] = true
			m.From = from.IP.String()
			out = append(out, m)
		}
	}
	return out, nil
}
