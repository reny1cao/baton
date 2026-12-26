package client

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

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

	since := func(b *Board, q *Msg) []string { return texts(b.since(q, "renyi", team, 10).Words) }

	b := as("renyi", drop, color, lunch, said("One moment"), said("OK"))
	same(t, len(b.waiting("renyi").Sent), 2, "both still wait")
	same(t, since(b, drop), []string{"Blue or red?", "Noodles?", "One moment", "OK"}, "with what the OK may belong to")
	same(t, since(b, color), []string{"Noodles?", "One moment", "OK"}, "each of them is shown all of it")
	same(t, texts(b.since(color, "renyi", team, 10).Also), []string{"May I drop the old table?"}, "also what was asked before it")
	text := team.waiting(b, b.waiting("renyi"), "renyi")
	same(t, strings.Count(text, `Dana wrote in the same chat since: "OK"`), 2, text)
	same(t, strings.Count(text, `the user wrote in the same chat since: "Noodles?"`), 2, text)
	has(t, text, mayAnswer)
	same(t, strings.Contains(text, "Other news"), false, "and not once more: "+text)
	has(t, team.thread(b, drop.Env.ID, "renyi"), "One moment")

	// Not all of a long talk, and it says so.
	long := []*Msg{drop}
	for range 14 {
		long = append(long, said("Hm"))
	}
	b = as("renyi", long...)
	has(t, team.waiting(b, b.waiting("renyi"), "renyi"), "4 earlier message(s) since are in read("+drop.Env.ID+")")
	same(t, strings.Count(team.thread(b, drop.Env.ID, "renyi"), "### n-"), 14)

	// Their own AI knows as well that they said something.
	d := as("dana", drop, said("OK"))
	text = team.waiting(d, d.waiting("dana"), "dana")
	has(t, text, `the user wrote in the same chat since: "OK"`)
	has(t, text, mayBeDone)
	same(t, strings.Contains(text, mayAnswer), false)
	same(t, team.after(as("renyi", drop, lunch), drop, "renyi", 10), "", "what only the user said is no news")

	// Also what their AI wrote, or what quotes something else that the user said. Not what
	// answers another question, or was said to somebody else, by somebody else or somewhere else.
	answer := msg("dana", Answer, Envelope{To: []string{"renyi"}, Re: color.Env.ID, Body: "Red", Quote: true})
	other := msg("dana", Note, Envelope{To: []string{"renyi"}, Body: "Go ahead", Origin: &Origin{Ref: "r2", Client: "cursor"}})
	quotes := msg("dana", Note, Envelope{To: []string{"renyi"}, Body: "Fine", Re: lunch.Env.ID})
	group := msg("dana", Note, Envelope{In: Everyone, Project: "p", Body: "Hi all"})
	b = as("renyi", drop, color, lunch, answer, other, quotes, group, msg("alex", Note, Envelope{To: []string{"renyi"}, Body: "Yes"}))
	same(t, since(b, drop), []string{"Noodles?", "Go ahead", "Fine"})
	same(t, texts(b.waiting("renyi").Sent), []string{"May I drop the old table?"})

	// Among several, what calls somebody else is not for whoever asked. Only who was asked can answer.
	all := func(from string, k Kind, e Envelope) *Msg {
		e.In, e.Project = Everyone, "p"
		return msg(from, k, e)
	}
	q := all("renyi", Question, Envelope{To: []string{"dana"}, Cc: []string{"alex", "kim"}, Body: "Can I merge?", Origin: ai})
	b = as("renyi", q, all("dana", Note, Envelope{To: []string{"alex", "kim", "renyi"}, Mentions: []string{"alex"}, Body: "@Alex OK"}))
	same(t, len(since(b, q)), 0)
	b = as("renyi", q, all("alex", Answer, Envelope{To: []string{"dana", "kim", "renyi"}, Re: q.Env.ID, Body: "No idea"}))
	same(t, b.open(q), true)
	same(t, since(b, q), []string{"No idea"})

	// An answer that they saw on their phone is still news to their AI.
	answer.Seen = true
	same(t, texts(as("renyi", color, answer).waiting("renyi").Known), []string{"Red"})
	answer.ReceivedAt = time.Now().Add(-10 * 24 * time.Hour).UTC().Format(time.RFC3339)
	color.ReceivedAt = answer.ReceivedAt
	same(t, texts(as("renyi", color, answer).waiting("renyi").Known), []string{"Red"}, "also after a holiday")

	// "One moment" with a quote counts as an answer. What came after it is there to be found.
	b = as("renyi", color, answer, said("No, blue"))
	has(t, team.waiting(b, b.waiting("renyi"), "renyi"), mayBeLater)
	has(t, team.thread(b, color.Env.ID, "renyi"), "No, blue")

	answer.Heard = true
	same(t, len(as("renyi", color, answer).waiting("renyi").Known), 0)

	// An AI that has read it hears that it was taken back, and the question is open again.
	back := msg("dana", Note, Envelope{To: []string{"renyi"}, Closes: Withdrawn, Re: answer.Env.ID, Body: "This was taken back."})
	b = as("renyi", color, answer, back)
	same(t, texts(b.waiting("renyi").Sent), []string{"Blue or red?"})
	has(t, team.waiting(b, b.waiting("renyi"), "renyi"), "Dana took back what they said in "+answer.Env.ID+" about "+color.Env.ID)
	answer.Heard, answer.Seen = false, false
	same(t, len(as("renyi", color, answer, back).waiting("renyi").Updates), 0, "nobody has to hear of what they never read")

	// It is off the list once the AI says that it is dealt with.
	drop.Done = true
	same(t, len(as("renyi", drop).waiting("renyi").Sent), 0)
}

