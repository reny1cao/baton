package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/wire"
)

// page is a person's open page, as its program sees the hub.
type page struct {
	t      *testing.T
	hub    *httptest.Server
	cookie string
	tab    string
	last   string
	state  struct {
		Tab, Me, Team string
		News          news
		Open          struct{ C, M string }
		Words         map[string]string
	}
}

func (p *page) get(path string) (code int, text string) {
	p.t.Helper()
	code, text, _ = surf(p.t, "GET", p.hub.URL+path, p.cookie, "", "Sec-Fetch-Site", "same-origin")
	return
}

func (p *page) ask(path string, what any) (code int, text string) {
	p.t.Helper()
	body, _ := json.Marshal(what)
	code, text, _ = surf(p.t, "POST", p.hub.URL+path, p.cookie, string(body), "Sec-Fetch-Site", "same-origin", "Accept", "*/*")
	return
}

func into[T any](t *testing.T, text string) (out T) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%v: %s", err, text)
	}
	return
}

var stated = regexp.MustCompile(`(?s)<script type="application/json" id="state">(.*?)</script>`)

func at(t *testing.T, hub *httptest.Server, user, path string) *page {
	t.Helper()
	p := &page{t: t, hub: hub, cookie: signedIn(t, hub, user), last: "0"}
	p.open(path)
	return p
}

func (p *page) open(path string) {
	p.t.Helper()
	code, text := p.get(path)
	m := stated.FindStringSubmatch(text)
	if code != 200 || m == nil {
		p.t.Fatal(code, text)
	}
	p.state.Open.C, p.state.Open.M, p.state.News = "", "", news{}
	if err := json.Unmarshal([]byte(m[1]), &p.state); err != nil {
		p.t.Fatal(err, m[1])
	}
	p.tab = p.state.Tab
}

func (n news) chat(id string) *chat {
	if i := slices.IndexFunc(n.Chats, func(c chat) bool { return c.ID == id }); i >= 0 {
		return &n.Chats[i]
	}
	return nil
}
func (n news) line(id string) *line {
	if i := slices.IndexFunc(n.Msgs, func(m line) bool { return m.ID == id }); i >= 0 {
		return &n.Msgs[i]
	}
	return nil
}

// listen is the connection for news. until says when enough has come.
func (p *page) listen(until func(news) bool) (all news) {
	p.t.Helper()
	ctx, stop := context.WithTimeout(p.t.Context(), 8*time.Second)
	defer stop()
	req, _ := http.NewRequestWithContext(ctx, "GET", p.hub.URL+"/events?tab="+p.tab+"&last="+p.last, nil)
	req.Header.Set("Cookie", p.cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	lines, id, kind := bufio.NewScanner(res.Body), "", ""
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		s := lines.Text()
		if x, ok := strings.CutPrefix(s, "id: "); ok {
			id = x
		} else if x, ok := strings.CutPrefix(s, "event: "); ok {
			kind = x
		} else if x, ok := strings.CutPrefix(s, "data: "); ok {
			if kind == "again" {
				p.t.Fatal("the hub does not know this page")
			}
			if kind == "" {
				n := into[news](p.t, x)
				p.last = id
				at, _ := strconv.Atoi(id)
				p.ask("/api/got", map[string]any{"tab": p.tab, "n": at})
				all.Chats, all.Msgs, all.People = append(n.Chats, all.Chats...), append(n.Msgs, all.Msgs...), append(all.People, n.People...)
				all.Gone = append(all.Gone, n.Gone...)
				if n.People != nil { // that is all of them
					all.People = n.People
				}
			}
		} else if s == "" {
			if kind = ""; until(all) {
				return
			}
		}
	}
	p.t.Error("nothing came")
	return
}

