package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/wire"
)

// Somebody from outside sees whom they know, and nothing else of the server.

// comes is somebody who opens a link in their browser: their cookie and where they land.
func comes(t *testing.T, hub *httptest.Server, token, name string) (cookie, to string) {
	t.Helper()
	code, text, head := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+token+`","name":"`+name+`"}`)
	if code != 200 {
		t.Fatal(code, text)
	}
	cookie, _, _ = strings.Cut(head.Get("Set-Cookie"), ";")
	return cookie, into[struct{ Next string }](t, text).Next
}

func names(n news) (out []string) {
	for _, p := range n.People {
		out = append(out, p.U)
	}
	slices.Sort(out)
	return
}

func program(t *testing.T, hub *httptest.Server, user string, calls string) string {
	t.Helper()
	code, text := ask(t, "POST", hub.URL+"/jmap/", user+"@t.i", calls)
	if code != 200 {
		return fmt.Sprint(code, " ", text)
	}
	return text
}

// sending is a message as a program sends it.
func sending(e wire.Envelope, to ...string) string {
	e.V, e.At = 1, "2026-01-01T00:00:00Z"
	if e.Thread = e.ID; e.Kind == "" {
		e.Kind = wire.Note
	}
	data, _ := wire.Encode(&e)
	var rcpt []obj
	for _, u := range to {
		if !strings.Contains(u, "@") {
			u += "@t.i"
		}
		rcpt = append(rcpt, obj{"email": u})
	}
	all, _ := json.Marshal(obj{"using": []string{"x"}, "methodCalls": []any{
		[]any{"Email/set", obj{"create": obj{"m": obj{"keywords": obj{}, "bodyStructure": obj{"subParts": []any{}}, "bodyValues": obj{"data": obj{"value": string(data)}}}}}, "0"},
		[]any{"EmailSubmission/set", obj{"create": obj{"s": obj{"identityId": "i", "emailId": "#m", "envelope": obj{"mailFrom": obj{"email": e.From + "@t.i"}, "rcptTo": rcpt}}}}, "1"},
	}})
	return string(all)
}

func TestWhoComesKnowsOnlyWhoInvitedThem(t *testing.T) {
	mail, h, hub := harbor(t)
	renyi := at(t, hub, "renyi", "/")
	mail.deliver(wire.Envelope{ID: "n-secret01", Kind: wire.Note, In: wire.Everyone, Project: "p", From: "dana", To: []string{"alex", "renyi"}, Body: "Our margins"})
	// Alex is no admin, and may bring somebody.
	token := invitation(t, hub.URL, "alex", `{"open":true}`)
	cookie, to := comes(t, hub, token, "Bei")
	if to != "/c/alex" {
		t.Error("they land in the conversation with whoever invited them, not at", to)
	}
	bei := &page{t: t, hub: hub, cookie: cookie}
	bei.open(to)
	if who := names(bei.state.News); !slices.Equal(who, []string{"alex", "bei"}) || len(bei.state.News.Chats) != 1 || bei.state.Open.C != "alex" {
		t.Error("they see", who, bei.state.News.Chats)
	}
	// No name, number or word of anybody else is in anything they get.
	for _, path := range []string{"/", "/team", "/c/alex", "/api/open", "/api/chat?id=alex", "/api/find?q=margins", "/api/invites"} {
		if _, text := bei.get(path); strings.Contains(text, "ana") && strings.Contains(text, "Dana") || strings.Contains(text, "Renyi") && path != "/team" || strings.Contains(text, "margins") && !strings.Contains(path, "margins") || strings.Contains(text, "Harbor") {
			t.Error(path, "tells of others:", text)
		}
	}
	for _, path := range []string{"/c/dana", "/c/p/p", "/c/@team", "/m/n-secret01"} {
		if code, _ := bei.get(path); code != 404 {
			t.Error(path, code)
		}
	}
	for path, want := range map[string]int{"/api/chat?id=dana": 404, "/api/chat?id=p/p": 404, "/api/who?id=n-secret01": 404, "/api/files?id=p/p": 404} {
		if code, text := bei.get(path); code != want {
			t.Error(path, code, text)
		}
	}
	// Nor do they hear of a project that they could guess.
	for _, body := range []map[string]any{{"id": "n-aaaaaaaa", "c": "dana", "x": "Hi"}, {"id": "n-aaaaaaab", "c": "p/p", "x": "Hi"}, {"id": "n-aaaaaaac", "c": "g/bei,dana,renyi", "x": "Hi"}} {
		if code, text := bei.ask("/api/send", body); code == 200 {
			t.Error("it went to somebody they do not know:", body, text)
		}
	}
	if code, text := bei.ask("/api/project", map[string]any{"name": "X", "who": []string{"dana"}}); code == 200 {
		t.Error("they made a project with a stranger:", text)
	}
	for path, body := range map[string]map[string]any{"/api/project/add": {"id": "p/p", "who": []string{"bei"}}, "/api/project/leave": {"id": "p/p"}} {
		if code, _ := bei.ask(path, body); code != 404 {
			t.Error(path, code)
		}
	}
	// Those here before do not see them either, but for the one who invited them.
	if renyi.open("/"); slices.Contains(names(renyi.state.News), "bei") {
		t.Error("everybody sees a guest of Alex")
	}
	if code, _ := ask(t, "POST", hub.URL+"/api/rooms/add", "renyi@t.i", `{"id":"p/p","who":["bei"]}`); code != 403 {
		t.Error("added by somebody who does not know them:", code)
	}
	// And what they write arrives.
	if code, text := bei.ask("/api/send", map[string]any{"id": "n-bbbbbbbb", "c": "alex", "x": "Here I am"}); code != 200 {
		t.Error(code, text)
	}
	if there, _ := mail.has("alex", "n-bbbbbbbb"); !there {
		t.Error("it did not arrive")
	}
	if there, _ := mail.has(recordUser, "n-bbbbbbbb"); there {
		t.Error("what is between two is in the record")
	}
	if h.member("bei").Admin {
		t.Error("a guest runs the server")
	}
}

