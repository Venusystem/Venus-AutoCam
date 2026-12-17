package onvif

import (
	"context"
	"encoding/xml"
	"fmt"
	"strings"
	"time"
)

// SyncTime calls GetSystemDateAndTime (unauthenticated per the ONVIF Core
// spec) and stores the device clock offset used for WS-Security Created
// timestamps; devices reject tokens whose Created is too far from their clock.
func (c *Client) SyncTime(ctx context.Context) (time.Duration, error) {
	b, err := c.call(ctx, nsDevice+"/GetSystemDateAndTime", `<tds:GetSystemDateAndTime/>`, false)
	if err != nil {
		return 0, err
	}
	var r struct {
		XMLName xml.Name
		UTC     struct {
			Time struct {
				Hour   int `xml:"Hour"`
				Minute int `xml:"Minute"`
				Second int `xml:"Second"`
			} `xml:"Time"`
			Date struct {
				Year  int `xml:"Year"`
				Month int `xml:"Month"`
				Day   int `xml:"Day"`
			} `xml:"Date"`
		} `xml:"SystemDateAndTime>UTCDateTime"`
	}
	if err := decodeBody(b, &r); err != nil {
		return 0, err
	}
	if r.UTC.Date.Year == 0 {
		return 0, fmt.Errorf("onvif: device returned no UTC time")
	}
	device := time.Date(r.UTC.Date.Year, time.Month(r.UTC.Date.Month), r.UTC.Date.Day, r.UTC.Time.Hour, r.UTC.Time.Minute, r.UTC.Time.Second, 0, time.UTC)
	off := device.Sub(c.clock())
	c.mu.Lock()
	c.offset = off
	c.mu.Unlock()
	return off, nil
}

// DeviceInformation is the GetDeviceInformation response.
type DeviceInformation struct {
	Manufacturer    string `xml:"Manufacturer"`
	Model           string `xml:"Model"`
	FirmwareVersion string `xml:"FirmwareVersion"`
	SerialNumber    string `xml:"SerialNumber"`
	HardwareID      string `xml:"HardwareId"`
}

// GetDeviceInformation performs the authenticated device-information call.
func (c *Client) GetDeviceInformation(ctx context.Context) (DeviceInformation, error) {
	b, err := c.call(ctx, nsDevice+"/GetDeviceInformation", `<tds:GetDeviceInformation/>`, true)
	if err != nil {
		return DeviceInformation{}, err
	}
	var r struct {
		XMLName xml.Name
		DeviceInformation
	}
	if err := decodeBody(b, &r); err != nil {
		return DeviceInformation{}, err
	}
	if r.XMLName.Local != "GetDeviceInformationResponse" || strings.TrimSpace(r.Model) == "" {
		return DeviceInformation{}, fmt.Errorf("onvif: unexpected device information response <%s>", r.XMLName.Local)
	}
	return r.DeviceInformation, nil
}

// Service is one entry of GetServices.
type Service struct {
	Namespace string `xml:"Namespace"`
	XAddr     string `xml:"XAddr"`
	Major     int    `xml:"Version>Major"`
	Minor     int    `xml:"Version>Minor"`
}

// GetServices lists the device's service endpoints (ONVIF 2.0+).
func (c *Client) GetServices(ctx context.Context) ([]Service, error) {
	b, err := c.call(ctx, nsDevice+"/GetServices", `<tds:GetServices><tds:IncludeCapability>false</tds:IncludeCapability></tds:GetServices>`, true)
	if err != nil {
		return nil, err
	}
	var r struct {
		Services []Service `xml:"Service"`
	}
	if err := decodeBody(b, &r); err != nil {
		return nil, err
	}
	return r.Services, nil
}

// Capabilities holds service XAddrs from the legacy GetCapabilities call.
type Capabilities struct {
	Device    string `xml:"Capabilities>Device>XAddr"`
	Media     string `xml:"Capabilities>Media>XAddr"`
	Events    string `xml:"Capabilities>Events>XAddr"`
	Imaging   string `xml:"Capabilities>Imaging>XAddr"`
	PTZ       string `xml:"Capabilities>PTZ>XAddr"`
	Analytics string `xml:"Capabilities>Analytics>XAddr"`
}

// GetCapabilities is the ONVIF 1.x capability call, used when GetServices is
// unavailable.
func (c *Client) GetCapabilities(ctx context.Context) (Capabilities, error) {
	b, err := c.call(ctx, nsDevice+"/GetCapabilities", `<tds:GetCapabilities><tds:Category>All</tds:Category></tds:GetCapabilities>`, true)
	if err != nil {
		return Capabilities{}, err
	}
	var r Capabilities
	if err := decodeBody(b, &r); err != nil {
		return Capabilities{}, err
	}
	return r, nil
}