// Whoever did not get a message has not seen it, however far they read after that, and its writer is told.
func TestNotEverybodyGotIt(t *testing.T) {
	s, h, hub := harbor(t)
	renyi, dana := at(t, hub, "renyi", "/"), at(t, hub, "dana", "/")
	s.mu.Lock()
	s.full = map[string]bool{"dana": true}
	s.mu.Unlock()
	code, text := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": "@team", "x": "Not before Monday"})
	if n := into[news](t, text); code != 200 || n.Missed != "Dana" || n.line("n-aaaaaaaa") == nil {
		t.Fatal(code, text)
	}
	s.mu.Lock()
	s.full = nil
	s.mu.Unlock()
	renyi.ask("/api/send", map[string]any{"id": "n-bbbbbbbb", "c": "@team", "x": "See you"})
	if code, text := dana.ask("/api/seen", map[string]any{"c": "@team", "ids": []string{"n-bbbbbbbb"}}); code != 200 {
		t.Fatal(code, text)
	}
	who := func(id string) (got, seen bool) {
		_, text := renyi.get("/api/who?id=" + id)
		for _, w := range into[struct{ Who []reach }](t, text).Who {
			if w.U == "dana" {
				return w.Got, w.Seen != nil
			}
		}
		t.Fatal(text)
		return
	}
	if got, seen := who("n-aaaaaaaa"); got || seen {
		t.Error("it is not with Dana", got, seen)
	}
	if got, seen := who("n-bbbbbbbb"); !got || !seen {
		t.Error("this one is", got, seen)
	}
	// Somebody's AI sends by itself, so the hub does not know of it until it says so. Nobody can say
	// that of what another one wrote.
	s.mu.Lock()
	s.full = map[string]bool{"dana": true}
	s.mu.Unlock()
	renyi.ask("/api/send", map[string]any{"id": "n-cccccccc", "c": "@team", "x": "By an AI"})
	h.live.reached("n-cccccccc", "dana", true)
	s.mu.Lock()
	s.full = nil
	s.mu.Unlock()
	renyi.ask("/api/send", map[string]any{"id": "n-dddddddd", "c": "@team", "x": "Later"})
	dana.ask("/api/seen", map[string]any{"c": "@team", "ids": []string{"n-dddddddd"}})
	if code, _ := dana.ask("/api/missed", map[string]any{"id": "n-cccccccc", "who": []string{"alex"}}); code != 404 {
		t.Error(code)
	}
	if code, text := renyi.ask("/api/missed", map[string]any{"id": "n-cccccccc", "who": []string{"dana", "nobody"}}); code != 200 {
		t.Error(code, text)
	}
	if got, seen := who("n-cccccccc"); got || seen {
		t.Error("it is not with Dana", got, seen)
	}
	// `baton resend` brings it after all.
	s.mu.Lock()
	for _, p := range s.boxes["renyi"].mail {
		if strings.Contains(p.data, "n-aaaaaaaa") {
			s.put("dana", &post{box: "inbox", from: "renyi", data: p.data, arrived: true})
			break
		}
	}
	s.mu.Unlock()
	dana.ask("/api/seen", map[string]any{"c": "@team", "ids": []string{"n-aaaaaaaa"}})
	if got, seen := who("n-aaaaaaaa"); !got || !seen {
		t.Error("Dana has looked at it now", got, seen)
	}
}

func TestTwoPeopleWriteToEachOther(t *testing.T) {
	_, _, hub := harbor(t)
	renyi := at(t, hub, "renyi", "/")
	// Everybody is there before anything was said.
	if c := renyi.state.News.chat("alex"); c == nil || c.N != "Alex Kim" || c.K != "person" || renyi.state.News.chat("renyi") != nil {
		t.Fatalf("%+v", renyi.state.News.Chats)
	}
	code, text := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": "alex", "x": "Is it <b>live</b>?"})
	sent := into[news](t, text).line("n-aaaaaaaa")
	if code != 200 || sent == nil || sent.X != "Is it <b>live</b>?" || sent.H != "" || sent.Of != 1 || sent.Got != 0 || sent.Seen != 0 {
		t.Fatal(code, text)
	}
	// Trying again does not say it twice.
	if code, _ := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": "alex", "x": "Is it <b>live</b>?"}); code != 200 {
		t.Error(code)
	}
	// Alex opens the list. It has arrived, and is not seen.
	alex := at(t, hub, "alex", "/")
	if c := alex.state.News.chat("renyi"); c == nil || len(c.New) != 1 || len(alex.state.News.Msgs) != 1 {
		t.Errorf("%+v %+v", c, alex.state.News.Msgs)
	}
	alex.listen(func(news) bool { return true })
	got := renyi.listen(func(n news) bool { m := n.line("n-aaaaaaaa"); return m != nil && m.Got == 1 })
	if m := got.line("n-aaaaaaaa"); m.Seen != 0 {
		t.Errorf("%+v", m)
	}
	// Alex looks at it, and answers.
	if code, text := alex.ask("/api/seen", map[string]any{"c": "renyi", "ids": []string{"n-aaaaaaaa"}}); code != 200 {
		t.Error(code, text)
	}
	renyi.listen(func(n news) bool { m := n.line("n-aaaaaaaa"); return m != nil && m.Seen == 1 && m.Old })
	_, text = renyi.get("/api/who?id=n-aaaaaaaa")
	if w := into[struct{ Who []reach }](t, text).Who; len(w) != 1 || w[0].U != "alex" || w[0].Seen == nil || *w[0].Seen < time.Now().Add(-time.Minute).UnixMilli() {
		t.Error(text)
	}
	alex.ask("/api/send", map[string]any{"id": "n-bbbbbbbb", "c": "renyi", "x": "Yes, since noon."})
	n := renyi.listen(func(n news) bool { return n.line("n-bbbbbbbb") != nil })
	if c := n.chat("alex"); c == nil || !slices.Equal(c.New, []string{"n-bbbbbbbb"}) || n.line("n-bbbbbbbb").Of != 0 {
		t.Errorf("%+v", n)
	}
	// Dana sees nothing of it, wherever they look.
	dana := at(t, hub, "dana", "/")
	if len(dana.state.News.Msgs) != 0 {
		t.Errorf("%+v", dana.state.News.Msgs)
	}
	for _, path := range []string{"/m/n-aaaaaaaa", "/api/who?id=n-aaaaaaaa", "/api/chat?id=renyi%2Balex"} {
		if code, _ := dana.get(path); code != 404 {
			t.Error(path, code)
		}
	}
	if _, text := dana.get("/api/find?q=noon"); strings.Contains(text, "noon") {
		t.Error(text)
	}
	// Nor can they take it back. They do not even learn that it is there.
	dana.ask("/api/unsay", map[string]string{"id": "n-aaaaaaaa"})
	if _, text = alex.get("/api/chat?id=renyi"); into[news](t, text).line("n-aaaaaaaa").Gone {
		t.Error(text)
	}
	// Renyi takes back what they said. It is gone for Alex as well.
	if code, text := renyi.ask("/api/unsay", map[string]string{"id": "n-aaaaaaaa"}); code != 200 {
		t.Error(code, text)
	}
	_, text = alex.get("/api/chat?id=renyi")
	if m := into[news](t, text).line("n-aaaaaaaa"); m == nil || !m.Gone || m.X != "" || strings.Contains(text, "live") {
		t.Error(text)
	}
}

