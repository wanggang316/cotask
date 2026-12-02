package cli

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// deviceKind is the kind of this machine, which the web app and the iOS app
// show as an icon: macbook, mac-mini, imac, mac-studio, mac-pro or mac on
// macOS; laptop, pc or server elsewhere. COTASK_DEVICE_KIND sets it. It is
// empty when the machine does not say.
func deviceKind() string {
	if kind := strings.TrimSpace(os.Getenv("COTASK_DEVICE_KIND")); kind != "" {
		return strings.ToLower(kind)
	}
	switch runtime.GOOS {
	case "darwin":
		return macKind(probe("sysctl", "-n", "hw.model"), func() string {
			return probe("system_profiler", "SPHardwareDataType")
		})
	case "linux":
		return linuxKind(readFile("/sys/class/dmi/id/chassis_type"), fileExists("/.dockerenv") || fileExists("/run/.containerenv"))
	case "windows":
		return windowsKind(probe("powershell", "-NoProfile", "-NonInteractive", "-Command",
			"(Get-CimInstance Win32_ComputerSystem).PCSystemType"))
	}
	return ""
}

// deviceOS is the operating system of this machine: macos, linux or windows.
func deviceOS() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "linux", "windows":
		return runtime.GOOS
	}
	return ""
}

// probe runs a command for a few seconds at most and returns what it wrote.
func probe(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func readFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// macModelName finds "Model Name: Mac mini" in the output of system_profiler.
var macModelName = regexp.MustCompile(`(?m)^\s*Model Name:\s*(.+)$`)

// macKind tells the kind of a Mac from its model identifier, such as
// "MacBookPro18,3" or "Macmini9,1". The Macs since 2022 have identifiers like
// "Mac14,3" that do not say the kind: then the model name from
// system_profiler does.
func macKind(model string, profile func() string) string {
	if kind := macKindOf(model); kind != "" {
		return kind
	}
	if m := macModelName.FindStringSubmatch(profile()); m != nil {
		if kind := macKindOf(m[1]); kind != "" {
			return kind
		}
	}
	return "mac"
}

func macKindOf(name string) string {
	n := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), " ", ""))
	switch {
	case strings.HasPrefix(n, "macbook"):
		return "macbook"
	case strings.HasPrefix(n, "macmini"):
		return "mac-mini"
	case strings.HasPrefix(n, "imac"):
		return "imac"
	case strings.HasPrefix(n, "macstudio"):
		return "mac-studio"
	case strings.HasPrefix(n, "macpro"):
		return "mac-pro"
	}
	return ""
}

// linuxKind tells the kind of a Linux machine from its SMBIOS chassis type
// (/sys/class/dmi/id/chassis_type). A machine with no chassis type, such as a
// virtual machine, a container or a board like a Raspberry Pi, is a server.
func linuxKind(chassis string, container bool) string {
	if container {
		return "server"
	}
	n, err := strconv.Atoi(chassis)
	if err != nil {
		return "server"
	}
	switch n {
	case 8, 9, 10, 14, 30, 31, 32: // portable, laptop, notebook, sub notebook, tablet, convertible, detachable
		return "laptop"
	case 3, 4, 5, 6, 7, 13, 15, 16, 35, 36: // desktop, low profile, pizza box, mini tower, tower, all in one, space saving, lunch box, mini PC, stick PC
		return "pc"
	}
	// 17, 23, 25, 28, 29 are server chassis, rack mount and blades; 1 and 2
	// (other, unknown) are what virtual machines report.
	return "server"
}

// windowsKind tells the kind of a Windows machine from PCSystemType of
// Win32_ComputerSystem.
func windowsKind(systemType string) string {
	switch strings.TrimSpace(systemType) {
	case "2": // mobile
		return "laptop"
	case "4", "5", "7": // enterprise server, SOHO server, performance server
		return "server"
	}
	return "pc"
}
