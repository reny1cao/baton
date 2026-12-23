package client

import (
	"bufio"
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

// Tells the person that a teammate sent something. Two ways, because either one
// alone can be missed: a desktop notification as it arrives, and a line from
// their own AI tool the next time they use it.

// news is what a teammate sent that this person should hear about, and has not read.
func (b *Board) news(me string) (out []*Msg) {
	for _, m := range b.Msgs {
		if !m.Seen && b.concerns(m, me) {
			out = append(out, m)
		}
	}
	return
}

// once keeps those not mentioned before this way ("shown" on screen or "told" in chat), and marks them as mentioned.
func once(way string, ids []string) []string {
	path := Home(way + ".json")
	var before []string
	_ = readJSON(path, &before)
	fresh := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return slices.Contains(before, id) })
	if len(fresh) > 0 {
		all := append(before, fresh...)
		data, _ := json.Marshal(all[max(0, len(all)-1000):])
		_ = writePrivate(path, data)
	}
	return fresh
}
func onceMsgs(way string, msgs []*Msg) []*Msg {
	fresh := once(way, each(msgs, func(m *Msg) string { return m.Env.ID }))
	return slices.DeleteFunc(slices.Clone(msgs), func(m *Msg) bool { return !slices.Contains(fresh, m.Env.ID) })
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

// outcome is said only where the words of the message may not say it themselves.
func outcome(e *Envelope) string {
	switch {
	case e.Kind == Assign && len(e.Tasks) == 1:
		return "New task"
	case e.Kind == Assign:
		return fmt.Sprintf("%d new tasks", len(e.Tasks))
	case e.Kind == Claim:
		return "Picked up"
	case e.Verdict != "":
		return map[string]string{"approve": "Approved", "request_changes": "Changes requested"}[e.Verdict]
	case e.Status != "":
		s := Words(e.Status)
		return strings.ToUpper(s[:1]) + s[1:]
	}
	return ""
}

// asMail is a message the way a mail app lists it: its subject, and how it begins.
func asMail(m *Msg, b *Board, me string) (subject, text string) {
	e := &m.Env
	for _, t := range b.unblocked[e.ID] {
		if t.Owner == me {
			return flat(t.Title), "Ready to start: the work it waited for is done"
		}
	}
	p := e.Packet
	if p == nil {
		p = &Packet{}
	}
	about := ""
	if t := b.Tasks[e.Re]; t != nil {
		about = t.Title
	} else if o := b.ByID[e.Re]; o != nil {
		if o.Env.Packet != nil {
			about = o.Env.Packet.Title
		}
		about = first(about, o.Env.Body)
	}
	if about != "" {
		subject = "Re: " + about
	} else {
		subject = first(p.Title, strings.Join(each(e.Tasks, func(t Task) string { return t.Title }), ", "))
	}
	says := first(e.Body, p.Intent, p.Context)
	if says == "" && len(e.Tasks) == 1 {
		says = e.Tasks[0].Detail
	}
	if p.NeededBy != "" {
		says = "Needed by " + p.NeededBy + ". " + flat(says)
	}
	return Cut(flat(subject), 100), Cut(Join(": ", outcome(e), flat(says)), 200)
}

// popupText is one notification, however many messages: coming back from holiday must not mean fifty of them.
func popupText(msgs []*Msg, t *Team, b *Board, me string) (title, body string) {
	if len(msgs) == 1 {
		subject, text := asMail(msgs[0], b, me)
		if subject != "" && text != "" {
			return t.Named(msgs[0].From) + ": " + subject, text
		}
		return t.Named(msgs[0].From), first(subject, text, `Ask your AI: "Anything for me?"`)
	}
	var people []string
	for _, m := range msgs {
		if n := t.Named(m.From); !slices.Contains(people, n) {
			people = append(people, n)
		}
	}
	title = fmt.Sprintf("%d new from %s", len(msgs), strings.Join(people[:min(3, len(people))], ", "))
	if len(people) > 3 {
		title += " and others"
	}
	return title, strings.Join(each(msgs[max(0, len(msgs)-3):], func(m *Msg) string {
		subject, text := asMail(m, b, me)
		return t.Named(m.From) + ": " + first(subject, text)
	}), "\n")
}

// ---- In the chat ------------------------------------------------------------

// summary holds counts and usernames only: a teammate's own words never go where an agent reads instructions.
func summary(msgs []*Msg) string {
	noun := map[Kind]string{Handoff: "handoff", Question: "question", Answer: "answer", Assign: "new task", Review: "review"}
	var kinds, people []string
	n := map[string]int{}
	for _, m := range msgs {
		k := noun[m.Env.Kind]
		if k == "" {
			k = "update"
		}
		if n[k]++; n[k] == 1 {
			kinds = append(kinds, k)
		}
		if !slices.Contains(people, m.From) {
			people = append(people, m.From)
		}
	}
	return strings.Join(each(kinds, func(k string) string {
		if n[k] == 1 {
			return "1 " + k
		}
		return fmt.Sprintf("%d %ss", n[k], k)
	}), ", ") + " from " + strings.Join(people, ", ")
}

// scripted is true in a run such as `claude -p`, where nobody is reading and extra text would spoil the output.
func scripted() bool { return strings.HasPrefix(os.Getenv("CLAUDE_CODE_ENTRYPOINT"), "sdk") }

// overdue is how long a question or handoff waits before its sender hears that nobody has reacted. They hear it once.
const overdue = 3 * 24 * time.Hour

// chatNotice is what to tell the person now, once per message, or "".
func chatNotice(b *Board, me string) string {
	var say []string
	if fresh := onceMsgs("told", b.news(me)); len(fresh) > 0 {
		say = append(say, "New in Baton for the user: "+summary(fresh)+".")
	}
	var late []string
	people := []string{}
	for _, m := range b.waiting(me).Sent {
		if age(m) > overdue && len(once("told", []string{"late:" + m.Env.ID})) > 0 {
			late = append(late, m.Env.ID)
			people = append(people, m.Env.To...)
		}
	}
	if len(late) > 0 {
		slices.Sort(people)
		say = append(say, fmt.Sprintf("No reaction yet, after more than 3 days, to what the user sent to %s (%s).", strings.Join(slices.Compact(people), ", "), strings.Join(late, ", ")))
	}
	if len(say) == 0 {
		return ""
	}
	return strings.Join(say, " ") + " Start your reply by telling them in one line, then do what they asked. The inbox tool has the details."
}

// HookNotice runs each time the user sends a message in an AI tool that has
// hooks. It reads what is already on this computer, so it takes no network.
func HookNotice(tool string, input []byte) string {
	c, err := LoadConfig()
	if err != nil || c.Quiet() || scripted() || scriptedHook(tool, input) {
		return ""
	}
	b := newBoard(merge(cached(mailPath(), c.Address).Msgs, cached(recordPath(), c.Address).Msgs))
	text := chatNotice(b, c.User)
	if text != "" && tool == "gemini" {
		data, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "BeforeAgent", "additionalContext": text}})
		return string(data)
	}
	return text
}

