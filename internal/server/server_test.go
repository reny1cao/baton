package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reny1cao/baton/internal/client"
)

// stand is a hub in front of a stand-in mail server that knows every password.
func stand(t *testing.T, proxied bool) (hub *httptest.Server, asked func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	mail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, password, _ := r.BasicAuth()
		mu.Lock()
		got = append(got, r.Header.Get("X-Forwarded-For")+" "+user+" "+r.URL.Path)
		mu.Unlock()
		if password == "wrong" {
			w.WriteHeader(401)
			return
		}
		body, _ := io.ReadAll(r.Body)
		switch has := func(s string) bool { return strings.Contains(string(body), s) }; {
		case has("x:Account/query") && (has(`"dana"`) || has(`"left"`)): // "left" was on the team once
			fmt.Fprint(w, `{"methodResponses":[["x:Account/query",{"ids":["1","2"]},"0"]]}`)
		case has("x:Account/get"):
			fmt.Fprint(w, `{"methodResponses":[["x:Account/get",{"list":[{"id":"1","emailAddress":"dana@t.i"},{"id":"2","emailAddress":"left@t.i","description":"Lee"}]},"0"]]}`)
		case has("x:Account/query"):
			fmt.Fprint(w, `{"methodResponses":[["x:Account/query",{"ids":[]},"0"]]}`)
		case has("x:Domain/query"):
			fmt.Fprint(w, `{"methodResponses":[["x:Domain/query",{"ids":["d"]},"0"]]}`)
		case has("x:Account/set"):
			fmt.Fprint(w, `{"methodResponses":[["x:Account/set",{"created":{"a":{"id":"3"}}},"0"]]}`)
		case has("x:AppPassword/set"):
			fmt.Fprint(w, `{"methodResponses":[["x:AppPassword/set",{"created":{"p":{"id":"dev1","secret":"right"}}},"0"]]}`)
		case len(body) > 0: // an empty mailbox
			var in struct{ MethodCalls [][3]json.RawMessage }
			_ = json.Unmarshal(body, &in)
			out := []string{}
			for i, m := range in.MethodCalls {
				a := map[string]string{
					`"Mailbox/get"`:  `{"list":[{"id":"d","role":"drafts"},{"id":"s","role":"sent"},{"id":"i","role":"inbox"}]}`,
					`"Identity/get"`: `{"list":[{"id":"i","email":"` + user + `"}]}`,
				}[string(m[0])]
				if a != "" {
					out = append(out, fmt.Sprintf(`[%s,%s,"%d"]`, m[0], a, i))
				}
			}
			fmt.Fprintf(w, `{"methodResponses":[%s]}`, strings.Join(out, ","))
		default:
			fmt.Fprintf(w, `{"username":%q,"accounts":{"a":{}},"apiUrl":"/jmap/"}`, user)
		}
	}))
	t.Cleanup(mail.Close)
	dir := t.TempDir()
	st, _ := json.Marshal(state{Team: `R<b>&D`, Record: "secret-of-the-record", Members: []client.Member{{User: "alex", Name: "Alex Kim"}, {User: "dana", Name: "Dana"}, {User: "renyi", Name: "Renyi", Admin: true}}})
	_ = os.WriteFile(filepath.Join(dir, "hub.json"), st, 0o600)
	_ = os.WriteFile(filepath.Join(dir, "baton-linux-amd64"), []byte("program"), 0o644)
	h, err := NewHub(Options{StalwartURL: mail.URL, AdminPassword: "x", Domain: "t.i", PublicURL: "https://t.example", Data: dir, Programs: dir, TrustProxy: proxied, Version: "9.9.9"})
	if err != nil {
		t.Fatal(err)
	}
	acquainted(h)
	hub = httptest.NewServer(h)
	t.Cleanup(hub.Close)
	return hub, func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := got
		got = nil
		return out
	}
}

func ask(t *testing.T, method, url, user, body string, headers ...string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if user != "" {
		name, password, ok := strings.Cut(user, ":")
		if !ok {
			password = "right"
		}
		req.SetBasicAuth(name, password)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data)
}

