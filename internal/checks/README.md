# internal/checks — check types and options

`checks.Adapter` runs one check against one device and returns PASS / FAIL /
UNKNOWN / NOT_SUPPORTED. Authentication, configuration and unsupported-endpoint
problems are never FAIL; only device faults and unreachability are.

## Adapter fields (set by the edge agent)

| Field | Purpose |
|---|---|
| `FFprobe`, `FFmpeg` | Binary paths (default: PATH lookup). |
| `Creds CredentialSource` | `checks.VaultSource(store)` resolves `Device.CredentialRef`. |
| `Devices DeviceDirectory` | `checks.NewDeviceMap(cfg.Devices)`; resolves a camera's parent NVR. |
| `TLS map[string]hikvision.TLSPolicy` | Per-device HTTPS policy (`ca_file`, `pin_sha256`); a policy switches the device to HTTPS. |
| `Sessions *Sessions` | `checks.NewSessions()`; keeps Digest nonces and the 10-minute auth-failure backoff across probes. Create once per agent. |

## Check types (`model.Check.Type`, constants in `internal/model/checks_types.go`)

| Type | Target | Result |
|---|---|---|
| `tcp` | device | PASS on connect. |
| `isapi` | device | `/ISAPI/System/deviceInfo` (or `path`) with Digest when the device has a `credential_ref`. |
| `hikvision-channel-status` | camera with `parent_id` → parent NVR, channel `Channel`; NVR → summary | Camera: offline channel FAIL, missing channel UNKNOWN. NVR: any offline FAIL (`#summary=info` makes it PASS with the list). Standalone camera: NOT_SUPPORTED. |
| `hikvision-disk-health` | the device itself | See `hikvision/interpret.go` for the status table. |
| `recording-search` | camera (via parent NVR if `parent_id`; standalone uses its own track 101) | PASS only if a recorded segment ends within `freshness`. |
| `video-loss` | – | Always NOT_SUPPORTED (see `checks.go`). |
| `rtsp` | device `rtsp` URL | Decoded frame via ffprobe; vault credential injected (own ref, or parent NVR's when the URL host is the NVR). |
| `frozen-video` | device `rtsp` URL | Two frames `gap` apart; mean abs diff < `threshold` → FAIL. Capture failure → UNKNOWN. |
| `onvif` | device | Authenticated GetDeviceInformation (WS-Security PasswordDigest). Requires `credential_ref`. |

`port` is the target's port (the parent NVR's for parent-routed checks); 0 means
80, or 443 for HTTPS.

## Options (URL fragment of `path`; never sent to devices)

| Option | Checks | Default |
|---|---|---|
| `scheme=http\|https` | ISAPI checks | https if a TLS policy exists or port is 443 |
| `summary=fail\|info` | NVR channel status | `fail` |
| `freshness=10m` | recording-search (1m–24h) | `10m` |
| `device_tz=+03:00` | recording-search: device prints local time with `Z` | UTC |
| `gap=3s` | frozen-video (1s–30s) | `3s` |
| `threshold=0.5` | frozen-video (0–255) | `0.5` |

Example: `"path": "/ISAPI/ContentMgmt/search#freshness=15m&device_tz=+03:00"`.
