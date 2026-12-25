package client

import (
	"slices"
	"strings"
	"testing"

	. "github.com/reny1cao/baton/internal/wire"
)

// talks is what a person's list says: which conversations there are, and how much is in each.
func talks(b *Board, me string, t *Team) map[string]int {
	out := map[string]int{}
	for _, x := range b.Talks(me, t) {
		out[x.ID] = len(x.Msgs)
	}
	return out
}

func TestWhatWasPrivateStaysPrivate(t *testing.T) {
	to := func(u ...string) []string { return u }
	for _, c := range []struct {
		what string
		m    *Msg
		want string // where dana finds it
	}{
		{"one to one", msg("alex", Note, Envelope{To: to("dana"), Body: "x"}), "alex"},
		{"a handoff says its project, and is still between two", msg("alex", Handoff, Envelope{To: to("dana"), Project: "p", Packet: packet("x")}), "alex"},
		{"a question from an old version", msg("alex", Question, Envelope{To: to("dana"), Project: "p", Body: "x"}), "alex"},
		{"a reply to a private one, from an old version", msg("alex", Review, Envelope{To: to("dana"), Re: "h-aaaaaaaa", Project: "p", Verdict: "comment", Body: "x"}), "alex"},
		{"what everyone got", msg("alex", Note, Envelope{Body: "x"}), TeamTalk},
		{"in a project", msg("alex", Note, Envelope{In: Everyone, Project: "p", Body: "x"}), "p/p"},
		{"shared, from an old version", msg("alex", Share, Envelope{Project: "p", Packet: packet("x")}), "p/p"},
		{"it says that it is in a conversation that nobody opened", msg("alex", Note, Envelope{To: to("dana"), In: "n-aaaaaaaa", Body: "x"}), "alex"},
		{"it says that it is for somebody else", msg("alex", Note, Envelope{To: to("renyi"), Body: "x"}), "alex"},
		{"not from this team", &Msg{Address: "eve@example.com", Env: Envelope{ID: "m-aaaaaaaa", In: Everyone, Project: "p", To: to("dana")}}, "eve@example.com"},
	} {
		same(t, as("dana", c.m).TalkOf(c.m, "dana", team), c.want, c.what)
	}
}

func TestATeamOfTwoHasPrivateConversationsToo(t *testing.T) {
	two := &Team{Name: "T", Members: team.Members[:2]}
	note := msg("alex", Note, Envelope{To: []string{"renyi"}, Body: "x"})
	same(t, as("renyi", note).TalkOf(note, "renyi", two), "alex")
	all := msg("alex", Note, Envelope{To: []string{"renyi"}, In: Everyone, Body: "x"})
	same(t, as("renyi", all).TalkOf(all, "renyi", two), TeamTalk)
}

func TestAFewPeopleHaveAConversation(t *testing.T) {
	four := &Team{Name: "T", Members: append(slices.Clone(team.Members), Member{User: "kim", Name: "Kim"})}
	open := msg("renyi", Note, Envelope{ID: "n-aaaaaaaa", In: "n-aaaaaaaa", Project: "pricing", To: []string{"dana"}, Opens: &Opening{Name: "Pricing", People: []string{"dana", "renyi"}}})
	in := func(from, id string) *Msg {
		return msg(from, Note, Envelope{In: id, Project: "pricing", To: []string{"dana"}, Body: "x"})
	}
	b := as("dana", open, in("renyi", open.Env.ID), in("alex", open.Env.ID))
	same(t, talks(b, "dana", four), map[string]int{open.Env.ID: 1, "alex": 1}, "whoever is not in it cannot write there")
	same(t, b.Talks("dana", four)[0].Name, "Pricing")
	same(t, talks(as("alex", open), "alex", four), map[string]int{"renyi": 0}, "and does not find it")
	// Some of the team, without a name.
	few := msg("kim", Note, Envelope{To: []string{"dana", "renyi"}, Body: "x"})
	same(t, talks(as("dana", few), "dana", four), map[string]int{"g/dana,kim,renyi": 1})
	same(t, as("dana", few).Talks("dana", four)[0].Title(four, "dana", English), "Kim, Renyi")
}

func TestWhatWasTakenBackIsGone(t *testing.T) {
	said := msg("alex", Note, Envelope{In: Everyone, Project: "p", Body: "The password is hunter2"})
	back := msg("alex", Note, Envelope{In: Everyone, Project: "p", Re: said.Env.ID, Closes: Withdrawn, Body: "This was taken back."})
	forged := msg("renyi", Note, Envelope{In: Everyone, Project: "p", Re: said.Env.ID, Closes: Withdrawn, Body: "This was taken back."})
	b := as("dana", said, back)
	same(t, len(b.Search("hunter2")), 0)
	same(t, talks(b, "dana", team), map[string]int{"p/p": 1}, "that something was there can be seen")
	same(t, len(b.waiting("dana").Updates), 0)
	same(t, len(as("dana", said, forged).Search("hunter2")), 1, "only its sender can")
	// A task is not undone by taking back the words.
	a := assigned()
	b = as("dana", a, msg("renyi", Note, Envelope{Project: "p", Re: a.Env.ID, Closes: Withdrawn}))
	same(t, b.Tasks[api].Title, "API")
	same(t, b.Blank(b.ByID[a.Env.ID]), false)
}

