package cli

import "testing"

func TestMacKind(t *testing.T) {
	none := func() string { return "" }
	cases := []struct {
		model, profile, want string
	}{
		{"MacBookPro18,3", "", "macbook"},
		{"MacBookAir10,1", "", "macbook"},
		{"Macmini9,1", "", "mac-mini"},
		{"iMac21,1", "", "imac"},
		{"MacPro7,1", "", "mac-pro"},
		{"Mac14,3", "Hardware:\n\n    Hardware Overview:\n\n      Model Name: Mac mini\n      Model Identifier: Mac14,3\n", "mac-mini"},
		{"Mac13,1", "      Model Name: Mac Studio\n", "mac-studio"},
		{"Mac15,3", "      Model Name: MacBook Pro\n", "macbook"},
		{"VirtualMac2,1", "", "mac"},
	}
	for _, c := range cases {
		profile := none
		if c.profile != "" {
			p := c.profile
			profile = func() string { return p }
		}
		if got := macKind(c.model, profile); got != c.want {
			t.Errorf("macKind(%q) = %q, want %q", c.model, got, c.want)
		}
	}
}

func TestLinuxKind(t *testing.T) {
	cases := []struct {
		chassis   string
		container bool
		want      string
	}{
		{"10", false, "laptop"},
		{"9", false, "laptop"},
		{"3", false, "pc"},
		{"35", false, "pc"},
		{"23", false, "server"},
		{"17", false, "server"},
		{"1", false, "server"},
		{"", false, "server"},
		{"3", true, "server"},
	}
	for _, c := range cases {
		if got := linuxKind(c.chassis, c.container); got != c.want {
			t.Errorf("linuxKind(%q, %v) = %q, want %q", c.chassis, c.container, got, c.want)
		}
	}
}

func TestWindowsKind(t *testing.T) {
	for in, want := range map[string]string{"1": "pc", "2": "laptop", "3": "pc", "4": "server", "": "pc"} {
		if got := windowsKind(in); got != want {
			t.Errorf("windowsKind(%q) = %q, want %q", in, got, want)
		}
	}
}
