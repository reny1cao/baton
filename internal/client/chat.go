package client

import (
	"slices"
	"strings"

	. "github.com/reny1cao/baton/internal/wire"
)

// Conversations. Nobody keeps a list of them: which one a message belongs to
// follows from who can see it. What the whole team can see is in its project,
// what two people wrote each other is between those two, and so on. So nothing
// that was private can turn up in front of others, whichever version wrote it.

type TalkKind string

const (
	Group  TalkKind = "group"  // a project, or a few people
	Person TalkKind = "person" // between this person and one other
)

// TeamTalk is the conversation that everybody is in. No one can be called that.
const TeamTalk = "@team"

// Talk is one conversation, as this person sees it.
type Talk struct {
	// The username of the other person, "p/" and a project, the id of the message
	// that opened it, or "g/" and the people in it.
	ID   string
	Kind TalkKind
	// What it is called, or "" when it goes by the people in it.
	Name    string
	Project string
	// Everyone in it, this person included. Nil: the whole team, whoever that is.
	Who []string
	// What was said, oldest first.
	Msgs []*Msg
	// When it began, if nothing was said yet.
	Opened string
}

// Talks sorts what this person has into conversations.
func (b *Board) Talks(me string, t *Team) (out []*Talk) {
	all := map[string]*Talk{}
	at := func(id string, kind TalkKind, name, project string, who []string) *Talk {
		x := all[id]
		if x == nil {
			x = &Talk{ID: id, Kind: kind, Name: name, Project: project, Who: who}
			all[id] = x
			out = append(out, x)
		}
		return x
	}
	for _, m := range b.Msgs {
		e := &m.Env
		var x *Talk
		switch id := b.TalkOf(m, me, t); {
		case id == "":
			continue
		case id == TeamTalk:
			x = at(id, Group, t.Name, "", nil)
		case strings.HasPrefix(id, "p/"):
			x = at(id, Group, id[2:], id[2:], nil)
		case strings.HasPrefix(id, "g/"):
			x = at(id, Group, "", "", strings.Split(id[2:], ","))
		case e.In == id: // in the one that this message opened
			o := &b.ByID[id].Env
			x = at(id, Group, o.Opens.Name, Slug(o.Opens.Name), b.room(id))
		default:
			x = at(id, Person, "", "", []string{id, me})
		}
		if e.Opens != nil {
			if x.Opened = m.When(); e.Opens.Name != "" {
				x.Name = e.Opens.Name
			}
			continue
		}
		if e.Closes == Withdrawn {
			continue // what it takes back says so itself
		}
		x.Msgs = append(x.Msgs, m)
	}
	return out
}

// Title is what this person calls a conversation.
func (x *Talk) Title(t *Team, me string, say Say) string {
	switch {
	case x.Kind == Person:
		return t.Named(x.ID)
	case x.Name != "":
		return x.Name
	}
	others := slices.DeleteFunc(slices.Clone(x.Who), func(u string) bool { return u == me })
	return strings.Join(each(others, t.Named), say(", "))
}

// room is who is in a conversation that somebody opened for a few people, or nil.
func (b *Board) room(id string) []string {
	m := b.ByID[id]
	if m == nil || m.Env.Opens == nil || m.Env.Opens.People == nil || m.From == "" {
		return nil
	}
	who := append(slices.Clone(m.Env.Opens.People), m.From)
	slices.Sort(who)
	return slices.Compact(who)
}

// TalkOf is the id of the conversation that a message is in.
func (b *Board) TalkOf(m *Msg, me string, t *Team) string {
	e := &m.Env
	if m.From == "" {
		return m.Address // not from this team, or not certainly. It is not mixed with what is.
	}
	who := e.Audience()
	who[slices.Index(who, e.From)] = m.From // e.From is only what the message says
	switch {
	case e.In == Everyone || e.In == "" && public(e):
		return projectTalk(e.Project)
	case e.In != "":
		// Only someone who is in it can say something there.
		if in := b.room(e.In); slices.Contains(in, m.From) && slices.Contains(in, me) {
			return e.In
		}
	}
	if !slices.Contains(who, me) {
		return m.From // it came to this person all the same, whatever it says
	}
	slices.Sort(who)
	if who = slices.Compact(who); len(who) > 2 {
		if t.allOf(who, m) && !b.strangers(t, who, m) {
			return projectTalk(e.Project)
		}
		return "g/" + strings.Join(who, ",")
	}
	for _, u := range who {
		if u != me {
			return u
		}
	}
	return "" // a note to oneself: a conversation has two in it
}

