package client

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// What a person has to know at this moment. A notification is over in seconds,
// so it must never be the only place where something is. This is that place: a
// thing stays in it until it is dealt with, and everything that shows it (the
// menu bar, the pages, the number on a phone) shows the same.

// Thing is one matter that waits for this person.
type Thing struct {
	ID   string   // of the message or the task, to open it
	Msg  *Msg     // what brought it here
	Task *TaskNow // when it is about a task
	// The person has to do something. Otherwise it is only to be read.
	Act bool
	// When it comes back, for what was put off.
	Until time.Time
	quiet bool // it waits without a sound
}

type Now struct {
	// The first one matters most.
	Things []Thing
	// Put off by the person, soonest first.
	Later []Thing
}

// Now is what waits for this person at that time.
func (b *Board) Now(me string, at time.Time) (n Now) {
	w := b.waiting(me)
	var all []Thing
	add := func(t Thing) {
		if t.Msg == nil {
			return
		}
		if until := t.Msg.Later[t.ID]; until > at.Unix() && !b.stirred(t.ID) {
			t.Until = time.Unix(until, 0)
			n.Later = append(n.Later, t)
			return
		}
		all = append(all, t)
	}
	// Somebody stands still until these are answered.
	for _, m := range w.Questions {
		add(Thing{ID: m.Env.ID, Msg: m, Act: true})
	}
	for _, t := range w.Reviews {
		add(Thing{ID: t.ID, Msg: t.lastBy(t.Owner), Task: t, Act: true})
	}
	for _, t := range w.Tasks {
		if t.State == ChangesRequested {
			add(Thing{ID: t.ID, Msg: t.lastBy(t.Reviewer), Task: t, Act: true})
		}
	}
	for _, m := range w.Handoffs {
		add(Thing{ID: m.Env.ID, Msg: m, Act: true})
	}
	for _, t := range w.Tasks {
		// What they took or gave themselves needs no telling.
		if t.State == Open && len(t.Waits()) == 0 && t.AssignedBy != me && len(t.owners) == 1 {
			add(Thing{ID: t.ID, Msg: b.start(t), Task: t, Act: true})
		}
	}
	// What came back to them, and what was said to them.
	for _, m := range w.Answers {
		add(Thing{ID: m.Env.ID, Msg: m})
	}
	for _, m := range w.Updates {
		if m.Env.Kind == Note && m.Env.Closes == Declined {
			add(Thing{ID: m.Env.ID, Msg: m})
		}
	}
	for _, m := range w.Updates {
		if m.Env.Kind == Note && m.Env.Closes == "" {
			add(Thing{ID: m.Env.ID, Msg: m, quiet: true})
		}
	}
	n.Things = all
	slices.SortStableFunc(n.Later, func(a, b Thing) int { return a.Until.Compare(b.Until) })
	return
}

// start is the message that made a task ready to begin: the one that finished what it waited for, or else the assignment.
func (b *Board) start(t *TaskNow) *Msg {
	for id, ready := range b.unblocked {
		if slices.Contains(ready, t) {
			return b.ByID[id]
		}
	}
	return t.History[0]
}

func (t *TaskNow) lastBy(user string) *Msg {
	for _, m := range slices.Backward(t.History) {
		if m.From == user {
			return m
		}
	}
	return t.last()
}

// stirred is true when a teammate said something that this person has not seen. What was put off comes back then.
func (b *Board) stirred(id string) bool {
	return slices.ContainsFunc(b.about(id), func(m *Msg) bool { return !m.Mine && !m.Seen && m.From != "" })
}

