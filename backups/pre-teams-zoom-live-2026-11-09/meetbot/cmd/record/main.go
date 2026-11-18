// Meeting recorder bot for Google Meet, Microsoft Teams, and Zoom (web).
// The platform is picked from the link. Audio is captured INSIDE the page
// (hooked WebRTC tracks -> WebAudio mix -> MediaRecorder) and saved as a WAV.
//
// Launch mode (bot starts its own Chrome):
//
//	go run ./meetbot/cmd/record -out meeting.wav "https://meet.google.com/abc-defg-hij" "Techyz Notetaker"
//
// Attach mode (you start Chrome/Edge yourself with --remote-debugging-port=9222):
//
//	go run ./meetbot/cmd/record -attach http://127.0.0.1:9222 -out meeting.wav "<meeting link>"
//
// Press Ctrl+C to stop: the bot flushes the audio, leaves the call and writes the WAV.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"example.com/internal/services"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// ---------------------------------------------------------------------------
// Configuration
// ---------------------------------------------------------------------------

// RecorderConfig holds all runtime configuration for a single recording session.
// CLI flags override environment variables, which override defaults.
type RecorderConfig struct {
	MeetingURL    string
	BotName       string
	OutputWAV     string
	AttachURL     string // empty = launch mode
	Headless      bool
	BrowserPath   string // empty = chromedp default discovery
	DebugDir      string
	MaxMinutes    int
	LobbyMin      int // lobby/admission timeout in minutes
	RunID         string
	ProfileDir    string // browser user-data-dir (launch mode only)
	MeetingID     string
	ChunkDir      string
	ChunkDuration time.Duration
}

const (
	recorderBuildID    = "zoom-prejoin-20261031-2"
	zoomPrejoinTimeout = 2 * time.Minute
	defaultBotName     = "Techyz Notetaker"
	defaultOutputWAV   = "meeting.wav"
	defaultMaxMinutes  = 120
	defaultLobbyMin    = 10
	defaultDebugDir    = "debug"
	bindingName        = "__sendChunk"
	consentMsg         = "Hi! I'm an AI notetaker. This meeting is being recorded and transcribed."
)

// hookJS runs in every new document BEFORE the meeting site's own scripts. It wraps
// RTCPeerConnection so every incoming audio track is mixed into one stream,
// and exposes __startRec / __stopRec / diagnostics for Go to call.
const hookJS = `
(() => {
  if (window.__recHooked) return;
  window.__recHooked = true;

  const ctx = new AudioContext();
  const dest = ctx.createMediaStreamDestination();
  const seen = new Set();

  function addTrack(track) {
    if (track.kind !== 'audio' || seen.has(track.id)) return;
    seen.add(track.id);
    const stream = new MediaStream([track]);
    // Chrome only delivers remote WebRTC audio to WebAudio if the stream is
    // also attached to a media element, so attach a muted one.
    const el = new Audio();
    el.muted = true;
    el.srcObject = stream;
    el.play().catch(() => {});
    ctx.createMediaStreamSource(stream).connect(dest);
  }

  const Wrapped = new Proxy(window.RTCPeerConnection, {
    construct(target, args) {
      const pc = new target(...args);
      pc.addEventListener('track', (e) => addTrack(e.track));
      return pc;
    },
  });
  window.RTCPeerConnection = Wrapped;
  window.webkitRTCPeerConnection = Wrapped;

  window.__trackCount = () => seen.size;

  let rec = null;
  let pending = 0;

  window.__ctxState = () => ctx.state;
  window.__recState = () => (rec ? rec.state : 'not-started');
  // Chrome starts audio engines suspended until a user action; keep nudging it awake
  setInterval(() => { if (ctx.state === 'suspended') ctx.resume().catch(() => {}); }, 1000);

  window.__startRec = () => {
    ctx.resume();
    rec = new MediaRecorder(dest.stream, { mimeType: 'audio/webm;codecs=opus' });
    rec.ondataavailable = async (e) => {
      if (!e.data.size) return;
      pending++;
      try {
        const buf = new Uint8Array(await e.data.arrayBuffer());
        let bin = '';
        for (let i = 0; i < buf.length; i += 0x8000) {
          bin += String.fromCharCode.apply(null, buf.subarray(i, i + 0x8000));
        }
        window.__sendChunk(btoa(bin));
      } finally {
        pending--;
      }
    };
    rec.start(1000); // emit a chunk every second
    return true;
  };

  window.__stopRec = () => new Promise((resolve) => {
    if (!rec || rec.state === 'inactive') return resolve(true);
    rec.onstop = () => {
      const t = setInterval(() => {
        if (pending === 0) { clearInterval(t); resolve(true); }
      }, 100);
    };
    rec.stop();
  });
})();
`

// ---------- participant scraping ----------

// Participant holds a scraped participant from the meeting UI.
type Participant struct {
	Name     string `json:"name"`
	Email    string `json:"email,omitempty"`
	Role     string `json:"role"`
	JoinedAt string `json:"joined_at"`
	LeftAt   string `json:"left_at,omitempty"`
}

// participantTracker keeps a deduplicated list of participants seen during the meeting.
type participantTracker struct {
	mu   sync.Mutex
	seen map[string]*Participant // keyed by name
}

func newParticipantTracker() *participantTracker {
	return &participantTracker{seen: make(map[string]*Participant)}
}

// update merges scraped names into the tracker, recording join times for new participants.
func (pt *participantTracker) update(names []string) {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	currentNames := make(map[string]bool)
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		currentNames[n] = true
		if _, exists := pt.seen[n]; !exists {
			pt.seen[n] = &Participant{
				Name:     n,
				Role:     "participant",
				JoinedAt: now,
			}
			log.Printf("   participant joined: %s", n)
		}
	}
	// Mark participants who have left
	for name, p := range pt.seen {
		if !currentNames[name] && p.LeftAt == "" {
			p.LeftAt = now
			log.Printf("   participant left: %s", name)
		}
	}
}

// list returns the final deduplicated participant list.
func (pt *participantTracker) list() []Participant {
	pt.mu.Lock()
	defer pt.mu.Unlock()
	result := make([]Participant, 0, len(pt.seen))
	for _, p := range pt.seen {
		result = append(result, *p)
	}
	return result
}

// writeParticipantsJSON writes the participant list as a JSON sidecar file.
func writeParticipantsJSON(path string, participants []Participant) error {
	data, err := json.MarshalIndent(participants, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling participants: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("writing participants file: %w", err)
	}
	return nil
}

// ---------- platform adapters ----------

// platform holds everything that differs between meeting sites.
// The recorder in run() is shared and never changes.
type platform struct {
	name               string
	match              *regexp.Regexp
	prejoin            func(ctx, stop context.Context, name string) error // get from the link to "join requested"
	inLobby            func(ctx context.Context) bool                     // waiting for the host to admit us
	inCall             func(ctx context.Context) bool                     // really inside the meeting
	blocked            func(ctx context.Context) string                   // non-empty if refused / meeting over
	announce           func(ctx context.Context)                          // post the recording notice in chat
	leave              func(ctx context.Context) bool
	scrapeParticipants func(ctx context.Context) []string // returns current participant names
}

func detectPlatform(url string) *platform {
	for _, p := range []*platform{meetPlatform(), teamsPlatform(), zoomPlatform()} {
		if p.match.MatchString(url) {
			return p
		}
	}
	return nil
}

// ---------- generic page helpers ----------

func evalBool(ctx context.Context, js string) bool {
	var ok bool
	if err := chromedp.Run(ctx, chromedp.Evaluate(js, &ok)); err != nil {
		return false
	}
	return ok
}

