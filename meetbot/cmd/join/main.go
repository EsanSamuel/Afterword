// Phase 1: join a Google Meet and stay there. No recording yet.
// Run from the project root:
//
//	go run ./cmd/join "https://meet.google.com/abc-defg-hij" "Techyz Notetaker"
//
// Press Ctrl+C to make the bot leave the call cleanly.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/chromedp/chromedp"
)

const (
	lobbyTimeout = 10 * time.Minute
	maxStay      = 30 * time.Minute // safety cap for testing
	debugDir     = "debug"
)

var meetURL = regexp.MustCompile(`^https://meet\.google\.com/`)

// ---------- helpers ----------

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

// dumpButtons prints every button label. When a selector breaks, this shows what Meet calls things now.
func dumpButtons(ctx context.Context) {
	out := evalString(ctx, `JSON.stringify([...document.querySelectorAll('button')]
		.map(b => (b.getAttribute('aria-label') || b.innerText || '').trim())
		.filter(Boolean))`)
	log.Printf("   buttons on page: %s", out)
}

// dumpText prints the first part of the page text, so you can see exactly what Meet says.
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
	time.Sleep(1 * time.Second) // let Meet finish re-rendering the page

	// Attempt 1: click, clear, type like a person
	_ = chromedp.Run(ctx,
		chromedp.Click(sel),
		chromedp.Clear(sel),
		chromedp.SendKeys(sel, name),
	)
	if got := evalString(ctx, `document.querySelector('input[aria-label="Your name"]').value`); got == name {
		log.Printf("   name typed: %q", got)
		return nil
	}

	// Attempt 2: set the value the way React expects, then fire input events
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

// ---------- main flow ----------

func run(stop context.Context, url, name string) error {
	if err := os.MkdirAll(debugDir, 0o755); err != nil {
		return err
	}

	log.Println("[1/6] launching Chrome")
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", false),                                // visible window so you can watch it
		chromedp.Flag("use-fake-ui-for-media-stream", true),             // auto-accept mic/cam prompt
		chromedp.Flag("use-fake-device-for-media-stream", true),         // don't touch your real mic/camera
		chromedp.Flag("enable-automation", false),                       // don't mark Chrome as automated
		chromedp.Flag("disable-blink-features", "AutomationControlled"), // hide the automation flag from sites
		chromedp.WindowSize(1280, 720),
	)
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelAlloc()
	pg, cancelPage := chromedp.NewContext(allocCtx)
	defer cancelPage()

	log.Println("[2/6] opening the meeting link")
	if err := chromedp.Run(pg, chromedp.Navigate(url)); err != nil {
		return fmt.Errorf("navigate failed: %w", err)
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
		log.Println("[3/6] entering bot name")
		if err := enterName(pg, name); err != nil {
			return fail(pg, "03_name_failed", err.Error())
		}

		log.Println("[4/6] turning off mic and camera")
		log.Printf("   mic off clicked: %v", clickSel(pg, `button[aria-label*="Turn off microphone"]`))
		log.Printf("   camera off clicked: %v", clickSel(pg, `button[aria-label*="Turn off camera"]`))
		shot(pg, "04_prejoin")

		log.Println("[5/6] clicking join")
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

	log.Println("[6/6] waiting to be admitted (admit the bot from the host's Meet window)")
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
	log.Println("JOINED. Check the participant list in the host's window. Press Ctrl+C to leave.")

	// Stay until Ctrl+C, the call ends, or the safety cap
	capTimer := time.After(maxStay)
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
loop:
	for {
		select {
		case <-stop.Done():
			log.Println("stop signal received, leaving")
			break loop
		case <-capTimer:
			log.Println("safety cap reached, leaving")
			break loop
		case <-tick.C:
			if !inMeeting(pg) {
				log.Println("meeting ended or bot was removed")
				break loop
			}
		}
	}

	if inMeeting(pg) {
		log.Printf("left call: %v", clickSel(pg, `button[aria-label*="Leave call"]`))
		time.Sleep(1 * time.Second)
	}
	return nil
}

func main() {
	if len(os.Args) < 2 || !meetURL.MatchString(os.Args[1]) {
		log.Fatal(`usage: go run ./cmd/join "https://meet.google.com/abc-defg-hij" ["Bot Name"]`)
	}
	name := "Techyz Notetaker"
	if len(os.Args) > 2 {
		name = strings.TrimSpace(os.Args[2])
	}

	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if err := run(stop, os.Args[1], name); err != nil {
		log.Fatalf("FAILED: %v", err)
	}
	log.Println("Phase 1 run finished cleanly")
}