// scriptedHook finds runs without a person from what the tool tells its hooks.
func scriptedHook(tool string, input []byte) bool {
	var in struct {
		Transcript string `json:"transcript_path"`
		Agent      string `json:"agent_id"`
	}
	_ = json.Unmarshal(input, &in)
	if in.Agent != "" {
		return true // a helper that the person's own agent started
	}
	if tool == "codex" {
		// The first line of a Codex session says what started it.
		if f, err := os.Open(in.Transcript); err == nil {
			defer f.Close()
			first, _ := bufio.NewReaderSize(f, 1<<16).ReadString('\n')
			return strings.Contains(first, `"source":"exec"`) || strings.Contains(first, `"originator":"codex_exec"`)
		}
	}
	if tool == "gemini" {
		return slices.ContainsFunc(parentArgs(), func(a string) bool { return a == "-p" || a == "--prompt" || strings.HasPrefix(a, "--prompt=") })
	}
	return false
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
		return false
	}
	os.Remove(path)
	return false
}

// showNew shows what arrived and was not shown before.
func (b *Baton) showNew(ctx context.Context) ([]*Msg, error) {
	board, err := b.Board(ctx)
	if err != nil {
		return nil, err
	}
	fresh := board.news(b.Me())
	if c, err := LoadConfig(); err != nil || c.Quiet() || len(fresh) == 0 {
		return nil, err
	}
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	show := onceMsgs("shown", fresh)
	if slices.ContainsFunc(show, func(m *Msg) bool { return t.Named(m.From) == m.From }) {
		if now, err := b.Hub.NewTeam(ctx); err == nil {
			t = now // they joined just now
		}
	}
	if len(show) > 0 {
		title, body := popupText(show, t, board, b.Me())
		Popup(title, body)
	}
	return show, nil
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
		_, err := b.showNew(ctx)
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
		// The limit is a safety net for a push that got lost.
		b.Wait(ctx, time.Minute)
	}
}