func TestWhatWasLostOnTheWayIsToldAgain(t *testing.T) {
	mail, h, hub := harbor(t)
	p := at(t, hub, "renyi", "/")
	mail.deliver(wire.Envelope{ID: "n-aaaaaaaa", Kind: wire.Note, From: "alex", To: []string{"renyi"}, Body: "One"})
	p.listen(func(n news) bool { return n.line("n-aaaaaaaa") != nil })
	one := p.last
	mail.deliver(wire.Envelope{ID: "n-bbbbbbbb", Kind: wire.Note, From: "alex", To: []string{"renyi"}, Body: "Two"})
	n := p.listen(func(n news) bool { return n.line("n-bbbbbbbb") != nil })
	if n.line("n-aaaaaaaa") != nil {
		t.Error("what it has already came again")
	}
	// The phone was in a tunnel, and that never reached it.
	p.last = one
	n = p.listen(func(n news) bool { return n.line("n-bbbbbbbb") != nil })
	if n.line("n-bbbbbbbb").Old || n.chat("alex") == nil {
		t.Errorf("%+v", n)
	}
	// A page of somebody else, and one that the hub never heard of, start over.
	other := at(t, hub, "dana", "/")
	for tab, cookie := range map[string]string{p.tab: other.cookie, "nonsense": p.cookie} {
		if _, text, _ := surf(t, "GET", hub.URL+"/events?tab="+tab, cookie, ""); !strings.Contains(text, "event: again") {
			t.Error(text)
		}
	}
	// So does a page that says it has less than the hub can tell again.
	h.live.mu.Lock()
	h.live.tabs[p.tab].gone = 5
	h.live.mu.Unlock()
	if _, text, _ := surf(t, "GET", hub.URL+"/events?tab="+p.tab+"&last=1", p.cookie, ""); !strings.Contains(text, "event: again") {
		t.Error(text)
	}
}

func TestAProjectWithEveryone(t *testing.T) {
	mail, _, hub := harbor(t)
	renyi, dana := at(t, hub, "renyi", "/"), at(t, hub, "dana", "/")
	code, text := renyi.ask("/api/project", map[string]any{"name": "Check out", "who": []string{"alex", "dana"}})
	made := into[struct {
		ID    string
		Chats []chat
	}](t, text)
	if code != 200 || !strings.HasPrefix(made.ID, "n-") || made.Chats[0].N != "Check out" || len(made.Chats[0].Who) != 3 {
		t.Fatal(code, text)
	}
	if code, text := renyi.ask("/api/project", map[string]any{"name": "check out", "who": []string{"alex"}}); code != 400 || !strings.Contains(text, "already") {
		t.Error(code, text)
	}
	if code, _ := dana.get(place(made.ID)); code != 200 {
		t.Error(code)
	}
	renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": made.ID, "x": "@Dana can you look at the numbers?", "at": []string{"dana"}})
	n := dana.listen(func(n news) bool { return n.line("n-aaaaaaaa") != nil })
	if c := n.chat(made.ID); !slices.Equal(c.Hits, []string{"n-aaaaaaaa"}) || !slices.Equal(c.Named, c.Hits) {
		t.Errorf("%+v", c)
	}
	alex := at(t, hub, "alex", place(made.ID))
	if c := alex.state.News.chat(made.ID); len(c.Hits) != 0 || len(c.New) != 1 || alex.state.Open.C != made.ID || !c.Asked {
		t.Errorf("%+v", c)
	}
	// Work for Dana, in front of the others.
	mail.deliver(wire.Envelope{ID: "h-aaaaaaaa", Kind: wire.Handoff, In: made.ID, From: "renyi", To: []string{"dana"}, Cc: []string{"alex"},
		Packet: &wire.Packet{Title: "Export", Intent: "One file a month", NextSteps: []string{"Split it", "Test <it>"}, Stops: []wire.Stop{{Stop: "No launch", Until: "Alex agrees"}}}, Repo: &wire.Repo{Remote: "https://github.com/a/b", Changed: 3}})
	hand := func(p *page) *line {
		_, text := p.get("/api/chat?id=" + url.QueryEscape(made.ID))
		return into[news](t, text).line("h-aaaaaaaa")
	}
	if m := hand(dana); m.Title != "[Handoff] Export" || !strings.Contains(m.H, ">Export</h") || !strings.Contains(m.H, "Test &lt;it&gt;") || !strings.Contains(m.H, "No launch (until Alex agrees)") || !strings.Contains(m.H, "3 changed files") {
		t.Errorf("%+v", m)
	}
	// All that is in a page's program is in the reader's language.
	renyi.cookie += "; lang=zh"
	if renyi.open("/"); renyi.state.Words["New messages"] != "以下是新消息" {
		t.Error("not in Chinese")
	}
	if _, text := renyi.ask("/api/project", map[string]any{"name": "Check out", "who": []string{"alex"}}); !strings.Contains(text, "已经") {
		t.Error("an error is not in Chinese:", text)
	}
}

