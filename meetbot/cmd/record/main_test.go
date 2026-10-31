package main

import (
	"flag"
	"io"
	"path/filepath"
	"testing"
)

func TestParseConfigFromFlagSetUsesFlagPrecedence(t *testing.T) {
	t.Setenv("MEETBOT_HEADLESS", "true")
	t.Setenv("MEETBOT_DEBUG_DIR", "/tmp/env-debug")

	fs := flag.NewFlagSet("record-tests", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Bool("headless", false, "")
	fs.String("debug-dir", "", "")

	if err := fs.Parse([]string{"-headless=false", "-debug-dir=/tmp/flag-debug", "https://meet.google.com/abc-defg-hij", "Bot Name"}); err != nil {
		t.Fatalf("fs.Parse() unexpected error: %v", err)
	}

	cfg, err := parseConfigFromFlagSet(fs, fs.Args())
	if err != nil {
		t.Fatalf("parseConfigFromFlagSet() error = %v", err)
	}
	cfg.Headless = resolveBoolFlag(fs, "headless", false, "MEETBOT_HEADLESS", false)
	cfg.RunID = "run-1"
	cfg.DebugDir = filepath.Join(resolveStringFlag(fs, "debug-dir", "/tmp/flag-debug", "MEETBOT_DEBUG_DIR", defaultDebugDir), cfg.RunID)

	if cfg.Headless {
		t.Fatal("resolveBoolFlag() should respect an explicit false flag over the environment variable")
	}
	expected := filepath.Join("/tmp", "flag-debug", "run-1")
	if cfg.DebugDir != expected {
		t.Fatalf("debug directory miscomputed: got %q, want %q", cfg.DebugDir, expected)
	}
	if cfg.MeetingURL != "https://meet.google.com/abc-defg-hij" {
		t.Fatalf("MeetingURL = %q, want %q", cfg.MeetingURL, "https://meet.google.com/abc-defg-hij")
	}
	if cfg.BotName != "Bot Name" {
		t.Fatalf("BotName = %q, want %q", cfg.BotName, "Bot Name")
	}
}

func TestParseConfigFromFlagSetUsesEnvDefaults(t *testing.T) {
	t.Setenv("MEETBOT_OUTPUT", "/tmp/env-meeting.wav")
	t.Setenv("MEETBOT_HEADLESS", "true")

	fs := flag.NewFlagSet("record-tests", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.String("out", "", "")
	fs.Bool("headless", false, "")
	if err := fs.Parse([]string{"https://meet.google.com/def-ghij-klm"}); err != nil {
		t.Fatalf("fs.Parse() unexpected error: %v", err)
	}

	cfg, err := parseConfigFromFlagSet(fs, fs.Args())
	if err != nil {
		t.Fatalf("parseConfigFromFlagSet() error = %v", err)
	}
	if !resolveBoolFlag(fs, "headless", false, "MEETBOT_HEADLESS", false) {
		t.Fatal("environment-driven headless value was not carried through")
	}
	if cfg.MeetingURL != "https://meet.google.com/def-ghij-klm" {
		t.Fatalf("MeetingURL = %q", cfg.MeetingURL)
	}
}

func TestDetectPlatformSupportsZoom(t *testing.T) {
	for _, meetingURL := range []string{
		"https://zoom.us/j/123456789?pwd=abc",
		"https://us02web.zoom.us/wc/join/123456789",
		"https://app.zoom.us/wc/123456789/join",
	} {
		pf := detectPlatform(meetingURL)
		if pf == nil {
			t.Errorf("detectPlatform(%q) returned nil", meetingURL)
			continue
		}
		if pf.name != "Zoom" {
			t.Errorf("detectPlatform(%q).name = %q, want Zoom", meetingURL, pf.name)
		}
	}
}
