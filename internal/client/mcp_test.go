package client

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	. "github.com/reny1cao/baton/internal/wire"
)

// What an AI tool gets to see, through the tools themselves.

type use func(name string, with map[string]any) string

// agent is an AI tool of this person.
func agent(t *testing.T, b *Baton) use {
	t.Helper()
	to := mcp.NewServer(&mcp.Implementation{Name: "baton", Version: "x"}, nil)
	(&server{baton: b}).addTools(to)
	here, there := mcp.NewInMemoryTransports()
	if _, err := to.Connect(t.Context(), here, nil); err != nil {
		t.Fatal(err)
	}
	tool, err := mcp.NewClient(&mcp.Implementation{Name: "cursor", Version: "1"}, nil).Connect(t.Context(), there, nil)
	if err != nil {
		t.Fatal(err)
	}
	return func(name string, with map[string]any) string {
		t.Helper()
		if with == nil {
			with = map[string]any{}
		}
		r, err := tool.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: with})
		if err != nil {
			t.Fatal(err)
		}
		out := r.Content[0].(*mcp.TextContent).Text
		if r.IsError {
			return "refused: " + out
		}
		return out
	}
}

type args = map[string]any

func TestAProjectDoesNotSwallowWhatItDoesNotShow(t *testing.T) {
	shared := msg("alex", Share, Envelope{Project: "checkout", Share: &ShareInfo{Type: "research"}, Packet: packet("Findings")})
	q := msg("renyi", Question, Envelope{To: []string{"alex"}, Project: "checkout", Re: shared.Env.ID, Thread: shared.Env.ID, Body: "Which port?"})
	a := msg("alex", Answer, Envelope{To: []string{"renyi"}, Project: "checkout", Re: q.Env.ID, Thread: shared.Env.ID, Body: "It is 7460."})
	n := msg("dana", Note, Envelope{To: []string{"renyi"}, Project: "checkout", Re: shared.Env.ID, Thread: shared.Env.ID, Body: "Stop using this."})
	plan := msg("alex", Assign, Envelope{Project: "checkout", Tasks: []Task{{ID: api, Title: "API", Owner: "dana", Reviewer: "renyi"}}})
	started := msg("dana", TaskUpdate, Envelope{Project: "checkout", Re: api, Status: "in_progress"})
	stuck := msg("dana", TaskUpdate, Envelope{Project: "checkout", Re: api, Status: "blocked", Body: "No key for the vendor."})
	f := &fakeServer{own: []map[string]any{stored(&shared.Env, "i"), stored(&q.Env, "s"), stored(&a.Env, "i"), stored(&n.Env, "i"), stored(&plan.Env, "i"), stored(&started.Env, "i"), stored(&stuck.Env, "i")}}
	call := agent(t, renyi(t, f))
	hasNot(t, call("project", args{"name": "checkout"}), "7460", "Stop using this", "No key for the vendor")
	box := call("inbox", nil)
	has(t, box, a.Env.ID, n.Env.ID, stuck.Env.ID)
	hasNot(t, box, shared.Env.ID, started.Env.ID)
	// Opening the conversation does show them.
	has(t, call("read", args{"id": q.Env.ID}), "7460", "Stop using this")
	hasNot(t, call("inbox", nil), a.Env.ID, n.Env.ID)
	has(t, call("read", args{"id": api}), "No key for the vendor")
	hasNot(t, call("inbox", nil), stuck.Env.ID)

	// Of a large project there are only titles to see.
	big := msg("alex", Share, Envelope{Project: "big", Share: &ShareInfo{Type: "research"}, Packet: &Packet{Title: "Measurements", Context: strings.Repeat("a long table ", fullSize/12)}})
	call = agent(t, renyi(t, &fakeServer{own: []map[string]any{stored(&big.Env, "i")}}))
	has(t, call("project", args{"name": "big"}), "listed by title")
	has(t, call("inbox", nil), big.Env.ID)
}

func TestWhatCouldNotBeOpenedIsNotRead(t *testing.T) {
	n := msg("alex", Note, Envelope{To: []string{"renyi"}, Body: "See the file."})
	call := agent(t, renyi(t, &fakeServer{own: []map[string]any{stored(&n.Env, "i", File{Name: "a.txt", Size: 7, BlobID: "lost"})}}))
	has(t, call("read", args{"id": n.Env.ID, "save_files": true}), "refused: ")
	has(t, call("inbox", nil), n.Env.ID)
	call("read", args{"id": n.Env.ID})
	hasNot(t, call("inbox", nil), n.Env.ID)
}

func TestAHandoffLeavesTheInboxOnceItIsTakenOrDeclined(t *testing.T) {
	one, two := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")}), msg("dana", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Invoices")})
	call := agent(t, renyi(t, &fakeServer{own: []map[string]any{stored(&one.Env, "i"), stored(&two.Env, "i")}}))
	// Picked up at once, without opening it first.
	has(t, call("pick_up", args{"person": "alex", "claim": one.Env.ID, "understood": "Lose none"}), "has it now")
	has(t, call("inbox", nil), "not picked up yet:\n- "+two.Env.ID)
	hasNot(t, call("inbox", nil), one.Env.ID)
	has(t, call("reply", args{"id": two.Env.ID, "body": "I will look at it tomorrow."}), "Sent to Dana", "stays in the user's inbox", "decline: true")
	has(t, call("inbox", nil), two.Env.ID)
	has(t, call("reply", args{"id": two.Env.ID, "body": "No time after all.", "decline": true}), "Dana was told")
	same(t, call("inbox", nil), "Nothing is waiting for you.")
}

