package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// What people do, against a team server that keeps messages in memory.

type fakeServer struct {
	mu          sync.Mutex
	own, record []map[string]any
	sent        []Envelope
	to          [][]string
	// What happens to the next message: "" arrives; "lost answer" arrives, but nobody
	// says so; "down" gets lost, and nobody says so; "gone after" arrives, and then the server is gone.
	next string
	gone bool
}

func stored(e *Envelope, box string, files ...File) map[string]any {
	data, _ := Encode(e)
	parts := []any{map[string]any{"partId": "data", "type": DataType, "name": DataName}}
	for i, f := range files {
		parts = append(parts, map[string]any{"partId": fmt.Sprint(i), "blobId": f.BlobID, "name": f.Name, "type": f.Type, "size": f.Size})
	}
	return map[string]any{"id": "e" + strings.ReplaceAll(e.ID, "-", "") + box, "receivedAt": e.At, "sentAt": e.At, "keywords": map[string]bool{}, "mailboxIds": map[string]bool{box: true},
		"headers": []any{map[string]any{"name": "Return-Path", "value": " <" + e.From + "@t.i>"}}, "attachments": parts, "textBody": []any{}, "bodyValues": map[string]any{"data": map[string]any{"value": string(data)}}}
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/team")
	switch {
	case f.gone:
		w.WriteHeader(502)
	case path == "/api/team" || r.URL.Path == "/api/team":
		fmt.Fprint(w, `{"team":"T","domain":"t.i","record":"/team","members":[{"user":"alex","name":"Alex"},{"user":"renyi","name":"Renyi"},{"user":"dana","name":"Dana"},{"user":"kim","name":"Kim"}]}`)
	case path == "/api/claims":
		fmt.Fprint(w, `{}`)
	case path == "/jmap/session":
		fmt.Fprint(w, `{"accounts":{"a":{}},"apiUrl":"/jmap/","uploadUrl":"/up/","downloadUrl":"/dl/{blobId}/{name}"}`)
	case path == "/up/":
		fmt.Fprint(w, `{"blobId":"uploaded"}`)
	case path == "/dl/theirs/file":
		fmt.Fprint(w, "content")
	case path == "/jmap/":
		f.jmap(w, r, path != r.URL.Path)
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeServer) jmap(w http.ResponseWriter, r *http.Request, shared bool) {
	var in struct{ MethodCalls [][3]json.RawMessage }
	_ = json.NewDecoder(r.Body).Decode(&in)
	box := &f.own
	if shared {
		box = &f.record
	}
	var out []any
	sent := false
	for i, m := range in.MethodCalls {
		var name string
		var a struct {
			SinceState string
			Position   int
			IDs        any
			Create     map[string]struct {
				BodyValues map[string]struct{ Value string }
				Envelope   struct{ RcptTo []struct{ Email string } }
			}
		}
		_, _ = json.Unmarshal(m[0], &name), json.Unmarshal(m[1], &a)
		var res any = map[string]any{}
		ids := []string{}
		switch name {
		case "Mailbox/get":
			res = map[string]any{"list": []any{map[string]any{"id": "d", "role": "drafts"}, map[string]any{"id": "s", "role": "sent"}, map[string]any{"id": "i", "role": "inbox"}}}
		case "Identity/get":
			res = map[string]any{"list": []any{map[string]any{"id": "i", "email": "renyi@t.i"}}}
		case "Email/changes":
			from := 0
			fmt.Sscan(a.SinceState, &from)
			for _, e := range (*box)[from:] {
				ids = append(ids, e["id"].(string))
			}
			res = map[string]any{"created": ids, "newState": fmt.Sprint(len(*box))}
		case "Email/query":
			for _, e := range (*box)[min(a.Position, len(*box)):] {
				ids = append(ids, e["id"].(string))
			}
			res = map[string]any{"ids": ids}
		case "Email/get":
			found := []any{}
			for _, id := range a.IDs.([]any) {
				for _, e := range *box {
					if e["id"] == id {
						found = append(found, e)
					}
				}
			}
			res = map[string]any{"list": found, "state": fmt.Sprint(len(*box))}
		case "Email/set":
			if m, ok := a.Create["m"]; ok && f.next != "down" {
				e := Parse([]byte(m.BodyValues["data"].Value))
				f.sent, f.own = append(f.sent, *e), append(f.own, stored(e, "s"))
				if public(e) {
					f.record = append(f.record, stored(e, "i"))
				}
				sent = true
			}
			res = map[string]any{"created": map[string]any{"m": map[string]any{"id": "x"}}}
		case "EmailSubmission/set":
			for _, to := range a.Create["s"].Envelope.RcptTo {
				ids = append(ids, strings.TrimSuffix(to.Email, "@t.i"))
			}
			if sent {
				f.to = append(f.to, ids)
			}
		}
		out = append(out, []any{name, res, fmt.Sprint(i)})
		if name == "EmailSubmission/set" && f.next != "" {
			f.gone = f.next == "gone after"
			lost := f.next != "gone after"
			f.next = ""
			if lost {
				w.WriteHeader(504)
				return
			}
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"methodResponses": out})
}

// renyi is a person on a team whose server is f.
func renyi(t *testing.T, f *fakeServer) *Baton {
	t.Helper()
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	t.Setenv("BATON_HOME", t.TempDir())
	teamDown = time.Time{}
	c := &Config{URL: s.URL, Team: "T", User: "renyi", Address: "renyi@t.i", Device: "d"}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, err := Connect(c, "x")
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

var rest = Packet{Title: "Rest of the retry work", Intent: "Finish it", Context: "The backoff is in"}

func TestPassingOnACheckpointOrATaskKeepsItsLimits(t *testing.T) {
	stop := Packet{Title: "Retry", Context: "Half done", Stops: []Stop{{Stop: "migrate.sh must not run", Until: "Dana approves"}}}
	checkpoint := msg("alex", Share, Envelope{To: []string{"renyi", "dana", "kim"}, Project: "p", Share: &ShareInfo{Type: "checkpoint"}, Packet: &stop, Repo: &Repo{Branch: "retry-v2"}})
	plan := assigned(Task{ID: "t-aaaaaaaa", Title: "API", Owner: "renyi", Detail: "Leave v1 alone"}, Task{ID: "t-bbbbbbbb", Title: "Unrelated", Owner: "kim"})
	note := msg("alex", Note, Envelope{Re: "t-aaaaaaaa", Body: "The vendor changed the format."})
	f := &fakeServer{record: []map[string]any{stored(&checkpoint.Env, "i", File{Name: "trace.txt", Size: 7, BlobID: "theirs"}), stored(&plan.Env, "i")}, own: []map[string]any{stored(&note.Env, "i")}}
	b := renyi(t, f)
	e, _, err := b.handoff(t.Context(), "dana", rest, "", checkpoint.Env.ID, From{})
	if err != nil {
		t.Fatal(err)
	}
	has(t, e.Render(), "migrate.sh must not run (said by alex)", "Until: Dana approves", "retry-v2", "Half done")
	e, _, err = b.handoff(t.Context(), "dana", rest, "", "t-aaaaaaaa", From{})
	if err != nil {
		t.Fatal(err)
	}
	has(t, e.Render(), "Leave v1 alone", "The vendor changed the format")
	hasNot(t, e.Render(), "Unrelated")
}

func TestNobodySaysThatWorkIsNewWithoutLooking(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")})
	f := &fakeServer{own: []map[string]any{stored(&h.Env, "i")}}
	b := renyi(t, f)
	for _, first := range []string{"none", ""} {
		b.offered = map[string]bool{}
		_, _, err := b.handoff(t.Context(), "dana", rest, "", first, From{})
		has(t, fmt.Sprint(err), "Nothing was sent yet", h.Env.ID)
		if _, _, err := b.handoff(t.Context(), "dana", rest, "", "none", From{}); err != nil {
			t.Error("the second time it is an answer:", err)
		}
	}
	if _, _, err := b.handoff(t.Context(), "dana", Packet{Title: "Other", Intent: "i", Context: "c"}, "", "none", From{}); err != nil {
		t.Error("and it need not be repeated:", err)
	}
}

func TestFilesThatDoNotFitAreNamed(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: &Packet{Title: "Retry", Stops: []Stop{{Stop: "Do not restart it"}}}})
	f := &fakeServer{own: []map[string]any{stored(&h.Env, "i", File{Name: "a.zip", Size: 12 << 20, BlobID: "a"}, File{Name: "b.zip", Size: 12 << 20, BlobID: "b"})}}
	e, _, err := renyi(t, f).handoff(t.Context(), "dana", rest, "", h.Env.ID, From{})
	if err != nil {
		t.Fatal(err)
	}
	has(t, e.Render(), "Do not restart it", "b.zip (from alex)")
	hasNot(t, e.Render(), "a.zip")
}