func TestSomebodyIsAddedToAProjectAndLeavesIt(t *testing.T) {
	mail, _, hub := harbor(t)
	alex, dana := at(t, hub, "alex", "/"), at(t, hub, "dana", "/")
	cookie, _ := comes(t, hub, invitation(t, hub.URL, "alex", `{"open":true}`), "Bei")
	bei := &page{t: t, hub: hub, cookie: cookie}
	bei.open("/")
	alex.ask("/api/send", map[string]any{"id": "n-early001", "c": "p/p", "x": "Said before"})
	if there, _ := mail.has(recordUser, "n-early001"); !there {
		t.Fatal("it is not in the record")
	}
	if there, _ := mail.has("bei", "n-early001"); there {
		t.Fatal("Bei got it")
	}
	if code, text := alex.ask("/api/project/add", map[string]any{"id": "p/p", "who": []string{"bei"}}); code != 200 || !slices.Contains(into[news](t, text).chat("p/p").Who, "bei") {
		t.Fatal(code, text)
	}
	// It turns up by itself, with what was said before and everybody in it.
	n := bei.listen(func(n news) bool { return n.chat("p/p") != nil })
	if who := names(n); !slices.Equal(who, []string{"alex", "bei", "dana", "renyi"}) {
		t.Error(who)
	}
	if _, text := bei.get("/api/chat?id=p/p"); into[news](t, text).line("n-early001") == nil {
		t.Error("what was said before is missing:", text)
	}
	dana.listen(func(n news) bool { return n.chat("p/p") != nil && slices.Contains(n.chat("p/p").Who, "bei") })
	bei.ask("/api/send", map[string]any{"id": "n-frombei1", "c": "p/p", "x": "Thanks"})
	if there, _ := mail.has("dana", "n-frombei1"); !there {
		t.Error("Dana did not get it")
	}
	// They knew Dana only through the project, and still do after writing to her.
	bei.ask("/api/send", map[string]any{"id": "n-frombei2", "c": "dana", "x": "Hi Dana"})
	if code, text := bei.ask("/api/project/leave", map[string]any{"id": "p/p"}); code != 200 {
		t.Fatal(code, text)
	}
	n = bei.listen(func(n news) bool { return slices.Contains(n.Gone, "p/p") })
	if who := names(n); !slices.Equal(who, []string{"alex", "bei", "dana"}) {
		t.Error("after leaving they know", who)
	}
	if code, _ := bei.get("/api/chat?id=p/p"); code != 404 {
		t.Error("they still read it:", code)
	}
	if _, text := bei.get("/api/find?q=" + url.QueryEscape("Said before")); strings.Contains(text, "n-early001") {
		t.Error("they still find it:", text)
	}
	// Added once more, all of it is there again.
	alex.ask("/api/project/add", map[string]any{"id": "p/p", "who": []string{"bei"}})
	if n := bei.listen(func(n news) bool { return n.chat("p/p") != nil }); n.line("n-early001") == nil {
		t.Error("it came back without what was said")
	}
	bei.ask("/api/project/leave", map[string]any{"id": "p/p"})
	alex.ask("/api/send", map[string]any{"id": "n-later001", "c": "p/p", "x": "Without Bei"})
	if there, _ := mail.has("bei", "n-later001"); there {
		t.Error("they still get it")
	}
	if there, _ := mail.has("dana", "n-later001"); !there {
		t.Error("the others do not get it any more")
	}
	// What they said stays, under their name.
	if at(t, hub, "renyi", "/c/p/p").state.News.line("n-frombei1") == nil {
		t.Error("what they said is gone")
	}
	if _, text := ask(t, "GET", hub.URL+"/api/team", "renyi@t.i", ""); !strings.Contains(text, `"left":[{"user":"bei","name":"Bei"`) {
		t.Error("nobody knows who wrote it:", text)
	}
}