func evalString(ctx context.Context, js string) string {
	var s string
	if err := chromedp.Run(ctx, chromedp.Evaluate(js, &s)); err != nil {
		return ""
	}
	return s
}

func exists(ctx context.Context, sel string) bool {
	q, _ := json.Marshal(sel)
	return evalBool(ctx, fmt.Sprintf(`!!document.querySelector(%s)`, q))
}

func clickSel(ctx context.Context, sel string) bool {
	q, _ := json.Marshal(sel)
	return evalBool(ctx, fmt.Sprintf(
		`(()=>{const e=document.querySelector(%s); if(!e) return false; e.click(); return true})()`, q))
}

// clickByText clicks the first element in scope whose text or aria-label contains any
// of the texts (case-insensitive) and returns which text matched.
func clickByText(ctx context.Context, scope string, texts ...string) string {
	t, _ := json.Marshal(texts)
	s, _ := json.Marshal(scope)
	return evalString(ctx, fmt.Sprintf(`(()=>{
		const t=%s.map(x=>x.toLowerCase());
		const label=e=>((e.innerText||'')+' '+(e.getAttribute('aria-label')||'')).toLowerCase();
		const el=[...document.querySelectorAll(%s)].find(e=>t.some(x=>label(e).includes(x)));
		if(!el) return '';
		const m=t.find(x=>label(el).includes(x));
		el.click(); return m;})()`, t, s))
}

// pageFind returns the first match of the regex pattern in the page text ("" if none).
func pageFind(ctx context.Context, pattern string) string {
	q, _ := json.Marshal(pattern)
	return evalString(ctx, fmt.Sprintf(
		`(()=>{const m=document.body.innerText.match(new RegExp(%s,'i')); return m?m[0]:''})()`, q))
}

func pageMatches(ctx context.Context, pattern string) bool {
	return pageFind(ctx, pattern) != ""
}

func waitFor(stop context.Context, timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		select {
		case <-stop.Done():
			return false
		case <-time.After(1 * time.Second):
		}
	}
	return false
}

// debugDir is set per-run from config; the global is used by shot/fail helpers.
var runDebugDir string

func shot(ctx context.Context, name string) {
	var buf []byte
	if err := chromedp.Run(ctx, chromedp.FullScreenshot(&buf, 80)); err != nil {
		return
	}
	p := filepath.Join(runDebugDir, name+".png")
	if os.WriteFile(p, buf, 0o644) == nil {
		log.Printf("   screenshot saved: %s", p)
	}
}

// dumpButtons prints every button label (and its data-tid if it has one). When a selector
// breaks, this shows what the site calls things now.
func dumpButtons(ctx context.Context) {
	out := evalString(ctx, `JSON.stringify([...document.querySelectorAll('button')]
		.map(b => {
			const l = (b.getAttribute('aria-label') || b.innerText || '').trim();
			const t = b.getAttribute('data-tid');
			return t ? l + ' [data-tid=' + t + ']' : l;
		}).filter(Boolean))`)
	log.Printf("   buttons on page: %s", out)
}

// dumpInputs prints text boxes and switches, to find the name field and device toggles.
func dumpInputs(ctx context.Context) {
	out := evalString(ctx, `JSON.stringify([...document.querySelectorAll('input,[role="switch"],[role="checkbox"],[role="textbox"]')]
		.map(e => [e.tagName, e.getAttribute('data-tid'), e.getAttribute('aria-label'), e.getAttribute('placeholder')]
			.filter(Boolean).join(' | ')).slice(0, 30))`)
	log.Printf("   inputs on page: %s", out)
}

func dumpText(ctx context.Context) {
	log.Printf("   page text: %q", evalString(ctx, `document.body.innerText.slice(0,400)`))
}

// dumpHTML writes the full page HTML to a file for post-mortem debugging.
func dumpHTML(ctx context.Context, name string) {
	html := evalString(ctx, `document.documentElement.outerHTML`)
	if html == "" {
		return
	}
	p := filepath.Join(runDebugDir, name+".html")
	if os.WriteFile(p, []byte(html), 0o644) == nil {
		log.Printf("   HTML dump saved: %s", p)
	}
}

func fail(ctx context.Context, shotName, msg string) error {
	shot(ctx, shotName)
	dumpButtons(ctx)
	dumpInputs(ctx)
	dumpText(ctx)
	dumpHTML(ctx, shotName)
	return fmt.Errorf("%s", msg)
}

// enterName fills a name box and checks that the box really holds the name.
func enterName(ctx context.Context, sel, name string) error {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := chromedp.Run(c, chromedp.WaitVisible(sel)); err != nil {
		return fmt.Errorf("name field not found: %w", err)
	}
	time.Sleep(1 * time.Second) // let the page finish re-rendering

	q, _ := json.Marshal(sel)
	read := fmt.Sprintf(`(document.querySelector(%s)||{}).value||''`, q)

	// Attempt 1: click, clear, type like a person
	_ = chromedp.Run(ctx,
		chromedp.Click(sel),
		chromedp.Clear(sel),
		chromedp.SendKeys(sel, name),
	)
	if got := evalString(ctx, read); got == name {
		log.Printf("   name typed: %q", got)
		return nil
	}

	// Attempt 2: set the value the way React expects, then fire input events
	n, _ := json.Marshal(name)
	evalBool(ctx, fmt.Sprintf(`(()=>{
		const i=document.querySelector(%s);
		const set=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;
		set.call(i,%s);
		i.dispatchEvent(new Event('input',{bubbles:true}));
		i.dispatchEvent(new Event('change',{bubbles:true}));
		return true})()`, q, n))
	got := evalString(ctx, read)
	if got != name {
		return fmt.Errorf("name box contains %q instead of %q", got, name)
	}
	log.Printf("   name set: %q", got)
	return nil
}

// ---------- Google Meet adapter ----------

const meetNameSel = `input[aria-label="Your name"]`

func meetPlatform() *platform {
	return &platform{
		name:     "Google Meet",
		match:    regexp.MustCompile(`^https://meet\.google\.com/`),
		prejoin:  meetPrejoin,
		inLobby:  meetInLobby,
		inCall:   meetInCall,
		blocked:  meetBlocked,
		announce: meetAnnounce,
		leave: func(ctx context.Context) bool {
			return clickSel(ctx, `button[aria-label*="Leave call"]`)
		},
		scrapeParticipants: meetScrapeParticipants,
	}
}

// meetScrapeParticipants opens the People panel and extracts participant names.
func meetScrapeParticipants(ctx context.Context) []string {
	// Try to open the "Show everyone" panel
	clickSel(ctx, `button[aria-label*="Show everyone"]`)
	time.Sleep(500 * time.Millisecond)

	out := evalString(ctx, `(() => {
		const names = [];
		// Method 1: participant list items with data-participant-id
		document.querySelectorAll('[data-participant-id]').forEach(el => {
			const name = el.innerText.trim().split('\n')[0];
			if (name) names.push(name);
		});
		// Method 2: list items in the people panel
		if (names.length === 0) {
			document.querySelectorAll('[role="listitem"]').forEach(el => {
				const name = el.innerText.trim().split('\n')[0];
				if (name && name.length < 100) names.push(name);
			});
		}
		return JSON.stringify(names);
	})()`)

	// Close the panel to not interfere with the call UI
	clickSel(ctx, `button[aria-label*="Close"]`)

	var names []string
	if err := json.Unmarshal([]byte(out), &names); err != nil {
		return nil
	}
	return names
}

// The lobby also has a "Leave call" button, so that button alone does not prove we are inside.
func meetInLobby(ctx context.Context) bool {
	return pageMatches(ctx, `wait until a meeting host|asking to be let in|let you in soon|someone will let you in`)
}