func TestAProjectIsStartedOnce(t *testing.T) {
	f := &fakeServer{}
	b := renyi(t, f)
	all := must[string](t)(b.Begin(t.Context(), "Check out", true, nil))
	same(t, all, "p/check-out")
	same(t, must[*Board](t)(b.Board(t.Context())).Called("check-out"), "Check out")
	few := must[string](t)(b.Begin(t.Context(), "Pricing", false, []string{"dana"}))
	same(t, f.to[len(f.to)-1], []string{"dana"}, "nobody else hears that it is there")
	same(t, must[string](t)(must[*Board](t)(b.Board(t.Context())).group("pricing", "renyi", must[*Team](t)(b.Team(t.Context())), false)), few)

	// Nothing that is sent says what it is called: a version that knows no conversations
	// among a few would share with the whole team under that name.
	work := must[*Envelope](t)(b.share(t.Context(), "Pricing", ShareInfo{Type: "research"}, Packet{Title: "Costs"}, From{}))
	same(t, []any{work.In, work.Project, work.V, work.To}, []any{few, "", 2, []string{"dana"}}, "and what one could answer in front of everybody is only a text to it")
	question, _, err := b.ask(t.Context(), question{to: "alex", text: "What do we pay?", about: work.ID}, From{})
	same(t, []any{err, question.Project, question.V}, []any{nil, "", 1})
	hand, _, err := b.handoff(t.Context(), "alex", Packet{Title: "x"}, "Pricing", false, "", From{})
	same(t, []any{err, hand.Project}, []any{nil, ""}, "who is not in it does not hear its name")
	board := must[*Board](t)(b.Board(t.Context()))
	same(t, []any{board.ProjectOf(board.ByID[work.ID]), len(board.Projects[few].Shares)}, []any{few, 1})
	for _, name := range []string{"check out", "Pricing", " "} {
		if _, err := b.Begin(t.Context(), name, false, []string{"alex"}); err == nil {
			t.Error("started again:", name)
		}
	}
	if _, err := b.Begin(t.Context(), "Check-out!", true, nil); err == nil || !strings.Contains(err.Error(), "called Check out already") {
		t.Error("for the team there is one of each name, however it is written:", err)
	}
}