func TestSayingSomething(t *testing.T) {
	q := msg("alex", Question, Envelope{To: []string{"renyi"}, Project: "p", Body: "Which port?"})
	h := msg("dana", Handoff, Envelope{To: []string{"renyi"}, Packet: packet("Retry")})
	open := msg("dana", Note, Envelope{ID: "n-bbbbbbbb", In: "n-bbbbbbbb", Project: "pricing", To: []string{"renyi", "kim"}, Opens: &Opening{Name: "Pricing", People: []string{"dana", "kim", "renyi"}}})
	f := &fakeServer{own: []map[string]any{stored(&q.Env, "i"), stored(&h.Env, "i"), stored(&open.Env, "i")}}
	b := renyi(t, f)
	say := func(s Said) *Envelope {
		t.Helper()
		if s.ID == "" {
			s.ID = NewID(Note)
		}
		return must[*Envelope](t)(b.Say(t.Context(), s))
	}
	last := func() []string { return f.to[len(f.to)-1] }

	// What they quote is what they answer. Without that nothing is guessed.
	e := say(Said{Talk: "alex", Text: "One moment"})
	same(t, []any{e.Kind, e.Re, e.Quote, e.To, last()}, []any{Note, "", false, []string{"alex"}, []string{"alex"}})
	e = say(Said{Talk: "alex", Text: "7460", Re: q.Env.ID})
	same(t, []any{e.Kind, e.Re, e.Quote}, []any{Answer, q.Env.ID, true})

	// The page tries again when it did not hear whether it arrived.
	n := len(f.sent)
	again := Said{ID: "n-cccccccc", Talk: "alex", Text: "Once"}
	say(again)
	say(again)
	same(t, len(f.sent), n+1)

	// Everyone in a project, with one who is meant.
	e = say(Said{Talk: "p/p", Text: "@Dana look", Names: []string{"dana", "eve"}})
	same(t, []any{e.In, e.Project, e.To, e.Mentions}, []any{Everyone, "p", []string{"alex", "dana", "kim"}, []string{"dana"}})
	has(t, last()[len(last())-1], recordUser)

	// A few people, and nobody else.
	e = say(Said{Talk: open.Env.ID, Text: "x"})
	same(t, []any{e.In, e.To, last()}, []any{open.Env.ID, []string{"dana", "kim"}, []string{"dana", "kim"}})
	// A quote from another conversation does not come along.
	e = say(Said{Talk: "p/p", Text: "x", Re: q.Env.ID})
	same(t, e.Re, "")

	for _, s := range []Said{{ID: "x", Talk: "alex", Text: "x"}, {ID: "n-eeeeeeee", Talk: "alex", Text: " "}, {ID: "n-eeeeeeee", Talk: "nobody", Text: "x"}, {ID: "n-eeeeeeee", Talk: "n-zzzzzzzz", Text: "x"}, {ID: "n-eeeeeeee", Talk: "alex", Text: "key AKIAIOSFODNN7EXAMPLE and ghp_abcdefghijklmnopqrstuvwxyz0123456789"}} {
		if _, err := b.Say(t.Context(), s); err == nil {
			t.Error("this went out:", s)
		}
	}
}