func TestALinkIntoAProject(t *testing.T) {
	_, h, hub := harbor(t)
	alex := at(t, hub, "alex", "/")
	made := func(p *page, body string) (string, int) {
		code, text, _ := surf(t, "POST", hub.URL+"/api/invites", p.cookie, body, "Sec-Fetch-Site", "same-origin")
		_, token, _ := strings.Cut(into[struct{ Link string }](t, text).Link, "#")
		return token, code
	}
	token, _ := made(alex, `{"open":true,"room":"p/p"}`)
	cookie, to := comes(t, hub, token, "Bei")
	if to != "/c/p/p" {
		t.Error("they land at", to)
	}
	bei := &page{t: t, hub: hub, cookie: cookie}
	bei.open(to)
	if bei.state.Open.C != "p/p" || len(names(bei.state.News)) != 4 {
		t.Errorf("%+v", bei.state)
	}
	if _, code := made(bei, `{"open":true,"room":"p/check-out"}`); code != 404 {
		t.Error("into a project they are not in:", code)
	}
	// Whoever left cannot bring others in with an old link. The link itself still is from them.
	late, _ := made(bei, `{"open":true,"room":"p/p"}`)
	bei.ask("/api/project/leave", map[string]any{"id": "p/p"})
	cookie, to = comes(t, hub, late, "Kim")
	if h.room("p/p").Has("kim") || to != "/c/bei" {
		t.Error("Kim is in it, at", to)
	}
	// Who is here already opens a link: they know each other now, under the name they have.
	dana := at(t, hub, "dana", "/")
	kim := &page{t: t, hub: hub, cookie: cookie}
	again, _ := made(kim, `{"open":true}`)
	code, text, _ := surf(t, "POST", hub.URL+"/api/look", dana.cookie, `{"token":"`+again+`"}`)
	if s := into[seen](t, text); code != 200 || !s.Here || s.Ask || s.Mine || s.By != "Kim" {
		t.Error(text)
	}
	code, text, _ = surf(t, "POST", hub.URL+"/in", dana.cookie, `{"token":"`+again+`"}`, "Sec-Fetch-Site", "same-origin")
	if code != 200 || !strings.Contains(text, `"/c/kim"`) || len(h.state.Members) != 5 {
		t.Error(code, text, len(h.state.Members))
	}
	if dana.open("/"); !slices.Contains(names(dana.state.News), "kim") {
		t.Error(names(dana.state.News))
	}
	if code, _, _ := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+again+`","name":"Eve"}`); code != 403 {
		t.Error("it worked twice:", code)
	}
}

