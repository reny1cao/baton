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
	MyAI   TalkKind = "ai"     // between this person and their own AI
)

// The ids of the conversations that every person has. No one can be called that.
const (
	AITalk   = "@ai"
	TeamTalk = "@team"
)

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
	last := map[string]int{} // by work: where its last step is
	for _, m := range b.Msgs {
		e := &m.Env
		var x *Talk
		switch id := b.TalkOf(m, me, t); {
		case id == "":
			continue
		case id == AITalk:
			x = at(id, MyAI, "", "", []string{me})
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
		if e.Job != "" && x.Kind == MyAI {
			// What an AI says about its work takes the place of its last step.
			if i, ok := last[e.Job]; ok {
				x.Msgs = slices.Delete(x.Msgs, i, i+1)
				for job, j := range last {
					if j > i {
						last[job] = j - 1
					}
				}
			}
			if delete(last, e.Job); e.Step {
				last[e.Job] = len(x.Msgs)
			}
		}
		x.Msgs = append(x.Msgs, m)
	}
	return out
}

// Title is what this person calls a conversation.
func (x *Talk) Title(t *Team, me string, say Say) string {
	switch {
	case x.Kind == MyAI:
		return say("My AI")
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
	if e.In == OwnAI && m.Mine {
		return AITalk
	}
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
		if t.allOf(who, m) {
			return projectTalk(e.Project)
		}
		return "g/" + strings.Join(who, ",")
	}
	for _, u := range who {
		if u != me {
			return u
		}
	}
	return "" // a note to oneself, from before there was a place for it
}

func projectTalk(name string) string {
	if name == "" {
		return TeamTalk
	}
	return "p/" + name
}

// allOf is true when these are all who were on the team at that time.
func (t *Team) allOf(who []string, m *Msg) bool {
	return !slices.ContainsFunc(t.Members, func(p Member) bool { return p.JoinedAt <= m.When() && !slices.Contains(who, p.User) })
}

// Unread is true for what this person has not looked at. How work goes on is never
// news, and what they answered by their own hand they have seen. When only their AI
// answered it, they may not know of either.
func (b *Board) Unread(m *Msg, me string) bool {
	if m.Mine && m.Env.In != OwnAI {
		return false
	}
	return !m.Seen && !m.Env.Step && !m.Hidden() && b.withdrawn[m.Env.ID] == nil && !slices.Contains(b.typed[m.Env.ID], me)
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