func meetInCall(ctx context.Context) bool {
	return exists(ctx, `button[aria-label*="Leave call"]`) && !meetInLobby(ctx)
}

func meetBlocked(ctx context.Context) string {
	return pageFind(ctx, `denied your request|no one responded|can't join this video call|you can.t join|meeting has ended`)
}

func meetPrejoin(ctx, stop context.Context, name string) error {
	log.Println("[3/7] entering bot name")
	if waitFor(stop, 15*time.Second, func() bool { return exists(ctx, meetNameSel) }) {
		if err := enterName(ctx, meetNameSel, name); err != nil {
			return fail(ctx, "03_name_failed", err.Error())
		}
	} else {
		log.Println("   no name box (signed in), continuing")
	}

	log.Println("[4/7] turning off mic and camera")
	log.Printf("   mic off clicked: %v", clickSel(ctx, `button[aria-label*="Turn off microphone"]`))
	log.Printf("   camera off clicked: %v", clickSel(ctx, `button[aria-label*="Turn off camera"]`))
	shot(ctx, "04_prejoin")

	log.Println("[5/7] clicking join")
	var clicked string
	if !waitFor(stop, 15*time.Second, func() bool {
		if meetInLobby(ctx) || meetInCall(ctx) {
			return true // the click already went through (the page changed, so its result was lost)
		}
		clicked = clickByText(ctx, "button", "Join now", "Ask to join")
		return clicked != ""
	}) {
		return fail(ctx, "05_no_join_button", "could not find the join button")
	}
	log.Printf("   clicked %q", clicked)
	return nil
}

// meetAnnounce posts a consent message in chat. Best effort: selectors change often.
func meetAnnounce(ctx context.Context) {
	if !clickSel(ctx, `button[aria-label*="Chat with everyone"]`) {
		log.Println("   could not open chat panel (consent message not posted)")
		return
	}
	const box = `textarea[aria-label*="Send a message"]`
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := chromedp.Run(c, chromedp.WaitVisible(box), chromedp.SendKeys(box, consentMsg+"\r")); err != nil {
		log.Printf("   could not post consent message: %v", err)
		return
	}
	time.Sleep(500 * time.Millisecond)
	clickSel(ctx, `button[aria-label*="Close"]`)
	log.Println("   consent message posted in chat")
}

// ---------- Microsoft Teams adapter ----------
//
// NOTE: Teams web selectors are inherently unstable. When something fails, the log
// lists every button (with its data-tid) and input on the page; use that output
// to correct the selectors below. The dumpHTML helper also saves the full page HTML.

// Centralized Teams selectors – all Teams DOM queries go through these constants
// so they can be updated in one place when Teams changes its UI.
const (
	// Pre-join screen: name input
	teamsNameSel = `input[data-tid="prejoin-display-name-input"], input[placeholder*="name" i]`
	// Pre-join screen: join button
	teamsJoinSel = `button[data-tid="prejoin-join-button"]`
	// In-call: hangup button (proves the bot is in the call)
	teamsHangupSel = `button[data-tid="hangup-button"], #hangup-button`
	// Chat button (for consent announcement)
	teamsChatSel = `button[data-tid="chat-button"], button[aria-label^="Chat"], button[aria-label*="Show conversation"]`
	// Chat text box
	teamsChatBoxSel = `[data-tid="ckeditor"], div[role="textbox"]`
)

// teamsBlockedPatterns is the regex used to detect terminal/blocked states.
const teamsBlockedPatterns = `you.ve been denied|denied entry|can.t join|unable to join|meeting has ended|you.ve been removed|no longer available|couldn.t find that meeting`

// teamsAuthPatterns detects sign-in redirects.
var teamsAuthHosts = []string{"login.microsoftonline.com", "login.live.com"}

// teamsUnsupportedBrowserPattern detects unsupported browser messages.
const teamsUnsupportedBrowserPattern = `browser.*(not|isn.t) supported|unsupported browser|use (chrome|edge|a supported browser)`

func teamsPlatform() *platform {
	return &platform{
		name:     "Microsoft Teams",
		match:    regexp.MustCompile(`^https://(teams\.microsoft\.com/(l/meetup-join|meet)/|teams\.live\.com/meet/)`),
		prejoin:  teamsPrejoin,
		inLobby:  teamsInLobby,
		inCall:   teamsInCall,
		blocked:  teamsBlocked,
		announce: teamsAnnounce,
		leave: func(ctx context.Context) bool {
			return clickSel(ctx, teamsHangupSel)
		},
		scrapeParticipants: teamsScrapeParticipants,
	}
}

// teamsScrapeParticipants opens the People/Roster panel and extracts participant names.
func teamsScrapeParticipants(ctx context.Context) []string {
	// Try to open the roster panel
	clickSel(ctx, `button[data-tid="roster-button"]`)
	if !exists(ctx, `button[data-tid="roster-button"]`) {
		clickByText(ctx, `button`, "people", "participants", "show participants")
	}
	time.Sleep(500 * time.Millisecond)

	out := evalString(ctx, `(() => {
		const names = [];
		// Method 1: roster participant items
		document.querySelectorAll('[data-tid="roster-participant"], [data-cid="roster-participant"]').forEach(el => {
			const name = el.innerText.trim().split('\n')[0];
			if (name) names.push(name);
		});
		// Method 2: list items in the people pane
		if (names.length === 0) {
			document.querySelectorAll('[role="listitem"], [data-tid*="participant"]').forEach(el => {
				const name = el.innerText.trim().split('\n')[0];
				if (name && name.length < 100) names.push(name);
			});
		}
		return JSON.stringify(names);
	})()`)

	var names []string
	if err := json.Unmarshal([]byte(out), &names); err != nil {
		return nil
	}
	return names
}

func teamsInLobby(ctx context.Context) bool {
	return pageMatches(ctx, `let you in soon|waiting for (someone|the organizer)|someone in the meeting should let you in|you.re in the lobby`)
}

func teamsInCall(ctx context.Context) bool {
	return exists(ctx, teamsHangupSel) && !teamsInLobby(ctx)
}

func teamsBlocked(ctx context.Context) string {
	return pageFind(ctx, teamsBlockedPatterns)
}

// teamsDetectAuthRedirect checks if the page has been redirected to a Microsoft login page.
func teamsDetectAuthRedirect(ctx context.Context) bool {
	host := evalString(ctx, `location.hostname`)
	for _, authHost := range teamsAuthHosts {
		if strings.Contains(host, authHost) {
			return true
		}
	}
	return false
}

// teamsDetectUnsupportedBrowser checks if Teams is showing an unsupported browser message.
func teamsDetectUnsupportedBrowser(ctx context.Context) bool {
	return pageMatches(ctx, teamsUnsupportedBrowserPattern)
}

// teamsTurnOffDevices switches the camera and mic off on the pre-join screen and returns how many it clicked.
func teamsTurnOffDevices(ctx context.Context) string {
	return evalString(ctx, `(() => {
		let n = 0;
		for (const el of document.querySelectorAll('[role="switch"],[role="checkbox"],button')) {
			const label = (el.getAttribute('aria-label') || el.innerText || '');
			if (!/(camera|video|microphone|\bmic\b)/i.test(label)) continue;
			const role = el.getAttribute('role');
			if (role === 'switch' || role === 'checkbox') {
				if (el.getAttribute('aria-checked') === 'true') { el.click(); n++; }
			} else if (/(turn|switch).*off|mute/i.test(label) && !/unmute|turn on/i.test(label)) {
				el.click(); n++;
			}
		}
		return String(n);
	})()`)
}

