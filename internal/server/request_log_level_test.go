package server

import (
	"log/slog"
	"testing"
)

func TestRequestLogLevel(t *testing.T) {
	cases := []struct {
		status, bytes int
		want          slog.Level
	}{
		{200, 1024, slog.LevelDebug},
		{200, largeResponseBytes - 1, slog.LevelDebug},
		{200, largeResponseBytes, slog.LevelInfo},
		{304, 0, slog.LevelDebug},
		{500, 10, slog.LevelWarn},
		{502, largeResponseBytes * 2, slog.LevelWarn},
	}
	for _, c := range cases {
		if got := requestLogLevel(c.status, c.bytes); got != c.want {
			t.Errorf("requestLogLevel(%d, %d) = %v, want %v", c.status, c.bytes, got, c.want)
		}
	}
}
