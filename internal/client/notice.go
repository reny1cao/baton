package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/reny1cao/baton/internal/jmap"
	. "github.com/reny1cao/baton/internal/wire"
)

// Tells the person that a teammate sent something, with a desktop notification.
// Their AI does not bring it up by itself: they would hear it in whatever
// conversation comes next, which is mostly about something else. It looks in the
// inbox when it is asked. So a notification counts only once it is out.

// unshown keeps those that no notification was about yet.
func unshown(keys ...string) []string {
	var before []string
	_ = readJSON(Home("shown.json"), &before)
	return slices.DeleteFunc(keys, func(k string) bool { return slices.Contains(before, k) })
}

// show is one notification about all of these. When this computer could not show
// it, they stay unshown, and the next round tries again.
func show(title, body string, keys []string) {
	if len(keys) > 0 && Popup(title, body) {
		markShown(keys)
	}
}

func markShown(keys []string) {
	var before []string
	_ = readJSON(Home("shown.json"), &before)
	all := append(before, keys...)
	data, _ := json.Marshal(all[max(0, len(all)-1000):])
	_ = writePrivate(Home("shown.json"), data)
}

// ---- On screen --------------------------------------------------------------

var heading = regexp.MustCompile(`(?m)^#{1,6}\s.*$`)

// flat is text as one line. Section headings say nothing there, unless there is nothing else.
func flat(s string) string {
	if out := oneLine(heading.ReplaceAllString(s, "")); out != "" {
		return out
	}
	return oneLine(s)
}

func first(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// Say puts a sentence in the reader's language. English is the key.
type Say func(sentence string, args ...any) string

// English is what computers show. Phones and browsers follow their owner's language.
func English(sentence string, args ...any) string {
	if len(args) == 0 {
		return sentence
	}
	return fmt.Sprintf(sentence, args...)
}

// Says is what a message comes down to: a line that says what it did, for those that
// did something, and the writer's own words.
func (b *Board) Says(m *Msg, me string, say Say) (line, words string) {
	e, p, about := &m.Env, m.Env.Packet, flat(b.title(m.Env.Re))
	if p == nil {
		p = &Packet{}
	}
	words = first(e.Body, p.Intent, p.Context)
	title := flat(p.Title)
	switch e.Kind {
	case Handoff:
		return say("[Handoff] %s", title), words
	case Share:
		if e.Share != nil && e.Share.Type == "checkpoint" {
			return say("[Where it stands] %s", title), words
		}
		if e.Share != nil && e.Share.Final {
			return say("[Decided] %s", title), words
		}
		return title, words
	case Assign:
		mine := slices.DeleteFunc(slices.Clone(e.Tasks), func(x Task) bool { return x.Owner != me })
		if len(mine) == 1 {
			words = mine[0].Detail
		} else if len(mine) == 0 {
			mine = e.Tasks
		}
		return say("[Task] %s", strings.Join(each(mine, func(x Task) string { return flat(x.Title) }), say(", "))), words
	case Claim:
		if b.Tasks[e.Re] != nil {
			return say("Took over: %s", about), words
		}
		return say("I’ll take it."), words
	case Review:
		switch e.Verdict {
		case "approve":
			return say("Approved: %s", about), words
		case "request_changes":
			return say("Asks for changes: %s", about), words
		}
	case TaskUpdate:
		if what := map[string]string{"in_progress": "Started: %s", "blocked": "Stuck: %s", "ready_for_review": "Ready for review: %s", "done": "Done: %s", "cancelled": "Cancelled: %s"}[e.Status]; what != "" {
			line = say(what, about)
			for _, t := range b.unblocked[e.ID] {
				if t.Owner == me {
					line += "\n" + say("You can start now: %s", flat(t.Title))
				}
			}
			return line, words
		}
	case Note, Answer:
		if strings.HasPrefix(e.ID, "m-") && !strings.HasPrefix(title, "Re:") {
			return title, words // written in a mail app
		}
	}
	return "", words
}

// Calls are the names of those an AI means in front of others, when its text does not call
// them, as a person's would. With nobody left out in a big group that is everyone.
func (t *Team) Calls(m *Msg, say Say) []string {
	e, all := &m.Env, m.Env.Audience()
	who := e.Mentions
	if e.Kind == Question || e.Kind == Handoff {
		who = e.To
	}
	if e.Origin == nil || len(all) < 3 || len(who) == 0 {
		return nil
	}
	own := *e
	own.Passed = nil
	if len(who) >= len(all)-1 {
		if e.In == "" || atAll.MatchString(own.Render()) {
			return nil // among a few, all are meant anyway
		}
		return []string{say("everyone")}
	}
	called := t.calledIn(own.Render(), who)
	return each(slices.DeleteFunc(slices.Clone(who), func(u string) bool { return slices.Contains(called, u) }), t.Named)
}

// title is what a task or message is called.
func (b *Board) title(id string) string {
	if t := b.Tasks[id]; t != nil {
		return t.Title
	}
	if o := b.ByID[id]; o != nil && o.Env.Packet != nil && o.Env.Packet.Title != "" {
		return o.Env.Packet.Title
	} else if o != nil {
		return o.Env.Body
	}
	return ""
}

// Heard is one notification, as a chat shows it: who, where, and what they said.
func (b *Board) Heard(m *Msg, t *Team, me string, say Say) (title, body string) {
	who := t.Named(m.From)
	if m.Env.Origin != nil {
		who = say("%s’s AI", who)
	}
	switch talk := b.TalkOf(m, me, t); {
	case talk == TeamTalk:
		who += " · " + t.Name
	case strings.HasPrefix(talk, "p/"):
		who += " · " + b.Called(m.Env.Project)
	case b.room(talk) != nil:
		who += " · " + b.ByID[talk].Env.Opens.Name
	case strings.HasPrefix(talk, "g/"): // it has no name, and this is not said to one person only
		others := slices.DeleteFunc(m.Env.Audience(), func(u string) bool { return u == me || u == m.From })
		who += " · " + strings.Join(append(each(others, t.Named), say("you")), say(", "))
	}
	line, words := b.Says(m, me, say)
	words = flat(strings.ReplaceAll(words, "@"+t.Named(me)+" ", ""))
	if line == "" && words == "" && len(m.Files) > 0 {
		words = m.Files[0].Name
	}
	return Cut(who, 100), Join("\n", Cut(line, 200), Cut(words, 200))
}

// Called is a project's name as its people write it.
func (b *Board) Called(project string) string {
	for _, m := range slices.Backward(b.Msgs) {
		if o := m.Env.Opens; o != nil && m.Env.In == Everyone && m.Env.Project == project && m.From != "" {
			return o.Name
		}
	}
	return project
}

// ---- Listening --------------------------------------------------------------

func lockPath() string { return Home("listener") }

// lead: each open AI tool runs its own copy of this program. One of them
// listens for everyone, and another takes over within seconds when that one closes.
func lead() bool {
	path, me := lockPath(), strconv.Itoa(os.Getpid())
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
		_, err = f.WriteString(me)
		return errors.Join(err, f.Close()) == nil
	}
	data, err := os.ReadFile(path)
	info, err2 := os.Stat(path)
	if err != nil || err2 != nil {
		return false // it changed hands just now
	}
	if string(data) == me {
		_ = os.Chtimes(path, time.Now(), time.Now())
		return true
	}
	// An old timestamp means the id now belongs to some other program, after a restart.
	pid, _ := strconv.Atoi(string(data))
	if pid <= 0 && time.Since(info.ModTime()) < time.Second || time.Since(info.ModTime()) < 3*time.Minute && pid > 0 && alive(pid) {
		// A copy that an update did not reach would go on showing notifications the old way. It sees this and stops.
		if mine := versionOf(os.Getpid()); pid > 0 && mine != "" && older(versionOf(pid), mine) {
			_ = writePrivate(path, []byte(me))
		}
		return false
	}
	os.Remove(path)
	return false
}