// Whatever program somebody writes, the hub looks at what it sends.
func TestNoProgramGetsAroundTheHub(t *testing.T) {
	mail, h, hub := harbor(t)
	comes(t, hub, invitation(t, hub.URL, "alex", `{"open":true}`), "Bei")
	arrived := func(id string, who ...string) {
		t.Helper()
		for _, u := range []string{"alex", "dana", "renyi", "bei", recordUser} {
			if there, _ := mail.has(u, id); there != slices.Contains(who, u) {
				t.Errorf("%s with %s: %v", id, u, there)
			}
		}
	}
	program(t, hub, "bei", sending(wire.Envelope{ID: "n-fine0001", From: "bei", To: []string{"alex"}, Body: "x"}, "alex"))
	arrived("n-fine0001", "bei", "alex")
	everyone := wire.Envelope{From: "bei", In: wire.Everyone, Project: "p", To: []string{"alex"}, Body: "x"}
	with := func(id string, e wire.Envelope) wire.Envelope { e.ID = id; return e }
	for what, c := range map[string][2]string{
		"to a stranger":                   {sending(wire.Envelope{ID: "n-bad00001", From: "bei", To: []string{"dana"}, Body: "x"}, "dana"), "n-bad00001"},
		"to one more than it says":        {sending(wire.Envelope{ID: "n-bad00002", From: "bei", To: []string{"alex"}, Body: "x"}, "alex", "DANA"), "n-bad00002"},
		"with a tag":                      {sending(wire.Envelope{ID: "n-bad00003", From: "bei", To: []string{"alex"}, Body: "x"}, "dana+x"), "n-bad00003"},
		"out of the server":               {sending(wire.Envelope{ID: "n-bad00004", From: "bei", To: []string{"alex"}, Body: "x"}, "eve@example.com"), "n-bad00004"},
		"into a project they are not in":  {sending(with("n-bad00005", everyone), "alex", recordUser), "n-bad00005"},
		"into what was the whole team":    {sending(wire.Envelope{ID: "n-bad00006", From: "bei", In: wire.Everyone, To: []string{"alex"}, Body: "x"}, "alex", recordUser), "n-bad00006"},
		"into a project that is not here": {sending(wire.Envelope{ID: "n-bad00007", From: "bei", In: "n-zzzzzzzz", To: []string{"alex"}, Body: "x"}, "alex"), "n-bad00007"},
	} {
		if text := program(t, hub, "bei", c[0]); !strings.Contains(text, `"error"`) || !strings.Contains(text, "othing was sent") {
			t.Error(what, text)
		}
		arrived(c[1])
	}
	// The same said in other ways that JSON has.
	fine := sending(wire.Envelope{ID: "n-odd00001", From: "bei", To: []string{"dana"}, Body: "x"}, "dana")
	for what, body := range map[string]string{
		"the name escaped":        strings.Replace(fine, "EmailSubmission/set", `Email\u0053ubmission/set`, 1),
		"the name in capitals":    strings.Replace(fine, "EmailSubmission/set", "emailsubmission/SET", 1),
		"twice":                   strings.Replace(fine, `"methodCalls":`, `"methodCalls":[],"methodCalls":`, 1),
		"the key in capitals":     strings.Replace(fine, `{"create":{"s":`, `{"CREATE":{"s":`, 1),
		"from another call":       strings.Replace(fine, `{"create":{"s":`, `{"#create":{"resultOf":"0","name":"x","path":"/"},"x":{"s":`, 1),
		"without an envelope":     strings.Replace(fine, `"envelope"`, `"other"`, 1),
		"in a file":               strings.Replace(fine, `"subParts":[]`, `"subParts":[{"type":"text/X-baton","blobId":"b1"}]`, 1),
		"with two that say who":   strings.Replace(fine, `"bodyValues":{`, `"bodyValues":{"more":`+strings.SplitN(strings.SplitN(fine, `"bodyValues":{"data":`, 2)[1], `}}`, 2)[0]+`},`, 1),
		"as nothing but nonsense": "nonsense",
	} {
		if body == fine {
			t.Fatal(what, "is not another way")
		}
		program(t, hub, "bei", body)
		arrived("n-odd00001", map[bool][]string{true: {"bei"}}[func() bool { there, _ := mail.has("bei", "n-odd00001"); return there }()]...)
	}
	// Written in one request and sent in the next, it is looked at all the same.
	h.mu.Lock()
	h.enter(h.room("p/p"), "bei")
	h.part(h.room("p/p"), "bei")
	h.mu.Unlock()
	draft := into[struct{ MethodCalls []json.RawMessage }](t, sending(with("n-two00001", everyone), "alex", recordUser))
	program(t, hub, "bei", `{"methodCalls":[`+string(draft.MethodCalls[0])+`]}`)
	mail.mu.Lock()
	last := mail.boxes["bei"].mail[len(mail.boxes["bei"].mail)-1].id
	mail.mu.Unlock()
	if text := program(t, hub, "bei", `{"methodCalls":[`+strings.Replace(string(draft.MethodCalls[1]), "#m", last, 1)+`]}`); !strings.Contains(text, "othing was sent") {
		t.Error(text)
	}
	arrived("n-two00001", "bei")
	// Those in a project write to it, and the hub keeps it. Nobody has to say so.
	program(t, hub, "dana", sending(wire.Envelope{ID: "n-good0001", From: "dana", In: wire.Everyone, Project: "p", To: []string{"alex", "renyi"}, Body: "x"}, "alex", "renyi"))
	arrived("n-good0001", "dana", "alex", "renyi", recordUser)
	// A version that takes everybody it knows for the team
	if text := program(t, hub, "alex", sending(wire.Envelope{ID: "n-old00001", From: "alex", In: wire.Everyone, Project: "p", To: []string{"dana", "renyi", "bei"}, Body: "x"}, "dana", "renyi", "bei", recordUser)); !strings.Contains(text, "baton update") {
		t.Error(text)
	}
	arrived("n-old00001")
	// Alex knows both, and they do not know each other.
	if text := program(t, hub, "alex", sending(wire.Envelope{ID: "n-both0001", From: "alex", To: []string{"dana", "bei"}, Body: "x"}, "dana", "bei")); !strings.Contains(text, client.Strangers) {
		t.Error(text)
	}
	arrived("n-both0001")
	// A file is not mail.
	if code, text := ask(t, "POST", hub.URL+"/jmap/upload/", "bei@t.i", "any bytes"); code != 200 || !strings.Contains(text, "blobId") {
		t.Error(code, text)
	}
	if code, _ := ask(t, "POST", hub.URL+"/jmap/", "bei@t.i", fine, "Content-Encoding", "gzip"); code != 400 {
		t.Error("nobody can look into that:", code)
	}
}

