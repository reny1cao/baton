package client

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

func TestPeopleHearAboutWhatInvolvesThem(t *testing.T) {
	all := []*Msg{
		assigned(), status("alex", api, "in_progress"), status("sam", "t-zzzzzzzz", "done"),
		msg("alex", Share, Envelope{Project: "p", Packet: packet("Findings")}), msg("", Handoff, Envelope{Packet: packet("fake")}),
	}
	kinds := func(me string) (out []Kind) {
		for _, m := range as(me, all...).news(me) {
			out = append(out, m.Env.Kind)
		}
		return
	}
	same(t, kinds("dana"), []Kind{Assign, TaskUpdate, Share}, "the reviewer")
	same(t, kinds("alex"), []Kind{Assign}, "the owner, who wrote the rest")
	same(t, kinds("kim"), []Kind{Share}, "someone with no part in the task, and never an unverified sender")
	for _, m := range all {
		m.Seen = true
	}
	same(t, len(as("dana", all...).news("dana")), 0, "nothing once read")
}

func TestANotificationReadsLikeMail(t *testing.T) {
	handoff := msg("alex", Handoff, Envelope{Packet: &Packet{Title: "Retry logic", Intent: "## Goal\nStop losing webhooks"}})
	question := msg("renyi", Question, Envelope{Re: handoff.Env.ID, Body: "When do retries stop?"})
	a := assigned()
	board := newBoard([]*Msg{a, handoff, question})
	shown := func(m *Msg) [2]string {
		title, body := popupText([]*Msg{m}, team, board, "alex", English)
		return [2]string{title, body}
	}
	for _, c := range []struct {
		m           *Msg
		title, body string
	}{
		{handoff, "Alex Kim hands you work", "Retry logic\nStop losing webhooks"},
		{question, "Renyi asks you", "When do retries stop?\nAbout: Retry logic"},
		// What was said comes first, and then what it is about.
		{msg("alex", Answer, Envelope{Re: question.Env.ID, Body: "After 5 attempts."}), "Alex Kim answers you", "After 5 attempts.\nAbout: When do retries stop?"},
		{msg("alex", Handoff, Envelope{Packet: &Packet{Title: "Fix", Intent: "Ship", NeededBy: "Friday"}}), "Alex Kim hands you work", "Fix\nNeeded by Friday. Ship"},
		{a, "Renyi gives you a task", "API"},
		{msg("alex", TaskUpdate, Envelope{Re: api, Status: "blocked", Body: "No access yet"}), "Alex Kim is stuck", "API\nNo access yet"},
		{msg("dana", Review, Envelope{Re: api, Verdict: "request_changes", Body: "Add a test"}), "Dana asks for changes", "API\nAdd a test"},
		{msg("dana", Review, Envelope{Re: api, Verdict: "comment", Body: "Nice"}), "Dana comments", "API\nNice"},
	} {
		same(t, shown(c.m), [2]string{c.title, c.body})
	}
	// The one who can start now hears that, not that some other task is done.
	plan := assigned(Task{ID: "t-11111111", Title: "Schema", Owner: "alex"}, Task{ID: "t-22222222", Title: "Page", Owner: "dana", DependsOn: []string{"t-11111111"}})
	done := status("alex", "t-11111111", "done")
	title, body := popupText([]*Msg{done}, team, newBoard([]*Msg{plan, done}), "dana", English)
	same(t, title+" | "+body, "You can start now | Page")
}

func TestManyMessagesAreOneNotification(t *testing.T) {
	msgs := []*Msg{msg("alex", Handoff, Envelope{Packet: packet("Retry")}), msg("dana", Question, Envelope{Body: "Which port?"}), msg("alex", Note, Envelope{Body: "a"}), msg("alex", Note, Envelope{Body: "b"})}
	title, body := popupText(msgs, team, newBoard(nil), "renyi", English)
	same(t, title, "4 new from Alex Kim, Dana")
	same(t, strings.Count(body, "\n"), 2)
}

