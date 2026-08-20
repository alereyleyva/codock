package diagnostics

import "testing"

func TestDarwinRouteOverlapUsesEffectiveInterface(t *testing.T) {
	for _, test := range []struct {
		name    string
		output  string
		overlap bool
	}{
		{name: "loopback", output: "route to: 127.80.255.254\ninterface: lo0\n", overlap: false},
		{name: "VPN", output: "route to: 127.80.255.254\ninterface: utun4\n", overlap: true},
		{name: "physical", output: "route to: 127.80.255.254\ninterface: en0\n", overlap: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			overlap, err := darwinRouteOverlap([]byte(test.output))
			if err != nil || overlap != test.overlap {
				t.Fatalf("overlap = %t, error = %v", overlap, err)
			}
		})
	}
}