func TestPassingWorkOnSaysThatItsSenderStillWaits(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")})
	call := agent(t, renyi(t, &fakeServer{own: []map[string]any{stored(&h.Env, "i")}}))
	has(t, call("handoff", args{"to": "dana", "title": "Webhooks", "intent": "i", "context": "c", "continues": h.Env.ID}), "Alex still sees "+h.Env.ID+" as waiting for the user", "was not told about Dana")
}

func TestNewsThatDoesNotFitIsCounted(t *testing.T) {
	var own []map[string]any
	for i := range 25 {
		own = append(own, stored(&msg("alex", Note, Envelope{To: []string{"renyi"}, Body: fmt.Sprintf("News number %d.", i)}).Env, "i"))
	}
	box := agent(t, renyi(t, &fakeServer{own: own}))("inbox", nil)
	has(t, box, "the last 20 of 25", "number 24")
	hasNot(t, box, "number 4.")
}

func TestTellAndWithdraw(t *testing.T) {
	f := &fakeServer{}
	call := agent(t, renyi(t, f))
	has(t, call("tell", args{"to": []string{"everyone"}, "message": "It is live."}), "Sent to Alex, Dana, Kim (n-")
	same(t, call("inbox", nil), "Nothing is waiting for you.")
	call("ask", args{"to": "alex", "question": "Which port?"})
	id := f.sent[len(f.sent)-1].ID
	has(t, call("inbox", nil), id)
	has(t, call("withdraw", args{"id": id}), "Taken back. Alex was told")
	same(t, call("inbox", nil), "Nothing is waiting for you.")
	if last := f.sent[len(f.sent)-1]; last.Body != "This is no longer needed." || !slices.Equal(last.To, []string{"alex"}) {
		t.Error(last)
	}
}

func TestANoKeepsWhatCameWithIt(t *testing.T) {
	h := msg("alex", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Webhooks")})
	f := &fakeServer{own: []map[string]any{stored(&h.Env, "i")}}
	file := filepath.Join(t.TempDir(), "trace.txt")
	_ = os.WriteFile(file, []byte("seven timeouts"), 0o600)
	call := agent(t, renyi(t, f))
	has(t, call("reply", args{"id": h.Env.ID, "body": "Not mine", "decline": true, "evidence": []args{{"claim": "Dana wrote this", "source": "git blame"}}, "files": []string{file}}), "will not take it")
	same(t, f.sent[0].Closes, Declined)
	has(t, f.sent[0].Render(), "Not mine", "Dana wrote this", "git blame")
	same(t, f.uploads, 1)
}

func TestAProjectDoesNotSwallowHowAReviewIsJudged(t *testing.T) {
	plan := func(owner, reviewer string) *Msg {
		return msg("alex", Assign, Envelope{Project: "p", To: []string{"renyi", "dana", "kim"}, Tasks: []Task{{ID: api, Title: "API", Owner: owner, Reviewer: reviewer, Acceptance: "No request is lost"}}})
	}
	mine, others := plan("dana", "renyi"), plan("dana", "kim")
	for m, waits := range map[*Msg]bool{mine: true, others: false} {
		b := as("renyi", m)
		_, read := team.project(b, b.Projects["p"], "renyi")
		same(t, slices.Contains(read, b.Msgs[0]), !waits)
	}
}

func TestReadSaysWhoItWasBetween(t *testing.T) {
	q := msg("renyi", Question, Envelope{To: []string{"dana"}, Body: "Lunch?"})
	s := msg("alex", Share, Envelope{Project: "p", To: []string{"renyi", "dana", "kim"}, Share: &ShareInfo{Type: "research"}, Packet: packet("Findings")})
	call := agent(t, renyi(t, &fakeServer{own: []map[string]any{stored(&q.Env, "s"), stored(&s.Env, "i")}}))
	has(t, call("read", args{"id": q.Env.ID}), "| from you to Dana |")
	has(t, call("read", args{"id": s.Env.ID}), "| from Alex |")
}

// Dana was a moment faster than the user, who still thinks that it is Alex's.
func TestWorkIsTakenOnlyFromWhoTheUserNamed(t *testing.T) {
	plan := msg("alex", Assign, Envelope{Project: "p", To: []string{"renyi", "dana", "kim"}, Tasks: []Task{{ID: api, Title: "API", Owner: "alex", Reviewer: "kim"}}})
	dana := msg("dana", Claim, Envelope{Project: "p", To: []string{"renyi", "alex", "kim"}, Re: api, Body: "All of it"})
	f := &fakeServer{own: []map[string]any{stored(&plan.Env, "i"), stored(&dana.Env, "i")}}
	b := renyi(t, f)
	told := 0
	b.claims = func(string, string, bool) error { told++; return nil }
	call := agent(t, b)
	take := func(person string) string {
		return call("pick_up", args{"person": person, "claim": api, "understood": "All of it"})
	}
	has(t, take("alex"), "refused: ", "API is with dana now, not with alex", "Nothing was claimed")
	same(t, []int{told, len(f.sent)}, []int{0, 0}, "nobody hears of it")
	has(t, take("dana"), "It is now the user's task")
	same(t, []int{told, len(f.sent)}, []int{1, 1}, "on purpose it works")
}