func projectTalk(name string) string {
	if name == "" {
		return TeamTalk
	}
	return "p/" + name
}

// allOf is true when these are all who were on the team at that time.
func (t *Team) allOf(who []string, m *Msg) bool {
	return !slices.ContainsFunc(slices.Concat(t.Members, t.Left), func(p Member) bool {
		return p.JoinedAt <= m.When() && (p.LeftAt == "" || p.LeftAt >= m.When()) && !slices.Contains(who, p.User)
	})
}

// strangers is true when somebody else was there at that time who left before anybody noted that
// (0.3): from the first to the last that these people know of them. Each of them has the same
// messages for that, so nobody finds it in another conversation than the others.
func (b *Board) strangers(t *Team, who []string, m *Msg) bool {
	key := strings.Join(who, ",")
	b.mu.Lock()
	defer b.mu.Unlock()
	there, found := b.there[key]
	if !found {
		there = map[string][2]string{}
		for _, m := range b.Msgs {
			all := m.Env.Audience()
			if m.From == "" || !public(&m.Env) && slices.ContainsFunc(who, func(u string) bool { return !slices.Contains(all, u) }) {
				continue
			}
			for _, u := range all {
				if !slices.Contains(who, u) {
					there[u] = [2]string{first(there[u][0], m.When()), m.When()}
				}
			}
		}
		b.there[key] = there
	}
	for u, at := range there {
		noted := slices.ContainsFunc(slices.Concat(t.Members, t.Left), func(p Member) bool { return p.User == u })
		if !noted && at[0] <= m.When() && m.When() <= at[1] {
			return true
		}
	}
	return false
}

// Unread is true for what this person has not looked at. What they answered by their
// own hand they have seen. When only their AI answered it, they may not know of either.
func (b *Board) Unread(m *Msg, me string) bool {
	return !m.Mine && !m.Seen && !m.Hidden() && b.withdrawn[m.Env.ID] == nil && !slices.Contains(b.typed[m.Env.ID], me)
}

// Calls is true when a message among several people is meant for this one.
func (b *Board) Calls(m *Msg, me string) bool {
	e := &m.Env
	if m.Mine {
		return false
	}
	if slices.Contains(e.Mentions, me) {
		return true
	}
	if slices.ContainsFunc(b.unblocked[e.ID], func(t *TaskNow) bool { return t.Owner == me }) {
		return true
	}
	task := b.Tasks[e.Re]
	switch e.Kind {
	case Question, Handoff:
		return slices.Contains(e.To, me)
	case Note, Answer:
		if e.In == "" { // from a mail app, or a version that wrote only to those who were meant
			return slices.Contains(e.To, me)
		}
	case Assign:
		return slices.ContainsFunc(e.Tasks, func(t Task) bool { return t.Owner == me })
	case TaskUpdate:
		return task != nil && task.Reviewer == me && (e.Status == "ready_for_review" || e.Status == "done")
	case Review:
		if task != nil {
			return task.Owner == me && e.Verdict != "comment"
		}
	case Claim:
		if task != nil {
			return slices.Contains(task.owners, me)
		}
	}
	// An answer to what they said.
	about := b.ByID[e.Re]
	return about != nil && about.Mine
}

// Rings is what is worth a sound: all that was written to this person, and of what
// was said among several people, what is meant for them.
func (b *Board) Rings(me string, t *Team) (out []*Msg) {
	for _, m := range b.Msgs {
		if m.Heard || !b.Unread(m, me) || m.From == "" {
			continue
		}
		if id := b.TalkOf(m, me, t); id == "" || (id == TeamTalk || strings.HasPrefix(id, "p/") || id == m.Env.In) && !b.Calls(m, me) {
			continue
		}
		out = append(out, m)
	}
	return
}
