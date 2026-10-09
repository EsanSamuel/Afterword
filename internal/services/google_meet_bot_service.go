package services

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

const (
	DefaultMeetBotName       = "Techyz Notetaker"
	DefaultMeetBotAttachURL  = "http://127.0.0.1:9222"
	DefaultMeetBotMaxMinutes = 10
	MaxMeetBotMaxMinutes     = 1440
)

var meetCodePattern = regexp.MustCompile(`^[a-z]{3}-[a-z]{4}-[a-z]{3}$`)

type GoogleMeetBotService struct{}

func NewGoogleMeetBotService() *GoogleMeetBotService {
	return &GoogleMeetBotService{}
}

func (s *GoogleMeetBotService) ValidateMeetURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Scheme != "https" || strings.ToLower(parsed.Hostname()) != "meet.google.com" ||
		parsed.User != nil || parsed.Port() != "" {
		return "", fmt.Errorf("meet_url must be a valid https://meet.google.com meeting link")
	}
	code := strings.Trim(parsed.Path, "/")
	if strings.Contains(code, "/") || !meetCodePattern.MatchString(code) {
		return "", fmt.Errorf("meet_url must contain a valid Google Meet code")
	}
	return parsed.String(), nil
}

func (s *GoogleMeetBotService) MeetCodeFromURL(meetURL string) (string, error) {
	parsed, err := url.Parse(meetURL)
	if err != nil {
		return "", err
	}
	return strings.Trim(parsed.Path, "/"), nil
}

func (s *GoogleMeetBotService) FindMeetBotRepoRoot() (string, error) {
	if configuredRoot := os.Getenv("MEETBOT_DIR"); configuredRoot != "" {
		root, err := filepath.Abs(configuredRoot)
		if err != nil {
			return "", fmt.Errorf("resolving MEETBOT_DIR: %w", err)
		}
		if _, err := os.Stat(filepath.Join(root, "meetbot", "cmd", "record", "main.go")); err != nil {
			return "", fmt.Errorf("MEETBOT_DIR does not contain meetbot/cmd/record: %w", err)
		}
		return root, nil
	}

	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getting working directory: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "meetbot", "cmd", "record", "main.go")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("could not find meetbot/cmd/record from the current directory; set MEETBOT_DIR to the repository root")
}

func (s *GoogleMeetBotService) RunMeetBot(ctx context.Context, repoRoot, outputPath, meetURL, botName string, maxMinutes int) error {
	attachURL := os.Getenv("MEETBOT_ATTACH_URL")
	if attachURL == "" {
		attachURL = DefaultMeetBotAttachURL
	}

	command := os.Getenv("MEETBOT_EXECUTABLE")
	args := []string{
		"-attach", attachURL,
		"-out", outputPath,
		"-max", strconv.Itoa(maxMinutes),
		meetURL,
		botName,
	}
	if command == "" {
		command = "go"
		args = append([]string{"run", "./meetbot/cmd/record"}, args...)
	}

	browser_env_path := os.Getenv("MEETBOT_BROWSER_PATH")
	browserPath := ""

	if browser_env_path != "" {
		browserPath = browser_env_path
	} else {
		var err error
		browserPath, err = findBrowser()
		if err != nil {
			return err
		}
	}

	profileDir := os.Getenv("MEETBOT_BROWSER_PROFILE_DIR")
	if profileDir == "" {
		profileDir = filepath.Join(os.TempDir(), "meetbot-profile")
	}

	openBrowserCmd := exec.Command(
		browserPath,
		"--remote-debugging-port=9222",
		"--user-data-dir=" + profileDir,
		"--mute-audio",
	)

	if err := openBrowserCmd.Start(); err != nil {
		return fmt.Errorf("failed to open browser: %w", err)
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = repoRoot
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Meet bot command failed: %w", err)
	}
	return nil
}

func findBrowser() (string, error) {
	/*candidates := []string{
		`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
		filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\Edge\Application\msedge.exe`),

		`C:\Program Files\Google\Chrome\Application\chrome.exe`,
		`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		filepath.Join(os.Getenv("LOCALAPPDATA"), `Google\Chrome\Application\chrome.exe`),
	}*/

	candidates := []string{"google-chrome", "chrome", "chromium", "chromium-browser", "msedge"}

	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}

	return "", fmt.Errorf("supported browser not found")
}