func TestTheMailServerGetsAnAddressItAccepts(t *testing.T) {
	hub, asked := stand(t, true)
	n := 0 // a new password each time, because the hub remembers a login for a while
	for _, path := range []string{"/api/team", "/jmap/session"} {
		for _, c := range [][2]string{{"203.0.113.7", "203.0.113.7"}, {"6.6.6.6, 100.100.1.1", "100.100.1.1"}, {"::ffff:10.0.0.4", "10.0.0.4"}, {"127.0.0.1", "127.0.0.1"}, {"nonsense", "127.0.0.1"}} {
			n++
			ask(t, "GET", hub.URL+path, fmt.Sprintf("alex@t.i:%d", n), "", "X-Forwarded-For", c[0])
			got := asked()
			// The last two: the address the hub itself saw. In Docker that is the network's gateway.
			if len(got) != 1 || !strings.HasPrefix(got[0], c[1]+" ") {
				t.Errorf("%s from %s: %v", path, c[0], got)
			}
		}
	}
	direct, asked := stand(t, false)
	ask(t, "GET", direct.URL+"/jmap/session", "alex@t.i", "", "X-Forwarded-For", "6.6.6.6", "Forwarded", "for=6.6.6.6")
	if got := asked(); !strings.HasPrefix(got[0], "127.0.0.1 ") {
		t.Error("without a proxy, nobody chooses their own address:", got)
	}
}

func TestWhatIsKeptIn(t *testing.T) {
	hub, asked := stand(t, false)
	for _, c := range []struct {
		method, path, user string
		want               int
	}{
		{"GET", "/jmap/session", "", 401}, {"GET", "/jmap/session", "admin", 401}, {"GET", "/jmap/session", "ADMIN@t.i", 401}, {"GET", "/jmap/session", " admin", 401}, {"GET", "/jmap/session", "admin\t@t.i", 401}, {"GET", "/jmap/session", " team@t.i", 401},
		{"GET", "/jmap/x..y", "alex@t.i", 200}, {"GET", "/jmap/../admin", "alex@t.i", 400}, {"GET", "/jmap/..", "alex@t.i", 400}, {"GET", "/jmap/session", "team@t.i", 401},
		{"GET", "/admin", "", 404}, {"GET", "/account", "", 404}, {"GET", "/dav/cal", "", 404}, {"GET", "/api/%2e%2e/admin", "", 400}, {"GET", "/jmap/%2e%2e/admin", "alex@t.i", 400}, {"GET", "/jmap//x", "alex@t.i", 400},
		{"GET", "/api/team", "", 401}, {"GET", "/api/team", "alex@t.i:wrong", 401}, {"GET", "/api/team", "eve@t.i", 403}, {"GET", "/api/team", "alex@other.i", 401}, {"GET", "/api/team", "alex@t.i", 200},
		{"GET", "/team/jmap/session", "", 410}, {"GET", "/team/jmap/session", "alex@t.i", 410}, {"POST", "/team/jmap", "alex@t.i", 410}, {"GET", "/jmap/ws", "alex@t.i", 404}, {"GET", "/team/admin", "alex@t.i", 404}, {"GET", "/teamjmap", "alex@t.i", 404},
		{"GET", "/api/members/dana/devices", "alex@t.i", 403}, {"DELETE", "/api/members/dana", "alex@t.i", 403}, {"DELETE", "/api/members/team", "renyi@t.i", 404}, {"GET", "/api/members", "alex@t.i", 403}, {"GET", "/api/members", "renyi@t.i", 200},
		{"POST", "/api/invites", "alex@t.i", 403}, {"GET", "/api/past", "", 401}, {"GET", "/api/past", "eve@t.i", 403}, {"GET", "/api/past/file?id=x&blob=y", "", 401}, {"GET", "/api/past/file?id=x&blob=y", "alex@t.i", 404}, {"POST", "/join", "", 405}, {"GET", "/dl/baton-linux-amd64", "", 200}, {"GET", "/dl/hub.json", "", 404}, {"GET", "/dl/", "", 404},
	} {
		body := ""
		if c.path == "/api/invites" {
			body = `{"user":"mallory","admin":true}`
		}
		if got, text := ask(t, c.method, hub.URL+c.path, c.user, body); got != c.want {
			t.Errorf("%s %s as %q: %d, not %d: %s", c.method, c.path, c.user, got, c.want, text)
		}
	}
	// The record is read with its own login, which nobody ever sees.
	asked()
	ask(t, "GET", hub.URL+"/api/past", "alex@t.i", "")
	if got := asked(); !slices.ContainsFunc(got, func(x string) bool { return strings.HasSuffix(x, " team@t.i /jmap/") }) {
		t.Error(got)
	}
	if _, text := ask(t, "GET", hub.URL+"/api/team", "alex@t.i", ""); strings.Contains(text, "secret") || !strings.Contains(text, `"version":"9.9.9"`) {
		t.Error(text)
	}
}

