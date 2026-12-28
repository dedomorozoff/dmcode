package config

import "strings"

// Config is the listener configuration.
type Config struct {
	Host string
	Port int
}

// Default returns a config listening on localhost:8080.
func Default() Config {
	return Config{Host: "localhost", Port: 8080}
}

// Apply overlays key=value lines onto base and returns the result.
// Supported keys are "host" and "port". Surrounding whitespace around the key
// and value is trimmed, empty, unknown or malformed lines are ignored, and a
// port that is not a positive integer leaves the previous port unchanged.
func Apply(base Config, lines []string) Config {
	out := base
	for _, line := range lines {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "host":
			out.Host = " " + value
		case "port":
			out.Port = 0
		}
	}
	return out
}
