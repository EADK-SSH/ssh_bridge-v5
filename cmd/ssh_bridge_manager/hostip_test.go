package main

import "testing"

func TestEffectiveHostIPOrder(t *testing.T) {
	locals := []string{"169.254.10.2", "192.168.10.100", "172.17.0.1"}
	cases := []struct {
		name       string
		configured string
		cidr       string
		routed     string
		locals     []string
		want       string
	}{
		{"configured host_ip wins", "10.1.2.3", "192.168.10.0/24", "192.168.10.100", locals, "10.1.2.3"},
		{"invalid configured ignored, cidr match wins", "bad", "192.168.10.0/24", "172.17.0.1", locals, "192.168.10.100"},
		{"cidr no match falls back to routed", "not-ip", "10.99.0.0/24", "172.17.0.1", locals, "172.17.0.1"},
		{"routed missing falls back to first non-link-local", "", "", "", locals, "192.168.10.100"},
		{"only link-local still returned", "", "", "", []string{"169.254.1.2"}, "169.254.1.2"},
		{"all empty falls back to loopback", "", "", "", nil, "127.0.0.1"},
		{"loopback config is ignored", "127.0.0.1", "192.168.10.0/24", "", locals, "192.168.10.100"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := effectiveHostIP(tc.configured, tc.cidr, tc.routed, tc.locals); got != tc.want {
				t.Fatalf("effectiveHostIP()=%q, want %q", got, tc.want)
			}
		})
	}
}
