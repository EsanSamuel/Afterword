package services

import (
	"reflect"
	"testing"
)

func TestGoogleMeetBotServiceValidateMeetURL(t *testing.T) {
	service := NewGoogleMeetBotService()
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "valid link", input: "https://meet.google.com/jkd-jkuo-wem"},
		{name: "valid link with auth query", input: "https://meet.google.com/jkd-jkuo-wem?authuser=0"},
		{name: "trims whitespace", input: "  https://meet.google.com/jkd-jkuo-wem  "},
		{name: "rejects non-google host", input: "https://example.com/jkd-jkuo-wem", wantErr: true},
		{name: "rejects insecure scheme", input: "http://meet.google.com/jkd-jkuo-wem", wantErr: true},
		{name: "rejects credentials", input: "https://user@meet.google.com/jkd-jkuo-wem", wantErr: true},
		{name: "rejects invalid code", input: "https://meet.google.com/not-a-meeting", wantErr: true},
		{name: "rejects nested path", input: "https://meet.google.com/jkd-jkuo-wem/extra", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := service.ValidateMeetURL(test.input)
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateMeetURL() error = %v, wantErr %v", err, test.wantErr)
			}
			if !test.wantErr && got == "" {
				t.Fatal("ValidateMeetURL() returned an empty URL")
			}
		})
	}
}

func TestGoogleMeetBotServiceMeetCodeFromURL(t *testing.T) {
	service := NewGoogleMeetBotService()
	got, err := service.MeetCodeFromURL("https://meet.google.com/jkd-jkuo-wem?authuser=0")
	if err != nil {
		t.Fatalf("MeetCodeFromURL() error = %v", err)
	}
	if got != "jkd-jkuo-wem" {
		t.Fatalf("MeetCodeFromURL() = %q, want %q", got, "jkd-jkuo-wem")
	}
}

func TestBuildRecorderArgsIncludesHeadlessAndBrowserConfig(t *testing.T) {
	args := buildRecorderArgs(
		"http://127.0.0.1:9222",
		"/tmp/meeting.wav",
		8,
		"https://meet.google.com/jkd-jkuo-wem",
		"Bot Name",
		true,
		"/tmp/chrome",
		"/tmp/profile",
		"run-123",
		"/tmp/debug",
	)

	want := []string{
		"-attach", "http://127.0.0.1:9222",
		"-out", "/tmp/meeting.wav",
		"-max", "8",
		"-headless",
		"-browser-path", "/tmp/chrome",
		"-profile-dir", "/tmp/profile",
		"-run-id", "run-123",
		"-debug-dir", "/tmp/debug",
		"https://meet.google.com/jkd-jkuo-wem",
		"Bot Name",
	}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("buildRecorderArgs() = %#v, want %#v", args, want)
	}
}