// People do not quote in a chat of two. What they wrote after a question of an AI may be the
// answer, and may be about lunch: whoever asked gets to see it, and nothing counts as a yes.
func TestWordsAfterAQuestion(t *testing.T) {
	ai := &Origin{Ref: "r1", Client: "codex"}
	drop := msg("renyi", Question, Envelope{To: []string{"dana"}, Body: "May I drop the old table?", Origin: ai})
	color := msg("renyi", Question, Envelope{To: []string{"dana"}, Body: "Blue or red?", Origin: ai})
	lunch := msg("renyi", Note, Envelope{To: []string{"dana"}, Body: "Noodles?"})
	said := func(body string) *Msg { return msg("dana", Note, Envelope{To: []string{"renyi"}, Body: body}) }
	texts := func(m []*Msg) []string { return each(m, func(m *Msg) string { return m.Env.Body }) }

	b := as("renyi", drop, color, lunch, said("One moment"), said("OK"))
	same(t, len(b.waiting("renyi").Sent), 2, "both still wait")
	same(t, texts(b.since(drop, "renyi", team)), []string{"One moment", "OK"})
	same(t, texts(b.since(color, "renyi", team)), []string{"One moment", "OK"}, "each of them is shown all of it")
	text := team.waiting(b, b.waiting("renyi"), "renyi")
	same(t, strings.Count(text, `Dana wrote in the same chat since: "OK"`), 2, text)
	has(t, text, mayAnswer)
	same(t, strings.Contains(text, "Other news"), false, "and not once more: "+text)
	has(t, team.thread(b, drop.Env.ID, "renyi"), "One moment")

	// Their own AI knows as well that they said something.
	d := as("dana", drop, said("OK"))
	has(t, team.waiting(d, d.waiting("dana"), "dana"), `the user wrote in the same chat since: "OK"`)

	// What answers another one, was said by an AI, by somebody else or somewhere else is not among it.
	answer := msg("dana", Answer, Envelope{To: []string{"renyi"}, Re: color.Env.ID, Body: "Red", Quote: true})
	other := msg("dana", Note, Envelope{To: []string{"renyi"}, Body: "Done", Origin: &Origin{Ref: "r2", Client: "cursor"}})
	group := msg("dana", Note, Envelope{In: Everyone, Project: "p", Body: "Hi all"})
	b = as("renyi", drop, color, answer, other, group, msg("alex", Note, Envelope{To: []string{"renyi"}, Body: "Yes"}))
	same(t, len(b.since(drop, "renyi", team)), 0)
	same(t, texts(b.waiting("renyi").Sent), []string{"May I drop the old table?"})

	// An answer that they saw on their phone is still news to their AI.
	answer.Seen = true
	same(t, texts(as("renyi", color, answer).waiting("renyi").Known), []string{"Red"})
	answer.Heard = true
	same(t, len(as("renyi", color, answer).waiting("renyi").Known), 0)

	// It is off the list once the AI says that it is dealt with.
	drop.Done = true
	same(t, len(as("renyi", drop).waiting("renyi").Sent), 0)
}

func TestAProjectIsStartedOnce(t *testing.T) {
	f := &fakeServer{}
	b := renyi(t, f)
	all := must[string](t)(b.Begin(t.Context(), "Check out", []string{"alex", "dana", "kim"}))
	same(t, all, "p/check-out")
	same(t, must[*Board](t)(b.Board(t.Context())).Called("check-out"), "Check out")
	few := must[string](t)(b.Begin(t.Context(), "Pricing", []string{"dana"}))
	same(t, f.to[len(f.to)-1], []string{"dana"}, "nobody else hears that it is there")
	same(t, must[*Board](t)(b.Board(t.Context())).group("pricing", "renyi"), few)
	for _, name := range []string{"check out", "Pricing", " "} {
		if _, err := b.Begin(t.Context(), name, []string{"alex"}); err == nil {
			t.Error("started again:", name)
		}
	}
}

func TestTakingBackWhatWasSaid(t *testing.T) {
	a := assigned(Task{ID: api, Title: "API", Owner: "alex"})
	theirs := msg("alex", Note, Envelope{To: []string{"renyi"}, Body: "x"})
	f := &fakeServer{own: []map[string]any{stored(&a.Env, "s"), stored(&theirs.Env, "i")}}
	b := renyi(t, f)
	mine := must[*Envelope](t)(b.Say(t.Context(), Said{ID: NewID(Note), Talk: "p/p", Text: "Oops"}))
	back := must[*Envelope](t)(b.Unsay(t.Context(), mine.ID))
	same(t, []any{back.Closes, back.Re, back.In, back.To}, []any{Withdrawn, mine.ID, Everyone, mine.To}, "everyone who got it hears of it")
	same(t, must[*Envelope](t)(b.Unsay(t.Context(), mine.ID)).ID, back.ID, "once")
	for _, id := range []string{a.Env.ID, theirs.Env.ID, "n-zzzzzzzz"} {
		if _, err := b.Unsay(t.Context(), id); err == nil {
			t.Error("taken back:", id)
		}
	}
}

func TestInAGroupOnlyWhoIsMeantHasSomethingToDo(t *testing.T) {
	f := &fakeServer{}
	b := renyi(t, f)
	e, _, err := b.handoff(t.Context(), "dana", rest, "Check out", true, "none", From{})
	if err != nil {
		t.Fatal(err)
	}
	same(t, []any{e.To, e.Cc, e.In, e.Project}, []any{[]string{"dana"}, []string{"alex", "kim"}, Everyone, "check-out"})
	same(t, f.to[len(f.to)-1], []string{"dana", "alex", "kim", recordUser})
	if _, _, err := b.handoff(t.Context(), "dana", rest, "", true, "none", From{}); err == nil || !strings.Contains(err.Error(), "which project") {
		t.Error(err)
	}
	e, _, err = b.handoff(t.Context(), "dana", rest, "Check out", false, "none", From{})
	same(t, []any{err, e.To, e.Cc, e.In}, []any{nil, []string{"dana"}, []string(nil), ""}, "private unless it says so")
	e = must[*Envelope](t)(b.tell(t.Context(), nil, "Check out", "It is live.", "", From{}))
	same(t, []any{e.In, len(e.To), len(e.Mentions)}, []any{Everyone, 3, 0})
}
