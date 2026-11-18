package services

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type TeamsBotService struct{}

func NewTeamsBotService() *TeamsBotService {
	return &TeamsBotService{}
}

func (s *TeamsBotService) ValidateTeamsURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	parsed, err := url.ParseRequestURI(value)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" {
		return "", fmt.Errorf("teams_url must be a valid https Microsoft Teams meeting link")
	}

	host := strings.ToLower(parsed.Hostname())
	path := parsed.EscapedPath()
	var meetingID string
	if strings.HasPrefix(path, "/l/meetup-join/") {
		meetingID = strings.TrimPrefix(path, "/l/meetup-join/")
	} else if strings.HasPrefix(path, "/meet/") {
		meetingID = strings.TrimPrefix(path, "/meet/")
	}
	if (host != "teams.microsoft.com" && host != "teams.live.com") || strings.Trim(meetingID, "/") == "" {
		return "", fmt.Errorf("teams_url must be a supported Microsoft Teams meeting link")
	}
	return parsed.String(), nil
}

func (s *TeamsBotService) FindTeamsBotRepoRoot() (string, error) {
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

func (s *TeamsBotService) RunTeamsBot(ctx context.Context, repoRoot, outputPath, teamsURL, botName string, maxMinutes int) error {
	return s.runTeamsBot(ctx, repoRoot, outputPath, teamsURL, botName, maxMinutes, "", "", 0)
}

func (s *TeamsBotService) RunTeamsBotWithChunks(ctx context.Context, repoRoot, outputPath, teamsURL, botName string, maxMinutes int, meetingID, chunkDir string, chunkDurationSeconds int) error {
	return s.runTeamsBot(ctx, repoRoot, outputPath, teamsURL, botName, maxMinutes, meetingID, chunkDir, chunkDurationSeconds)
}

func (s *TeamsBotService) runTeamsBot(ctx context.Context, repoRoot, outputPath, teamsURL, botName string, maxMinutes int, meetingID, chunkDir string, chunkDurationSeconds int) error {
	attachURL := os.Getenv("MEETBOT_ATTACH_URL")
	if attachURL == "" {
		attachURL = DefaultMeetBotAttachURL
	}

	command := os.Getenv("MEETBOT_EXECUTABLE")
	args := buildRecorderArgs(
		attachURL,
		outputPath,
		maxMinutes,
		teamsURL,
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

	fmt.Println("Using fresh browser profile:", profileDir)
	launchArgs := []string{
		"--remote-debugging-port=9222",
		"--user-data-dir=" + profileDir,
		"--inprivate",    // no implicit sign-in with the Windows account
		"--disable-sync", // never sync the profile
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
		return fmt.Errorf("Teams bot command failed: %w", err)
	}
	return nil
}
