package store

import "strings"

// DeviceKinds are the kinds of machine that a daemon can report. The apps
// show an icon for each; anything else is stored as empty, a generic machine.
var DeviceKinds = []string{"macbook", "mac-mini", "imac", "mac-studio", "mac-pro", "mac", "laptop", "pc", "server"}

// NormalizeDeviceKind returns the kind in lower case, or empty when it is not
// one of DeviceKinds.
func NormalizeDeviceKind(kind string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	for _, k := range DeviceKinds {
		if k == kind {
			return k
		}
	}
	return ""
}

// NormalizeDeviceOS returns macos, linux or windows, or empty.
func NormalizeDeviceOS(os string) string {
	switch os = strings.ToLower(strings.TrimSpace(os)); os {
	case "macos", "linux", "windows":
		return os
	case "darwin":
		return "macos"
	}
	return ""
}
