//go:build darwin

package agent

import "testing"

func TestParseDarwinCPU(t *testing.T) {
	want := func(value float64) *float64 { return &value }
	input := func(first, second string) string {
		return "      cpu    load average\n us sy id   1m   5m   15m\n" + first + "\n" + second + "\n"
	}
	tests := []struct {
		name string
		in   string
		want *float64
	}{
		{"idle 67", input(" 12 10 78  6.72 10.43 18.55", " 18 15 67  14.15 11.63 19.10"), want(33)},
		{"zero usage", input(" 0 0 100  0.10 0.20 0.30", " 1 0 99  0.10 0.20 0.30"), want(1)},
		{"repeated valid row", input(" 10 10 80  0.10 0.20 0.30", " 10 10 80  0.10 0.20 0.30"), want(20)},
		{"repeated idle row", input(" 0 0 100  0.10 0.20 0.30", " 0 0 100  0.10 0.20 0.30"), want(0)},
		{"no data", "", nil},
		{"missing row", input(" 10 10 80  0.10 0.20 0.30", ""), nil},
		{"malformed", input(" 10 10 80  0.10 0.20 0.30", " 0 0 oops  0.10 0.20 0.30"), nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseDarwinCPU([]byte(tc.in))
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
