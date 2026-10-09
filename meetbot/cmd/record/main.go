// Phase 2: join a Google Meet and record its audio to a WAV file.
//
// Launch mode (bot starts its own Chrome):
//
//	go run ./cmd/record -out meeting.wav "https://meet.google.com/abc-defg-hij" "Techyz Notetaker"
//
// Attach mode (you start Chrome yourself with --remote-debugging-port=9222):
//
//	go run ./cmd/record -attach http://127.0.0.1:9222 -out meeting.wav "https://meet.google.com/abc-defg-hij"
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

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

const (
	lobbyTimeout = 10 * time.Minute
	debugDir     = "debug"
	bindingName  = "__sendChunk"
	consentMsg   = "Hi! I'm an AI notetaker. This meeting is being recorded and transcribed."
)

var meetURL = regexp.MustCompile(`^https://meet\.google\.com/`)

// hookJS runs in every new document BEFORE Meet's own scripts. It wraps
// RTCPeerConnection so every incoming audio track is mixed into one stream,
// and exposes __startRec / __stopRec / __trackCount for Go to call.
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

// ---------- page helpers ----------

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

func clickSel(ctx context.Context, sel string) bool {
	q, _ := json.Marshal(sel)
	return evalBool(ctx, fmt.Sprintf(
		`(()=>{const e=document.querySelector(%s); if(!e) return false; e.click(); return true})()`, q))
}

// clickButtonText clicks the first button containing any of the texts and returns which text matched.
func clickButtonText(ctx context.Context, texts ...string) string {
	q, _ := json.Marshal(texts)
	return evalString(ctx, fmt.Sprintf(
		`(()=>{const t=%s; const b=[...document.querySelectorAll('button')]
		  .find(b=>t.some(s=>b.innerText.includes(s)));
		  if(!b) return ''; const m=t.find(s=>b.innerText.includes(s)); b.click(); return m;})()`, q))
}

// inLobby is true while Meet shows "wait until a host lets you in". The lobby also has a
// "Leave call" button, so that button alone does not prove the bot is inside the meeting.
func inLobby(ctx context.Context) bool {
	return evalBool(ctx, `/(wait until a meeting host|asking to be let in|let you in soon|someone will let you in)/i.test(document.body.innerText)`)
}

// inMeeting is true only when the bot is really in the call (Leave call button present and not in the lobby).
func inMeeting(ctx context.Context) bool {
	return evalBool(ctx, `!!document.querySelector('button[aria-label*="Leave call"]')`) && !inLobby(ctx)
}

