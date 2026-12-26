package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// What people do, against a Baton server that keeps messages in memory.

type fakeServer struct {
	mu          sync.Mutex
	own, record []map[string]any
	rooms       []Room // and everybody is in what the messages speak of
	sent        []Envelope
	to          [][]string
	// What happens to the next message: "" arrives; "lost answer" arrives, but nobody
	// says so; "down" gets lost, and nobody says so; "gone after" arrives, and then the server is gone.
	next    string
	gone    bool
	uploads int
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
	path := r.URL.Path
	switch {
	case f.gone:
		w.WriteHeader(502)
	case path == "/api/team":
		all := &Team{Name: "T", Domain: "t.i", Members: []Member{{User: "alex", Name: "Alex"}, {User: "renyi", Name: "Renyi"}, {User: "dana", Name: "Dana"}, {User: "kim", Name: "Kim"}}, Rooms: append(slices.Clone(f.rooms), Room{ID: TeamTalk, Name: "T", Who: []string{"alex", "dana", "kim", "renyi"}})}
		for _, m := range messages(slices.Concat(f.record, f.own)) {
			if id := RoomOf(&m.Env); (strings.HasPrefix(id, "p/") || m.Env.Opens != nil) && all.room(id) == nil {
				r := Room{ID: id, Name: strings.TrimPrefix(id, "p/"), Who: []string{"alex", "dana", "kim", "renyi"}}
				if o := m.Env.Opens; o != nil {
					r.Name, r.Who = o.Name, o.People
				}
				all.Rooms = append(all.Rooms, r)
			}
		}
		_ = json.NewEncoder(w).Encode(all)
	case path == "/api/past":
		_ = json.NewEncoder(w).Encode(Past{Msgs: messages(f.record)})
	case path == "/api/rooms":
		var room Room
		_ = json.NewDecoder(r.Body).Decode(&room)
		if !room.Has("renyi") {
			room.Who = append(room.Who, "renyi")
		}
		f.rooms = append(f.rooms, room)
		fmt.Fprint(w, `{}`)
	case path == "/api/past/file":
		fmt.Fprint(w, "content")
	case path == "/api/claims":
		fmt.Fprint(w, `{}`)
	case path == "/jmap/session":
		fmt.Fprint(w, `{"accounts":{"a":{}},"apiUrl":"/jmap/","uploadUrl":"/up/","downloadUrl":"/dl/{blobId}/{name}"}`)
	case path == "/up/":
		f.uploads++
		fmt.Fprint(w, `{"blobId":"uploaded"}`)
	case path == "/dl/theirs/file":
		fmt.Fprint(w, "content")
	case path == "/jmap/":
		f.jmap(w, r)
	default:
		w.WriteHeader(404)
	}
}

func messages(mail []map[string]any) (all []*Msg) {
	for _, x := range mail {
		var e email
		data, _ := json.Marshal(x)
		_ = json.Unmarshal(data, &e)
		all = append(all, toMsg(&e, "", "team@t.i"))
	}
	return
}