// A page that was away gets all that it missed, however much, and hears of what
// changed about messages from long before.
func TestMuchWasSaidMeanwhile(t *testing.T) {
	mail, _, hub := harbor(t)
	say := func(i int) string {
		id := fmt.Sprintf("n-aaaaaa%s%s", string(rune('a'+i/26)), string(rune('a'+i%26)))
		mail.deliver(wire.Envelope{ID: id, Kind: wire.Note, From: "alex", To: []string{"renyi"}, Body: fmt.Sprint("No. ", i)})
		time.Sleep(time.Millisecond)
		return id
	}
	first := say(0)
	p := at(t, hub, "renyi", place("alex"))
	p.listen(func(news) bool { return true })
	last := ""
	for i := range 130 {
		last = say(i + 1)
	}
	n := p.listen(func(n news) bool { return n.line(last) != nil })
	if len(n.Msgs) != 130 {
		t.Error("of 130 messages came", len(n.Msgs))
	}
	mine := at(t, hub, "alex", place("renyi"))
	if code, text := mine.ask("/api/unsay", map[string]string{"id": first}); code != 200 {
		t.Fatal(code, text)
	}
	n = p.listen(func(n news) bool { return n.line(first) != nil })
	if m := n.line(first); !m.Gone || !m.Old || m.X != "" || len(n.Msgs) != 1 {
		t.Errorf("%+v", n.Msgs)
	}
}

// Only what the page is for can be done with it, whoever has signed in with this browser since.
func TestSomebodyElseSignedIn(t *testing.T) {
	_, _, hub := harbor(t)
	code, text, _ := surf(t, "POST", hub.URL+"/api/send", signedIn(t, hub, "dana"), `{"id":"n-aaaaaaaa","c":"alex","x":"Hi"}`, "Sec-Fetch-Site", "same-origin", "Baton-Me", "renyi")
	if code != 401 || len(at(t, hub, "alex", "/").state.News.Msgs) != 0 {
		t.Error(code, text)
	}
}

// What only one's AI answered may be news. What one answered oneself is not.
func TestMyAIAnswered(t *testing.T) {
	mail, _, hub := harbor(t)
	for i, by := range []*wire.Origin{{Ref: "one", Client: "claude"}, nil} {
		q, a := fmt.Sprint("q-aaaaaaa", i+2), fmt.Sprint("a-aaaaaaa", i+2)
		mail.deliver(wire.Envelope{ID: q, Kind: wire.Question, From: "alex", To: []string{"renyi"}, Body: "When?"})
		mail.deliver(wire.Envelope{ID: a, Kind: wire.Answer, Re: q, Thread: q, From: "renyi", To: []string{"alex"}, Body: "Friday", Origin: by})
	}
	if c := at(t, hub, "renyi", "/").state.News.chat("alex"); !slices.Equal(c.New, []string{"q-aaaaaaa2"}) {
		t.Errorf("%+v", c)
	}
}