func TestOneOfTwoGetsIt(t *testing.T) {
	hub, _ := stand(t, false)
	claim := func(user, holder string) (int, string) {
		return ask(t, "POST", hub.URL+"/api/claims", user+"@t.i", `{"id":"t-aaaaaaaa","holder":"`+holder+`"}`)
	}
	var all sync.WaitGroup
	won := make(chan string, 20)
	for i := range 20 {
		user := []string{"alex", "dana"}[i%2]
		all.Go(func() {
			if code, _ := claim(user, "renyi"); code == 200 {
				won <- user
			}
		})
	}
	all.Wait()
	close(won)
	winners := map[string]bool{}
	for w := range won {
		winners[w] = true
	}
	if len(winners) != 1 {
		t.Fatal(winners)
	}
	winner, loser := "alex", "dana"
	if winners["dana"] {
		winner, loser = "dana", "alex"
	}
	if code, text := claim(loser, "renyi"); code != 409 || !strings.Contains(text, "took this a moment ago") {
		t.Error(code, text)
	}
	// Later, knowing who has it, someone may take it over openly.
	if code, _ := claim(loser, winner); code != 200 {
		t.Error("taking over from the one who has it:", code)
	}
}

func TestInvitesAndPages(t *testing.T) {
	hub, _ := stand(t, false)
	code, text := ask(t, "POST", hub.URL+"/api/invites", "renyi@t.i", `{"user":"sam","name":"Sam O'Neil","knows":["ui"]}`)
	var i struct{ Command, Windows, Link string }
	_ = json.Unmarshal([]byte(text), &i)
	_, token, _ := strings.Cut(i.Link, "#")
	if code != 200 || i.Command != "curl -fsSL https://t.example/install.sh | BATON_INVITE="+token+" sh" || i.Windows != "$env:BATON_INVITE='"+token+"'; irm https://t.example/install.ps1 | iex" {
		t.Error(code, text)
	}
	for _, bad := range []string{`{"user":"team"}`, `{"user":"Sam Oneil"}`, `{"user":"sam","hours":9999}`, `{"user":"sam","name":"a\nb"}`, `{"user":"sam","name":"a\u2028b"}`, `{"user":"sam","name":"\u001b[2J"}`, `nonsense`} {
		if code, _ := ask(t, "POST", hub.URL+"/api/invites", "renyi@t.i", bad); code != 400 {
			t.Error(code, bad)
		}
	}
	// A username that is taken would hand over that person's mail.
	for user, name := range map[string]string{"dana": "Dana", "left": "Lee"} {
		if code, text := ask(t, "POST", hub.URL+"/api/invites", "renyi@t.i", `{"user":"`+user+`","name":"Dana Two"}`); code != 409 || !strings.Contains(text, "taken by "+name+".") || !strings.Contains(text, "--again") {
			t.Error(user, code, text)
		}
		if code, text := ask(t, "POST", hub.URL+"/api/invites", "renyi@t.i", `{"user":"`+user+`","again":true}`); code != 200 {
			t.Error(user, code, text)
		}
	}
	if code, _ := ask(t, "POST", hub.URL+"/api/join", "", `{"token":"nope","device":"x"}`); code != 403 {
		t.Error(code)
	}
	// Anyone may add a computer of their own.
	if code, _ := ask(t, "POST", hub.URL+"/api/invites", "alex@t.i", `{"user":"alex"}`); code != 200 {
		t.Error(code)
	}
	_, page := ask(t, "GET", hub.URL+"/join", "", "")
	if strings.Contains(page, "R&lt;b") || strings.Contains(page, "@NONCE@") {
		t.Error(page)
	}
	for _, f := range []string{"/install.sh", "/install.ps1"} {
		if _, text := ask(t, "GET", hub.URL+f, "", ""); !strings.Contains(text, "https://t.example/dl") || strings.Contains(text, "@BASE@") {
			t.Error(f, text)
		}
	}
}

