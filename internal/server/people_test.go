package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/wire"
)

// What people do on the pages, with mail going around.

func holds(t *testing.T, page string, all ...string) {
	t.Helper()
	for _, s := range all {
		if !strings.Contains(page, s) {
			t.Errorf("not on the page: %s", s)
		}
	}
}
func holdsNot(t *testing.T, page string, any ...string) {
	t.Helper()
	for _, s := range any {
		if strings.Contains(page, s) {
			t.Errorf("on the page: %s", s)
		}
	}
}

func TestAPageThatChangesByItselfHasNotBeenRead(t *testing.T) {
	mail, _, hub := harbor(t)
	me := signedIn(t, hub, "renyi")
	mail.deliver(wire.Envelope{ID: "q-aaaaaaaa", Kind: wire.Question, From: "renyi", To: []string{"alex"}, Body: "Which bank?"})
	page := hub.URL + "/m/q-aaaaaaaa"
	surf(t, "GET", page, me, "")
	mail.deliver(wire.Envelope{ID: "a-aaaaaaaa", Kind: wire.Answer, From: "alex", To: []string{"renyi"}, Re: "q-aaaaaaaa", Thread: "q-aaaaaaaa", Body: "The one in Lisbon"})
	_, text, _ := surf(t, "GET", page, me, "", "Baton-Refresh", "1")
	holds(t, text, "The one in Lisbon", `data-unread="a-aaaaaaaa"`)
	if _, read := mail.has("renyi", "a-aaaaaaaa"); read {
		t.Error("nobody was there, and it counts as read")
	}
	_, home, _ := surf(t, "GET", hub.URL+"/", me, "")
	holds(t, home, "Alex Kim answers you")
	// Now somebody moves the mouse. One more came at that moment, which the page does not show yet.
	mail.deliver(wire.Envelope{ID: "n-aaaaaaaa", Kind: wire.Note, From: "alex", To: []string{"renyi"}, Re: "q-aaaaaaaa", Thread: "q-aaaaaaaa", Body: "Or Porto"})
	if code, text, _ := submit(t, page+"/seen", me, "ids=a-aaaaaaaa"); code != 204 {
		t.Error(code, text)
	}
	_, one := mail.has("renyi", "a-aaaaaaaa")
	_, two := mail.has("renyi", "n-aaaaaaaa")
	if !one || two {
		t.Error("what was seen is read, and nothing else:", one, two)
	}
	// Whoever opens the page has seen it all.
	_, text, _ = surf(t, "GET", page, me, "")
	holdsNot(t, text, "data-unread")
	if _, read := mail.has("renyi", "n-aaaaaaaa"); !read {
		t.Error("opened, and still new")
	}
}