func TestFilesInAConversation(t *testing.T) {
	_, _, hub := harbor(t)
	renyi, alex := at(t, hub, "renyi", "/"), at(t, hub, "alex", "/")
	var picture bytes.Buffer
	_ = png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 30, 20)))
	up := func(name, data string) wire.File {
		t.Helper()
		code, text, _ := surf(t, "POST", hub.URL+"/api/upload?name="+url.QueryEscape(name), renyi.cookie, data, "Sec-Fetch-Site", "same-origin")
		if code != 200 {
			t.Fatal(code, text)
		}
		return into[wire.File](t, text)
	}
	one, two := up("a.png", picture.String()), up(`..\x<b>.html`, "<script>1</script>")
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": "alex", "files": []wire.File{one, two}}); code != 200 {
		t.Fatal(code, text)
	}
	_, text := alex.get("/api/files?id=renyi")
	f := into[news](t, text).Msgs[0].Files
	if len(f) != 2 || !f[0].Pic || f[0].W != 30 || f[0].H != 20 || f[1].Pic || f[1].N != "x<b>.html" {
		t.Fatal(text)
	}
	if code, data, head := surf(t, "GET", hub.URL+f[0].URL, alex.cookie, ""); code != 200 || data != picture.String() || head.Get("Content-Type") != "image/png" {
		t.Error(code, head)
	}
	if _, _, head := surf(t, "GET", hub.URL+f[1].URL, alex.cookie, ""); !strings.HasPrefix(head.Get("Content-Disposition"), "attachment") || head.Get("Content-Type") != "application/octet-stream" {
		t.Error(head)
	}
	if code, _, _ := surf(t, "GET", hub.URL+f[0].URL, signedIn(t, hub, "dana"), ""); code != 404 {
		t.Error("Dana gets a file that was not for them", code)
	}

	// What holds only text is read in the page. It is told as data, never as a page of its own.
	note, page, sham := up("note.md", "# Done\n\n<script>1</script>"), up("x.csv", "a,\"b\nc\"\n<script>1</script>,2"), up("sham.txt", "\xff\xfe\x00")
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-bbbbbbbb", "c": "alex", "files": []wire.File{note, page, sham, one}}); code != 200 {
		t.Fatal(code, text)
	}
	_, text = alex.get("/api/chat?id=renyi")
	f = into[news](t, text).line("n-bbbbbbbb").Files
	if !f[0].Txt || !f[1].Txt || f[3].Txt {
		t.Error(text)
	}
	read := func(i int) (int, map[string]string) {
		code, text, head := surf(t, "GET", hub.URL+strings.TrimSuffix(f[i].URL, "?look")+"?text", alex.cookie, "", "Sec-Fetch-Site", "same-origin")
		if code != 200 {
			return code, nil
		}
		if !strings.HasPrefix(head.Get("Content-Type"), "application/json") {
			t.Error(head)
		}
		return code, into[map[string]string](t, text)
	}
	if _, d := read(0); !strings.Contains(d["h"], "<h1") || strings.Contains(d["h"], "<script") {
		t.Error(d)
	}
	if _, d := read(1); d["h"] != "<table><tr><th>a</th><th>b\nc</th></tr><tr><td>&lt;script&gt;1&lt;/script&gt;</td><td>2</td></tr></table>" {
		t.Error(d)
	}
	for _, i := range []int{2, 3} {
		if code, d := read(i); code != 415 {
			t.Error(f[i].N, code, d)
		}
	}
	if code, _, _ := surf(t, "GET", hub.URL+f[0].URL+"?text", signedIn(t, hub, "dana"), ""); code != 404 {
		t.Error("Dana reads a file that was not for them", code)
	}
}

func TestTheAppOnAComputerIsTold(t *testing.T) {
	mail, _, hub := harbor(t)
	p := at(t, hub, "renyi", "/")
	now := func(seen string) client.Desk {
		_, text := p.get("/api/now?lang=en&seen=" + seen)
		return into[client.Desk](t, text)
	}
	mail.deliver(wire.Envelope{ID: "n-aaaaaaaa", Kind: wire.Note, From: "alex", To: []string{"renyi"}, Body: "Lunch?"})
	mail.deliver(wire.Envelope{ID: "n-bbbbbbbb", Kind: wire.Note, In: wire.Everyone, Project: "p", From: "alex", To: []string{"renyi", "dana"}, Body: "For all"})
	d := now("")
	if d.Count != 1 || len(d.Rings) != 1 || d.Rings[0].Talk != "alex" || d.Rings[0].Title != "Alex Kim" || d.Rings[0].Body != "Lunch?" {
		t.Errorf("%+v", d)
	}
	// It hears at once that it was seen on another device.
	soon := make(chan client.Desk, 1)
	go func() { soon <- now(d.Mark) }()
	time.Sleep(100 * time.Millisecond)
	p.ask("/api/seen", map[string]any{"c": "alex", "ids": []string{"n-aaaaaaaa"}})
	select {
	case d = <-soon:
		if d.Count != 0 || len(d.Rings) != 0 {
			t.Errorf("%+v", d)
		}
	case <-time.After(10 * time.Second):
		t.Error("it was not told")
	}
}

// What is answered in a notification was read there.
func TestAnsweredInANotification(t *testing.T) {
	mail, _, hub := harbor(t)
	p := at(t, hub, "renyi", "/")
	for i, x := range []string{"Are you there?", "Lunch?", "At one?"} {
		mail.deliver(wire.Envelope{ID: fmt.Sprintf("n-aaaaaaa%d", i+2), Kind: wire.Note, From: "alex", To: []string{"renyi"}, Body: x})
		time.Sleep(2 * time.Millisecond)
	}
	if code, text := p.ask("/api/send", map[string]any{"id": "n-bbbbbbbb", "c": "alex", "x": "Yes", "seen": "n-aaaaaaa3"}); code != 200 {
		t.Fatal(code, text)
	}
	_, text := p.get("/api/now?lang=en")
	if d := into[client.Desk](t, text); d.Count != 1 || len(d.Rings) != 1 || d.Rings[0].ID != "n-aaaaaaa4" {
		t.Errorf("%+v", d)
	}
}

