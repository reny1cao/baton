package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"testing"
	"time"
)

// paper is a tray that writes down what it is told.
type paper struct {
	mu    sync.Mutex
	rings []DeskRing
	kept  func(string) bool
	open  bool
}

func (p *paper) count(int)                  {}
func (p *paper) back()                      {}
func (p *paper) signedOut(string, string)   {}
func (p *paper) looking() bool              { return p.open }
func (p *paper) idle() time.Duration        { return 0 }
func (p *paper) keep(yes func(string) bool) { p.kept = yes }
func (p *paper) ring(r DeskRing)            { p.mu.Lock(); p.rings = append(p.rings, r); p.mu.Unlock() }
func (p *paper) take() (out []DeskRing) {
	p.mu.Lock()
	out, p.rings = p.rings, nil
	p.mu.Unlock()
	return
}
func rung(ids ...string) (out []DeskRing) {
	return each(ids, func(id string) DeskRing { return DeskRing{ID: id, Talk: "alex", Title: "Alex", Body: id} })
}

func trayWith(t *testing.T) (*deskApp, *paper) {
	t.Helper()
	was := readText(Home("config.json"))
	_ = writePrivate(Home("config.json"), []byte(`{"url":"https://team.example","user":"renyi","address":"renyi@t.i"}`))
	os.Remove(Home("shown.json"))
	t.Cleanup(func() {
		os.Remove(Home("shown.json"))
		if _ = writePrivate(Home("config.json"), []byte(was)); was == "" {
			os.Remove(Home("config.json"))
		}
	})
	p := &paper{}
	return &deskApp{b: &Baton{Config: &Config{URL: "https://team.example"}}, on: p}, p
}

func TestTheAppRingsOnceForEachMessage(t *testing.T) {
	d, p := trayWith(t)
	d.now = Desk{Count: 2, Rings: rung("n-a", "n-b")}
	d.ring(false)
	d.ring(false)
	same(t, each(p.take(), func(r DeskRing) string { return r.ID }), []string{"n-a", "n-b"})
	same(t, []bool{p.kept("n-a"), p.kept("n-gone"), p.kept("not-n-x"), p.kept("many")}, []bool{true, false, true, true})

	// Coming back from a holiday.
	d.now = Desk{Count: 6, Rings: rung("n-a", "n-b", "n-c", "n-d", "n-e", "n-f")}
	d.ring(false)
	many := p.take()
	same(t, len(many), 1)
	same(t, many[0], DeskRing{ID: "many", Title: "4 new messages", Body: "Alex: n-d\nAlex: n-e\nAlex: n-f"})
}

func TestNothingRingsAboutWhatIsBeingRead(t *testing.T) {
	d, p := trayWith(t)
	p.open = true
	d.now = Desk{Count: 1, Rings: rung("n-a")}
	d.ring(false)
	same(t, len(p.take()), 0)
	d.mu.Lock()
	d.now = Desk{} // the page said that it was seen
	d.mu.Unlock()
	time.Sleep(1300 * time.Millisecond)
	same(t, len(p.take()), 0)
	// But about another conversation it does.
	d.mu.Lock()
	d.now = Desk{Count: 1, Rings: rung("n-b")}
	d.mu.Unlock()
	d.ring(false)
	time.Sleep(1300 * time.Millisecond)
	same(t, len(p.take()), 1)
}

func TestAnAnswerInANotification(t *testing.T) {
	d, p := trayWith(t)
	var got []map[string]string
	fails := 1
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		var x map[string]string
		_ = json.Unmarshal(data, &x)
		got = append(got, x)
		if x["x"] == "never" {
			w.WriteHeader(400)
		} else if fails--; fails >= 0 {
			w.WriteHeader(502)
		} else {
			_, _ = w.Write([]byte("{}"))
		}
	}))
	defer hub.Close()
	d.b.Hub = &Hub{url: hub.URL}
	r := DeskRing{ID: "n-a", Talk: "alex"}
	d.answer(r, " ", false)
	d.answer(r, " At five ", false)
	same(t, len(got), 2)
	same(t, got[0], got[1], "the same message, so that it cannot arrive twice")
	same(t, []string{got[1]["c"], got[1]["x"], got[1]["seen"], got[1]["picks"]}, []string{"alex", "At five", "n-a", ""})
	d.answer(r, "Yes", true)
	same(t, got[2]["picks"], "n-a")
	same(t, len(p.take()), 0)
	d.answer(r, "never", false)
	no := p.take()
	same(t, len(no), 1)
	same(t, no[0].Body, "never", "the words are not lost")
}

func TestWhatOpensInTheWindow(t *testing.T) {
	d, _ := trayWith(t)
	for to, want := range map[string][2]bool{
		"https://team.example/c/alex": {false, true},
		"https://team.example.evil/x": {true, false},
		"http://team.example/":        {true, false},
		"mailto:a@b.c":                {true, false},
		"claude-cli://open?q=x":       {true, false},
		"file:///etc/passwd":          {false, false},
		"javascript:alert(1)":         {false, false},
	} {
		outside, home := d.outside(to)
		same(t, [2]bool{outside, home}, want, to)
	}
	same(t, []string{talkPath(""), talkPath("p/shop"), talkPath("@ai"), talkPath("g/alex,dana"), talkPath("..?x")}, []string{"/", "/c/p/shop", "/c/@ai", "/c/g/alex%2Cdana", "/c/..%3Fx"})
	same(t, slices.Contains(unshown("x"), "x"), true)
}