// showNew shows what happened and was not shown before.
func (b *Baton) showNew(ctx context.Context) (*Board, error) {
	board, err := b.Board(ctx)
	if err != nil {
		return nil, err
	}
	c, err := LoadConfig()
	if err != nil || c.Quiet() {
		return board, err
	}
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	rings := board.Rings(b.Me(), t)
	if slices.ContainsFunc(rings, func(m *Msg) bool { return t.Named(m.From) == m.From && len(unshown(m.Env.ID)) > 0 }) {
		if now, err := b.Hub.NewTeam(ctx); err == nil {
			t = now // they joined just now
		}
	}
	showAll(board, t, b.Me())
	return board, nil
}

func showAll(b *Board, t *Team, me string) {
	// Whoever invited someone wants to know that they came.
	for _, m := range t.Members {
		if at, err := time.Parse(time.RFC3339, m.JoinedAt); err == nil && m.By == me && m.User != me && time.Since(at) < 24*time.Hour {
			show(fmt.Sprintf("%s joined %s", m.Name, t.Name), "You can write to them now, or tell your AI: “Send this to "+m.Name+".”", unshown("joined:"+m.User+m.JoinedAt))
		}
	}
	rings := b.Rings(me, t)
	keys := unshown(each(rings, func(m *Msg) string { return m.Env.ID })...)
	rings = slices.DeleteFunc(rings, func(m *Msg) bool { return !slices.Contains(keys, m.Env.ID) })
	if title, body := b.HeardAll(rings, t, me, English); len(rings) > 0 {
		show(title, body, keys)
	}
}

// HeardAll is one notification, however many messages: coming back from a holiday must not mean fifty of them.
func (b *Board) HeardAll(msgs []*Msg, t *Team, me string, say Say) (title, body string) {
	if len(msgs) == 0 {
		return "", ""
	}
	if len(msgs) == 1 {
		return b.Heard(msgs[0], t, me, say)
	}
	return say("%d new messages", len(msgs)), strings.Join(each(msgs[max(0, len(msgs)-3):], func(m *Msg) string {
		title, body := b.Heard(m, t, me, say)
		return title + say(": ") + Cut(oneLine(body), 100)
	}), "\n")
}

// Listen shows notifications until it is stopped. It runs inside the MCP server, so it works whenever an AI tool is open.
func (b *Baton) Listen(ctx context.Context) {
	defer func() {
		if data, _ := os.ReadFile(lockPath()); string(data) == strconv.Itoa(os.Getpid()) {
			os.Remove(lockPath())
		}
	}()
	pause := func(d time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
	for ctx.Err() == nil {
		if !lead() {
			pause(5 * time.Second)
			continue
		}
		found, err := b.showNew(ctx)
		var hub *HubError
		// Signed out for good: stop. Retrying a dead password could get everyone
		// behind the same address locked out.
		if jmap.Is(err, "auth") || errors.As(err, &hub) && (hub.Status == 401 || hub.Status == 403) || errors.Is(err, ErrNotJoined) {
			return
		}
		if err != nil {
			pause(10 * time.Second)
			continue
		}
		// The limit is a safety net for a push that got lost, and brings the next try for what could not be shown.
		b.WaitAfter(ctx, time.Minute, found)
	}
}