func TestAProjectIsNotTakenForAnotherOne(t *testing.T) {
	open := func(from, id, name string) *Msg {
		return msg(from, Note, Envelope{ID: id, In: id, To: []string{"renyi"}, Opens: &Opening{Name: name, People: []string{"renyi", from}}})
	}
	in := func(id, title string) *Msg {
		return msg("dana", Share, Envelope{In: id, To: []string{"renyi"}, Share: &ShareInfo{Type: "research"}, Packet: packet(title)})
	}
	b := as("renyi", open("dana", "n-aaaaaaaa", "Budget"), open("alex", "n-bbbbbbbb", "budget"), open("dana", "n-cccccccc", "Client A+"), open("alex", "n-dddddddd", "Client A-"), in("n-aaaaaaaa", "Rent"),
		msg("alex", Note, Envelope{In: Everyone, Project: "client-a", Body: "x"}), msg("alex", Note, Envelope{In: Everyone, Project: "client-a", Opens: &Opening{Name: "Client A"}}))
	for name, want := range map[string]string{"Client A+": "n-cccccccc", "client a-": "n-dddddddd", "Client A": "p/client-a", "client_a": "p/client-a", "n-bbbbbbbb": "n-bbbbbbbb", "p/client-a": "p/client-a", "Something new": "p/something-new"} {
		same(t, must[string](t)(b.group(name, "renyi", team, true)), want, name)
	}
	// What is said is for those who are in it. Under a name that is only like it, or an id with a
	// slip in it, it would be in front of the whole team.
	for name, want := range map[string]string{"Client": "n-cccccccc", "Client A#": "p/client-a", "Something new": "Known projects", "n-cccccccd": "Known projects", "p/n-cccccccd": "Known projects", "p/something-new": "Known projects"} {
		_, err := b.group(name, "renyi", team, false)
		has(t, fmt.Sprint(name, err), "No project", want, "Nothing was done")
	}
	for name, want := range map[string]string{"Client": `give "p/Client"`, "p/Client A#": "too much like it", "n-cccccccd": "Known projects", "p/n-cccccccd": "Known projects"} {
		_, err := b.group(name, "renyi", team, true)
		has(t, fmt.Sprint(name, err), want, "Nothing was done")
	}
	same(t, must[string](t)(b.group("p/Client", "renyi", team, true)), "p/client", "whoever says so begins one")
	same(t, []bool{alike("官网首页", "官网"), alike("capital", "api"), alike("api-v2", "api"), alike("a", "a-b")}, []bool{true, false, true, true})
	_, err := b.group("Budget", "renyi", team, true)
	has(t, fmt.Sprint(err), "Ask the user which one", `n-aaaaaaaa "Budget": Dana, Renyi`, `n-bbbbbbbb "budget": Alex Kim, Renyi`)
	text, _ := team.project(b, must[*Project](t)(b.known("n-aaaaaaaa", "renyi", team)), "renyi")
	has(t, text, "Rent", "Only these see it: Dana, Renyi", "Nothing from: Renyi.")
	text, _ = team.project(b, must[*Project](t)(b.known("n-bbbbbbbb", "renyi", team)), "renyi")
	hasNot(t, text, "Rent")
}

func TestAnAIKnowsWhoReadsItsAnswer(t *testing.T) {
	open := msg("dana", Note, Envelope{ID: "n-aaaaaaaa", In: "n-aaaaaaaa", To: []string{"alex", "renyi"}, Opens: &Opening{Name: "Pay", People: []string{"alex", "dana", "renyi"}}})
	few := msg("dana", Question, Envelope{In: open.Env.ID, To: []string{"renyi"}, Cc: []string{"alex"}, Body: "How much for Alex?"})
	all := msg("dana", Question, Envelope{In: Everyone, Project: "p", To: []string{"renyi"}, Cc: []string{"alex"}, Body: "Today?"})
	one := msg("dana", Question, Envelope{To: []string{"renyi"}, Body: "Just us?"})
	b := as("renyi", open, few, all, one)
	inbox := team.waiting(b, b.waiting("renyi"), "renyi")
	has(t, inbox, `"Question: How much for Alex?" (`, `[in the group "Pay": Alex Kim, Dana, Renyi read it, and any answer to it]`, `[in the group "p": the whole team reads it`)
	same(t, team.along(b, one), "")
	has(t, team.thread(b, few.Env.ID, "renyi"), "Alex Kim, Dana, Renyi read it")
}

func TestAnAnswerAmongAFewGoesToAllOfThem(t *testing.T) {
	lunch := msg("alex", Note, Envelope{To: []string{"renyi", "dana"}, Body: "Lunch at one?"})
	left := msg("alex", Note, Envelope{To: []string{"renyi", "mei"}, Body: "Who has the key?"})
	old := msg("mei", Note, Envelope{To: []string{"renyi"}, Body: "Where is it?"})
	b := renyi(t, &fakeServer{own: []map[string]any{stored(&lunch.Env, "i"), stored(&left.Env, "i"), stored(&old.Env, "i")}})
	e := must[*Envelope](t)(b.reply(t.Context(), lunch.Env.ID, "Yes", nil, From{}))
	same(t, []any{e.To, e.In}, []any{[]string{"alex", "dana"}, ""})
	now, board := must[*Team](t)(b.Team(t.Context())), must[*Board](t)(b.Board(t.Context()))
	same(t, []string{board.TalkOf(board.ByID[e.ID], "renyi", now), board.TalkOf(board.ByID[lunch.Env.ID], "renyi", now)}, []string{"g/alex,dana,renyi", "g/alex,dana,renyi"})
	has(t, now.along(board, board.ByID[lunch.Env.ID]), "who all read any answer to it")
	// Without one of them it would be another conversation, so it goes to who wrote it, and the AI is not told otherwise.
	same(t, must[*Envelope](t)(b.reply(t.Context(), left.Env.ID, "I do", nil, From{})).To, []string{"alex"})
	hasNot(t, now.along(board, board.ByID[left.Env.ID]), "any answer")
	if _, err := b.reply(t.Context(), old.Env.ID, "Here", nil, From{}); err == nil || !strings.Contains(err.Error(), "Not on the team any more: mei. Nothing was sent") {
		t.Error("it says that it was sent:", err)
	}
	if _, _, err := b.ask(t.Context(), question{text: "Did you find it?", about: old.Env.ID}, From{}); err == nil {
		t.Error("asked somebody")
	}
}

