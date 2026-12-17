package model

// Check type identifiers understood by internal/checks.Adapter. Profiles in
// metadata/profiles.json refer to these strings in Check.Type.
const (
	CheckTCP         = "tcp"
	CheckISAPI       = "isapi"                    // Hikvision deviceInfo (Digest when CredentialRef set)
	CheckHikChannel  = "hikvision-channel-status" // NVR IP-channel online state
	CheckHikDisk     = "hikvision-disk-health"    // NVR/camera storage status
	CheckRecording   = "recording-search"         // ISAPI ContentMgmt search freshness
	CheckVideoLoss   = "video-loss"               // currently always NOT_SUPPORTED
	CheckRTSP        = "rtsp"                     // decoded frame via ffprobe
	CheckFrozenVideo = "frozen-video"             // frame-difference heuristic via ffmpeg
	CheckONVIF       = "onvif"                    // authenticated GetDeviceInformation
)