func TestOnlyTheHubIsPublished(t *testing.T) {
	local, open := composeFile(""), composeFile("team.example.com")
	for _, c := range []string{local, open} {
		if strings.Count(c, "    ports:\n") != 1 {
			t.Error(c)
		}
	}
	if !strings.Contains(local, `"127.0.0.1:${PORT}:8080"`) || strings.Contains(local, "443") {
		t.Error("only on this computer unless there is a domain", local)
	}
	if !strings.Contains(open, `"443:8443"`) || strings.Contains(open, "127.0.0.1:${PORT}") {
		t.Error(open)
	}
	for in, want := range map[string]string{"Alex Kim": "alex.kim", "Alex@x.com": "alex", "José": "jose", "9lives": "lives", "雷": ""} {
		if got := ToUsername(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for u, want := range map[string]bool{"http://localhost:7460": true, "http://localhost.evil.com": false, "http://10.0.0.2": false, "http://127.0.0.1": true} {
		if client.IsLoopback(u) != want {
			t.Error(u)
		}
	}
}

func TestSomeoneWhoWasRemovedCannotFinishWhatTheyStarted(t *testing.T) {
	hub, _ := stand(t, false)
	h := hub.Config.Handler.(*Hub)
	conn, err := net.Dial("tcp", strings.TrimPrefix(hub.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	body := `{"user":"alex"}`
	req, _ := http.NewRequest("GET", "/", nil)
	req.SetBasicAuth("alex@t.i", "right")
	fmt.Fprintf(conn, "POST /api/invites HTTP/1.1\r\nHost: x\r\nAuthorization: %s\r\nContent-Length: %d\r\n\r\n%s", req.Header.Get("Authorization"), len(body), body[:5])
	time.Sleep(100 * time.Millisecond)
	if code, text := ask(t, "DELETE", hub.URL+"/api/members/alex", "renyi@t.i", ""); code != 200 {
		t.Fatal(code, text)
	}
	fmt.Fprint(conn, body[5:])
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || res.StatusCode != 403 {
		t.Error(err, res)
	}
	if n := len(h.state.Invites); n != 0 {
		t.Error("invites:", n)
	}
}

func TestStrangersCannotUseUpTheMailServer(t *testing.T) {
	hub, asked := stand(t, false)
	var open sync.Map
	h := hub.Config.Handler.(*Hub)
	h.http.Transport = &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := net.Dial(network, addr)
		open.Store(c, true)
		return c, err
	}}
	for i := range 50 {
		if i%25 == 24 {
			time.Sleep(1100 * time.Millisecond) // long enough for it to ask again
		}
		if code, _ := ask(t, "GET", hub.URL+"/healthz", "", ""); code != 200 {
			t.Fatal(code)
		}
	}
	if n := len(asked()); n > 4 {
		t.Error("the mail server was asked", n, "times")
	}
	n := 0
	open.Range(func(_, _ any) bool { n++; return true })
	if n != 1 {
		t.Error(n, "connections instead of one that is used again")
	}
}

func TestSettingsOfAServer(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if keys, _, err := readEnv(path); err != nil || len(keys) > 0 {
		t.Error("none yet", keys, err)
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readEnv(path); err == nil {
		t.Error("what cannot be read is not the same as nothing")
	}
}
