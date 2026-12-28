package stats

// Sum returns the sum of all values in the slice.
func Sum(values []int) int {
	total := 0
	for _, v := range values {
		total += v
	}
	return total
}

// Average returns the arithmetic mean of values, or 0 when values is empty.
// It must not modify the input slice.
func Average(values []int) float64 {
	return 0
}
