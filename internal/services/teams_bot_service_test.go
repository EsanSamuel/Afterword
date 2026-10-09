package services

import "testing"

func TestTeamsBotServiceValidateTeamsURL(t *testing.T) {
	service := NewTeamsBotService()
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "teams microsoft meeting link", input: "https://teams.microsoft.com/l/meetup-join/19%3ameeting_example/0?context=%7B%7D"},
		{name: "teams live meeting link", input: "https://teams.live.com/meet/123456789"},
		{name: "trims whitespace", input: "  https://teams.microsoft.com/meet/123  "},
		{name: "rejects unsupported host", input: "https://example.com/meet/123", wantErr: true},
		{name: "rejects insecure scheme", input: "http://teams.microsoft.com/meet/123", wantErr: true},
		{name: "rejects credentials", input: "https://user@teams.microsoft.com/meet/123", wantErr: true},
		{name: "rejects explicit port", input: "https://teams.microsoft.com:443/meet/123", wantErr: true},
		{name: "rejects unsupported path", input: "https://teams.microsoft.com/l/channel/123", wantErr: true},
		{name: "rejects missing meeting identifier", input: "https://teams.microsoft.com/meet/", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := service.ValidateTeamsURL(test.input)
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateTeamsURL() error = %v, wantErr %v", err, test.wantErr)
			}
			if !test.wantErr && got == "" {
				t.Fatal("ValidateTeamsURL() returned an empty URL")
			}
		})
	}
}