func (f *fakeServer) jmap(w http.ResponseWriter, r *http.Request) {
	var in struct{ MethodCalls [][3]json.RawMessage }
	_ = json.NewDecoder(r.Body).Decode(&in)
	box := &f.own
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
				if RoomOf(e) != "" {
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
	note := msg("alex", Note, Envelope{Re: "t-aaaaaaaa", To: []string{"renyi", "dana", "kim"}, Body: "The vendor changed the format."})
	quiet := msg("alex", Note, Envelope{Re: "t-aaaaaaaa", To: []string{"renyi"}, Body: "Dana is slow, I think."})
	f := &fakeServer{record: []map[string]any{stored(&checkpoint.Env, "i", File{Name: "trace.txt", Size: 7, BlobID: "theirs"}), stored(&plan.Env, "i")}, own: []map[string]any{stored(&note.Env, "i"), stored(&quiet.Env, "i")}}
	b := renyi(t, f)
	e, _, err := b.handoff(t.Context(), "dana", rest, "", false, checkpoint.Env.ID, false, From{})
	if err != nil {
		t.Fatal(err)
	}
	has(t, e.Render(), "migrate.sh must not run (said by alex)", "Until: Dana approves", "retry-v2", "Half done")
	e, _, err = b.handoff(t.Context(), "dana", rest, "", false, "t-aaaaaaaa", false, From{})
	if err != nil {
		t.Fatal(err)
	}
	has(t, e.Render(), "Leave v1 alone", "The vendor changed the format")
	hasNot(t, e.Render(), "Unrelated", "Dana is slow")
}

func TestPassingOnDoesNotTellWhatOthersWereAsked(t *testing.T) {
	cp := msg("alex", Share, Envelope{To: []string{"renyi", "dana", "kim"}, Project: "p", Share: &ShareInfo{Type: "checkpoint"}, Packet: packet("Retry")})
	plan := msg("alex", Assign, Envelope{Project: "p", To: []string{"renyi", "dana", "kim"}, Tasks: []Task{{ID: api, Title: "API", Owner: "renyi"}}})
	theirs := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")})
	mine := msg("renyi", Handoff, Envelope{To: []string{"alex"}, Packet: packet("Cron")})
	own := msg("renyi", Share, Envelope{To: []string{"alex", "dana", "kim"}, Project: "p", Share: &ShareInfo{Type: "checkpoint"}, Packet: packet("Billing")})
	for _, work := range []*Msg{cp, plan, theirs, mine, own} {
		id := work.Env.ID
		if work == plan {
			id = api
		}
		box := map[bool]string{true: "s", false: "i"}
		about := func(from, to string, k Kind, re, text string) *Msg {
			return msg(from, k, Envelope{To: []string{to}, Re: re, Thread: work.Env.Thread, Body: text})
		}
		q1 := about("renyi", "alex", Question, id, "Which file, Alex?")
		a1 := about("alex", "renyi", Answer, q1.Env.ID, "It is retry.go")
		q2 := about("renyi", "dana", Question, id, "Is Alex up to this?")
		a2 := about("dana", "renyi", Answer, q2.Env.ID, "I doubt it")
		f := &fakeServer{}
		for _, m := range []*Msg{work, q1, a1, q2, a2} {
			f.own = append(f.own, stored(&m.Env, box[m.From == "renyi"]))
		}
		e, _, err := renyi(t, f).handoff(t.Context(), "kim", rest, "", false, id, false, From{})
		if err != nil {
			t.Fatal(err)
		}
		hasNot(t, e.Render(), "Is Alex up to this", "I doubt it")
		if work == own { // Alex has no more to do with it than anyone else
			hasNot(t, e.Render(), "Which file", "retry.go")
		} else {
			has(t, e.Render(), "Which file, Alex?", "It is retry.go")
		}
	}
}

func TestWhatWasTakenBackCanBeAskedAgain(t *testing.T) {
	f := &fakeServer{}
	b := renyi(t, f)
	for range 2 {
		q, _, err := b.ask(t.Context(), question{to: "alex", text: "Which port?"}, From{})
		if err != nil {
			t.Fatal(err)
		}
		must[*Envelope](t)(b.withdraw(t.Context(), q.ID, "", From{}))
		h, _, err := b.handoff(t.Context(), "alex", rest, "", false, "none", false, From{})
		if err != nil {
			t.Fatal(err)
		}
		must[*Envelope](t)(b.withdraw(t.Context(), h.ID, "", From{}))
	}
	same(t, len(f.sent), 8, "each time it goes out")
}

func TestNobodyHearsOfAClaimThatWasRefused(t *testing.T) {
	theirs := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")})
	mine := msg("renyi", Handoff, Envelope{To: []string{"alex"}, Packet: packet("Cron")})
	b := renyi(t, &fakeServer{own: []map[string]any{stored(&theirs.Env, "i"), stored(&mine.Env, "s")}})
	b.claims = func(id, _ string, _ bool) error { t.Error("the hub was told of", id); return nil }
	secret := "with ghp_" + strings.Repeat("a1B2", 9)
	if _, _, err := b.claim(t.Context(), theirs.Env.ID, "alex", secret, From{}); err == nil {
		t.Error("it went out")
	}
	if _, err := b.withdraw(t.Context(), mine.Env.ID, secret, From{}); err == nil {
		t.Error("it went out")
	}
}

func TestNobodySaysThatWorkIsNewWithoutLooking(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")})
	f := &fakeServer{own: []map[string]any{stored(&h.Env, "i")}}
	b := renyi(t, f)
	for _, first := range []string{"none", ""} {
		b.offered = map[string]bool{}
		_, _, err := b.handoff(t.Context(), "dana", rest, "", false, first, false, From{})
		has(t, fmt.Sprint(err), "Nothing was sent yet", h.Env.ID)
		if _, _, err := b.handoff(t.Context(), "dana", rest, "", false, "none", false, From{}); err != nil {
			t.Error("the second time it is an answer:", err)
		}
	}
	if _, _, err := b.handoff(t.Context(), "dana", Packet{Title: "Other", Intent: "i", Context: "c"}, "", false, "none", false, From{}); err != nil {
		t.Error("and it need not be repeated:", err)
	}
}

func TestFilesThatDoNotFitAreNamed(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: &Packet{Title: "Retry", Stops: []Stop{{Stop: "Do not restart it"}}}})
	f := &fakeServer{own: []map[string]any{stored(&h.Env, "i", File{Name: "a.zip", Size: 12 << 20, BlobID: "a"}, File{Name: "b.zip", Size: 12 << 20, BlobID: "b"})}}
	e, _, err := renyi(t, f).handoff(t.Context(), "dana", rest, "", false, h.Env.ID, false, From{})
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
	if _, _, err := b.claim(t.Context(), h.Env.ID, "alex", "I take it", From{}); err != nil {
		t.Fatal(err)
	}
	same(t, f.to, [][]string{{"alex"}, {"alex"}})
	// A question to someone else about it does not let them in on the rest.
	h2 := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Another")})
	f = &fakeServer{own: []map[string]any{stored(&h2.Env, "i")}}
	b = renyi(t, f)
	if _, _, err := b.ask(t.Context(), question{to: "dana", about: h2.Env.ID, text: "Do you know this code?"}, From{}); err != nil {
		t.Fatal(err)
	}
	must[*Board](t)(b.review(t.Context(), h2.Env.ID, "comment", "For Alex only", From{}))
	if _, _, err := b.claim(t.Context(), h2.Env.ID, "alex", "I take it", From{}); err != nil {
		t.Fatal(err)
	}
	same(t, f.to, [][]string{{"dana"}, {"alex"}, {"alex"}})
	// And what the two of them said does not go along when the work is passed on.
	e, _, err := b.handoff(t.Context(), "kim", rest, "", false, h2.Env.ID, false, From{})
	if err != nil {
		t.Fatal(err)
	}
	has(t, e.Render(), "For Alex only")
	hasNot(t, e.Render(), "Do you know this code?")
}

