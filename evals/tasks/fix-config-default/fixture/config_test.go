package config

import "testing"

func TestApply(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  Config
	}{
		{
			name:  "no lines keeps defaults",
			lines: nil,
			want:  Config{Host: "localhost", Port: 8080},
		},
		{
			name:  "overrides both keys",
			lines: []string{"host=example.com", "port=9090"},
			want:  Config{Host: "example.com", Port: 9090},
		},
		{
			name:  "trims whitespace",
			lines: []string{"  host =  example.com  ", " port = 9090 "},
			want:  Config{Host: "example.com", Port: 9090},
		},
		{
			name:  "ignores unknown and malformed lines",
			lines: []string{"", "invalid", "timeout=5", "port=not-a-number"},
			want:  Config{Host: "localhost", Port: 8080},
		},
		{
			name:  "invalid port leaves previous value",
			lines: []string{"port=9090", "port=0", "port=-1"},
			want:  Config{Host: "localhost", Port: 9090},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Apply(Default(), tc.lines); got != tc.want {
				t.Fatalf("Apply(%v) = %+v, want %+v", tc.lines, got, tc.want)
			}
		})
	}
}