func TestWhatWasAnsweredIsNoNewsAnyMore(t *testing.T) {
	q := msg("alex", Question, Envelope{To: []string{"renyi"}, Body: "Which port?"})
	same(t, len(as("renyi", q).news("renyi")), 1)
	// Nobody opened it first: the answer came straight from the inbox, or from another device.
	a := msg("renyi", Answer, Envelope{To: []string{"alex"}, Re: q.Env.ID, Body: "7460"})
	same(t, len(as("renyi", q, a).news("renyi")), 0)
	same(t, len(as("alex", q, a).news("alex")), 1, "the answer is news to who asked")
	// Someone else's answer does not mean that this person has seen the question.
	both := msg("alex", Question, Envelope{To: []string{"renyi", "dana"}, Body: "Lunch?"})
	b := as("renyi", both, msg("dana", Answer, Envelope{To: []string{"alex"}, Re: both.Env.ID, Body: "Yes"}))
	same(t, b.news("renyi")[0].Env.ID, both.Env.ID)
}

// screen stands in for this computer's. While it is broken, nothing gets out.
type screen struct {
	broken bool
	shown  []string
}

func newScreen(t *testing.T) *screen {
	s, real := &screen{}, onScreen
	onScreen = func(title, body string) error {
		if s.broken {
			return errors.New("no screen")
		}
		s.shown = append(s.shown, title+" | "+body)
		return nil
	}
	os.Remove(Home("shown.json"))
	t.Cleanup(func() {
		onScreen = real
		os.Remove(Home("shown.json"))
	})
	return s
}

func (s *screen) take() (out []string) { out, s.shown = s.shown, nil; return }

func TestANotificationThatFailedComesAgain(t *testing.T) {
	s := newScreen(t)
	q := msg("alex", Question, Envelope{To: []string{"renyi"}, Body: "Which port?"})
	s.broken = true
	showAll(as("renyi", q), team, "renyi")
	showAll(as("renyi", q), team, "renyi")
	same(t, s.take(), nil)
	s.broken = false
	showAll(as("renyi", q), team, "renyi")
	same(t, s.take(), []string{"Alex Kim asks you | Which port?"})
	showAll(as("renyi", q), team, "renyi")
	same(t, s.take(), nil, "once it is out, never again")

	// What came in the meantime goes along, and what was read in the meantime does not.
	s.broken = true
	h, n := msg("alex", Handoff, Envelope{Packet: packet("Retry")}), msg("dana", Question, Envelope{Body: "Lunch?"})
	showAll(as("renyi", q, h), team, "renyi")
	s.broken = false
	showAll(as("renyi", q, h, n), team, "renyi")
	same(t, s.take(), []string{"2 new from Alex Kim, Dana | Alex Kim hands you work: Retry\nDana asks you: Lunch?"})
	s.broken = true
	late := msg("alex", Question, Envelope{Body: "Still there?"})
	showAll(as("renyi", late), team, "renyi")
	late.Seen, s.broken = true, false
	showAll(as("renyi", late), team, "renyi")
	same(t, s.take(), nil)
}

func TestTheInviterHearsThatSomeoneCame(t *testing.T) {
	s := newScreen(t)
	now := *team
	now.Members = append(slices.Clone(team.Members), Member{User: "kim", Name: "Kim", By: "renyi", JoinedAt: time.Now().UTC().Format(time.RFC3339)})
	s.broken = true
	showAll(newBoard(nil), &now, "renyi")
	s.broken = false
	showAll(newBoard(nil), &now, "alex")
	same(t, s.take(), nil, "somebody else's guest")
	showAll(newBoard(nil), &now, "renyi")
	showAll(newBoard(nil), &now, "renyi")
	same(t, s.take(), []string{"Kim joined " + team.Name + " | Say to your AI: “Send this to Kim.”"})
}

func TestTheSenderHearsOnceThatNobodyReacted(t *testing.T) {
	s := newScreen(t)
	old := func(m *Msg, days int) *Msg {
		m.ReceivedAt = time.Now().Add(-time.Duration(days) * 24 * time.Hour).UTC().Format(time.RFC3339)
		m.Env.At = m.ReceivedAt
		return m
	}
	h := msg("renyi", Handoff, Envelope{To: []string{"dana"}, Packet: packet("Retry")})
	old(h, 1)
	showAll(as("renyi", h), team, "renyi")
	same(t, s.take(), nil, "not on the first day")
	old(h, 4)
	s.broken = true
	showAll(as("renyi", h), team, "renyi")
	s.broken = false
	showAll(as("renyi", h), team, "renyi")
	same(t, s.take(), []string{"Dana has not picked it up yet | Retry\nYou sent this 4 days ago."})
	showAll(as("renyi", h), team, "renyi")
	same(t, s.take(), nil, "once")

	q, p := old(msg("renyi", Question, Envelope{To: []string{"alex"}, Body: "Which port?"}), 5), old(msg("renyi", Question, Envelope{To: []string{"dana"}, Body: "Lunch?"}), 4)
	showAll(as("renyi", q, p), team, "renyi")
	same(t, s.take(), []string{"Nobody has reacted to 2 things you sent | Alex Kim: Which port?\nDana: Lunch?"})
	a := old(msg("renyi", Question, Envelope{To: []string{"alex"}, Body: "And now?"}), 4)
	showAll(as("renyi", a, msg("alex", Answer, Envelope{To: []string{"renyi"}, Re: a.Env.ID, Body: "Now"})), team, "renyi")
	same(t, s.take(), []string{"Alex Kim answers you | Now\nAbout: And now?"}, "an answer is a reaction")
}