func teamsPrejoin(ctx, stop context.Context, name string) error {
	log.Println("[3/7] getting past the 'open in app' page")
	// The landing page offers "Continue on this browser" / "Join on the web instead".
	// (Your browser may also show an "Open Microsoft Teams?" pop-up: choose Cancel.)
	retries := 0
	joinClicked := false // guard: don't click "continue on browser" after we've already passed that stage
	if !waitFor(stop, 60*time.Second, func() bool {
		// Already at pre-join?
		if exists(ctx, teamsNameSel) || exists(ctx, teamsJoinSel) {
			return true // guests see a name box; a signed-in bot goes straight to the join button
		}
		// Already admitted?
		if teamsInLobby(ctx) || teamsInCall(ctx) {
			return true
		}
		// Check for auth redirect early
		if teamsDetectAuthRedirect(ctx) {
			return true // handled after waitFor returns
		}
		// Check for unsupported browser
		if teamsDetectUnsupportedBrowser(ctx) {
			return true // handled after waitFor returns
		}
		// Check for terminal states
		if teamsBlocked(ctx) != "" {
			return true // handled after waitFor returns
		}
		// Try clicking the "continue on browser" links
		if !joinClicked {
			if t := clickByText(ctx, `button, a, [role="button"]`,
				"continue on this browser", "join on the web instead", "join on the web"); t != "" {
				log.Printf("   clicked %q", t)
				joinClicked = true
				time.Sleep(3 * time.Second)
				return false
			}
		}
		// Teams sometimes shows a load-error page with "Retry" / "Clear cache and retry"
		if retries < 3 {
			txt := "retry"
			if retries == 2 {
				txt = "clear cache and retry"
			}
			if t := clickByText(ctx, "button", txt); t != "" {
				retries++
				log.Printf("   Teams showed a load error, clicked %q (attempt %d/3)", t, retries)
				time.Sleep(8 * time.Second)
				// Reset join guard since the page reloaded
				joinClicked = false
			}
		}
		return false
	}) {
		if teamsDetectAuthRedirect(ctx) {
			return fail(ctx, "03_needs_signin",
				"Teams is asking the bot to sign in. Sign in once in the bot's browser profile with the bot's Microsoft account, then run again")
		}
		return fail(ctx, "03_no_join_screen",
			"never reached the join screen. The meeting may need sign-in, or Teams changed its page")
	}

	// Post-waitFor checks for terminal states detected during the wait loop
	if teamsDetectAuthRedirect(ctx) {
		return fail(ctx, "03_needs_signin",
			"Teams is asking the bot to sign in. Sign in once in the bot's browser profile with the bot's Microsoft account, then run again")
	}
	if teamsDetectUnsupportedBrowser(ctx) {
		return fail(ctx, "03_unsupported_browser",
			"Teams says this browser is not supported. Use Chrome or Microsoft Edge")
	}
	if r := teamsBlocked(ctx); r != "" {
		return fail(ctx, "03_blocked", "Teams shows: "+r)
	}

	if exists(ctx, teamsNameSel) {
		log.Println("[4/7] entering bot name")
		if err := enterName(ctx, teamsNameSel, name); err != nil {
			return fail(ctx, "04_name_failed", err.Error())
		}
	} else {
		log.Println("[4/7] no name box (signed in), continuing")
	}

	log.Println("[5/7] turning off mic and camera")
	log.Printf("   devices switched off: %s", teamsTurnOffDevices(ctx))
	shot(ctx, "05_prejoin")

	log.Println("[6/7] clicking join")
	// Guard: only click join once, then wait for state transition.
	joinAttempts := 0
	const maxJoinAttempts = 3
	if !waitFor(stop, 20*time.Second, func() bool {
		if teamsInLobby(ctx) || teamsInCall(ctx) {
			return true
		}
		if joinAttempts >= maxJoinAttempts {
			return false // stop trying; will fail below
		}
		// Try the data-tid selector first, fall back to text-based
		clicked := false
		if clickSel(ctx, teamsJoinSel) {
			clicked = true
		} else if clickByText(ctx, "button", "join now") != "" {
			clicked = true
		}
		if clicked {
			joinAttempts++
			log.Printf("   join click attempt %d/%d", joinAttempts, maxJoinAttempts)
			// Wait for the page to react before checking again
			time.Sleep(3 * time.Second)
			return teamsInLobby(ctx) || teamsInCall(ctx)
		}
		return false
	}) {
		if joinAttempts >= maxJoinAttempts {
			return fail(ctx, "06_join_exhausted",
				fmt.Sprintf("clicked join %d times without reaching lobby or call", maxJoinAttempts))
		}
		return fail(ctx, "06_no_join_button", "could not click the join button")
	}
	return nil
}

// teamsAnnounce posts a consent message in the meeting chat. Best effort.
func teamsAnnounce(ctx context.Context) {
	if !clickSel(ctx, teamsChatSel) {
		log.Println("   could not open chat panel (consent message not posted)")
		return
	}
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if err := chromedp.Run(c, chromedp.WaitVisible(teamsChatBoxSel), chromedp.Click(teamsChatBoxSel), chromedp.SendKeys(teamsChatBoxSel, consentMsg+"\r")); err != nil {
		log.Printf("   could not post consent message: %v", err)
		return
	}
	log.Println("   consent message posted in chat")
}

// ---------- Zoom adapter ----------

const (
	zoomNameSel       = `input#input-for-name, input[placeholder*="name" i], input[aria-label*="name" i]`
	zoomJoinButtonSel = `button#joinBtn, button.preview-join-button, button[aria-label="Join" i], button[aria-label="Join Meeting" i]`
	zoomHangupSel     = `button[aria-label*="Leave" i], button[aria-label*="End" i], .footer-button__leave`
	zoomChatBoxSel    = `textarea[aria-label*="message" i], [contenteditable="true"][data-placeholder*="message" i], [role="textbox"]`
	zoomBlockedRegexp = `invalid meeting id|meeting does not exist|meeting has been ended|host ended the meeting|removed by the host|unable to join this meeting`
)

func zoomPlatform() *platform {
	return &platform{
		name:    "Zoom",
		match:   regexp.MustCompile(`^https://(?:[a-z0-9-]+\.)*zoom\.(?:us|com)/(?:j/[0-9]{9,11}|wc/(?:join/)?[0-9]{9,11}(?:/join)?)`),
		prejoin: zoomPrejoin,
		inLobby: zoomInLobby,
		inCall:  zoomInCall,
		blocked: zoomBlocked,
		announce: func(ctx context.Context) {
			zoomAnnounce(ctx)
		},
		leave: func(ctx context.Context) bool {
			return clickSel(ctx, zoomHangupSel) || clickByText(ctx, "button", "leave meeting", "leave") != ""
		},
	}
}

func zoomInLobby(ctx context.Context) bool {
	return pageMatches(ctx, `waiting room|waiting for the host|waiting for host to start|please wait for the host|host will let you in|let you in soon|host has joined|let them know you.re here`)
}

func zoomInCall(ctx context.Context) bool {
	return exists(ctx, zoomHangupSel) && !zoomInLobby(ctx)
}

func zoomBlocked(ctx context.Context) string {
	return pageFind(ctx, zoomBlockedRegexp)
}

func zoomJoinButtonReady(ctx context.Context) bool {
	selector, _ := json.Marshal(zoomJoinButtonSel)
	return evalBool(ctx, fmt.Sprintf(`(() => {
		const button = document.querySelector(%s);
		return !!button && !button.disabled &&
			button.getAttribute('aria-disabled') !== 'true' &&
			!button.classList.contains('disabled');
	})()`, selector))
}