func TestWhoHasSeenItIsKept(t *testing.T) {
	path := t.TempDir() + "/live.json"
	l, err := newLive(path)
	if err != nil {
		t.Fatal(err)
	}
	l.saw("a+b", "a", "2026-12-25T08:00:00Z 1", false)
	l.saw("a+b", "a", "2026-12-25T09:00:00Z 1", true)
	l.saw("a+b", "a", "2026-12-25T07:00:00Z 1", true) // reading an old one again changes nothing
	sent := time.Now()
	l.visited("b")
	if err := l.flush(); err != nil {
		t.Fatal(err)
	}
	if l, err = newLive(path); err != nil {
		t.Fatal(err)
	}
	for place, want := range map[string][2]bool{"2026-12-25T07:30:00Z 1": {true, false}, "2026-12-25T08:30:00Z 1": {true, true}, "2026-12-25T09:30:00Z 1": {false, false}} {
		if at, yes := l.seen("a+b", "a", place); yes != want[0] || (at != "") != want[1] {
			t.Error(place, at, yes)
		}
	}
	msg := func(at time.Time) *wire.Msg { return &wire.Msg{ReceivedAt: at.UTC().Format(time.RFC3339)} }
	if !l.has("b", msg(sent.Add(-time.Minute))) || l.has("b", msg(sent.Add(time.Minute))) || l.has("c", msg(sent)) {
		t.Error("who has it")
	}
	// A page that is open need not be alive. What counts is what it says that it got.
	l.enter("c")
	tab := l.open("c", nil, "")
	l.gave(l.tab(tab, "c"), 1, msg(sent).Place())
	l.gave(l.tab(tab, "c"), 2, msg(sent.Add(time.Hour)).Place())
	if l.has("c", msg(sent)) {
		t.Error("nobody said that it arrived")
	}
	if l.took(tab, "c", 1); !l.has("c", msg(sent)) || l.has("c", msg(sent.Add(time.Hour))) {
		t.Error("what arrived")
	}
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Error(err, info.Mode())
	}
}

// Taking work and taking it back at the same moment: one of the two.
func TestTakenAndTakenBack(t *testing.T) {
	_, h, _ := harbor(t)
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

// Whoever left gets nothing more, and nor does somebody with a similar name who came after them.
func TestWritingToSomebodyWhoLeft(t *testing.T) {
	mail, h, hub := harbor(t)
	renyi, alex := at(t, hub, "renyi", "/"), at(t, hub, "alex", "/")
	_, text := renyi.ask("/api/project", map[string]any{"name": "Secret", "who": []string{"alex"}})
	room := into[struct{ ID string }](t, text).ID
	if room != "" && !strings.HasPrefix(room, "n-") {
		t.Fatal(text)
	}
	if _, err := h.signOut(t.Context(), "alex", ""); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.state.Members = append(h.state.Members, client.Member{User: "alexa", Name: "Alexa Kim", JoinedAt: time.Now().UTC().Format(time.RFC3339)})
	h.mu.Unlock()
	mail.mu.Lock()
	mail.boxes["alexa"] = &postbox{}
	before := len(mail.boxes["alex"].mail)
	mail.mu.Unlock()
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": "alex", "x": "Only for you"}); code != 400 || !strings.Contains(text, "not here any more") {
		t.Error(code, text)
	}
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-bbbbbbbb", "c": room, "x": "Now without Alex"}); code != 200 {
		t.Error("whoever is alone in it can go on:", code, text)
	}
	mail.mu.Lock()
	if len(mail.boxes["alexa"].mail) != 0 || len(mail.boxes["alex"].mail) != before {
		t.Error("it went to somebody")
	}
	mail.mu.Unlock()
	if _, text := renyi.get("/api/chat?id=" + room); !slices.Equal(into[news](t, text).chat(room).Who, []string{"renyi"}) {
		t.Error(text)
	}
	if code, _ := alex.get("/api/chat?id=renyi"); code != 401 && code != 403 {
		t.Error(code)
	}
}

// Without one of a few, the others would get it in the conversation that is only theirs.
func TestSomebodyOfAFewLeft(t *testing.T) {
	mail, h, hub := harbor(t)
	h.mu.Lock() // with Kim, three are not the whole team
	h.state.Members = append(h.state.Members, client.Member{User: "kim", Name: "Kim", JoinedAt: time.Now().UTC().Format(time.RFC3339)})
	h.tie("kim", "renyi")
	h.mu.Unlock()
	mail.mu.Lock()
	mail.boxes["kim"] = &postbox{}
	mail.mu.Unlock()
	renyi, few := at(t, hub, "renyi", "/"), "g/alex,dana,renyi"
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": few, "x": "The three of us"}); code != 200 {
		t.Fatal(code, text)
	}
	if _, err := h.signOut(t.Context(), "alex", ""); err != nil {
		t.Fatal(err)
	}
	mail.mu.Lock()
	before := len(mail.boxes["dana"].mail)
	mail.mu.Unlock()
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-bbbbbbbb", "c": few, "x": "Now two"}); code != 400 || !strings.Contains(text, "not here any more") {
		t.Error(code, text)
	}
	mail.mu.Lock()
	if len(mail.boxes["dana"].mail) != before {
		t.Error("Dana got it")
	}
	mail.mu.Unlock()
	_, text := renyi.get("/api/chat?id=" + url.QueryEscape(few))
	if c := into[news](t, text).chat(few); c == nil || !c.Shut || len(c.Left) != 1 {
		t.Error(text)
	}
}