func TestWhomAnAIMeansStandsInFrontOnce(t *testing.T) {
	for text, want := range map[string][]string{"Thanks @Dana": {}, "Thanks": {"Dana"}, "Run `npm i @Dana`": {"Dana"}} {
		m := msg("alex", Note, Envelope{In: Everyone, Project: "p", To: []string{"dana", "renyi"}, Mentions: []string{"dana"}, Origin: &Origin{}, Body: text})
		got := team.Calls(m, English)
		same(t, append([]string{}, got...), want, text)
	}
	all := Envelope{In: Everyone, To: []string{"dana", "renyi"}, Mentions: []string{"dana", "renyi"}, Origin: &Origin{}, Body: "We are live"}
	same(t, team.Calls(msg("alex", Note, all), English), []string{"everyone"})
	all.Body = "@everyone We are live"
	same(t, len(team.Calls(msg("alex", Note, all), English)), 0)
	bold := as("renyi", msg("dana", Note, Envelope{To: []string{"renyi"}, Body: "请看**重要**的事情"}))
	same(t, len(bold.search("重要的事情", 9)), 1, "whoever looks for it does not see the signs")
}

func TestWhoLeftTookPartInWhatWasSaid(t *testing.T) {
	then, left := "2020-01-01T00:00:00Z", "2999-01-01T00:00:00Z"
	now := &Team{Name: "T", Domain: "t.i", Members: []Member{{User: "renyi", Name: "Renyi", JoinedAt: then}, {User: "alexandra", Name: "Alexandra", JoinedAt: then}, {User: "dana", Name: "Dana", JoinedAt: then}},
		Left: []Member{{User: "alex", Name: "Alex", JoinedAt: then, LeftAt: left}}}
	about := msg("dana", Note, Envelope{To: []string{"renyi", "alexandra"}, Body: "About Alex"})
	same(t, as("renyi", about).TalkOf(about, "renyi", now), "g/alexandra,dana,renyi", "it does not turn up in front of the whole team")
	now.Left[0].LeftAt = "2020-01-02T00:00:00Z"
	same(t, as("renyi", about).TalkOf(about, "renyi", now), TeamTalk, "who had left by then has nothing to do with it")
	same(t, now.Named("alex"), "Alex")
	_, err := now.Find("Alex")
	has(t, fmt.Sprint(err), "Alex is not on the team any more")
	same(t, must[*Member](t)(now.Find("alexa")).User, "alexandra")
	// Somebody new who is called what the username of the other was
	now.Members = append(now.Members, Member{User: "alex2", Name: "Alex", JoinedAt: left})
	_, err = now.Find("alex")
	has(t, fmt.Sprint(err), "username alex)", "alex2")
	same(t, must[*Member](t)(now.Find("alex2")).Name, "Alex")
	now.Members = append(now.Members, Member{User: "alex", Name: "Alex", JoinedAt: left})
	same(t, now.gone("alex") == nil, true, "and came back")
}

func TestWhoLeftBeforeThatWasNoted(t *testing.T) {
	at := func(m *Msg, day string) *Msg { m.ReceivedAt = "2026-01-" + day + "T00:00:00Z"; return m }
	three := &Team{Name: "T", Members: []Member{{User: "renyi", Name: "Renyi"}, {User: "alex", Name: "Alex"}, {User: "dana", Name: "Dana"}}}
	all := at(msg("dana", Note, Envelope{To: []string{"renyi", "alex", "mei"}, Body: "Hello"}), "01")
	about := at(msg("dana", Note, Envelope{To: []string{"renyi", "alex"}, Body: "About Mei"}), "02")
	last := at(msg("mei", Share, Envelope{Project: "p", Packet: packet("x")}), "03")
	after := at(msg("dana", Note, Envelope{To: []string{"renyi", "alex"}, Body: "To all of us"}), "04")
	b := as("renyi", all, about, last, after)
	same(t, each([]*Msg{about, after}, func(m *Msg) string { return b.TalkOf(m, "renyi", three) }), []string{"g/alex,dana,renyi", TeamTalk})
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
	if _, _, err := b.handoff(t.Context(), "dana", rest, "Check out", true, "none", From{}); err == nil || !strings.Contains(err.Error(), "There are none yet") {
		t.Error("in front of the whole team, in a project that nobody knows:", err)
	}
	must[string](t)(b.Begin(t.Context(), "Check out", true, nil))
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