func TestSayingNoAndTakingBackOnThePage(t *testing.T) {
	mail, h, hub := harbor(t)
	renyi, alex := signedIn(t, hub, "renyi"), signedIn(t, hub, "alex")
	open := func(cookie, path string) string {
		t.Helper()
		_, text, _ := surf(t, "GET", hub.URL+path, cookie, "")
		return text
	}
	mail.deliver(wire.Envelope{ID: "h-aaaaaaaa", Kind: wire.Handoff, From: "alex", To: []string{"renyi"}, Packet: &wire.Packet{Title: "Retry logic"}})
	// "Later" is not a no.
	submit(t, hub.URL+"/m/h-aaaaaaaa/reply", renyi, "text="+url.QueryEscape("I will look at it tomorrow."))
	holds(t, open(renyi, "/"), "Alex Kim hands you work", "Retry logic")
	holds(t, open(alex, "/"), "Renyi has not picked it up yet")
	_, _, head := submit(t, hub.URL+"/m/h-aaaaaaaa/reply", renyi, "no=1&text="+url.QueryEscape("I am away."))
	home := open(renyi, head.Get("Location"))
	holds(t, home, "is off your list, and Alex was told.")
	holdsNot(t, home, "Alex Kim hands you work")
	if e := mail.last("alex"); e.Closes != wire.Declined || e.Body != "I cannot take this. I am away." {
		t.Errorf("%+v", e)
	}
	if !mail.marked("renyi", "h-aaaaaaaa", "baton-done") {
		t.Error("a computer with an older version still lists it")
	}
	home = open(alex, "/")
	holds(t, home, "Renyi cannot take this")
	holdsNot(t, home, "has not picked it up yet")

	// Alex asks something and no longer needs it.
	mail.deliver(wire.Envelope{ID: "q-aaaaaaaa", Kind: wire.Question, From: "alex", To: []string{"renyi"}, Body: "Which bank?"})
	holds(t, open(renyi, "/"), "Which bank?")
	holds(t, open(alex, "/m/q-aaaaaaaa"), "Take this back. Renyi is told", "This goes to Renyi.")
	holdsNot(t, open(renyi, "/m/q-aaaaaaaa"), "Take this back.", "This goes to")
	if code, _, _ := submit(t, hub.URL+"/m/q-aaaaaaaa/back", renyi, ""); code != 400 {
		t.Error("someone else took it back:", code)
	}
	submit(t, hub.URL+"/m/q-aaaaaaaa/back", alex, "")
	if e := mail.last("renyi"); e.Closes != wire.Withdrawn || e.Re != "q-aaaaaaaa" {
		t.Errorf("%+v", e)
	}
	text := open(renyi, "/m/q-aaaaaaaa")
	holds(t, text, "took this back, so there is nothing left to do.")
	holdsNot(t, text, "Send the answer")
	holdsNot(t, open(alex, "/m/q-aaaaaaaa"), "is told that it is no longer needed")
	holds(t, open(renyi, "/"), "Nothing waits for you.")

	// Taking it and taking it back at the same moment: one of the two.
	if err := h.claim("alex", "h-bbbbbbbb", "alex", true); err != nil {
		t.Error(err)
	}
	if err := h.claim("renyi", "h-bbbbbbbb", "alex", false); err == nil || !strings.Contains(err.Error(), "took this back a moment ago") {
		t.Error("picked up after it was taken back:", err)
	}
	if err := h.claim("renyi", "h-cccccccc", "alex", false); err != nil {
		t.Error(err)
	}
	if err := h.claim("alex", "h-cccccccc", "alex", true); err == nil || !strings.Contains(err.Error(), "picked this up a moment ago") {
		t.Error("taken back after it was picked up:", err)
	}
}

// phoneOf makes the hub send its pushes for renyi to a stand-in, and starts it.
func phoneOf(t *testing.T, h *Hub, cookie string, pushed http.HandlerFunc) {
	t.Helper()
	service := httptest.NewTLSServer(pushed)
	t.Cleanup(service.Close)
	h.push.http, h.push.hosts = service.Client(), []string{strings.TrimPrefix(service.URL, "https://")}
	h.push.key()
	_, sub := newPhone(service.URL + "/x")
	secret, _, _ := strings.Cut(strings.TrimPrefix(cookie, cookieName+"="), ".")
	h.push.saved.Subs = []subscriber{{Subscription: sub, User: "renyi", Lang: "en", Device: "p", Auth: "Basic " + secret}}
	h.push.start(t.Context())
}

func TestWhatComesJustBeforeTheHubListensIsNotLate(t *testing.T) {
	mail, h, hub := harbor(t)
	cookie := signedIn(t, hub, "renyi")
	pushed := make(chan bool, 9)
	var once sync.Once
	mail.early = func() {
		once.Do(func() {
			mail.deliver(wire.Envelope{ID: "q-aaaaaaaa", Kind: wire.Question, From: "alex", To: []string{"renyi"}, Body: "Which bank?"})
		})
	}
	phoneOf(t, h, cookie, func(w http.ResponseWriter, r *http.Request) { pushed <- true; w.WriteHeader(201) })
	select {
	case <-pushed:
	case <-time.After(10 * time.Second):
		t.Error("it waits for the next look at the mail, a minute later")
	}
}

