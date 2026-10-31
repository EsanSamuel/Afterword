package services

import "testing"

func TestZoomBotServiceValidateZoomURL(t *testing.T) {
	service := NewZoomBotService()
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "zoom join link", input: "https://zoom.us/j/123456789?pwd=abc", want: "https://app.zoom.us/wc/123456789/join?pwd=abc"},
		{name: "web client link", input: "https://us02web.zoom.us/wc/join/123456789?fromPWA=1", want: "https://app.zoom.us/wc/123456789/join?fromPWA=1"},
		{name: "app web client link", input: "https://app.zoom.us/wc/123456789/join", want: "https://app.zoom.us/wc/123456789/join"},
		{name: "trims whitespace", input: "  https://zoom.us/j/123456789  ", want: "https://app.zoom.us/wc/123456789/join"},
		{name: "rejects lookalike host", input: "https://zoom.us.example.org/j/123456789", wantErr: true},
		{name: "rejects unsupported host", input: "https://example.com/j/123456789", wantErr: true},
		{name: "rejects insecure scheme", input: "http://zoom.us/j/123456789", wantErr: true},
		{name: "rejects credentials", input: "https://user@zoom.us/j/123456789", wantErr: true},
		{name: "rejects explicit port", input: "https://zoom.us:443/j/123456789", wantErr: true},
		{name: "rejects invalid meeting ID", input: "https://zoom.us/j/not-a-meeting", wantErr: true},
		{name: "rejects unsupported path", input: "https://zoom.us/profile/123456789", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := service.ValidateZoomURL(test.input)
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateZoomURL() error = %v, wantErr %v", err, test.wantErr)
			}
			if !test.wantErr && got != test.want {
				t.Fatalf("ValidateZoomURL() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestZoomBotServiceZoomMeetingID(t *testing.T) {
	service := NewZoomBotService()
	for _, test := range []struct {
		url  string
		want string
	}{
		{url: "https://zoom.us/j/123456789?pwd=abc", want: "123456789"},
		{url: "https://us02web.zoom.us/wc/join/987654321", want: "987654321"},
		{url: "https://app.zoom.us/wc/876543210/join", want: "876543210"},
	} {
		got, err := service.ZoomMeetingID(test.url)
		if err != nil {
			t.Fatalf("ZoomMeetingID(%q) error = %v", test.url, err)
		}
		if got != test.want {
			t.Errorf("ZoomMeetingID(%q) = %q, want %q", test.url, got, test.want)
		}
	}
}
