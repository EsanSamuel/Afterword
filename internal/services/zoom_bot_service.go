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

type ZoomBotService struct{}

func NewZoomBotService() *ZoomBotService {
	return &ZoomBotService{}
}

var zoomMeetingPathPattern = regexp.MustCompile(`^/(?:j/([0-9]{9,11})|wc/(?:join/)?([0-9]{9,11})(?:/join)?)/?$`)

func (s *ZoomBotService) ValidateZoomURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" {
		return "", fmt.Errorf("zoom_url must be a valid https Zoom meeting link")
	}

	host := strings.ToLower(parsed.Hostname())
	if (host != "zoom.us" && !strings.HasSuffix(host, ".zoom.us") &&
		host != "zoom.com" && !strings.HasSuffix(host, ".zoom.com")) ||
		zoomMeetingPathPattern.FindStringSubmatch(parsed.Path) == nil {
		return "", fmt.Errorf("zoom_url must be a supported Zoom meeting link")
	}

	meetingID, err := s.ZoomMeetingID(parsed.String())
	if err != nil {
		return "", err
	}
	return (&url.URL{
		Scheme:   "https",
		Host:     "app.zoom.us",
		Path:     "/wc/" + meetingID + "/join",
		RawQuery: parsed.RawQuery,
	}).String(), nil
}

func (s *ZoomBotService) ZoomMeetingID(zoomURL string) (string, error) {
	parsed, err := url.Parse(zoomURL)
	if err != nil {
		return "", fmt.Errorf("parsing Zoom URL: %w", err)
	}
	match := zoomMeetingPathPattern.FindStringSubmatch(parsed.Path)
	if match == nil {
		return "", fmt.Errorf("Zoom URL does not contain a valid meeting ID")
	}
	for _, id := range match[1:] {
		if id != "" {
			return id, nil
		}
	}
	return "", fmt.Errorf("Zoom URL does not contain a valid meeting ID")
}

func (s *ZoomBotService) FindZoomBotRepoRoot() (string, error) {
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

func (s *ZoomBotService) RunZoomBot(ctx context.Context, repoRoot, outputPath, zoomURL, botName string, maxMinutes int) error {
	return s.runZoomBot(ctx, repoRoot, outputPath, zoomURL, botName, maxMinutes, "", "", 0)
}

func (s *ZoomBotService) RunZoomBotWithChunks(ctx context.Context, repoRoot, outputPath, zoomURL, botName string, maxMinutes int, meetingID, chunkDir string, chunkDurationSeconds int) error {
	return s.runZoomBot(ctx, repoRoot, outputPath, zoomURL, botName, maxMinutes, meetingID, chunkDir, chunkDurationSeconds)
}

func (s *ZoomBotService) runZoomBot(ctx context.Context, repoRoot, outputPath, zoomURL, botName string, maxMinutes int, meetingID, chunkDir string, chunkDurationSeconds int) error {
	attachURL := os.Getenv("MEETBOT_ATTACH_URL")
	if attachURL == "" {
		attachURL = DefaultMeetBotAttachURL
	}

	command := os.Getenv("MEETBOT_EXECUTABLE")
	args := buildRecorderArgs(
		attachURL,
		outputPath,
		maxMinutes,
		zoomURL,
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

	browserPath, err := findBrowser()
	if err != nil {
		return err
	}
	profileDir, err := os.MkdirTemp(os.TempDir(), "zoombot-profile-*")
	if err != nil {
		return fmt.Errorf("create fresh browser profile: %w", err)
	}

	launchArgs := []string{
		"--remote-debugging-port=9222",
		"--user-data-dir=" + profileDir,
		"--inprivate",
		"--disable-sync",
		"--no-first-run",
		"--no-default-browser-check",
		"--mute-audio",
		"--no-sandbox",
		"--disable-dev-shm-usage",
		"--ignore-gpu-blocklist",
		"--enable-webgl",
		"--disable-blink-features=AutomationControlled",
		"--disable-features=ExternalProtocolDialog",
		"--window-size=1280,720",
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
		return fmt.Errorf("Zoom bot command failed: %w", err)
	}
	return nil
}
