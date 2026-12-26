package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/wire"
)

// A mail server in memory: enough of one that people can sign in, write to each
// other and hear of new mail, with the real hub in front.

type post struct {
	id, box, from, at, data string
	arrived                 bool // and not written here
	keywords                map[string]bool
	files                   []obj
	changed                 int
}
type postbox struct {
	mail  []*post
	gone  []string
	state int
}
type device struct{ id, name, user, secret, at string }

type mailServer struct {
	early func() // called when someone is about to listen for changes, and does not yet
	*httptest.Server
	mu      sync.Mutex
	boxes   map[string]*postbox
	logins  []device
	count   int
	blobs   map[string][]byte
	changed chan struct{}
	full    map[string]bool // whose mailbox refuses what comes
	refused obj             // by whom the last message was
}

const rightPassword = "right"

// harbor is a team of three on such a server. Renyi is its admin.
func harbor(t *testing.T) (*mailServer, *Hub, *httptest.Server) {
	t.Helper()
	s := &mailServer{boxes: map[string]*postbox{}, blobs: map[string][]byte{}, changed: make(chan struct{})}
	s.Server = httptest.NewServer(s)
	t.Cleanup(func() { s.CloseClientConnections(); s.Close() })
	dir, since := t.TempDir(), time.Now().Add(-240*time.Hour).UTC().Format(time.RFC3339)
	data, _ := json.Marshal(state{Team: "Harbor", Record: rightPassword, Members: []client.Member{{User: "alex", Name: "Alex Kim", JoinedAt: since}, {User: "dana", Name: "Dana", JoinedAt: since}, {User: "renyi", Name: "Renyi", Admin: true, JoinedAt: since}}})
	if err := os.WriteFile(filepath.Join(dir, "hub.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"alex", "dana", "renyi", recordUser} {
		s.boxes[u] = &postbox{}
	}
	h, err := NewHub(Options{StalwartURL: s.URL, AdminPassword: "x", Domain: "t.i", PublicURL: "http://localhost", Data: dir, Programs: dir, Version: "9.9.9"})
	if err != nil {
		t.Fatal(err)
	}
	acquainted(h, "p/p", "p/check-out")
	hub := httptest.NewServer(h)
	t.Cleanup(func() { hub.CloseClientConnections(); hub.Close() })
	return s, h, hub
}

// acquainted are people who all know each other, and are in these projects together.
func acquainted(h *Hub, projects ...string) {
	var all []string
	for _, m := range h.state.Members {
		for _, u := range all {
			h.tie(u, m.User)
		}
		all = append(all, m.User)
	}
	slices.Sort(all)
	h.state.Rooms = []client.Room{{ID: client.TeamTalk, Name: h.state.Team, Who: all}}
	for _, id := range projects {
		h.state.Rooms = append(h.state.Rooms, client.Room{ID: id, Name: id[2:], Who: slices.Clone(all)})
	}
	h.state.Whole = "2020-01-01T00:00:00Z"
}

// signedIn is a person's browser: its cookie.
func signedIn(t *testing.T, hub *httptest.Server, user string) string {
	t.Helper()
	code, text, head := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+invitation(t, hub.URL, user, `{"user":"`+user+`"}`)+`"}`)
	if code != 200 {
		t.Fatal(code, text)
	}
	cookie, _, _ := strings.Cut(head.Get("Set-Cookie"), ";")
	return cookie
}

// submit is a form as a page of the hub sends it.
func submit(t *testing.T, url, cookie, form string) (int, string, http.Header) {
	t.Helper()
	return surf(t, "POST", url, cookie, form, "Content-Type", "application/x-www-form-urlencoded", "Sec-Fetch-Site", "same-origin")
}

// deliver is a message that someone sent.
func (s *mailServer) deliver(e wire.Envelope) {
	e.V, e.At = 1, time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	if e.Thread == "" {
		e.Thread = e.ID
	}
	data, _ := wire.Encode(&e)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.put(e.From, &post{box: "sent", from: e.From, data: string(data)})
	to := append(slices.Clone(e.To), e.Cc...)
	if client.RoomOf(&e) != "" {
		to = append(to, recordUser)
	}
	for _, to := range to {
		s.put(to, &post{box: "inbox", from: e.From, data: string(data), arrived: true})
	}
}

