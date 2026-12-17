package checks

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Check options travel in the URL fragment of model.Check.Path so that the
// shared model.Check struct does not change, e.g.
//
//	"path": "/ISAPI/ContentMgmt/search#freshness=15m&device_tz=+03:00"
//	"path": "#gap=4s&threshold=1.5"           (frozen-video)
//	"path": "#summary=info"                    (NVR-level channel status)
//	"path": "/ISAPI/System/deviceInfo#scheme=https"
//
// Fragments are never sent to devices. Unknown keys are ignored.
type options struct {
	path   string
	values url.Values
}

func parseOptions(raw string) options {
	path, frag, _ := strings.Cut(raw, "#")
	v, err := url.ParseQuery(frag)
	if err != nil {
		v = url.Values{}
	}
	return options{path: path, values: v}
}

func (o options) pathOr(def string) string {
	if o.path == "" {
		return def
	}
	return o.path
}

func (o options) str(key, def string) string {
	if v := o.values.Get(key); v != "" {
		return v
	}
	return def
}

func (o options) duration(key string, def, min, max time.Duration) time.Duration {
	d, err := time.ParseDuration(o.values.Get(key))
	if err != nil || d < min || d > max {
		return def
	}
	return d
}

func (o options) float(key string, def, min, max float64) float64 {
	f, err := strconv.ParseFloat(o.values.Get(key), 64)
	if err != nil || f < min || f > max {
		return def
	}
	return f
}

func (o options) integer(key string, def, min, max int) int {
	n, err := strconv.Atoi(o.values.Get(key))
	if err != nil || n < min || n > max {
		return def
	}
	return n
}