// blocked returns a reason if Meet is showing a "you can't join" style message.
func blocked(ctx context.Context) string {
	return evalString(ctx, `(()=>{
		const t=document.body.innerText;
		const m=t.match(/(denied your request|no one responded|can't join this video call|you can.t join|meeting has ended)/i);
		return m ? m[0] : '';
	})()`)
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

func shot(ctx context.Context, name string) {
	var buf []byte
	if err := chromedp.Run(ctx, chromedp.FullScreenshot(&buf, 80)); err != nil {
		return
	}
	p := filepath.Join(debugDir, name+".png")
	if os.WriteFile(p, buf, 0o644) == nil {
		log.Printf("   screenshot saved: %s", p)
	}
}

func dumpButtons(ctx context.Context) {
	out := evalString(ctx, `JSON.stringify([...document.querySelectorAll('button')]
		.map(b => (b.getAttribute('aria-label') || b.innerText || '').trim())
		.filter(Boolean))`)
	log.Printf("   buttons on page: %s", out)
}

func dumpText(ctx context.Context) {
	log.Printf("   page text: %q", evalString(ctx, `document.body.innerText.slice(0,400)`))
}

func fail(ctx context.Context, shotName, msg string) error {
	shot(ctx, shotName)
	dumpButtons(ctx)
	dumpText(ctx)
	return fmt.Errorf("%s", msg)
}

// enterName fills the guest name box and checks that the box really holds the name.
func enterName(ctx context.Context, name string) error {
	const sel = `input[aria-label="Your name"]`

	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := chromedp.Run(c, chromedp.WaitVisible(sel)); err != nil {
		return fmt.Errorf("name field not found: %w", err)
	}
	time.Sleep(1 * time.Second)

	_ = chromedp.Run(ctx,
		chromedp.Click(sel),
		chromedp.Clear(sel),
		chromedp.SendKeys(sel, name),
	)
	if got := evalString(ctx, `document.querySelector('input[aria-label="Your name"]').value`); got == name {
		log.Printf("   name typed: %q", got)
		return nil
	}

	q, _ := json.Marshal(name)
	evalBool(ctx, fmt.Sprintf(`(()=>{
		const i=document.querySelector('input[aria-label="Your name"]');
		const set=Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set;
		set.call(i,%s);
		i.dispatchEvent(new Event('input',{bubbles:true}));
		i.dispatchEvent(new Event('change',{bubbles:true}));
		return true})()`, q))
	got := evalString(ctx, `document.querySelector('input[aria-label="Your name"]').value`)
	if got != name {
		return fmt.Errorf("name box contains %q instead of %q", got, name)
	}
	log.Printf("   name set: %q", got)
	return nil
}

// announce posts a consent message in chat. Best effort: selectors change often.
func announce(ctx context.Context) {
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

// ---------- audio chunks -> file -> wav ----------

type chunkWriter struct {
	mu sync.Mutex
	f  *os.File
}

func (w *chunkWriter) write(b []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.f.Write(b); err != nil {
		log.Printf("write chunk: %v", err)
	}
}

func toWav(webm, wav string) error {
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "warning",
		"-i", webm, "-vn", "-ac", "1", "-ar", "16000", wav) // mono 16 kHz suits pyannote/Whisper
	cmd.Stderr = os.Stderr
	return cmd.Run()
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
	cmd := exec.Command("ffmpeg", "-hide_banner", "-i", wav, "-af", "volumedetect", "-f", "null", "-")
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
func run(stop context.Context, attach, url, name, outWav string, maxMin int) error {
	if err := os.MkdirAll(debugDir, 0o755); err != nil {
		return err
	}
	webmPath := outWav + ".webm"

	var allocCtx context.Context
	var cancelAlloc context.CancelFunc
	if attach != "" {
		log.Printf("[1/7] attaching to Chrome at %s", attach)
		allocCtx, cancelAlloc = chromedp.NewRemoteAllocator(context.Background(), attach)
	} else {
		log.Println("[1/7] launching Chrome")
		opts := append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.Flag("headless", false),
			chromedp.Flag("use-fake-ui-for-media-stream", true),             // auto-accept mic/cam prompt
			chromedp.Flag("use-fake-device-for-media-stream", true),         // don't touch your real mic/camera
			chromedp.Flag("enable-automation", false),                       // don't mark Chrome as automated
			chromedp.Flag("disable-blink-features", "AutomationControlled"), // hide the automation flag from sites
			chromedp.Flag("autoplay-policy", "no-user-gesture-required"),
			chromedp.WindowSize(1280, 720),
		)
		allocCtx, cancelAlloc = chromedp.NewExecAllocator(context.Background(), opts...)
	}
	defer cancelAlloc()
	pg, cancelPage := chromedp.NewContext(allocCtx)
	defer cancelPage()

	f, err := os.Create(webmPath)
	if err != nil {
		return err
	}
	cw := &chunkWriter{f: f}
	var received atomic.Int64

	// Receive audio chunks sent from the page via the runtime binding
	chromedp.ListenTarget(pg, func(ev interface{}) {
		if e, ok := ev.(*runtime.EventBindingCalled); ok && e.Name == bindingName {
			if b, err := base64.StdEncoding.DecodeString(e.Payload); err == nil {
				cw.write(b)
				received.Add(int64(len(b)))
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
		if navErr = chromedp.Run(pg, chromedp.Navigate(url)); navErr == nil {
			break
		}
		log.Printf("   page load failed (attempt %d/4): %v", attempt, navErr)
		time.Sleep(5 * time.Second)
	}
	if navErr != nil {
		return fmt.Errorf("navigate failed after retries: %w", navErr)
	}
	time.Sleep(3 * time.Second) // let Meet's UI render
	shot(pg, "01_loaded")

	if r := blocked(pg); r != "" {
		return fail(pg, "01_blocked", "Meet shows: "+r)
	}

	// Steps 3 to 5 only apply while the bot is still on the pre-join screen
	if inMeeting(pg) || inLobby(pg) {
		log.Println("already in the meeting or lobby, skipping the pre-join steps")
	} else {
		log.Println("[3/7] entering bot name")
		hasName := waitFor(stop, 15*time.Second, func() bool {
			return evalBool(pg, `!!document.querySelector('input[aria-label="Your name"]')`)
		})
		if hasName {
			if err := enterName(pg, name); err != nil {
				return fail(pg, "03_name_failed", err.Error())
			}
		} else {
			log.Println("   no name box (signed in), continuing")
		}

		log.Println("[4/7] turning off mic and camera")
		log.Printf("   mic off clicked: %v", clickSel(pg, `button[aria-label*="Turn off microphone"]`))
		log.Printf("   camera off clicked: %v", clickSel(pg, `button[aria-label*="Turn off camera"]`))
		shot(pg, "04_prejoin")

		log.Println("[5/7] clicking join")
		var clicked string
		if !waitFor(stop, 15*time.Second, func() bool {
			if inLobby(pg) || inMeeting(pg) {
				return true // the click already went through (the page changed, so its result was lost)
			}
			clicked = clickButtonText(pg, "Join now", "Ask to join")
			return clicked != ""
		}) {
			return fail(pg, "05_no_join_button", "could not find the join button")
		}
		log.Printf("   clicked %q", clicked)
	}

	log.Println("[6/7] waiting to be admitted (admit the bot from the host's Meet window)")
	start := time.Now()
	lastLog := time.Now()
	admitted := waitFor(stop, lobbyTimeout, func() bool {
		if inMeeting(pg) {
			return true
		}
		if r := blocked(pg); r != "" {
			log.Printf("   Meet says: %s", r)
			return true // stop waiting; handled below
		}
		if time.Since(lastLog) > 10*time.Second {
			log.Printf("   still waiting... (%ds)", int(time.Since(start).Seconds()))
			lastLog = time.Now()
		}
		return false
	})
	if !inMeeting(pg) {
		if !admitted {
			return fail(pg, "06_not_admitted", "stopped before being admitted (timeout or Ctrl+C)")
		}
		return fail(pg, "06_denied", "the host denied the bot or the call ended")
	}
	shot(pg, "06_joined")

	log.Println("[7/7] JOINED. Recording. Press Ctrl+C to stop.")
	var started bool
	startErr := chromedp.Run(pg, chromedp.Evaluate(`window.__startRec()`, &started,
		// treat the call as a user action so Chrome lets the audio engine start
		func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithUserGesture(true) }))
	if startErr != nil || !started {
		return fail(pg, "07_no_recorder", "could not start the in-page recorder (hook script did not load?)")
	}
	announce(pg)

	// Stay until the meeting ends, the bot is removed, the time cap hits, or we get a stop signal
	deadline := time.After(time.Duration(maxMin) * time.Minute)
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	lastProgress := time.Now()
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
			if !inMeeting(pg) {
				log.Println("meeting ended or bot was removed")
				shot(pg, "07_left")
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
		}
	}

	// Flush the recorder (waits for the last chunks to arrive), then leave
	var ok bool
	_ = chromedp.Run(pg, chromedp.Evaluate(`window.__stopRec()`, &ok,
		func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }))
	if inMeeting(pg) {
		log.Printf("left call: %v", clickSel(pg, `button[aria-label*="Leave call"]`))
	}
	time.Sleep(500 * time.Millisecond)
	cw.mu.Lock()
	_ = f.Close()
	cw.mu.Unlock()

	if received.Load() == 0 {
		_ = os.Remove(webmPath)
		return fmt.Errorf("no audio data arrived from the page, so there is nothing to convert (check the 'audio engine' and 'recorder' states in the log above)")
	}
	log.Printf("converting %d KB of raw audio to WAV", received.Load()/1024)
	if err := toWav(webmPath, outWav); err != nil {
		return fmt.Errorf("convert to wav (raw audio kept at %s): %w", webmPath, err)
	}
	_ = os.Remove(webmPath)
	analyzeAudio(outWav)
	return nil
}

func main() {
	attach := flag.String("attach", "", "attach to a running Chrome, e.g. http://127.0.0.1:9222 (default: launch Chrome)")
	out := flag.String("out", "meeting.wav", "output WAV file")
	maxMin := flag.Int("max", 10, "stop after this many minutes (safety cap)")
	flag.Parse()

	args := flag.Args()
	if len(args) < 1 || !meetURL.MatchString(args[0]) {
		log.Fatal(`usage: go run ./cmd/record [-attach http://127.0.0.1:9222] [-out meeting.wav] [-max 10] "https://meet.google.com/abc-defg-hij" ["Bot Name"]`)
	}
	name := "Techyz Notetaker"
	if len(args) > 1 {
		name = strings.TrimSpace(args[1])
	}

	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if err := run(stop, *attach, args[0], name, *out, *maxMin); err != nil {
		log.Fatalf("FAILED: %v", err)
	}
	log.Println("Phase 2 run finished cleanly")
}