// put needs s.mu.
func (s *mailServer) put(user string, p *post) {
	s.count++
	p.id, p.at, p.keywords = fmt.Sprint("e", s.count), time.Now().UTC().Format(time.RFC3339), map[string]bool{"$seen": !p.arrived}
	s.touch(user, p)
	s.boxes[user].mail = append(s.boxes[user].mail, p)
}

// touch needs s.mu.
func (s *mailServer) touch(user string, p *post) {
	s.boxes[user].state++
	p.changed = s.boxes[user].state
	close(s.changed)
	s.changed = make(chan struct{})
}

// has says whether a message arrived with someone, and whether they have read it.
func (s *mailServer) has(user, id string) (there, read bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.boxes[user].mail {
		if strings.Contains(p.data, `"id":"`+id+`"`) {
			return true, p.keywords["$seen"]
		}
	}
	return
}

func (s *mailServer) marked(user, id, keyword string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.boxes[user].mail, func(p *post) bool { return strings.Contains(p.data, `"id":"`+id+`"`) && p.keywords[keyword] })
}

// last is the newest message that someone got.
func (s *mailServer) last(user string) *wire.Envelope {
	s.mu.Lock()
	defer s.mu.Unlock()
	mail := slices.DeleteFunc(slices.Clone(s.boxes[user].mail), func(p *post) bool { return !p.arrived })
	if len(mail) == 0 {
		return &wire.Envelope{}
	}
	return wire.Parse([]byte(mail[len(mail)-1].data))
}