func TestOnlyOneToolListens(t *testing.T) {
	path := lockPath()
	defer os.Remove(path)
	same(t, lead(), true)
	same(t, lead(), true, "and keeps listening")
	// Held by a program that is running: this test's own parent.
	pid, _ := json.Marshal(os.Getppid())
	_ = os.WriteFile(path, pid, 0o600)
	same(t, lead(), false)
	// That id now belongs to something else, after a restart.
	old := time.Now().Add(-5 * time.Minute)
	_ = os.Chtimes(path, old, old)
	lead()
	same(t, lead(), true)
	// Its program is gone.
	_ = os.WriteFile(path, []byte("99999999"), 0o600)
	lead()
	same(t, lead(), true)
}

func TestReopeningOpensACopy(t *testing.T) {
	s := &Session{Agent: "claude", Session: "s-1", Cwd: `D:\my work`}
	same(t, s.reopen("windows"), "pushd \"D:\\my work\"\nclaude --fork-session --resume s-1")
	s.Cwd = "/w"
	same(t, s.reopen("linux"), "cd /w && claude --fork-session --resume s-1")
	s.Agent, s.Cwd = "codex", "/it's mine"
	same(t, s.reopen("darwin"), `cd '/it'\''s mine' && codex fork s-1`)
}

func TestTheProxyInMacOSSettings(t *testing.T) {
	text := func(on string) string {
		return "<dictionary> {\n  ExceptionsList : <array> {\n    0 : *.local\n    1 : 10.0.0.0/8\n    2 : intranet.example\n  }\n  HTTPEnable : 1\n  HTTPPort : 1\n  HTTPProxy : 10.9.9.9\n  HTTPSEnable : " + on + "\n  HTTPSPort : 7890\n  HTTPSProxy : 127.0.0.1\n}\n"
	}
	c := parseScutil(text("1"))
	same(t, c.HTTPSProxy, "http://127.0.0.1:7890")
	has(t, c.NoProxy, ".local", "intranet.example")
	hasNot(t, c.NoProxy, "10.0.0.0")
	if parseScutil(text("0")) != nil || parseScutil("<dictionary> {\n}\n") != nil {
		t.Error("only when it is on")
	}
}

func TestTheTeamServerIsReachedThroughThisComputersProxy(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	asked := make(chan string, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		b := make([]byte, 500)
		n, _ := c.Read(b)
		_, _ = c.Write([]byte("HTTP/1.1 502 No\r\n\r\n"))
		c.Close()
		first, _, _ := strings.Cut(string(b[:n]), "\r\n")
		asked <- first
	}()
	for _, k := range []string{"https_proxy", "no_proxy", "NO_PROXY"} {
		t.Setenv(k, "")
	}
	t.Setenv("HTTPS_PROXY", "http://"+l.Addr().String())
	proxy.find = nil
	defer func() { proxy.find = nil }()
	err = (&Hub{url: "https://team.invalid"}).Call(t.Context(), "GET", "/api/team", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Cannot reach the team server") {
		t.Error(err)
	}
	same(t, <-asked, "CONNECT team.invalid:443 HTTP/1.1")
}

func TestVersions(t *testing.T) {
	for _, c := range [][3]string{{"0.2.10", "0.2.9", "y"}, {"0.2.9", "0.2.10", ""}, {"0.2.0", "0.2.0", ""}, {"", "0.2.0", ""}, {"dev", "0.2.0", ""}} {
		same(t, newer(c[0], c[1]), c[2] == "y", c[0], c[1])
	}
	sums := strings.Repeat("0", 64) + "  baton-linux-amd64\n"
	if Checked(sums, "baton-linux-amd64", nil) == nil || Checked(sums, "other", nil) == nil {
		t.Error("a wrong or a missing checksum must stop an update")
	}
}