func zoomClickJoin(ctx context.Context) string {
	return evalString(ctx, `(() => {
		const button = [...document.querySelectorAll('button')].find((el) => {
			const label = (el.innerText || el.getAttribute('aria-label') || '').trim().toLowerCase();
			return /^(join|join meeting|join now|ask to join)$/.test(label) &&
				!el.disabled && el.getAttribute('aria-disabled') !== 'true' &&
				!el.classList.contains('disabled');
		});
		if (!button) return '';
		const label = (button.innerText || button.getAttribute('aria-label') || '').trim();
		button.click();
		return label;
	})()`)
}

func zoomPrejoin(ctx, stop context.Context, name string) error {
	log.Println("[3/7] opening Zoom in the browser")
	prejoinReady := waitFor(stop, zoomPrejoinTimeout, func() bool {
		if exists(ctx, zoomNameSel) || zoomJoinButtonReady(ctx) ||
			zoomInLobby(ctx) || zoomInCall(ctx) || zoomBlocked(ctx) != "" {
			return true
		}
		if clicked := clickByText(ctx, `button, a, [role="button"]`,
			"join from your browser", "join from browser", "continue on this browser"); clicked != "" {
			log.Printf("   clicked %q", clicked)
			time.Sleep(3 * time.Second)
		}
		return false
	})
	if !prejoinReady {
		// Zoom can finish rendering its web-client form at the same time as the
		// wait expires, so check the final page state before reporting a timeout.
		prejoinReady = exists(ctx, zoomNameSel) || zoomJoinButtonReady(ctx) ||
			zoomInLobby(ctx) || zoomInCall(ctx) || zoomBlocked(ctx) != ""
		if prejoinReady {
			log.Println("   Zoom prejoin became available at the end of the wait; proceeding")
		}
	}
	if prejoinReady {
		if reason := zoomBlocked(ctx); reason != "" {
			return fail(ctx, "03_blocked", "Zoom shows: "+reason)
		}
	} else {
		if err := stop.Err(); err != nil {
			return fail(ctx, "03_stopped", fmt.Sprintf("stopped while waiting for the Zoom join screen: %v", err))
		}
		return fail(ctx, "03_no_join_screen", fmt.Sprintf(
			"Zoom prejoin was not detected (name_field=%t, join_ready=%t, lobby=%t, in_call=%t). Recorder build: %s",
			exists(ctx, zoomNameSel),
			zoomJoinButtonReady(ctx),
			zoomInLobby(ctx),
			zoomInCall(ctx),
			recorderBuildID,
		))
	}

	if zoomInLobby(ctx) || zoomInCall(ctx) {
		return nil
	}
	if exists(ctx, zoomNameSel) {
		log.Println("   Zoom name field detected")
		log.Println("[4/7] entering bot name")
		if err := enterName(ctx, zoomNameSel, name); err != nil {
			return fail(ctx, "04_name_failed", err.Error())
		}
	}

	log.Println("[5/7] turning off mic and camera")
	log.Printf("   devices switched off: %s", teamsTurnOffDevices(ctx))
	shot(ctx, "05_prejoin")

	log.Println("[6/7] clicking join")
	joinClicked := false
	if !waitFor(stop, 20*time.Second, func() bool {
		if zoomInLobby(ctx) || zoomInCall(ctx) {
			return true
		}
		if joinClicked {
			return false
		}
		if clicked := zoomClickJoin(ctx); clicked != "" {
			joinClicked = true
			log.Printf("   clicked %q", clicked)
			time.Sleep(3 * time.Second)
			return zoomInLobby(ctx) || zoomInCall(ctx)
		}
		return false
	}) {
		return fail(ctx, "06_no_join_button", "could not find the Zoom join button")
	}
	return nil
}

func zoomAnnounce(ctx context.Context) {
	if clickByText(ctx, "button", "chat") == "" {
		log.Println("   could not open Zoom chat panel (consent message not posted)")
		return
	}
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if err := chromedp.Run(c, chromedp.WaitVisible(zoomChatBoxSel), chromedp.Click(zoomChatBoxSel), chromedp.SendKeys(zoomChatBoxSel, consentMsg+"\r")); err != nil {
		log.Printf("   could not post consent message: %v", err)
		return
	}
	log.Println("   consent message posted in chat")
}

// ---------- audio chunks -> file -> wav ----------

type chunkWriter struct {
	mu      sync.Mutex
	cond    *sync.Cond
	f       *os.File
	written int64
	closed  bool
	live    *livePCMProcessor
}

func newChunkWriter(f *os.File) *chunkWriter {
	w := &chunkWriter{f: f}
	w.cond = sync.NewCond(&w.mu)
	return w
}

func (w *chunkWriter) write(b []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	n, err := w.f.Write(b)
	if err != nil {
		log.Printf("write chunk: %v", err)
		return
	}
	w.written += int64(n)
	w.cond.Broadcast()
}

func (w *chunkWriter) closeAndWait() error {
	w.mu.Lock()
	w.closed = true
	w.cond.Broadcast()
	w.mu.Unlock()
	if w.live == nil {
		return nil
	}
	return w.live.closeAndWait()
}

type livePCMProcessor struct {
	stdin      io.WriteCloser
	cmd        *exec.Cmd
	chunker    *services.AudioChunker
	writer     *chunkWriter
	readerDone chan error
	pumpDone   chan error
}

func startLivePCMProcessor(writer *chunkWriter, meetingID, outputDir string, chunkDuration time.Duration) (*livePCMProcessor, error) {
	chunker, err := services.NewAudioChunker(meetingID, outputDir, 16000, 1, 16, chunkDuration)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-f", "webm", "-i", "pipe:0", "-vn", "-ac", "1", "-ar", "16000", "-acodec", "pcm_s16le", "-f", "s16le", "pipe:1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("starting live audio decoder: %w", err)
	}
	p := &livePCMProcessor{stdin: stdin, cmd: cmd, chunker: chunker, writer: writer, readerDone: make(chan error, 1), pumpDone: make(chan error, 1)}
	go func() {
		buf := make([]byte, 64*1024)
		var processingErr error
		for {
			n, readErr := stdout.Read(buf)
			if n > 0 && processingErr == nil {
				ready, chunkErr := chunker.WritePCM(buf[:n])
				if chunkErr != nil {
					processingErr = chunkErr
				}
				for _, chunk := range ready {
					if err := writeChunkReady(chunk); err != nil {
						processingErr = err
						break
					}
				}
			}
			if readErr != nil {
				if readErr != io.EOF {
					if processingErr != nil {
						p.readerDone <- fmt.Errorf("%w (decoder output: %v)", processingErr, readErr)
					} else {
						p.readerDone <- readErr
					}
				} else {
					p.readerDone <- processingErr
				}
				return
			}
		}
	}()
	go p.pumpWebM()
	return p, nil
}