func (s *mailServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	address, password, _ := r.BasicAuth()
	user, _, _ := strings.Cut(address, "@")
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	known := password == rightPassword || user == adminUser || slices.ContainsFunc(s.logins, func(l device) bool { return l.user == user && l.secret == password })
	s.mu.Unlock()
	switch {
	case !known:
		w.WriteHeader(401)
	case r.URL.Path == "/jmap/session":
		fmt.Fprintf(w, `{"username":%q,"accounts":{%q:{}},"apiUrl":"/jmap/","eventSourceUrl":"/jmap/eventsource/","uploadUrl":"/jmap/upload/","downloadUrl":"/jmap/download/{blobId}"}`, address, user)
	case r.URL.Path == "/jmap/upload/":
		s.mu.Lock()
		defer s.mu.Unlock()
		s.count++
		id := fmt.Sprint("b", s.count)
		s.blobs[id] = body
		fmt.Fprintf(w, `{"blobId":%q}`, id)
	case strings.HasPrefix(r.URL.Path, "/jmap/download/"):
		s.mu.Lock()
		defer s.mu.Unlock()
		_, _ = w.Write(s.blobs[strings.TrimPrefix(r.URL.Path, "/jmap/download/")])
	case r.URL.Path == "/jmap/eventsource/":
		s.stream(w, r, user)
	default:
		var in struct{ MethodCalls [][3]json.RawMessage }
		_ = json.Unmarshal(body, &in)
		out := []any{}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, c := range in.MethodCalls {
			var name string
			_ = json.Unmarshal(c[0], &name)
			out = append(out, []any{name, s.do(user, name, c[1]), c[2]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"methodResponses": out})
	}
}

// stream ends with the first news, like the real one when it is asked to.
func (s *mailServer) stream(w http.ResponseWriter, r *http.Request, user string) {
	now := func() (int, chan struct{}) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.boxes[user].state, s.changed
	}
	if s.early != nil {
		s.early()
	}
	before, changed := now()
	w.Header().Set("Content-Type", "text/event-stream")
	w.(http.Flusher).Flush()
	for state := before; state == before; state, changed = now() {
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
	fmt.Fprint(w, "event: state\ndata: {}\n\n")
}

type obj = map[string]any

// do needs s.mu.
func (s *mailServer) do(user, name string, args json.RawMessage) any {
	var a struct {
		IDs, Destroy          []string
		SinceState, AccountID string
		Position              int
		Filter                struct{ Name string }
		Update, Create        map[string]obj
	}
	_ = json.Unmarshal(args, &a)
	box, ids, list := s.boxes[user], []string{}, []any{}
	switch name {
	case "Mailbox/get":
		return obj{"list": []obj{{"id": "drafts", "role": "drafts"}, {"id": "sent", "role": "sent"}, {"id": "inbox", "role": "inbox"}}}
	case "Identity/get":
		return obj{"list": []obj{{"id": "i", "email": user + "@t.i"}}}
	case "Email/query":
		for _, p := range box.mail[min(a.Position, len(box.mail)):] {
			ids = append(ids, p.id)
		}
		return obj{"ids": ids}
	case "Email/changes":
		since, _ := strconv.Atoi(a.SinceState)
		for _, p := range box.mail {
			if p.changed > since {
				ids = append(ids, p.id)
			}
		}
		return obj{"created": ids, "destroyed": box.gone, "newState": fmt.Sprint(box.state)}
	case "Email/get":
		for _, p := range box.mail {
			if slices.Contains(a.IDs, p.id) {
				heads := []obj{}
				if p.arrived {
					heads = append(heads, obj{"name": "Return-Path", "value": "<" + p.from + "@t.i>"})
				}
				list = append(list, obj{"id": p.id, "receivedAt": p.at, "sentAt": p.at, "keywords": p.keywords, "mailboxIds": obj{p.box: true}, "headers": heads,
					"attachments": append([]obj{{"partId": "data", "name": wire.DataName, "type": wire.DataType}}, p.files...), "bodyValues": obj{"data": obj{"value": p.data}}})
			}
		}
		return obj{"list": list, "state": fmt.Sprint(box.state)}
	case "Email/set":
		for _, p := range box.mail {
			for key, on := range a.Update[p.id] {
				if !strings.HasPrefix(key, "keywords/") {
					continue
				}
				p.keywords[strings.TrimPrefix(key, "keywords/")] = on == true
				s.touch(user, p)
			}
		}
		if len(a.Destroy) > 0 {
			box.mail = slices.DeleteFunc(box.mail, func(p *post) bool { return slices.Contains(a.Destroy, p.id) })
			box.gone = append(box.gone, a.Destroy...)
		}
		if m := a.Create["m"]; m != nil {
			p := &post{box: "sent", from: user, data: m["bodyValues"].(obj)["data"].(obj)["value"].(string)}
			for _, x := range m["bodyStructure"].(obj)["subParts"].([]any) {
				if f := x.(obj); f["blobId"] != nil {
					f["size"] = len(s.blobs[f["blobId"].(string)])
					p.files = append(p.files, f)
				}
			}
			s.put(user, p)
			if m["keywords"].(obj)["$seen"] != true {
				p.keywords["$seen"] = false
			}
			return obj{"created": obj{"m": obj{"id": p.id}}}
		}
	case "EmailSubmission/set":
		s.refused = obj{}
		for _, x := range a.Create {
			for _, to := range x["envelope"].(obj)["rcptTo"].([]any) {
				who, _, _ := strings.Cut(to.(obj)["email"].(string), "@")
				if s.full[who] {
					s.refused[who+"@t.i"] = obj{"delivered": "no", "smtpReply": "451 4.4.5 Rate limit exceeded, try again later."}
					continue
				}
				s.put(who, &post{box: "inbox", from: user, data: box.mail[len(box.mail)-1].data, files: box.mail[len(box.mail)-1].files, arrived: true})
			}
		}
	case "EmailSubmission/get":
		return obj{"list": []obj{{"deliveryStatus": s.refused}}}
	case "x:Account/query":
		if s.boxes[a.Filter.Name] != nil {
			ids = append(ids, a.Filter.Name)
		}
		return obj{"ids": ids}
	case "x:Account/get":
		return obj{"list": []obj{{"id": a.IDs[0], "emailAddress": a.IDs[0] + "@t.i", "description": a.IDs[0]}}}
	case "x:Domain/query":
		return obj{"ids": []string{"d"}}
	case "x:Account/set":
		who := a.Create["a"]["name"].(string)
		s.boxes[who] = &postbox{}
		return obj{"created": obj{"a": obj{"id": who}}}
	case "x:AppPassword/set":
		if p := a.Create["p"]; p != nil {
			s.count++
			l := device{fmt.Sprint("dev", s.count), p["description"].(string), a.AccountID, fmt.Sprint("secret", s.count), time.Now().UTC().Format(time.RFC3339)}
			s.logins = append(s.logins, l)
			return obj{"created": obj{"p": obj{"id": l.id, "secret": l.secret}}}
		}
		s.logins = slices.DeleteFunc(s.logins, func(l device) bool { return slices.Contains(a.Destroy, l.id) })
	case "x:AppPassword/get":
		for _, l := range s.logins {
			if l.user == a.AccountID {
				list = append(list, obj{"id": l.id, "description": l.name, "createdAt": l.at})
			}
		}
		return obj{"list": list}
	}
	return obj{}
}