func TestThePhoneWaitsForAComputerThatIsJustReadingTheMail(t *testing.T) {
	mail, h, hub := harbor(t)
	cookie := signedIn(t, hub, "renyi")
	pushed := make(chan bool, 9)
	listen := func(ctx context.Context, password string) {
		req, _ := http.NewRequestWithContext(ctx, "GET", hub.URL+"/jmap/eventsource/", nil)
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("renyi@t.i:"+password)))
		if res, err := http.DefaultClient.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
	}
	listen(t.Context(), "wrong")
	if h.listening("renyi") {
		t.Error("a stranger counts as their computer")
	}
	write := func(id string, soon bool) {
		t.Helper()
		mail.deliver(wire.Envelope{ID: id, Kind: wire.Question, From: "alex", To: []string{"renyi"}, Body: "Which bank?"})
		select {
		case <-pushed:
			if !soon {
				t.Error("the phone did not wait for the computer")
			}
		case <-time.After(1500 * time.Millisecond):
			if soon {
				t.Error("no computer is on, and the phone stays silent")
			}
		}
	}
	phoneOf(t, h, cookie, func(w http.ResponseWriter, r *http.Request) { pushed <- true; w.WriteHeader(201) })
	write("q-aaaaaaaa", true)
	// A computer hears of new mail, and is away for the moment that it takes to get it.
	ctx, off := context.WithCancel(t.Context())
	defer off()
	go func() {
		for ctx.Err() == nil {
			listen(ctx, rightPassword)
			time.Sleep(300 * time.Millisecond)
		}
	}()
	for end := time.Now().Add(5 * time.Second); !h.listening("renyi") && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	write("q-bbbbbbbb", false)
}

func TestInvitesGoWithWhoeverMadeThem(t *testing.T) {
	_, h, hub := harbor(t)
	h.mu.Lock()
	h.member("alex").Admin = true
	h.mu.Unlock()
	bob := invitation(t, hub.URL, "alex", `{"user":"bob","name":"Bob","admin":true}`)
	kim := invitation(t, hub.URL, "renyi", `{"user":"kim","name":"Kim"}`)
	if code, text := ask(t, "DELETE", hub.URL+"/api/members/alex", "renyi@t.i", ""); code != 200 {
		t.Fatal(code, text)
	}
	if code, text := ask(t, "POST", hub.URL+"/api/join", "", `{"token":"`+bob+`","device":"x"}`); code == 200 || h.member("bob") != nil {
		t.Error("an invite outlived the admin who made it:", code, text)
	}
	if code, text := ask(t, "POST", hub.URL+"/api/join", "", `{"token":"`+kim+`","device":"x"}`); code != 200 {
		t.Error("somebody else's invite is gone too:", code, text)
	}
}

func TestThePageSaysWhoATaskGoesTo(t *testing.T) {
	mail, _, hub := harbor(t)
	me := signedIn(t, hub, "renyi")
	// Sam had it, and has left the team since.
	mail.deliver(wire.Envelope{ID: "g-aaaaaaaa", Kind: wire.Assign, Project: "p", From: "renyi", To: []string{"alex"}, Tasks: []wire.Task{{ID: "t-aaaaaaaa", Title: "API", Owner: "sam"}}})
	mail.deliver(wire.Envelope{ID: "c-aaaaaaaa", Kind: wire.Claim, Project: "p", From: "alex", To: []string{"renyi"}, Re: "t-aaaaaaaa"})
	_, text, _ := surf(t, "GET", hub.URL+"/m/t-aaaaaaaa", me, "")
	holds(t, text, "This goes to ")
	holdsNot(t, text, "This goes to the whole team.") // Dana hears nothing
}

