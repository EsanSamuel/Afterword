package services

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

const (
	DefaultMeetBotName       = "Techyz Notetaker"
	DefaultMeetBotAttachURL  = "http://127.0.0.1:9222"
	DefaultMeetBotMaxMinutes = 120
	MaxMeetBotMaxMinutes     = 1440
)

// var meetCodePattern = regexp.MustCompile(`^[a-z]{3}-[a-z]{4}-[a-z]{3}$`)

type GoogleMeetBotService struct{}

func NewGoogleMeetBotService() *GoogleMeetBotService {
	return &GoogleMeetBotService{}
}

var meetPathPattern = regexp.MustCompile(`^(?:meet/)?([a-z]{3}-[a-z]{4}-[a-z]{3})$`)

func (s *GoogleMeetBotService) ValidateMeetURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Scheme != "https" || strings.ToLower(parsed.Hostname()) != "meet.google.com" ||
		parsed.User != nil || parsed.Port() != "" {
		return "", fmt.Errorf("meet_url must be a valid https://meet.google.com meeting link")
	}
	m := meetPathPattern.FindStringSubmatch(strings.ToLower(strings.Trim(parsed.Path, "/")))
	if m == nil {
		return "", fmt.Errorf("meet_url must contain a valid Google Meet code")
	}
	// canonical form: drops the "/meet/" prefix and query parameters like ?authuser=0
	return "https://meet.google.com/" + m[1], nil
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
	return s.runMeetBot(ctx, repoRoot, outputPath, meetURL, botName, maxMinutes, "", "", 0)
}

func (s *GoogleMeetBotService) RunMeetBotWithChunks(ctx context.Context, repoRoot, outputPath, meetURL, botName string, maxMinutes int, meetingID, chunkDir string, chunkDurationSeconds int) error {
	return s.runMeetBot(ctx, repoRoot, outputPath, meetURL, botName, maxMinutes, meetingID, chunkDir, chunkDurationSeconds)
}

func (s *GoogleMeetBotService) runMeetBot(ctx context.Context, repoRoot, outputPath, meetURL, botName string, maxMinutes int, meetingID, chunkDir string, chunkDurationSeconds int) error {
	attachURL := os.Getenv("MEETBOT_ATTACH_URL")
	if attachURL == "" {
		attachURL = DefaultMeetBotAttachURL
	}

	command := os.Getenv("MEETBOT_EXECUTABLE")
	args := buildRecorderArgs(
		attachURL,
		outputPath,
		maxMinutes,
		meetURL,
		botName,
		os.Getenv("MEETBOT_HEADLESS") == "true",
		os.Getenv("MEETBOT_BROWSER_PATH"),
		os.Getenv("MEETBOT_BROWSER_PROFILE_DIR"),
		os.Getenv("MEETBOT_RUN_ID"),
		os.Getenv("MEETBOT_DEBUG_DIR"),
	)
	if command == "" {
		command = "go"
		args = append([]string{"run", "./meetbot/cmd/record"}, args...)
	}

	//browserPath := os.Getenv("MEETBOT_BROWSER_PATH")
	browserPath := ""
	if browserPath == "" {
		var err error
		browserPath, err = findBrowser()
		if err != nil {
			return err
		}
	}

	//profileDir := os.Getenv("MEETBOT_BROWSER_PROFILE_DIR")
	profileDir, err := os.MkdirTemp(
		os.TempDir(),
		"meetbot-profile-*",
	)
	if err != nil {
		return fmt.Errorf("create fresh browser profile: %w", err)
	}

	launchArgs := []string{
		"--remote-debugging-port=9222",
		"--user-data-dir=" + profileDir,
		"--mute-audio",
		"--no-sandbox",
		"--disable-dev-shm-usage",
		"--disable-gpu",
		"--disable-blink-features=AutomationControlled",
		"--window-size=1280,720",
		"--user-agent=Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36",
		"--autoplay-policy=no-user-gesture-required",
		"--use-fake-ui-for-media-stream",
		"--use-fake-device-for-media-stream",
	}
	if os.Getenv("MEETBOT_HEADLESS") == "true" {
		launchArgs = append(launchArgs, "--headless=new")
	}
	openBrowserCmd := exec.Command(browserPath, launchArgs...)
	if err := openBrowserCmd.Start(); err != nil {
		return fmt.Errorf("failed to open browser: %w", err)
	}
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = repoRoot
	if chunkDir != "" {
		cmd.Env = append(os.Environ(),
			"MEETBOT_MEETING_ID="+meetingID,
			"MEETBOT_CHUNK_DIR="+chunkDir,
			"MEETBOT_CHUNK_DURATION_SECONDS="+strconv.Itoa(chunkDurationSeconds),
		)
	}
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("Meet bot command failed: %w", err)
	}
	return nil
}

func buildRecorderArgs(attachURL, outputPath string, maxMinutes int, meetURL, botName string, headless bool, browserPath, profileDir, runID, debugDir string) []string {
	args := []string{"-attach", attachURL, "-out", outputPath, "-max", strconv.Itoa(maxMinutes)}
	if headless {
		args = append(args, "-headless")
	}
	if browserPath != "" {
		args = append(args, "-browser-path", browserPath)
	}
	if profileDir != "" {
		args = append(args, "-profile-dir", profileDir)
	}
	if runID != "" {
		args = append(args, "-run-id", runID)
	}
	if debugDir != "" {
		args = append(args, "-debug-dir", debugDir)
	}
	return append(args, meetURL, botName)
}

func findBrowser() (string, error) {
	candidates := []string{"google-chrome", "chrome", "chromium", "chromium-browser", "msedge"}
	if runtime.GOOS == "windows" {
		candidates = append([]string{
			filepath.Join(os.Getenv("PROGRAMFILES"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("PROGRAMFILES(X86)"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Google", "Chrome", "Application", "chrome.exe"),
			filepath.Join(os.Getenv("PROGRAMFILES"), "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(os.Getenv("PROGRAMFILES(X86)"), "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Edge", "Application", "msedge.exe"),
		}, candidates...)
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}

	return "", fmt.Errorf("supported browser not found")
}