func (p *livePCMProcessor) pumpWebM() {
	var pumpErr error
	buf := make([]byte, 64*1024)
	var offset int64
	for {
		p.writer.mu.Lock()
		for offset >= p.writer.written && !p.writer.closed {
			p.writer.cond.Wait()
		}
		available := p.writer.written - offset
		closed := p.writer.closed
		p.writer.mu.Unlock()
		if available == 0 && closed {
			break
		}
		n := int64(len(buf))
		if n > available {
			n = available
		}
		read, err := p.writer.f.ReadAt(buf[:n], offset)
		if err != nil && err != io.EOF {
			pumpErr = err
			break
		}
		if read == 0 {
			pumpErr = io.ErrUnexpectedEOF
			break
		}
		written, err := p.stdin.Write(buf[:read])
		offset += int64(read)
		if err != nil {
			pumpErr = err
			break
		}
		if written != read {
			pumpErr = io.ErrShortWrite
			break
		}
	}
	if err := p.stdin.Close(); pumpErr == nil && err != nil {
		pumpErr = err
	}
	// Drain decoder output before Wait closes the StdoutPipe. Otherwise a large
	// final PCM write can be truncated while FFmpeg is shutting down.
	readErr := <-p.readerDone
	waitErr := p.cmd.Wait()
	if pumpErr == nil {
		pumpErr = waitErr
	}
	if pumpErr == nil {
		pumpErr = readErr
	}
	if pumpErr != nil {
		pumpErr = fmt.Errorf("live FFmpeg decoder failed: %w", pumpErr)
	}
	if pumpErr == nil {
		remaining, err := p.chunker.Finalize()
		if err != nil {
			pumpErr = err
		} else {
			for _, chunk := range remaining {
				if err := writeChunkReady(chunk); err != nil {
					pumpErr = err
					break
				}
			}
		}
	}
	if pumpErr != nil && waitErr != nil {
		pumpErr = fmt.Errorf("%w (ffmpeg: %v)", pumpErr, waitErr.Error())
	}
	p.pumpDone <- pumpErr
}

func (p *livePCMProcessor) closeAndWait() error {
	return <-p.pumpDone
}

func writeChunkReady(chunk services.AudioChunk) error {
	data, err := json.Marshal(chunk)
	if err != nil {
		return err
	}
	tmp := chunk.FilePath + ".ready.json.tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, chunk.FilePath+".ready.json"); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func toWav(ctx context.Context, webm, wav string) error {
	// Use a bounded timeout for FFmpeg conversion (5 minutes should be ample)
	convertCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(convertCtx, "ffmpeg", "-y", "-loglevel", "warning",
		"-i", webm, "-vn", "-ac", "1", "-ar", "16000", wav) // mono 16 kHz suits pyannote/Whisper
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg failed: %w: %s", err, stderr.String())
	}
	return nil
}

// validateWAV checks that the output file exists, is non-empty, and has a valid WAV header.
func validateWAV(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("WAV file not found: %w", err)
	}
	if info.Size() < 44 {
		return fmt.Errorf("WAV file too small (%d bytes), likely empty or corrupt", info.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("cannot open WAV: %w", err)
	}
	defer f.Close()
	header := make([]byte, 12)
	if _, err := f.Read(header); err != nil {
		return fmt.Errorf("cannot read WAV header: %w", err)
	}
	if string(header[:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return fmt.Errorf("invalid WAV header (not a RIFF/WAVE file)")
	}
	return nil
}

// analyzeAudio prints size, rough duration and loudness so you can tell right away if the WAV is silent.
func analyzeAudio(wav string) {
	st, err := os.Stat(wav)
	if err != nil {
		log.Printf("   cannot read %s: %v", wav, err)
		return
	}
	secs := float64(st.Size()-44) / 32000.0 // 16 kHz * 2 bytes * 1 channel
	log.Printf("   file: %s, %.0f KB, about %.0f seconds", wav, float64(st.Size())/1024, secs)

	var buf bytes.Buffer
	analyzeCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(analyzeCtx, "ffmpeg", "-hide_banner", "-i", wav, "-af", "volumedetect", "-f", "null", "-")
	cmd.Stderr = &buf
	_ = cmd.Run()

	re := regexp.MustCompile(`(mean|max)_volume: (-?[\d.]+) dB`)
	var mean, max float64
	found := false
	for _, m := range re.FindAllStringSubmatch(buf.String(), -1) {
		v, _ := strconv.ParseFloat(m[2], 64)
		if m[1] == "mean" {
			mean = v
		} else {
			max = v
		}
		found = true
	}
	if !found {
		log.Println("   could not measure loudness")
		return
	}
	log.Printf("   loudness: mean %.1f dB, peak %.1f dB", mean, max)
	if max < -55 {
		log.Println("   WARNING: the recording looks silent. See the troubleshooting notes.")
	} else {
		log.Println("   audio detected. Play the WAV and check you can hear the voices.")
	}
}

// ---------- main flow ----------

// run joins the meeting and records until it ends. stop is cancelled by Ctrl+C / SIGTERM.
// The browser lives on context.Background() so we can still talk to the page
// after stop fires and flush the last audio chunks cleanly.
func run(stop context.Context, pf *platform, cfg *RecorderConfig) error {
	// Set up per-run debug directory
	runDebugDir = cfg.DebugDir
	if err := os.MkdirAll(runDebugDir, 0o755); err != nil {
		return fmt.Errorf("creating debug directory: %w", err)
	}
	webmPath := cfg.OutputWAV + ".webm"

	log.Printf("[run:%s] platform=%s headless=%v attach=%q", cfg.RunID, pf.name, cfg.Headless, cfg.AttachURL)

	var allocCtx context.Context
	var cancelAlloc context.CancelFunc
	if cfg.AttachURL != "" {
		log.Printf("[1/7] attaching to the browser at %s (%s)", cfg.AttachURL, pf.name)
		allocCtx, cancelAlloc = chromedp.NewRemoteAllocator(context.Background(), cfg.AttachURL)
	} else {
		log.Printf("[1/7] launching Chrome (%s, headless=%v)", pf.name, cfg.Headless)
		opts := append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.Flag("headless", cfg.Headless),
			chromedp.Flag("use-fake-ui-for-media-stream", true),             // auto-accept mic/cam prompt
			chromedp.Flag("use-fake-device-for-media-stream", true),         // don't touch your real mic/camera
			chromedp.Flag("enable-automation", false),                       // don't mark Chrome as automated
			chromedp.Flag("disable-blink-features", "AutomationControlled"), // hide the automation flag from sites
			chromedp.Flag("autoplay-policy", "no-user-gesture-required"),
			chromedp.WindowSize(1280, 720),
		)
		if cfg.BrowserPath != "" {
			opts = append(opts, chromedp.ExecPath(cfg.BrowserPath))
		}
		if cfg.ProfileDir != "" {
			opts = append(opts, chromedp.UserDataDir(cfg.ProfileDir))
		}
		allocCtx, cancelAlloc = chromedp.NewExecAllocator(context.Background(), opts...)
	}
	defer cancelAlloc()
	pg, cancelPage := chromedp.NewContext(allocCtx)
	defer cancelPage()

	f, err := os.Create(webmPath)
	if err != nil {
		return fmt.Errorf("creating WebM file: %w", err)
	}
	cw := newChunkWriter(f)
	liveClosed := false
	defer func() {
		if !liveClosed {
			// Early exits during browser setup or meeting admission must also
			// release the live FFmpeg process and its archive reader.
			_ = cw.closeAndWait()
			_ = f.Close()
		}
	}()
	if cfg.ChunkDir != "" && cfg.MeetingID != "" {
		live, err := startLivePCMProcessor(cw, cfg.MeetingID, cfg.ChunkDir, cfg.ChunkDuration)
		if err != nil {
			log.Printf("live chunk transcription unavailable; complete recording will still be saved: %v", err)
			_ = os.WriteFile(filepath.Join(cfg.ChunkDir, "live_failed"), []byte(err.Error()), 0644)
		} else {
			cw.live = live
			log.Printf("live audio chunking enabled: every %s", cfg.ChunkDuration)
		}
	}
	var received atomic.Int64

	// Receive audio chunks sent from the page via the runtime binding
	chromedp.ListenTarget(pg, func(ev interface{}) {
		if e, ok := ev.(*runtime.EventBindingCalled); ok && e.Name == bindingName {
			if b, err := base64.StdEncoding.DecodeString(e.Payload); err == nil {
				cw.write(b)
				received.Add(int64(len(b)))
			} else {
				log.Printf("   chunk decode error: %v", err)
			}
		}
	})

	// Install the binding and hook script before the page loads
	err = chromedp.Run(pg,
		chromedp.ActionFunc(func(ctx context.Context) error {
			return runtime.AddBinding(bindingName).Do(ctx)
		}),
		chromedp.ActionFunc(func(ctx context.Context) error {
			_, err := page.AddScriptToEvaluateOnNewDocument(hookJS).Do(ctx)
			return err
		}),
	)
	if err != nil {
		return fmt.Errorf("setup failed: %w", err)
	}

	log.Println("[2/7] opening the meeting link")
	var navErr error
	for attempt := 1; attempt <= 4; attempt++ {
		if navErr = chromedp.Run(pg, chromedp.Navigate(cfg.MeetingURL)); navErr == nil {
			break
		}
		log.Printf("   page load failed (attempt %d/4): %v", attempt, navErr)
		time.Sleep(5 * time.Second)
	}
	if navErr != nil {
		return fmt.Errorf("navigate failed after retries: %w", navErr)
	}
	time.Sleep(3 * time.Second) // let the page render
	shot(pg, "01_loaded")

	if r := pf.blocked(pg); r != "" {
		return fail(pg, "01_blocked", pf.name+" shows: "+r)
	}

	// Pre-join steps only apply while the bot is not yet in the meeting or the waiting room
	if pf.inCall(pg) || pf.inLobby(pg) {
		log.Println("already in the meeting or lobby, skipping the pre-join steps")
	} else if err := pf.prejoin(pg, stop, cfg.BotName); err != nil {
		return err
	}

	lobbyTimeout := time.Duration(cfg.LobbyMin) * time.Minute
	log.Printf("[7/7] waiting to be admitted (timeout: %v)", lobbyTimeout)
	start := time.Now()
	lastLog := time.Now()
	admitted := waitFor(stop, lobbyTimeout, func() bool {
		if pf.inCall(pg) {
			return true
		}
		if r := pf.blocked(pg); r != "" {
			log.Printf("   %s says: %s", pf.name, r)
			return true // stop waiting; handled below
		}
		if time.Since(lastLog) > 10*time.Second {
			log.Printf("   still waiting... (%ds)", int(time.Since(start).Seconds()))
			lastLog = time.Now()
		}
		return false
	})
	if !pf.inCall(pg) {
		if !admitted {
			return fail(pg, "07_not_admitted", "stopped before being admitted (timeout or Ctrl+C)")
		}
		return fail(pg, "07_denied", "the host denied the bot or the call ended")
	}
	shot(pg, "07_joined")

	log.Println("JOINED. Recording. Press Ctrl+C to stop.")
	var started bool
	startErr := chromedp.Run(pg, chromedp.Evaluate(`window.__startRec()`, &started,
		// treat the call as a user action so Chrome lets the audio engine start
		func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithUserGesture(true) }))
	if startErr != nil || !started {
		return fail(pg, "08_no_recorder", "could not start the in-page recorder (hook script did not load?)")
	}
	pf.announce(pg)

	// Start participant tracking
	tracker := newParticipantTracker()
	if pf.scrapeParticipants != nil {
		if names := pf.scrapeParticipants(pg); len(names) > 0 {
			tracker.update(names)
			log.Printf("   initial participant scrape: %d participants", len(names))
		}
	}

	// Stay until the meeting ends, the bot is removed, the time cap hits, or we get a stop signal
	deadline := time.After(time.Duration(cfg.MaxMinutes) * time.Minute)
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	lastProgress := time.Now()
	lastParticipantScrape := time.Now()
