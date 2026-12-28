package sum

import "testing"

func TestSum(t *testing.T) {
	cases := []struct {
		name   string
		values []int
		want   int
	}{
		{name: "empty", values: nil, want: 0},
		{name: "single", values: []int{5}, want: 5},
		{name: "several", values: []int{1, 2, 3, 4}, want: 10},
		{name: "negative", values: []int{-2, 7, -5}, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Sum(tc.values); got != tc.want {
				t.Fatalf("Sum(%v) = %d, want %d", tc.values, got, tc.want)
			}
		})
	}
}