func TestWhatIsAddedGoesOnlyToWhoItWasBetween(t *testing.T) {
	shared := msg("alex", Share, Envelope{Project: "p", To: []string{"renyi", "dana", "kim"}, Share: &ShareInfo{Type: "research"}, Packet: packet("Findings")})
	plan := msg("dana", Assign, Envelope{Project: "p", To: []string{"renyi", "alex", "kim"}, Tasks: []Task{{ID: api, Title: "API", Owner: "alex", Reviewer: "kim"}}})
	mine := msg("renyi", Share, Envelope{Project: "p", To: []string{"alex", "dana", "kim"}, Share: &ShareInfo{Type: "research"}, Packet: packet("My findings")})
	// Alex asked something about Renyi's work, and Renyi answered.
	asked := msg("alex", Question, Envelope{To: []string{"renyi"}, Project: "p", Re: mine.Env.ID, Thread: mine.Env.ID, Body: "Is this certain?"})
	answered := msg("renyi", Answer, Envelope{To: []string{"alex"}, Project: "p", Re: asked.Env.ID, Thread: mine.Env.ID, Body: "Between us: no."})
	all := []map[string]any{stored(&shared.Env, "i"), stored(&plan.Env, "i"), stored(&mine.Env, "s"), stored(&asked.Env, "i"), stored(&answered.Env, "s")}
	b := renyi(t, &fakeServer{record: all[:3:3], own: all})
	to := func(id string) []string {
		return must[*Envelope](t)(b.reply(t.Context(), id, "One more thing about "+id, nil, From{})).To
	}
	for _, about := range []string{shared.Env.ID, api} {
		q, _, err := b.ask(t.Context(), question{to: "dana", about: about, text: "Just between us: is Alex up to this?"}, From{})
		if err != nil {
			t.Fatal(err)
		}
		same(t, to(q.ID), []string{"dana"}, "added to a question about "+about)
	}
	same(t, to(answered.Env.ID), []string{"alex"}, "added to an answer")
	same(t, to(mine.Env.ID), []string{"alex", "dana", "kim"}, "what I shared with everyone")
	same(t, to(api), []string{"alex", "dana", "kim"}, "a task, in front of its project")
}