loop:
	for {
		select {
		case <-stop.Done():
			log.Println("stop signal received, finishing up")
			break loop
		case <-deadline:
			log.Println("time cap reached, finishing up")
			break loop
		case <-tick.C:
			if !pf.inCall(pg) {
				log.Println("meeting ended or bot was removed")
				shot(pg, "09_left")
				dumpText(pg)
				break loop
			}
			if time.Since(lastProgress) > 10*time.Second {
				tracks := evalString(pg, `String(window.__trackCount ? window.__trackCount() : -1)`)
				actx := evalString(pg, `window.__ctxState ? window.__ctxState() : 'no-hook'`)
				rstate := evalString(pg, `window.__recState ? window.__recState() : 'no-hook'`)
				log.Printf("   recording... %d KB received, tracks hooked: %s, audio engine: %s, recorder: %s",
					received.Load()/1024, tracks, actx, rstate)
				lastProgress = time.Now()
			}
			// Periodically scrape participants (every 30 seconds)
			if pf.scrapeParticipants != nil && time.Since(lastParticipantScrape) > 30*time.Second {
				if names := pf.scrapeParticipants(pg); len(names) > 0 {
					tracker.update(names)
				}
				lastParticipantScrape = time.Now()
			}
		}
	}

	// Flush the recorder (waits for the last chunks to arrive), then leave
	log.Println("stopping in-page recorder...")
	stopRecCtx, stopRecCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer stopRecCancel()
	var ok bool
	_ = chromedp.Run(pg, chromedp.Evaluate(`window.__stopRec()`, &ok,
		func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }))
	// Wait briefly for any final chunks in flight
	select {
	case <-stopRecCtx.Done():
		log.Println("   timed out waiting for final chunks")
	case <-time.After(2 * time.Second):
	}

	if pf.inCall(pg) {
		log.Printf("left call: %v", pf.leave(pg))
	}
	time.Sleep(500 * time.Millisecond)
	liveErr := cw.closeAndWait()
	liveClosed = true
	cw.mu.Lock()
	_ = f.Close()
	cw.mu.Unlock()
	if liveErr != nil {
		log.Printf("live chunk processing failed; preserving full recording: %v", liveErr)
		if cfg.ChunkDir != "" {
			_ = os.WriteFile(filepath.Join(cfg.ChunkDir, "live_failed"), []byte(liveErr.Error()), 0644)
		}
	}

	if received.Load() == 0 {
		// Don't remove the WebM - it may be useful for debugging
		return fmt.Errorf("no audio data arrived from the page, so there is nothing to convert (check the 'audio engine' and 'recorder' states in the log above)")
	}
	log.Printf("converting %d KB of raw audio to WAV", received.Load()/1024)
	if err := toWav(context.Background(), webmPath, cfg.OutputWAV); err != nil {
		// Preserve the WebM for recovery
		return fmt.Errorf("convert to wav failed (raw audio kept at %s): %w", webmPath, err)
	}

	// Validate the output
	if err := validateWAV(cfg.OutputWAV); err != nil {
		// Keep both files for investigation
		return fmt.Errorf("WAV validation failed (raw audio at %s): %w", webmPath, err)
	}

	// Only remove the WebM after successful conversion AND validation
	_ = os.Remove(webmPath)
	analyzeAudio(cfg.OutputWAV)

	// Write participant list as JSON sidecar
	participants := tracker.list()
	if len(participants) > 0 {
		participantsPath := cfg.OutputWAV + ".participants.json"
		if err := writeParticipantsJSON(participantsPath, participants); err != nil {
			log.Printf("   warning: could not write participants file: %v", err)
		} else {
			log.Printf("   wrote %d participants to %s", len(participants), participantsPath)
		}
	}

	return nil
}

