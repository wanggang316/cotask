package cli

import (
	"strings"
	"testing"
)

func TestDeviceName(t *testing.T) {
	t.Setenv("COTASK_DEVICE_NAME", "  build box  ")
	if got := deviceName(); got != "build box" {
		t.Fatalf("deviceName() = %q, want the value of COTASK_DEVICE_NAME", got)
	}

	t.Setenv("COTASK_DEVICE_NAME", "")
	got := deviceName()
	if got == "" || strings.HasSuffix(got, ".local") {
		t.Fatalf("deviceName() = %q, want a name without the .local suffix", got)
	}
}