func TestANoAndAnythingTakenBackIsTold(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")})
	q := msg("dana", Question, Envelope{To: []string{"renyi"}, Body: "Lunch?"})
	f := &fakeServer{own: []map[string]any{stored(&h.Env, "i"), stored(&q.Env, "i")}}
	b := renyi(t, f)
	fails := func(e *Envelope, err error) string {
		if t.Helper(); err == nil {
			t.Error("it went out:", e)
		}
		return fmt.Sprint(err)
	}
	has(t, fails(b.decline(t.Context(), q.Env.ID, "", nil, From{})), "Only a handoff")
	has(t, fails(b.withdraw(t.Context(), h.Env.ID, "", From{})), "Only who sent this")
	no := must[*Envelope](t)(b.decline(t.Context(), h.Env.ID, " ", nil, From{}))
	same(t, []any{no.Kind, no.Closes, no.Body, no.To[0]}, []any{Note, Declined, "I cannot take this.", "alex"})
	has(t, fails(b.decline(t.Context(), h.Env.ID, "Again", nil, From{})), "does not wait for you")

	mine, _, err := b.handoff(t.Context(), "dana", rest, "", false, "none", false, From{})
	if err != nil {
		t.Fatal(err)
	}
	back := must[*Envelope](t)(b.withdraw(t.Context(), mine.ID, "Kim did it already.", From{}))
	same(t, []any{back.Kind, back.Closes, back.Body, back.To[0]}, []any{Note, Withdrawn, "Kim did it already.", "dana"})
	has(t, fails(b.withdraw(t.Context(), mine.ID, "", From{})), "already took this back")
	same(t, len(must[*Board](t)(b.Board(t.Context())).waiting("renyi").Sent), 0)

	// Too late: Dana has it, and Alex answered.
	mine2, _, _ := b.handoff(t.Context(), "dana", Packet{Title: "Second", Intent: "i", Context: "c"}, "", false, "none", false, From{})
	ask, _, _ := b.ask(t.Context(), question{to: "alex", text: "Which port?"}, From{})
	took, said := msg("dana", Claim, Envelope{To: []string{"renyi"}, Re: mine2.ID}), msg("alex", Answer, Envelope{To: []string{"renyi"}, Re: ask.ID, Body: "7460"})
	f.mu.Lock()
	f.own = append(f.own, stored(&took.Env, "i"), stored(&said.Env, "i"))
	f.mu.Unlock()
	has(t, fails(b.withdraw(t.Context(), mine2.ID, "", From{})), "dana already picked this up")
	has(t, fails(b.withdraw(t.Context(), ask.ID, "", From{})), "answered already")
}

func TestTellingSomeoneLeavesNothingWaiting(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")})
	f := &fakeServer{own: []map[string]any{stored(&h.Env, "i")}}
	b := renyi(t, f)
	e := must[*Envelope](t)(b.tell(t.Context(), []string{"Dana", "Kim", "dana"}, "", "It is live.", h.Env.ID, From{}))
	same(t, []any{e.Kind, e.To, e.Re}, []any{Note, []string{"dana", "kim"}, h.Env.ID})
	e = must[*Envelope](t)(b.tell(t.Context(), []string{"Everyone"}, "", "The server moves tonight.", "", From{}))
	same(t, []any{e.To, e.Mentions}, []any{[]string{"alex", "dana", "kim"}, []string{"alex", "dana", "kim"}}, "meant for each of them")
	must[string](t)(b.Begin(t.Context(), "Check out", []string{"alex", "dana", "kim"}))
	e = must[*Envelope](t)(b.tell(t.Context(), []string{"everyone"}, "Check out", "It is live.", "", From{}))
	same(t, []any{e.In, e.Mentions}, []any{f.rooms[0].ID, []string{"alex", "dana", "kim"}})
	board := must[*Board](t)(b.Board(t.Context()))
	same(t, []int{len(board.waiting("renyi").Sent), len(board.waiting("renyi").Handoffs)}, []int{0, 1})
	for _, who := range [][]string{{"renyi"}, {}, {"nobody"}} {
		if _, err := b.tell(t.Context(), who, "", "Hello!", "", From{}); err == nil {
			t.Error("it went to", who)
		}
	}
	// They hear of it once, and it is news until they read it.
	n := msg("renyi", Note, Envelope{To: []string{"dana"}, Body: "Good morning"})
	n.ReceivedAt = time.Now().Add(-5 * 24 * time.Hour).UTC().Format(time.RFC3339)
	w := as("dana", n).waiting("dana")
	same(t, []int{len(as("dana", n).Rings("dana", team)), len(w.Updates), len(w.Questions)}, []int{1, 1, 0})
	// Also when it went to everyone, from this version or from one that did not say whom it is meant for.
	for _, n := range []*Msg{msg("renyi", Note, *e), msg("renyi", Note, Envelope{To: []string{"alex", "dana", "kim"}, Body: "The server moves tonight."})} {
		same(t, []int{len(as("dana", n).Rings("dana", team)), len(as("dana", n).waiting("dana").Updates)}, []int{1, 1})
	}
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