// parseConfig builds a RecorderConfig from CLI flags, environment variables, and defaults.
// Precedence: explicit CLI flag > environment variable > default value.
func parseConfig() *RecorderConfig {
	fs := flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	attach := fs.String("attach", "", "attach to a running Chrome/Edge, e.g. http://127.0.0.1:9222 (default: launch Chrome)")
	out := fs.String("out", "", "output WAV file (default: meeting.wav, env: MEETBOT_OUTPUT)")
	maxMin := fs.Int("max", 0, "stop after this many minutes (default: 120, env: MEETBOT_MAX_MINUTES)")
	lobbyMin := fs.Int("lobby-timeout", 0, "lobby/admission timeout in minutes (default: 10, env: MEETBOT_LOBBY_TIMEOUT)")
	headless := fs.Bool("headless", false, "run browser in headless mode (env: MEETBOT_HEADLESS)")
	browserPath := fs.String("browser-path", "", "path to Chrome/Edge executable (env: MEETBOT_BROWSER_PATH)")
	debugDir := fs.String("debug-dir", "", "directory for debug screenshots and HTML dumps (env: MEETBOT_DEBUG_DIR)")
	runID := fs.String("run-id", "", "unique identifier for this recording run (env: MEETBOT_RUN_ID)")
	profileDir := fs.String("profile-dir", "", "browser user-data directory for launch mode (env: MEETBOT_BROWSER_PROFILE_DIR)")
	if err := fs.Parse(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
	args := fs.Args()
	if len(args) < 1 {
		log.Fatal(`usage: go run ./meetbot/cmd/record [flags] "<meeting link>" ["Bot Name"]

Flags:
  -attach URL       attach to existing Chrome DevTools endpoint
  -out FILE         output WAV path (default: meeting.wav)
  -max MINUTES      max recording duration (default: 10)
  -lobby-timeout M  lobby admission timeout in minutes (default: 10)
  -headless         run browser headless
  -browser-path P   path to Chrome/Edge executable
  -debug-dir DIR    debug output directory
  -run-id ID        unique recording run identifier
  -profile-dir DIR  browser user-data directory

Environment variables (lower precedence than flags):
  MEETBOT_OUTPUT, MEETBOT_MAX_MINUTES, MEETBOT_LOBBY_TIMEOUT,
  MEETBOT_HEADLESS, MEETBOT_BROWSER_PATH, MEETBOT_DEBUG_DIR,
  MEETBOT_RUN_ID, MEETBOT_BROWSER_PROFILE_DIR`)
	}

	cfg := &RecorderConfig{
		MeetingURL:  args[0],
		BotName:     defaultBotName,
		AttachURL:   *attach,
		OutputWAV:   resolveString(*out, "MEETBOT_OUTPUT", defaultOutputWAV),
		MaxMinutes:  resolveInt(*maxMin, "MEETBOT_MAX_MINUTES", defaultMaxMinutes),
		LobbyMin:    resolveInt(*lobbyMin, "MEETBOT_LOBBY_TIMEOUT", defaultLobbyMin),
		Headless:    resolveBool(*headless, "MEETBOT_HEADLESS", false),
		BrowserPath: resolveString(*browserPath, "MEETBOT_BROWSER_PATH", ""),
		ProfileDir:  resolveString(*profileDir, "MEETBOT_BROWSER_PROFILE_DIR", ""),
		MeetingID:   os.Getenv("MEETBOT_MEETING_ID"),
		ChunkDir:    os.Getenv("MEETBOT_CHUNK_DIR"),
	}
	chunkSeconds := 300
	if raw := os.Getenv("MEETBOT_CHUNK_DURATION_SECONDS"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 30 && parsed <= 3600 {
			chunkSeconds = parsed
		}
	}
	cfg.ChunkDuration = time.Duration(chunkSeconds) * time.Second
	if len(args) > 1 {
		cfg.BotName = strings.TrimSpace(args[1])
	}
	cfg.RunID = resolveString(*runID, "MEETBOT_RUN_ID", "")
	if cfg.RunID == "" {
		cfg.RunID = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	baseDebug := resolveString(*debugDir, "MEETBOT_DEBUG_DIR", defaultDebugDir)
	cfg.DebugDir = filepath.Join(baseDebug, cfg.RunID)
	return cfg
}

func parseConfigFromFlagSet(fs *flag.FlagSet, args []string) (*RecorderConfig, error) {
	cfg := &RecorderConfig{}
	if len(args) < 1 {
		return nil, fmt.Errorf(`usage: go run ./meetbot/cmd/record [flags] "<meeting link>" ["Bot Name"]

Flags:
  -attach URL       attach to existing Chrome DevTools endpoint
  -out FILE         output WAV path (default: meeting.wav)
  -max MINUTES      max recording duration (default: 10)
  -lobby-timeout M  lobby admission timeout in minutes (default: 10)
  -headless         run browser headless
  -browser-path P   path to Chrome/Edge executable
  -debug-dir DIR    debug output directory
  -run-id ID        unique recording run identifier
  -profile-dir DIR  browser user-data directory

Environment variables (lower precedence than flags):
  MEETBOT_OUTPUT, MEETBOT_MAX_MINUTES, MEETBOT_LOBBY_TIMEOUT,
  MEETBOT_HEADLESS, MEETBOT_BROWSER_PATH, MEETBOT_DEBUG_DIR,
  MEETBOT_RUN_ID, MEETBOT_BROWSER_PROFILE_DIR`)
	}
	cfg.MeetingURL = args[0]
	cfg.BotName = defaultBotName
	if len(args) > 1 {
		cfg.BotName = strings.TrimSpace(args[1])
	}
	return cfg, nil
}

// resolveString returns the flag value if non-empty, else the env var, else the default.
func hasFlag(fs *flag.FlagSet, name string) bool {
	if fs == nil {
		return false
	}
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func resolveStringFlag(fs *flag.FlagSet, name, flagVal, envKey, defaultVal string) string {
	if fs != nil && hasFlag(fs, name) {
		if flagVal != "" {
			return flagVal
		}
		if v := os.Getenv(envKey); v != "" {
			return v
		}
		return defaultVal
	}
	return resolveString(flagVal, envKey, defaultVal)
}

func resolveIntFlag(fs *flag.FlagSet, name string, flagVal int, envKey string, defaultVal int) int {
	if fs != nil && hasFlag(fs, name) {
		return flagVal
	}
	return resolveInt(flagVal, envKey, defaultVal)
}

func resolveBoolFlag(fs *flag.FlagSet, name string, flagVal bool, envKey string, defaultVal bool) bool {
	if fs != nil && hasFlag(fs, name) {
		return flagVal
	}
	return resolveBool(flagVal, envKey, defaultVal)
}

func resolveString(flagVal, envKey, defaultVal string) string {
	if flagVal != "" {
		return flagVal
	}
	if v := os.Getenv(envKey); v != "" {
		return v
	}
	return defaultVal
}

// resolveInt returns the flag value if non-zero, else the env var parsed as int, else the default.
func resolveInt(flagVal int, envKey string, defaultVal int) int {
	if flagVal != 0 {
		return flagVal
	}
	if v := os.Getenv(envKey); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return defaultVal
}

// resolveBool returns true if the flag is set, else checks the env var, else uses the default.
func resolveBool(flagVal bool, envKey string, defaultVal bool) bool {
	if flagVal {
		return true
	}
	if v := os.Getenv(envKey); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return defaultVal
}

func main() {
	cfg := parseConfig()
	log.Printf("recorder build: %s", recorderBuildID)

	pf := detectPlatform(cfg.MeetingURL)
	if pf == nil {
		log.Fatal("unsupported link: only Google Meet, Microsoft Teams, and Zoom links are supported")
	}

	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if err := run(stop, pf, cfg); err != nil {
		log.Fatalf("FAILED: %v", err)
	}
	log.Println("run finished cleanly")
}
