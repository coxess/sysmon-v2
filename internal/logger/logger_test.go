package logger

import (
	"log/slog"
	"testing"
)

func TestParseLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"debug":    slog.LevelDebug,
		"DEBUG":    slog.LevelDebug,
		"info":     slog.LevelInfo,
		"":         slog.LevelInfo,
		"warn":     slog.LevelWarn,
		"warning":  slog.LevelWarn,
		"error":    slog.LevelError,
		"  info  ": slog.LevelInfo,
	}
	for in, want := range cases {
		got, err := ParseLevel(in)
		if err != nil {
			t.Errorf("ParseLevel(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("ParseLevel(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseLevelUnknownFallsBackToInfo(t *testing.T) {
	got, err := ParseLevel("verbose")
	if err == nil {
		t.Error("unknown level should report an error")
	}
	if got != slog.LevelInfo {
		t.Errorf("unknown level = %v, want info fallback", got)
	}
}

func TestNewReturnsLoggerAtAnyLevel(t *testing.T) {
	for _, name := range []string{"debug", "info", "warn", "error"} {
		l := New(name)
		if l == nil {
			t.Fatalf("New(%q) returned nil", name)
		}
		lvl, _ := ParseLevel(name)
		if !l.Enabled(t.Context(), lvl) {
			t.Errorf("logger at %s not enabled for its own level", name)
		}
	}
}