func TestWhatIsBetweenTwoPeopleStaysThere(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Please look at this")})
	f := &fakeServer{own: []map[string]any{stored(&h.Env, "i")}}
	b := renyi(t, f)
	must[*Board](t)(b.review(t.Context(), h.Env.ID, "comment", "For Alex only", From{}))
	if _, _, err := b.claim(t.Context(), h.Env.ID, "I take it", From{}); err != nil {
		t.Fatal(err)
	}
	same(t, f.to, [][]string{{"alex"}, {"alex"}})
}

func TestAddingToYourOwnQuestionDoesNotAnswerIt(t *testing.T) {
	f := &fakeServer{}
	b := renyi(t, f)
	q, _, err := b.ask(t.Context(), question{to: "alex", text: "Which port?"}, From{})
	if err != nil {
		t.Fatal(err)
	}
	// The first version of Baton takes every answer for one, so it must not be sent as one.
	same(t, must[*Envelope](t)(b.reply(t.Context(), q.ID, "I mean staging.", nil, From{})).Kind, Note)
	same(t, len(must[*Board](t)(b.Board(t.Context())).waiting("renyi").Sent), 1)
}

func TestNobodyGetsAMessageTwiceWhenTheAnswerIsLost(t *testing.T) {
	for _, what := range []string{"lost answer", "down"} {
		f := &fakeServer{next: what}
		b := renyi(t, f)
		ask := func() (*Envelope, error) {
			e, _, err := b.ask(t.Context(), question{to: "alex", text: "Which port?"}, From{})
			return e, err
		}
		_, err := ask()
		has(t, fmt.Sprint(err), "not certain whether this was sent")
		e := must[*Envelope](t)(ask())
		same(t, len(f.sent), 1, what)
		same(t, e.ID, f.sent[0].ID, what)
	}
}