// The hub looks at the mail to push it, and a page of the same browser may look right after. What that page saw first is still new to the hub.
func TestWhatAnOpenPageSawFirstIsStillPushed(t *testing.T) {
	mail, h, hub := harbor(t)
	cookie := signedIn(t, hub, "renyi")
	secret, _, _ := strings.Cut(strings.TrimPrefix(cookie, cookieName+"="), ".")
	b, err := h.visit("renyi", "Basic "+secret, "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	board, err := b.Board(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	mail.deliver(wire.Envelope{ID: "q-aaaaaaaa", Kind: wire.Question, From: "alex", To: []string{"renyi"}, Body: "Which bank?"})
	surf(t, "GET", hub.URL+"/", cookie, "")
	start := time.Now()
	b.WaitAfter(t.Context(), 5*time.Second, board)
	if took := time.Since(start); took > 2*time.Second {
		t.Error("it waited", took)
	}
	// With nothing new it waits, and does not go round and round.
	if board, err = b.Board(t.Context()); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	b.WaitAfter(t.Context(), 300*time.Millisecond, board)
	if took := time.Since(start); took < 250*time.Millisecond {
		t.Error("it did not wait:", took)
	}
}

func TestPuttingOffAndTheNextThing(t *testing.T) {
	mail, _, hub := harbor(t)
	renyi := signedIn(t, hub, "renyi")
	open := func(path string) string {
		t.Helper()
		_, text, _ := surf(t, "GET", hub.URL+path, renyi, "")
		return text
	}
	desk := func(seen string) (d client.Desk) {
		t.Helper()
		_, text, _ := surf(t, "GET", hub.URL+"/api/now?lang=en&seen="+seen, renyi, "", "Sec-Fetch-Site", "same-origin")
		if err := json.Unmarshal([]byte(text), &d); err != nil {
			t.Fatal(text)
		}
		return
	}
	mail.deliver(wire.Envelope{ID: "h-aaaaaaaa", Kind: wire.Handoff, From: "alex", To: []string{"renyi"}, Packet: &wire.Packet{Title: "Retry logic"}})
	mail.deliver(wire.Envelope{ID: "q-aaaaaaaa", Kind: wire.Question, From: "dana", To: []string{"renyi"}, Body: "Which bank?"})
	holds(t, open("/"), "2 things wait for you", "Your answer")
	d := desk("")
	if d.Count != 2 || d.Title != "Dana asks you" || len(d.Rings) != 2 {
		t.Errorf("%+v", d)
	}
	// An answer leads to the next thing.
	_, _, head := submit(t, hub.URL+"/m/q-aaaaaaaa/reply", renyi, "text=Any")
	if at := head.Get("Location"); at != "/?did=q-aaaaaaaa" {
		t.Error(at)
	}
	holds(t, open("/?did=q-aaaaaaaa"), "One thing waits for you", "Retry logic", "Sent.")
	// The app waits for something else to say, and hears it at once from another device.
	d = desk("")
	soon := make(chan client.Desk, 1)
	go func() {
		for d := d; ; {
			if d = desk(d.Mark); d.Later > 0 || t.Context().Err() != nil {
				soon <- d
				return
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	submit(t, hub.URL+"/m/h-aaaaaaaa/later", renyi, "until=tomorrow&tz=-480")
	select {
	case d = <-soon:
		if d.Count != 0 || d.Later != 1 {
			t.Errorf("%+v", d)
		}
	case <-time.After(10 * time.Second):
		t.Error("it was not told")
	}
	holds(t, open("/"), "Nothing waits for you.", "Put off", "Retry logic")
	submit(t, hub.URL+"/m/h-aaaaaaaa/later", renyi, "until=now")
	holds(t, open("/"), "One thing waits for you")
	if code, _, _ := submit(t, hub.URL+"/m/h-aaaaaaaa/later", renyi, "until=never"); code != 400 {
		t.Error(code)
	}
}

func TestTomorrowIsAfterTheySlept(t *testing.T) {
	at := func(now, choice, tz string) string {
		r := httptest.NewRequest("POST", "/", strings.NewReader("until="+choice+"&tz="+tz))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		n, _ := time.Parse(time.RFC3339, now)
		out, err := until(r, n)
		if err != nil {
			t.Fatal(err)
		}
		return out.UTC().Format(time.RFC3339)
	}
	for _, c := range [][4]string{
		{"2026-12-25T08:00:00Z", "tomorrow", "-480", "2026-12-26T01:00:00Z"}, // Friday afternoon in Shanghai
		{"2026-12-25T17:00:00Z", "tomorrow", "-480", "2026-12-26T01:00:00Z"}, // one at night there
		{"2026-12-25T08:00:00Z", "monday", "-480", "2026-12-28T01:00:00Z"},
		{"2026-12-28T08:00:00Z", "monday", "-480", "2027-01-04T01:00:00Z"},
		{"2026-12-27T08:00:00Z", "monday", "480", "2026-12-28T17:00:00Z"},
	} {
		if got := at(c[0], c[1], c[2]); got != c[3] {
			t.Error(c, got)
		}
	}
}