func TestWhatIsKeptOfAProjectIsForThoseInIt(t *testing.T) {
	mail, h, hub := harbor(t)
	comes(t, hub, invitation(t, hub.URL, "alex", `{"open":true}`), "Bei")
	mail.deliver(wire.Envelope{ID: "n-kept0001", Kind: wire.Note, In: wire.Everyone, Project: "p", From: "dana", To: []string{"alex", "renyi"}, Body: "x"})
	mail.mu.Lock()
	p := mail.boxes[recordUser].mail[0]
	p.files = append(p.files, obj{"type": "text/plain", "name": "a.txt", "blobId": "f1", "size": 3})
	mail.blobs["f1"] = []byte("abc")
	eid := p.id
	mail.mu.Unlock()
	file := "/api/past/file?id=" + eid + "&blob=f1"
	past := func(user, ask2 string) client.Past {
		_, text := ask(t, "GET", hub.URL+"/api/past"+ask2, user+"@t.i", "")
		return into[client.Past](t, text)
	}
	if code, text := ask(t, "GET", hub.URL+file, "alex@t.i", ""); code != 200 || text != "abc" {
		t.Error(code, text)
	}
	if code, _ := ask(t, "GET", hub.URL+file, "bei@t.i", ""); code != 404 || len(past("bei", "").Msgs) != 0 {
		t.Error("Bei reads what is not theirs", code)
	}
	all := past("alex", "").Msgs
	if len(all) != 1 {
		t.Fatal(all)
	}
	if more := past("alex", "?n=1&mark="+client.PastMark(all)); more.From != 1 || len(more.Msgs) != 0 {
		t.Error("what they have comes once more", more)
	}
	h.mu.Lock()
	h.enter(h.room("p/p"), "bei")
	h.mu.Unlock()
	if len(past("bei", "").Msgs) != 1 {
		t.Error("whoever comes later does not read it")
	}
	if code, _ := ask(t, "GET", hub.URL+file, "bei@t.i", ""); code != http.StatusOK {
		t.Error(code)
	}
}

func TestEverybodyWhoLeavesIsOutOfTheirProjects(t *testing.T) {
	_, h, _ := harbor(t)
	if _, err := h.signOut(t.Context(), "alex", ""); err != nil {
		t.Fatal(err)
	}
	if r := h.room("p/p"); r.Has("alex") || !r.Had("alex") {
		t.Errorf("%+v", r)
	}
	if got := h.circle("dana").Named("alex"); got != "Alex Kim" {
		t.Error("nobody knows who that was:", got)
	}
}
