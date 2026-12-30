//go:build windows

package windows

import "testing"

func TestDevicePathNormalization(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"COM3", `\\.\COM3`},
		{" COM3 ", `\\.\COM3`},
		{`\\.\COM3`, `\\.\COM3`},
		{`\Device\COM3`, `\\.\COM3`},
		{`\\.\Device\COM3`, `\\.\COM3`},
		{`\??\COM3`, `\\.\COM3`},
		{`\\?\COM3`, `\\?\COM3`},
	}
	for _, tc := range cases {
		if got := devicePath(tc.in); got != tc.want {
			t.Errorf("devicePath(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}
