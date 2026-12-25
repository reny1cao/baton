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

// news is what a teammate sent that this person should hear about, and has neither read nor replied to.
func (b *Board) news(me string) (out []*Msg) {
	for _, m := range b.Msgs {
		if !m.Seen && !slices.Contains(b.replied[m.Env.ID], me) && b.withdrawn[m.Env.ID] == nil && b.concerns(m, me) {
			out = append(out, m)
		}
	}
	return
}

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

// Happened is a message as one sentence about people, and what it is about:
// "Alex hands you work" and "Payment retries, second half".
func Happened(m *Msg, t *Team, b *Board, me string, say Say) (what, about string) {
	e, who := &m.Env, t.Named(m.From)
	p := e.Packet
	if p == nil {
		p = &Packet{}
	}
	for _, x := range b.unblocked[e.ID] {
		if x.Owner == me {
			return say("You can start now"), flat(x.Title)
		}
	}
	task := b.Tasks[e.Re]
	about = b.title(e.Re)
	switch e.Kind {
	case Question:
		if e.Wants == "handoff" {
			return say("%s asks you to hand over", who), first(about, e.Body)
		}
		return say("%s asks you", who), e.Body
	case Handoff:
		return say("%s hands you work", who), p.Title
	case Answer:
		return say("%s answers you", who), about
	case Assign:
		var mine, check []string
		for _, x := range e.Tasks {
			if x.Owner == me {
				mine = append(mine, x.Title)
			} else if x.Reviewer == me {
				check = append(check, x.Title)
			}
		}
		if len(mine) == 1 {
			return say("%s gives you a task", who), mine[0]
		}
		if len(mine) > 1 {
			return say("%s gives you %d tasks", who, len(mine)), strings.Join(mine, ", ")
		}
		if len(check) > 0 {
			return say("%s counts on your review", who), strings.Join(check, ", ")
		}
		return say("%s gave out tasks", who), strings.Join(each(e.Tasks, func(x Task) string { return x.Title }), ", ")
	case Claim:
		return say("%s picked this up", who), about
	case Review:
		switch e.Verdict {
		case "approve":
			return say("%s approves", who), about
		case "request_changes":
			return say("%s asks for changes", who), about
		}
		return say("%s comments", who), about
	case TaskUpdate:
		switch {
		case task != nil && task.Reviewer == me && (e.Status == "ready_for_review" || e.Status == "done"):
			return say("%s wants your review", who), about
		case e.Status == "blocked":
			return say("%s is stuck", who), about
		case e.Status == "done":
			return say("%s finished", who), about
		case e.Status == "ready_for_review":
			return say("%s is ready for review", who), about
		case e.Status == "cancelled":
			return say("%s cancelled a task", who), about
		}
		return say("%s is working on this", who), about
	case Share:
		if e.Share != nil && e.Share.Type == "design" {
			if e.Share.Final {
				return say("%s decided the plan", who), p.Title
			}
			return say("%s proposes a design", who), p.Title
		}
		if e.Share != nil && e.Share.Type == "checkpoint" {
			return say("%s saved where work stands", who), p.Title
		}
		return say("%s shared with the team", who), p.Title
	case Note:
		switch e.Closes {
		case Declined:
			return say("%s cannot take this", who), about
		case Withdrawn:
			return say("%s took this back", who), about
		}
	}
	return say("%s writes", who), first(about, p.Title)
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

// words is how a message begins, where its sentence and title do not say it.
func words(e *Envelope, me string) string {
	p := e.Packet
	if p == nil {
		p = &Packet{}
	}
	s := e.Body
	if e.Kind == Question {
		s = ""
	}
	s = first(s, p.Intent, p.Context)
	if e.Kind == Assign {
		var mine []Task
		for _, x := range e.Tasks {
			if x.Owner == me {
				mine = append(mine, x)
			}
		}
		if len(mine) == 1 {
			s = mine[0].Detail
		}
	}
	return flat(s)
}

// popupText is one notification, however many messages: coming back from holiday must not mean fifty of them.
func popupText(msgs []*Msg, t *Team, b *Board, me string, say Say) (title, body string) {
	if len(msgs) == 1 {
		m := msgs[0]
		what, about := Happened(m, t, b, me, say)
		about, says := Cut(flat(about), 200), words(&m.Env, me)
		if p := m.Env.Packet; p != nil && p.NeededBy != "" {
			says = Join(". ", say("Needed by %s", flat(p.NeededBy)), says)
		}
		if re := flat(b.title(m.Env.Re)); m.Env.Kind == Question && re != "" && re != about {
			says = say("About: %s", re)
		}
		says = Cut(says, 200)
		if m.Env.Kind == Answer || m.Env.Kind == Note {
			// What was said is the news. What it is about comes after.
			if about != "" && says != "" {
				about = say("About: %s", about)
			}
			return Cut(what, 100), first(Join("\n", says, about), say(`Ask your AI: "Anything for me?"`))
		}
		return Cut(what, 100), first(Join("\n", about, says), say(`Ask your AI: "Anything for me?"`))
	}
	var people []string
	for _, m := range msgs {
		if n := t.Named(m.From); !slices.Contains(people, n) {
			people = append(people, n)
		}
	}
	names := strings.Join(people[:min(3, len(people))], ", ")
	title = say("%d new from %s", len(msgs), names)
	if len(people) > 3 {
		title = say("%d new from %s and others", len(msgs), names)
	}
	return title, strings.Join(each(msgs[max(0, len(msgs)-3):], func(m *Msg) string {
		what, about := Happened(m, t, b, me, say)
		return Join(": ", what, Cut(flat(first(about, words(&m.Env, me))), 100))
	}), "\n")
}

// overdue is how long a question or handoff waits before its sender hears that nobody has reacted. They hear it once.
const overdue = 3 * 24 * time.Hour

// late is what this person sent that nobody has reacted to for that long.
func (b *Board) late(me string) []*Msg {
	return slices.DeleteFunc(b.waiting(me).Sent, func(m *Msg) bool { return age(m) <= overdue })
}

// lateText is one notification about what is late, however much it is.
func lateText(msgs []*Msg, t *Team, b *Board, me string) (title, body string) {
	about := func(m *Msg) string {
		_, s := Happened(m, t, b, me, English)
		return flat(s)
	}
	if len(msgs) == 1 {
		who, what := b.silent(msgs[0])
		return Cut(t.names(who)+" "+what, 100), Join("\n", Cut(about(msgs[0]), 200), "You sent this "+ago(age(msgs[0]))+".")
	}
	return fmt.Sprintf("%d things you sent are still waiting", len(msgs)), strings.Join(each(msgs[max(0, len(msgs)-3):], func(m *Msg) string {
		who, _ := b.silent(m)
		return Join(": ", t.names(who), Cut(about(m), 100))
	}), "\n")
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
	if slices.ContainsFunc(board.Rings(b.Me(), time.Now()), func(r Ring) bool { return t.Named(r.Msg.From) == r.Msg.From && len(unshown(r.Key)) > 0 }) {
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
			show(fmt.Sprintf("%s joined %s", m.Name, t.Name), fmt.Sprintf("Say to your AI: “Send this to %s.”", m.Name), unshown("joined:"+m.User+m.JoinedAt))
		}
	}
	pick := func(from []*Msg, key func(*Msg) string) (msgs []*Msg, keys []string) {
		keys = unshown(each(from, key)...)
		return slices.DeleteFunc(slices.Clone(from), func(m *Msg) bool { return !slices.Contains(keys, key(m)) }), keys
	}
	// Only what needs them. The rest is there when they look.
	rings := b.Rings(me, time.Now())
	key := func(m *Msg) string {
		return rings[slices.IndexFunc(rings, func(r Ring) bool { return r.Msg == m })].Key
	}
	if msgs, keys := pick(slices.Compact(each(rings, func(r Ring) *Msg { return r.Msg })), key); len(msgs) > 0 {
		title, body := popupText(msgs, t, b, me, English)
		show(title, body, keys)
	}
	if msgs, keys := pick(b.late(me), func(m *Msg) string { return "late:" + m.Env.ID }); len(msgs) > 0 {
		title, body := lateText(msgs, t, b, me)
		show(title, body, keys)
	}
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
