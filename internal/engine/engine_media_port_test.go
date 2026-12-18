package engine

import "testing"

func TestCallMediaPort(t *testing.T) {
	cases := []struct {
		name                    string
		base, local, call, want int
	}{
		{"default base is SIP port + 2", 0, 5070, 1, 5072},
		{"default call 5 reaches 5080", 0, 5070, 5, 5080},
		{"explicit base call 1", 20000, 5070, 1, 20000},
		{"explicit base call 5", 20000, 5070, 5, 20008},
		{"call number below 1 treated as 1", 20000, 5070, 0, 20000},
		{"wraps above 65535", 65534, 5070, 2, 1024},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := callMediaPort(tc.base, tc.local, tc.call); got != tc.want {
				t.Fatalf("callMediaPort(%d, %d, %d) = %d, want %d", tc.base, tc.local, tc.call, got, tc.want)
			}
		})
	}
}
