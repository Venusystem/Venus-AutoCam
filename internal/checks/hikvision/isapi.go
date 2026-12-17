package hikvision

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

// ISAPI resource paths used by Venus Guard.
const (
	PathDeviceInfo      = "/ISAPI/System/deviceInfo"
	PathChannelStatus   = "/ISAPI/ContentMgmt/InputProxy/channels/status"
	PathChannels        = "/ISAPI/ContentMgmt/InputProxy/channels"
	PathHDD             = "/ISAPI/ContentMgmt/Storage/hdd"
	PathContentSearch   = "/ISAPI/ContentMgmt/search"
	defaultSearchMeta   = "//recordType.meta.std-cgi.com"
	maxSearchResults    = 50
	maxSearchPages      = 3
	searchTimeLayoutUTC = "2006-01-02T15:04:05Z"
)

// Element names are matched by local name only, so responses work with any of
// the namespaces Hikvision firmware emits (http://www.hikvision.com/ver20/XMLSchema,
// http://www.isapi.org/ver20/XMLSchema, http://www.std-cgi.com/ver20/XMLSchema).

// ResponseStatus is the ISAPI error/status document.
type ResponseStatus struct {
	XMLName       xml.Name
	RequestURL    string `xml:"requestURL"`
	StatusCode    int    `xml:"statusCode"`
	StatusString  string `xml:"statusString"`
	SubStatusCode string `xml:"subStatusCode"`
}

// NotSupported reports the documented "not supported" sub-status.
func (r ResponseStatus) NotSupported() bool {
	return strings.EqualFold(r.SubStatusCode, "notSupport")
}

// DeviceInfo is /ISAPI/System/deviceInfo.
type DeviceInfo struct {
	XMLName         xml.Name
	DeviceName      string `xml:"deviceName"`
	DeviceID        string `xml:"deviceID"`
	Model           string `xml:"model"`
	SerialNumber    string `xml:"serialNumber"`
	MACAddress      string `xml:"macAddress"`
	FirmwareVersion string `xml:"firmwareVersion"`
	FirmwareDate    string `xml:"firmwareReleasedDate"`
	DeviceType      string `xml:"deviceType"`
}

// ParseDeviceInfo decodes and minimally validates a DeviceInfo document.
func ParseDeviceInfo(b []byte) (DeviceInfo, error) {
	var d DeviceInfo
	if err := xml.Unmarshal(b, &d); err != nil {
		return d, fmt.Errorf("hikvision: deviceInfo: %w", err)
	}
	if d.XMLName.Local != "DeviceInfo" || strings.TrimSpace(d.Model) == "" {
		return d, fmt.Errorf("hikvision: unexpected deviceInfo document <%s>", d.XMLName.Local)
	}
	return d, nil
}

// IsRecorder guesses from deviceType whether the device is an NVR/DVR. The
// deviceType vocabulary is not fully documented; values seen in documentation
// include "IPCamera", "IPDome", "NVR", "DVR", "HybirdNVR" (sic).
func (d DeviceInfo) IsRecorder() bool {
	t := strings.ToUpper(d.DeviceType)
	return strings.Contains(t, "NVR") || strings.Contains(t, "DVR")
}

// ChannelStatus is one InputProxyChannelStatus entry.
type ChannelStatus struct {
	ID           string `xml:"id"`
	Online       string `xml:"online"`
	DetectResult string `xml:"chanDetectResult"`
	IPAddress    string `xml:"sourceInputPortDescriptor>ipAddress"`
}

// IsOnline parses the xs:boolean online flag.
func (c ChannelStatus) IsOnline() (online, ok bool) {
	v, err := strconv.ParseBool(strings.TrimSpace(c.Online))
	return v, err == nil
}

// ChannelStatusList is /ISAPI/ContentMgmt/InputProxy/channels/status.
type ChannelStatusList struct {
	XMLName  xml.Name
	Channels []ChannelStatus `xml:"InputProxyChannelStatus"`
}

// ParseChannelStatus decodes an InputProxyChannelStatusList.
func ParseChannelStatus(b []byte) (ChannelStatusList, error) {
	var l ChannelStatusList
	if err := xml.Unmarshal(b, &l); err != nil {
		return l, fmt.Errorf("hikvision: channel status: %w", err)
	}
	if l.XMLName.Local != "InputProxyChannelStatusList" {
		return l, fmt.Errorf("hikvision: unexpected channel status document <%s>", l.XMLName.Local)
	}
	return l, nil
}

// Find returns the entry whose id equals channel.
func (l ChannelStatusList) Find(channel int) (ChannelStatus, bool) {
	want := strconv.Itoa(channel)
	for _, c := range l.Channels {
		if strings.TrimSpace(c.ID) == want {
			return c, true
		}
	}
	return ChannelStatus{}, false
}

// InputChannel is one configured IP channel (/ISAPI/ContentMgmt/InputProxy/channels).
type InputChannel struct {
	ID        string `xml:"id"`
	Name      string `xml:"name"`
	IPAddress string `xml:"sourceInputPortDescriptor>ipAddress"`
}

// InputChannelList is the configured IP channel list.
type InputChannelList struct {
	XMLName  xml.Name
	Channels []InputChannel `xml:"InputProxyChannel"`
}

// ParseInputChannels decodes an InputProxyChannelList.
func ParseInputChannels(b []byte) (InputChannelList, error) {
	var l InputChannelList
	if err := xml.Unmarshal(b, &l); err != nil {
		return l, fmt.Errorf("hikvision: channel list: %w", err)
	}
	if l.XMLName.Local != "InputProxyChannelList" {
		return l, fmt.Errorf("hikvision: unexpected channel list document <%s>", l.XMLName.Local)
	}
	return l, nil
}

// HDD is one entry of /ISAPI/ContentMgmt/Storage/hdd. Capacity and FreeSpace
// are documented as MB (xs:float).
type HDD struct {
	ID        string  `xml:"id"`
	Name      string  `xml:"hddName"`
	Type      string  `xml:"hddType"`
	Status    string  `xml:"status"`
	Capacity  float64 `xml:"capacity"`
	FreeSpace float64 `xml:"freeSpace"`
	Property  string  `xml:"property"`
}

// HDDList is /ISAPI/ContentMgmt/Storage/hdd.
type HDDList struct {
	XMLName xml.Name
	Disks   []HDD `xml:"hdd"`
}

// ParseHDDList decodes an hddList document.
func ParseHDDList(b []byte) (HDDList, error) {
	var l HDDList
	if err := xml.Unmarshal(b, &l); err != nil {
		return l, fmt.Errorf("hikvision: hdd list: %w", err)
	}
	if l.XMLName.Local != "hddList" {
		return l, fmt.Errorf("hikvision: unexpected hdd document <%s>", l.XMLName.Local)
	}
	return l, nil
}
