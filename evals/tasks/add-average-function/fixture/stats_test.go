package stats

import "testing"

func TestSum(t *testing.T) {
	if got := Sum([]int{1, 2, 3}); got != 6 {
		t.Fatalf("Sum = %d, want 6", got)
	}
}

func TestAverage(t *testing.T) {
	cases := []struct {
		name   string
		values []int
		want   float64
	}{
		{name: "empty", values: nil, want: 0},
		{name: "single", values: []int{5}, want: 5},
		{name: "whole mean", values: []int{2, 4, 6}, want: 4},
		{name: "fractional mean", values: []int{1, 2}, want: 1.5},
		{name: "negative", values: []int{-4, -2, 0}, want: -2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Average(tc.values); got != tc.want {
				t.Fatalf("Average(%v) = %v, want %v", tc.values, got, tc.want)
			}
		})
	}
}

func TestAverageDoesNotModifyInput(t *testing.T) {
	values := []int{3, 6}
	_ = Average(values)
	if values[0] != 3 || values[1] != 6 {
		t.Fatalf("Average modified its input: %v", values)
	}
}