// A face stays with its person when others come and go, and a project's face is the same for all.
func TestFacesStay(t *testing.T) {
	_, h, hub := harbor(t)
	before := h.numbers()
	if _, err := h.signOut(t.Context(), "alex", ""); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	h.state.Members = append(h.state.Members, client.Member{User: "abe", Name: "Abe", JoinedAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	h.mu.Unlock()
	after := h.numbers()
	for user, n := range before {
		if after[user] != n {
			t.Error(user, n, after[user])
		}
	}
	if after["abe"] != len(before) {
		t.Error("the new one has a face that somebody had", after)
	}
	renyi := at(t, hub, "renyi", "/")
	var got struct{ Taken []int }
	if _, text := renyi.get("/api/face"); json.Unmarshal([]byte(text), &got) != nil || !slices.Equal(got.Taken, []int{0, 1, 3}) {
		t.Error(text)
	}
	for n, want := range map[int]int{1: 409, -1: 400, 288: 400, 200: 200} {
		if code, text := renyi.ask("/api/face", map[string]int{"n": n}); code != want {
			t.Error(n, code, text)
		}
	}
	h.mu.Lock()
	h.state.Members = append(h.state.Members, client.Member{User: "ann", Name: "Ann", JoinedAt: time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)})
	h.mu.Unlock()
	if now := h.numbers(); now["renyi"] != 200 || now["dana"] != before["dana"] || now["ann"] != before["renyi"] {
		t.Error("a chosen face stays, and what it leaves is free", now)
	}
	h.mu.Lock()
	h.state.Rooms = append(h.state.Rooms, client.Room{ID: "p/first", Name: "First", Who: []string{"renyi"}}, client.Room{ID: "p/both", Name: "Both", Who: []string{"dana", "renyi"}})
	last := len(h.state.Rooms) - 1
	h.mu.Unlock()
	for _, user := range []string{"dana", "renyi"} {
		_, text := at(t, hub, user, "/").get("/api/chat?id=p/both")
		if c := into[news](t, text).chat("p/both"); c == nil || c.H != last {
			t.Error(user, text)
		}
	}
}

func TestTakenBackBeforeItArrives(t *testing.T) {
	_, _, hub := harbor(t)
	renyi, alex := at(t, hub, "renyi", "/"), at(t, hub, "alex", "/")
	if code, text := renyi.ask("/api/unsay", map[string]string{"id": "n-aaaaaaaa"}); code != 200 {
		t.Error(code, text)
	}
	if code, text := renyi.ask("/api/send", map[string]any{"id": "n-aaaaaaaa", "c": "alex", "x": "Too late"}); code != 410 {
		t.Error(code, text)
	}
	renyi.ask("/api/send", map[string]any{"all": []map[string]any{{"id": "n-aaaaaaaa", "c": "alex", "x": "Too late"}, {"id": "n-bbbbbbbb", "c": "alex", "x": "First"}, {"id": "n-cccccccc", "c": "alex", "x": "Second"}}})
	_, text := alex.get("/api/chat?id=renyi")
	if n := into[news](t, text); len(n.Msgs) != 2 || n.Msgs[0].X != "First" || n.Msgs[1].X != "Second" {
		t.Error(text)
	}
}

// A handoff that was taken back takes its files with it.
func TestTheFilesOfWhatWasTakenBack(t *testing.T) {
	mail, _, hub := harbor(t)
	alex, renyi := at(t, hub, "alex", "/"), at(t, hub, "renyi", "/")
	h := wire.Envelope{ID: "h-aaaaaaaa", Kind: wire.Handoff, From: "alex", To: []string{"renyi"}, Packet: &wire.Packet{Title: "Salaries"}}
	mail.deliver(h)
	mail.mu.Lock()
	mail.blobs["b"] = []byte("secret")
	for _, u := range []string{"alex", "renyi"} {
		for _, p := range mail.boxes[u].mail {
			p.files = []obj{{"type": "text/plain", "name": "salaries.txt", "disposition": "attachment", "blobId": "b", "size": 6}}
		}
	}
	mail.mu.Unlock()
	if _, text := renyi.get("/m/h-aaaaaaaa/0"); text != "secret" {
		t.Fatal(text)
	}
	if _, text := renyi.get("/api/find?q=salaries.txt"); into[news](t, text).line("h-aaaaaaaa") == nil {
		t.Error("a file is not found by its name:", text)
	}
	if code, text := alex.ask("/api/unsay", map[string]string{"id": "h-aaaaaaaa"}); code != 200 {
		t.Fatal(code, text)
	}
	if code, text := renyi.get("/m/h-aaaaaaaa/0"); code != 404 {
		t.Error(code, text)
	}
	if _, text := renyi.get("/api/find?q=salaries"); len(into[news](t, text).Msgs) != 0 {
		t.Error(text)
	}
}

// Somebody comes back to more than a page is told of.
func TestSoMuchThatOnlyTheEndIsRead(t *testing.T) {
	mail, _, hub := harbor(t)
	for i := range most + 20 {
		mail.deliver(wire.Envelope{ID: "n-many" + fmt.Sprintf("%04d", i), Kind: wire.Note, From: "alex", To: []string{"renyi"}, Body: "x"})
	}
	renyi := at(t, hub, "renyi", "/c/alex")
	c := renyi.state.News.chat("alex")
	if len(c.New) != most || c.New[0] != "n-many0020" {
		t.Fatal(len(c.New), c.New[0])
	}
	renyi.ask("/api/seen", map[string]any{"c": "alex", "ids": c.New})
	if _, text := renyi.get("/api/chat?id=alex"); len(into[news](t, text).chat("alex").New) != 0 {
		t.Error("what came before is new for ever")
	}
	alex := at(t, hub, "alex", "/c/renyi")
	if m := alex.state.News.Msgs; m[len(m)-1].Seen != 1 {
		t.Errorf("%+v", m[len(m)-1])
	}
}

// After the hub was started again a page goes on where it was, without being loaded again.
func TestAPageGoesOnAfterTheHubStarted(t *testing.T) {
	mail, h, hub := harbor(t)
	for i := range 60 {
		mail.deliver(wire.Envelope{ID: "n-many" + fmt.Sprintf("%04d", i), Kind: wire.Note, From: "renyi", To: []string{"alex"}, Body: "x"})
	}
	renyi := at(t, hub, "renyi", "/")
	clear(h.live.tabs)
	_, text := renyi.get("/api/open?c=alex&to=n-many0005")
	d := into[struct {
		Tab, Version string
		Now          int64
		News         news
	}](t, text)
	if d.Tab == "" || d.Now == 0 || d.Version != h.site.mark || d.News.line("n-many0005") == nil || !d.News.chat("alex").Asked || d.News.chat("dana") == nil {
		t.Fatal(text[:200])
	}
	renyi.tab, renyi.last = d.Tab, "0"
	mail.deliver(wire.Envelope{ID: "n-aaaaaaaa", Kind: wire.Note, From: "alex", To: []string{"renyi"}, Body: "One"})
	renyi.listen(func(n news) bool { return n.line("n-aaaaaaaa") != nil })
}

// A page that was kept from the last time gets only what it does not have.
func TestAPageGoesOnFromWhatWasKept(t *testing.T) {
	mail, _, hub := harbor(t)
	say := func(id, from, to string) {
		mail.deliver(wire.Envelope{ID: id, Kind: wire.Note, From: from, To: []string{to}, Body: "x"})
	}
	for i := range 60 {
		say("n-many"+fmt.Sprintf("%04d", i), "renyi", "alex")
	}
	renyi := at(t, hub, "renyi", "/")
	_, text := renyi.get("/api/chat?id=alex")
	had := into[news](t, text).Msgs
	sum := func(l []line) uint32 {
		h := fnv.New32a()
		for _, y := range l {
			_, _ = h.Write([]byte(y.V))
		}
		return h.Sum32()
	}
	open := func(k kept) (chat, []line) {
		t.Helper()
		code, text := renyi.ask("/api/open", map[string]any{"have": map[string]kept{"alex": k}})
		if code != 200 {
			t.Fatal(code, text)
		}
		n := into[struct{ News news }](t, text).News
		return *n.chat("alex"), slices.DeleteFunc(n.Msgs, func(y line) bool { return y.C != "alex" })
	}
	all := kept{had[0].ID, had[len(had)-1].ID, sum(had)}
	if c, l := open(all); !c.Joins || !c.Asked || !*c.More || len(l) != 0 {
		t.Error("nothing is new:", c, len(l))
	}
	say("n-aaaaaaaa", "renyi", "alex")
	if c, l := open(all); !c.Joins || len(l) != 1 || l[0].ID != "n-aaaaaaaa" {
		t.Error("one is new:", c, len(l))
	}
	// Something about what the page has is different now
	if c, l := open(kept{all.First, all.Last, all.Sum + 1}); !c.Joins || len(l) != len(had)+1 || l[0].ID != all.First {
		t.Error("all of it again:", c, len(l))
	}
	// It has something that is not there, or so little that much would be missing between
	for _, k := range []kept{{"n-gone0001", all.Last, 1}, {all.First, "n-gone0001", 1}, {}} {
		if c, l := open(k); c.Joins || c.Asked || len(l) != 1 {
			t.Error("only the last one:", c, len(l))
		}
	}
	for i := range most {
		say("n-more"+fmt.Sprintf("%04d", i), "renyi", "alex")
	}
	if c, l := open(all); c.Joins || len(l) != 1 {
		t.Error("too much is new:", c, len(l))
	}
	// Where an address leads
	code, text := renyi.ask("/api/open", map[string]any{"m": "n-many0005"})
	if d := into[struct {
		Open struct{ C, M string }
		News news
	}](t, text); code != 200 || d.Open.C != "alex" || d.Open.M != "n-many0005" || d.News.line("n-many0005") == nil {
		t.Error(code, d.Open)
	}
	if code, _ := renyi.ask("/api/open", map[string]any{"m": "n-secret01"}); code != 404 {
		t.Error(code)
	}
}

func TestTwoProjectsWithOneName(t *testing.T) {
	mail, h, hub := harbor(t)
	mail.deliver(wire.Envelope{ID: "n-opening1", Kind: wire.Note, In: wire.Everyone, Project: "website", From: "alex", To: []string{"renyi", "dana"}, Opens: &wire.Opening{Name: "官网"}})
	h.state.Rooms = append(h.state.Rooms, client.Room{ID: "p/website", Name: "官网", Who: []string{"alex", "dana", "renyi"}})
	renyi := at(t, hub, "renyi", "/")
	if code, text := renyi.ask("/api/project", map[string]any{"name": "官网", "who": []string{"alex"}}); code != 400 || !strings.Contains(text, "already") {
		t.Error(code, text)
	}
}