// Meanwhile is what happened without needing this person: not read yet, or from
// the last day. Of what was said about one matter, only the newest.
func (b *Board) Meanwhile(me string, at time.Time) (out []*Msg) {
	n := b.Now(me, at)
	shown := map[string]bool{}
	for _, t := range slices.Concat(n.Things, n.Later) {
		shown[t.Msg.Env.ID], shown[t.ID] = true, true
	}
	for _, m := range slices.Backward(b.Msgs) {
		e := &m.Env
		if m.Mine || e.Kind == Question || e.Kind == Handoff || !b.concerns(m, me) || m.Seen && (m.Shared || age(m) > 24*time.Hour) || shown[e.ID] || e.Re != "" && shown[e.Re] {
			continue
		}
		// What they reacted to since is behind them.
		if e.Re != "" && slices.ContainsFunc(b.about(e.Re), func(x *Msg) bool { return x.Mine && x.ReceivedAt >= m.ReceivedAt && x.Env.ID != e.Re }) {
			continue
		}
		if e.Kind == Assign && !slices.ContainsFunc(e.Tasks, func(t Task) bool { return !shown[t.ID] }) {
			continue
		}
		shown[first(e.Re, e.ID)] = true
		out = append(out, m)
	}
	return
}

// Ring is something worth a sound, once. The key says which once.
type Ring struct {
	Key string
	Thing
}

// Rings are the things that this person has not reacted to, and those that come back after they were put off.
func (b *Board) Rings(me string, at time.Time) (out []Ring) {
	had := map[string]bool{}
	for _, t := range b.Now(me, at).Things {
		key := t.Msg.Env.ID
		if until := t.Msg.Later[t.ID]; until > 0 && until <= at.Unix() {
			key = fmt.Sprintf("later:%s:%d", t.ID, until)
		} else if t.quiet || t.Msg.Seen || slices.Contains(b.replied[key], me) {
			continue
		}
		if !had[key] {
			had[key] = true
			out = append(out, Ring{key, t})
		}
	}
	return
}

// Next is when something that was put off comes back, or zero.
func (n Now) Next() time.Time {
	if len(n.Later) == 0 {
		return time.Time{}
	}
	return n.Later[0].Until
}

// ---- Putting off ----------------------------------------------------------------

// laterKeyword marks a message on the mail server, so that all of a person's
// devices know. It ends in what is put off and until when.
const laterKeyword = "baton-later-"

func laterFrom(keywords map[string]bool) (out map[string]int64) {
	for k, on := range keywords {
		rest, ok := strings.CutPrefix(k, laterKeyword)
		at := strings.LastIndex(rest, "-")
		if !ok || !on || at < 0 {
			continue
		}
		if until, err := strconv.ParseInt(rest[at+1:], 10, 64); err == nil {
			if out == nil {
				out = map[string]int64{}
			}
			out[rest[:at]] = max(out[rest[:at]], until)
		}
	}
	return
}

// PutOff takes something from a person's sight until then. A zero time brings it back. Nobody is told.
func (b *Baton) PutOff(ctx context.Context, board *Board, id string, until time.Time) error {
	n := board.Now(b.Me(), time.Now())
	all := slices.Concat(n.Things, n.Later)
	i := slices.IndexFunc(all, func(t Thing) bool { return t.ID == id })
	if i < 0 || all[i].Msg.Shared {
		return fmt.Errorf("This is not waiting for you any more.")
	}
	m := all[i].Msg
	// It counts as seen from here on, so that only something new brings it back early.
	if err := b.Read(ctx, slices.DeleteFunc(board.about(id), func(x *Msg) bool { return x.Mine })); err != nil {
		return err
	}
	if old := m.Later[id]; old > 0 {
		if err := b.mailbox.mark(ctx, []*Msg{m}, fmt.Sprint(laterKeyword, id, "-", old), false); err != nil {
			return err
		}
	}
	if until.IsZero() {
		return nil
	}
	return b.mailbox.mark(ctx, []*Msg{m}, fmt.Sprint(laterKeyword, id, "-", until.Unix()), true)
}

// ---- For the app in the menu bar --------------------------------------------------

// Desk is what the app in the menu bar shows, in the reader's language.
type Desk struct {
	Mark  string     `json:"mark"`  // of all of this, to ask only for something else
	Count int        `json:"count"` // how many things wait
	Title string     `json:"title"` // the first: "Alex asks you"
	About string     `json:"about"` // and what it is about
	Age   string     `json:"age"`   // when it waits for a day or more
	Many  string     `json:"many"`  // "3 things wait for you"
	Later int        `json:"later"` // put off
	Waits []string   `json:"waits"` // the ids of all that wait
	Rings []DeskRing `json:"rings"`
}
type DeskRing struct {
	Key   string `json:"key"`
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}
