package server

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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
	// The app there says that nobody has touched it for a while.
	if code, text := ask(t, "GET", hub.URL+"/api/now?idle=300", "renyi@t.i", ""); code != 200 {
		t.Fatal(code, text)
	}
	write("q-cccccccc", true)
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
