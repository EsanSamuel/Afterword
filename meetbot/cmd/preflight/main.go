// Phase 0 preflight: checks everything the Meet bot needs before you try joining a meeting.
// Run from the project root:  go run ./cmd/preflight
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

var failed bool

func report(name string, err error, detail string) {
	if err != nil {
		failed = true
		fmt.Printf("[FAIL] %-22s %v\n", name, err)
		return
	}
	fmt.Printf("[ OK ] %-22s %s\n", name, detail)
}

func checkGo() (string, error) {
	return fmt.Sprintf("%s (%s/%s)", runtime.Version(), runtime.GOOS, runtime.GOARCH), nil
}

func checkFFmpeg() (string, error) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return "", fmt.Errorf("ffmpeg not found on PATH. Install it and add its bin folder to PATH, then reopen the terminal")
	}
	out, err := exec.Command(path, "-version").Output()
	if err != nil {
		return "", fmt.Errorf("found %s but it failed to run: %w", path, err)
	}
	first := strings.SplitN(string(out), "\n", 2)[0]
	return fmt.Sprintf("%s\n%25s%s", strings.TrimSpace(first), "", path), nil
}

// checkChrome launches Chrome headless, opens a blank page and tests the browser
// features the bot relies on (WebRTC, WebAudio, MediaRecorder with Opus).
func checkChrome() (string, error) {
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), chromedp.DefaultExecAllocatorOptions[:]...)
	defer cancelAlloc()
	ctx, cancel := chromedp.NewContext(allocCtx)
	defer cancel()
	ctx, cancelT := context.WithTimeout(ctx, 30*time.Second)
	defer cancelT()

	var ua, featuresJSON string
	err := chromedp.Run(ctx,
		chromedp.Navigate("about:blank"),
		chromedp.Evaluate(`navigator.userAgent`, &ua),
		chromedp.Evaluate(`JSON.stringify({
			webrtc: typeof RTCPeerConnection !== 'undefined',
			audioCtx: typeof AudioContext !== 'undefined',
			recorder: typeof MediaRecorder !== 'undefined',
			opus: typeof MediaRecorder !== 'undefined' && MediaRecorder.isTypeSupported('audio/webm;codecs=opus')
		})`, &featuresJSON),
	)
	if err != nil {
		return "", fmt.Errorf("could not launch Chrome (is it installed in the default location?): %w", err)
	}

	var raw map[string]bool
	_ = json.Unmarshal([]byte(featuresJSON), &raw)
	for _, k := range []string{"webrtc", "audioCtx", "recorder", "opus"} {
		if !raw[k] {
			return "", fmt.Errorf("this Chrome lacks the %q feature the bot needs; update Chrome", k)
		}
	}
	return fmt.Sprintf("launched OK; WebRTC, WebAudio, MediaRecorder+Opus supported\n%25s%s", "", ua), nil
}

func checkInternet() (string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get("https://meet.google.com")
	if err != nil {
		return "", fmt.Errorf("cannot reach meet.google.com: %w", err)
	}
	defer resp.Body.Close()
	return fmt.Sprintf("meet.google.com reachable (HTTP %d)", resp.StatusCode), nil
}

func checkWritable() (string, error) {
	f, err := os.CreateTemp(".", "preflight-*.tmp")
	if err != nil {
		return "", fmt.Errorf("cannot write to the current folder: %w", err)
	}
	name := f.Name()
	f.Close()
	_ = os.Remove(name)
	return "current folder is writable", nil
}

func main() {
	fmt.Println("Meet bot preflight check")
	fmt.Println(strings.Repeat("-", 60))

	for _, c := range []struct {
		name string
		fn   func() (string, error)
	}{
		{"Go", checkGo},
		{"ffmpeg", checkFFmpeg},
		{"Chrome + browser APIs", checkChrome},
		{"Internet", checkInternet},
		{"Write access", checkWritable},
	} {
		detail, err := c.fn()
		report(c.name, err, detail)
	}

	fmt.Println(strings.Repeat("-", 60))
	if failed {
		fmt.Println("Phase 0 NOT done: fix the [FAIL] lines above and run this again.")
		os.Exit(1)
	}
	fmt.Println("Phase 0 done: everything the bot needs is in place.")
}