func TestWhatWentOutIsNotReportedAsFailed(t *testing.T) {
	task := assigned(Task{ID: api, Title: "API", Owner: "renyi", Reviewer: "dana"})
	f := &fakeServer{record: []map[string]any{stored(&task.Env, "i")}}
	b := renyi(t, f)
	must[*Board](t)(b.Board(t.Context()))
	f.next = "gone after"
	_, err := b.updateTask(t.Context(), api, "in_progress", "Started", From{})
	has(t, fmt.Sprint(err), "This went out as u-", "do not send it again")
}

func TestAServerThatNeverAnswersIsNotWaitedForTwice(t *testing.T) {
	f := &fakeServer{}
	b := renyi(t, f)
	must[*Team](t)(b.Hub.NewTeam(t.Context()))
	f.gone = true
	b.Hub.url = "http://127.0.0.1:1"
	must[*Team](t)(b.Hub.NewTeam(t.Context()))
	if time.Since(teamDown) > time.Minute {
		t.Error("it does not remember that the server is away")
	}
}

func TestTheSameUpdateLaterIsNews(t *testing.T) {
	for _, what := range []string{"", "lost answer", "down"} {
		task := assigned(Task{ID: api, Title: "API", Owner: "renyi", Reviewer: "dana"})
		f := &fakeServer{record: []map[string]any{stored(&task.Env, "i")}}
		b := renyi(t, f)
		must[*Board](t)(b.Board(t.Context()))
		f.next = what
		if _, err := b.updateTask(t.Context(), api, "in_progress", "", From{}); (err != nil) != (what != "") {
			t.Error(what, err)
		}
		must[*Board](t)(b.updateTask(t.Context(), api, "blocked", "waiting for the key", From{}))
		must[*Board](t)(b.updateTask(t.Context(), api, "in_progress", "", From{}))
		same(t, f.sent[len(f.sent)-1].Status, "in_progress", what)
	}
}
