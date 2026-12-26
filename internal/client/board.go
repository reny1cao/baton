package client

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// Team state, computed from messages. There is no other database: people who
// hold the same messages always compute the same board.

type State string

const (
	Open             State = "open"
	InProgress       State = "in_progress"
	Blocked          State = "blocked"
	InReview         State = "in_review"
	ChangesRequested State = "changes_requested"
	Done             State = "done"
	Cancelled        State = "cancelled"
)

type TaskNow struct {
	Task
	Project    string
	AssignedBy string
	State      State
	// Tasks this one waits for.
	After []*TaskNow
	// The assignment and everything said about the task since.
	History []*Msg
	// Everyone who has owned it.
	owners []string
}

func (t *TaskNow) IsOpen() bool { return t.State != Done && t.State != Cancelled }

// Waits lists the unfinished tasks this one comes after.
func (t *TaskNow) Waits() (out []*TaskNow) {
	for _, d := range t.After {
		if d.IsOpen() {
			out = append(out, d)
		}
	}
	return
}
func (t *TaskNow) last() *Msg { return t.History[len(t.History)-1] }

// involved is everyone who has something to do with a task.
func (t *TaskNow) involved() []string {
	return append([]string{t.Reviewer, t.AssignedBy}, t.owners...)
}

type Project struct {
	ID     string // see ProjectOf
	Name   string
	Shares []*Msg
	Tasks  []*TaskNow
	// Newest design, final ones winning over proposals.
	Design        *Msg
	DesignVersion int
}

type Board struct {
	At       string // the state of the person's own mailbox, see WaitAfter
	Msgs     []*Msg
	ByID     map[string]*Msg
	Tasks    map[string]*TaskNow
	Projects map[string]*Project
	tasks    []*TaskNow
	projects []*Project
	answered map[string]bool
	// Who took over a message (a handoff or a checkpoint), and with which one of theirs.
	taken map[string]*Msg
	// Who said that they will not take a handoff.
	declined map[string][]string
	// What its sender took back, and with which message.
	withdrawn map[string]*Msg
	// Who said something about a message, and who did it by their own hand, so that they have seen it.
	replied, typed map[string][]string
	// Who dealt with a handoff by saying something about it, as versions before 0.2.2 have it.
	settled map[string][]string
	// Tasks that a message made ready to start.
	unblocked map[string][]*TaskNow
	// News about tasks whose assignment has not arrived yet.
	early map[string][]*Msg
	// When others are first and last heard of, by who is in a conversation, see strangers.
	mu    sync.Mutex
	there map[string]map[string][2]string
	// The projects that this person is in, by the id of their conversation.
	rooms map[string]*Room
	// What the Baton server has of them, by the id of the message.
	past map[string]bool
}

// pickReviewer picks a reviewer who is not the owner: whoever has the fewest
// reviews, and between equals the next person around the circle. With one task
// each, that gives everyone exactly one review.
func pickReviewer(owner string, people []string, load map[string]int) string {
	at := slices.Index(people, owner)
	circle := slices.Concat(people[at+1:], people[:at+1])
	circle = slices.DeleteFunc(circle, func(p string) bool { return p == owner })
	if len(circle) == 0 {
		return ""
	}
	best := slices.MinFunc(circle, func(a, b string) int { return load[a] - load[b] })
	load[best]++
	return best
}

func newBoard(input []*Msg, rooms ...Room) *Board {
	b := &Board{ByID: map[string]*Msg{}, Tasks: map[string]*TaskNow{}, Projects: map[string]*Project{}, answered: map[string]bool{}, taken: map[string]*Msg{}, declined: map[string][]string{}, withdrawn: map[string]*Msg{}, replied: map[string][]string{}, typed: map[string][]string{}, settled: map[string][]string{}, unblocked: map[string][]*TaskNow{}, early: map[string][]*Msg{}, there: map[string]map[string][2]string{}, rooms: map[string]*Room{}}
	for i := range rooms {
		b.rooms[rooms[i].ID] = &rooms[i]
	}
	// The first message to use an id keeps it, so nobody can replace or replay another's.
	for _, m := range slices.SortedFunc(slices.Values(input), byTime(func(m *Msg) string { return m.ReceivedAt })) {
		if b.ByID[m.Env.ID] == nil {
			b.ByID[m.Env.ID] = m
			b.Msgs = append(b.Msgs, m)
		}
	}
	// What was refused at first and sent again belongs where it was written, or
	// old news would undo what happened since.
	slices.SortFunc(b.Msgs, byTime(func(m *Msg) string { return first(m.SentAt, m.ReceivedAt) }))
	// Within a second only senders' clocks tell what came first, and they differ. An answer never came
	// before what it answers.
	for i := range b.Msgs {
		for j := i + 1; j < len(b.Msgs) && b.Msgs[j].When() == b.Msgs[i].When(); j++ {
			if b.Msgs[i].Env.Re == b.Msgs[j].Env.ID {
				q := b.Msgs[j]
				b.Msgs = slices.Insert(slices.Delete(b.Msgs, j, j+1), i, q)
				break
			}
		}
	}
	for _, m := range b.Msgs {
		b.unsay(m)
	}
	for _, m := range b.Msgs {
		// Only verified teammates change shared state, and what was taken back changes nothing.
		if m.From != "" && !b.Blank(m) {
			b.apply(m)
		}
	}
	for _, r := range rooms {
		if r.ID != TeamTalk {
			b.project(projectOf(r.ID))
		}
	}
	return b
}

// unsay takes the words out of what m takes back, if it takes something back.
// Questions and handoffs keep theirs: somebody's AI may be at work on one, and
// has to know what is off.
func (b *Board) unsay(m *Msg) {
	old := b.ByID[m.Env.Re]
	if m.From == "" || m.Env.Closes != Withdrawn || old == nil || old.From != m.From || old.Hidden() || !slices.Contains([]Kind{Note, Answer, Share}, old.Env.Kind) {
		return
	}
	c := *old // the mailbox still holds the old one
	c.Env.Body, c.Env.Packet, c.Env.Passed, c.Env.Mentions, c.Files = "", nil, nil, nil, nil
	b.ByID[c.Env.ID], b.Msgs[slices.Index(b.Msgs, old)] = &c, &c
	b.withdrawn[c.Env.ID] = m
}

// Blank is true for a message that has no words any more, because they were taken back.
func (b *Board) Blank(m *Msg) bool {
	return b.withdrawn[m.Env.ID] != nil && m.Env.Kind != Question && m.Env.Kind != Handoff
}

// byTime orders messages by the mail server's clock, because senders' clocks
// differ. The sender's time only settles messages from the same second.
func byTime(at func(*Msg) string) func(a, b *Msg) int {
	return func(a, b *Msg) int {
		return cmp.Or(cmp.Compare(at(a), at(b)), cmp.Compare(a.Env.At, b.Env.At), cmp.Compare(a.Env.ID, b.Env.ID))
	}
}

// ProjectOf is the project that a message belongs to: the message that opened it, or its Slug if it
// is from before 0.4. Messages do not have the name, so that nobody else hears of it, and it may be
// called like another one.
func (b *Board) ProjectOf(m *Msg) string {
	if in := m.Env.In; in != "" && in != Everyone {
		return in
	}
	return m.Env.Project
}

func (b *Board) project(id string) *Project {
	if id == "" {
		return nil
	}
	p := b.Projects[id]
	if p == nil {
		p = &Project{ID: id, Name: id}
		if r := cmp.Or(b.rooms["p/"+id], b.rooms[id]); r != nil {
			p.Name = oneLine(r.Name)
		}
		b.Projects[id] = p
		b.projects = append(b.projects, p)
	}
	return p
}

func (b *Board) apply(m *Msg) {
	env, from := &m.Env, m.From
	p, task := b.project(b.ProjectOf(m)), b.Tasks[env.Re]
	if task != nil {
		task.History = append(task.History, m)
	} else if strings.HasPrefix(env.Re, "t-") {
		b.early[env.Re] = append(b.early[env.Re], m)
		return
	}
	if env.Re != "" {
		b.replied[env.Re] = append(b.replied[env.Re], from)
		if env.Origin == nil {
			b.typed[env.Re] = append(b.typed[env.Re], from)
		}
		// Those versions told people that any answer of their agent takes a handoff off
		// the list. This one says so when it does not. Without that, work which was
		// done and answered long ago would come back as not picked up.
		if env.Closes == "" && (env.Kind == Answer || env.Kind == Review || env.Kind == Note && env.Origin != nil) {
			b.settled[env.Re] = append(b.settled[env.Re], from)
		}
	}
	switch env.Kind {
	case Answer:
		// Adding to one's own question does not answer it, and nobody answers for somebody else.
		if q := b.ByID[env.Re]; q == nil || q.From != from && (q.Env.Kind != Question || slices.Contains(q.Env.To, from)) {
			b.answered[env.Re] = true
		}
	case Note:
		switch o := b.ByID[env.Re]; {
		case o == nil:
		case env.Closes == Declined && o.Env.Kind == Handoff && slices.Contains(o.Env.To, from):
			b.declined[env.Re] = append(b.declined[env.Re], from)
		case env.Closes == Withdrawn && o.From == from && (o.Env.Kind == Question || o.Env.Kind == Handoff):
			b.withdrawn[env.Re] = m
		}
	case Handoff:
		// Somebody may have asked for this. While it is not clear which request it answers, all of them stay.
		var asked []string
		for _, q := range b.Msgs[:slices.Index(b.Msgs, m)] {
			x, y := b.ProjectOf(q), b.ProjectOf(m)
			if e := &q.Env; e.Wants == "handoff" && b.open(q) && slices.Contains(e.To, from) && slices.Contains(env.To, q.From) && (x == y || x == "" || y == "") {
				asked = append(asked, e.ID)
			}
		}
		if len(asked) == 1 {
			b.answered[asked[0]] = true
		}
	case Share:
		if p == nil || env.Share == nil {
			break
		}
		p.Shares = append(p.Shares, m)
		if env.Share.Type == "design" {
			p.DesignVersion++
			if env.Share.Final || p.Design == nil || !p.Design.Env.Share.Final {
				p.Design = m
			}
		}
	case Assign:
		for _, spec := range env.Tasks {
			if b.Tasks[spec.ID] != nil {
				continue
			}
			// Nobody reviews their own work, whatever the message says.
			if spec.Reviewer == spec.Owner {
				spec.Reviewer = ""
			}
			t := &TaskNow{Task: spec, AssignedBy: from, State: Open, History: []*Msg{m}, owners: []string{spec.Owner}}
			b.Tasks[spec.ID] = t
			b.tasks = append(b.tasks, t)
			if p != nil {
				t.Project = p.Name
				p.Tasks = append(p.Tasks, t)
			}
		}
		// All of them exist now, so each can point at the others.
		for _, spec := range env.Tasks {
			t := b.Tasks[spec.ID]
			for _, id := range t.DependsOn {
				if d := b.Tasks[id]; d != nil && t.History[0] == m && !d.needs(t) {
					t.After = append(t.After, d)
				}
			}
		}
		for _, spec := range env.Tasks {
			news := b.early[spec.ID]
			delete(b.early, spec.ID)
			for _, m := range news {
				b.apply(m)
			}
		}
	case Claim:
		if old := b.ByID[env.Re]; task == nil && old != nil && old != m {
			b.taken[env.Re] = m
		}
	}
	if task == nil {
		return
	}
	was := task.IsOpen()
	switch {
	case env.Kind == TaskUpdate && env.Status == "cancelled":
		if from == task.AssignedBy || from == task.Owner {
			task.State = Cancelled
		}
	case env.Kind == TaskUpdate && env.Status != "" && from == task.Owner:
		task.State = State(env.Status)
		// An owner cannot skip review: "done" means "ready for review" when there is a reviewer.
		if env.Status == "done" || env.Status == "ready_for_review" {
			task.State = InReview
			if task.Reviewer == "" {
				task.State = Done
			}
		}
	case env.Kind == Review && from == task.Reviewer && task.State == InReview:
		switch env.Verdict {
		case "approve":
			task.State = Done
		case "request_changes":
			task.State = ChangesRequested
		}
	case env.Kind == Claim && task.IsOpen() && from != task.Owner:
		previous := task.Owner
		task.Owner = from
		task.owners = append(task.owners, from)
		if task.Reviewer == from {
			task.Reviewer = task.AssignedBy
			if task.AssignedBy == from {
				task.Reviewer = previous
			}
		}
		if task.State == Blocked {
			task.State = Open
		}
	}
	if was && !task.IsOpen() {
		for _, t := range b.tasks {
			if t.IsOpen() && slices.Contains(t.After, task) && len(t.Waits()) == 0 {
				b.unblocked[env.ID] = append(b.unblocked[env.ID], t)
			}
		}
	}
}

// needs is true when t comes after other, directly or not.
func (t *TaskNow) needs(other *TaskNow) bool {
	seen := map[*TaskNow]bool{}
	var walk func(*TaskNow) bool
	walk = func(t *TaskNow) bool {
		if seen[t] {
			return false
		}
		seen[t] = true
		return t == other || slices.ContainsFunc(t.After, walk)
	}
	return walk(t)
}

// toldAll is true for what somebody said about the task to all who have to do with
// it, or to the whole team, as versions before 0.2.2 did. It is part of the task.
func (t *TaskNow) toldAll(m *Msg, team *Team) bool {
	missed := func(who []string) bool {
		return slices.ContainsFunc(who, func(u string) bool { return u != "" && u != m.From && !slices.Contains(m.Env.To, u) })
	}
	inside := t.involved()
	return m.Env.Re == t.ID && m.Env.Kind == Note && (slices.Contains(inside, m.From) && !missed(inside) ||
		!missed(each(team.Members, func(p Member) string { return p.User })))
}

// thread is every message in a conversation, oldest first.
func (b *Board) thread(id string) (out []*Msg) {
	root := id
	if m := b.ByID[id]; m != nil {
		root = m.Env.Thread
	} else if t := b.Tasks[id]; t != nil {
		root = t.History[0].Env.Thread
	}
	for _, m := range b.Msgs {
		if m.Env.Thread == root {
			out = append(out, m)
		}
	}
	return
}

// about is everything said about a message or a task, oldest first.
func (b *Board) about(id string) (out []*Msg) {
	x := b.Tasks[id]
	if x == nil {
		return b.thread(id)
	}
	seen := map[*Msg]bool{}
	for _, m := range b.Msgs {
		// What was said about the task, and the replies to that.
		if slices.Contains(x.History, m) || (m.Env.Re != "" && seen[b.ByID[m.Env.Re]]) {
			seen[m] = true
			out = append(out, m)
		}
	}
	return
}

// concerns says whether a message is this person's business. Task news goes to
// the whole team, so that everyone can see the state, but only those involved
// want to be told about it.
func (b *Board) concerns(m *Msg, me string) bool {
	env := &m.Env
	if m.Mine || m.From == "" {
		return false
	}
	if slices.ContainsFunc(b.unblocked[env.ID], func(t *TaskNow) bool { return t.Owner == me }) {
		return true
	}
	if env.In != "" && (env.Kind == Note || env.Kind == Answer) && env.Closes == "" {
		return b.Calls(m, me) // the rest of what is said in a group is there to be looked at
	}
	switch env.Kind {
	case Assign:
		return slices.ContainsFunc(env.Tasks, func(t Task) bool { return t.Owner == me || t.Reviewer == me })
	case TaskUpdate, Review, Claim:
		if t := b.Tasks[env.Re]; t != nil {
			return slices.Contains(t.involved(), me)
		}
		about := b.ByID[env.Re]
		return about != nil && about.Mine
	}
	return true
}

// recent is how far back an agent looks for the work that a new handoff may continue.
const recent = 30 * 24 * time.Hour

func age(m *Msg) time.Duration {
	at, err := time.Parse(time.RFC3339, m.ReceivedAt)
	if err != nil {
		return 0
	}
	return time.Since(at)
}

// waitsFor lists who has neither taken nor declined a handoff yet. Reading it is
// not taking it, and neither is a reply: "I will look at it tomorrow" must not
// make the work disappear for both of them.
func (b *Board) waitsFor(m *Msg) (out []string) {
	id := m.Env.ID
	if t := b.taken[id]; m.Env.Kind != Handoff || b.withdrawn[id] != nil || (t != nil && t.From != m.From) {
		return nil
	}
	for _, u := range m.Env.To {
		if !slices.Contains(b.declined[id], u) && !slices.Contains(b.settled[id], u) {
			out = append(out, u)
		}
	}
	return
}

// open is true for a question that still wants an answer.
func (b *Board) open(q *Msg) bool {
	return q.Env.Kind == Question && !b.answered[q.Env.ID] && b.withdrawn[q.Env.ID] == nil
}

// Since is what was said in the same conversation after a question. People do not quote in a
// chat of two, so the answer may be among it, and so may "one moment" or a word about lunch.
// Only somebody who knows why it was asked can tell, and only with all of it in view.
type Since struct {
	Words []*Msg
	// How many came before these.
	Left int
	// What else the same person was asked there and has not answered. "Yes" may belong to that.
	Also []*Msg
}

// since has at most so many words, and none when nobody but the one who asked said something.
func (b *Board) since(q *Msg, me string, t *Team, most int) (s Since) {
	q = b.ByID[q.Env.ID]
	talk, theirs, after := b.TalkOf(q, me, t), false, false
	for _, m := range b.Msgs {
		e, re := &m.Env, b.ByID[m.Env.Re]
		after = after || m == q
		if m == q || b.TalkOf(m, me, t) != talk || m.Hidden() || b.Blank(m) {
			continue
		}
		asks := m.From == q.From && e.Kind == Question && b.open(m)
		if asks && slices.ContainsFunc(e.To, func(u string) bool { return slices.Contains(q.Env.To, u) }) {
			s.Also = append(s.Also, m)
		}
		if !after {
			continue
		}
		switch about := re == q; {
		case m.From == q.From:
			if e.Kind != Note && !asks {
				continue
			}
		case about && (e.Kind == Note || e.Kind == Answer):
			theirs = true
		case e.Kind != Note || !slices.Contains(q.Env.To, m.From):
			continue
		case re != nil && re.From != q.From && re.From != m.From, len(e.Mentions) > 0 && !slices.Contains(e.Mentions, q.From):
			continue // said to somebody else
		default:
			theirs = true
		}
		s.Words = append(s.Words, m)
	}
	if !theirs {
		return Since{}
	}
	s.Left = max(0, len(s.Words)-most)
	s.Words = s.Words[s.Left:]
	return s
}

// asked is true for an answer to a question that this person's AI wrote.
func (b *Board) asked(m *Msg) bool {
	q := b.ByID[m.Env.Re]
	return q != nil && q.Mine && q.Env.Origin != nil
}

// byHand is true when a person answered a question themselves, and not their AI.
func (b *Board) byHand(q *Msg) bool {
	return slices.ContainsFunc(b.Msgs, func(m *Msg) bool {
		return m.Env.Kind == Answer && m.Env.Re == q.Env.ID && m.Env.Origin == nil && !b.Blank(m)
	})
}

// silent is who has not reacted to a question or handoff yet, and what they have not done.
func (b *Board) silent(m *Msg) (who []string, what string) {
	if m.Env.Kind == Question {
		return m.Env.To, "has not answered yet"
	}
	return b.waitsFor(m), "has not picked it up yet"
}

type Waiting struct {
	Questions, Handoffs, Answers []*Msg
	// Answers to what an AI of theirs asked, which they saw and no AI did.
	Known          []*Msg
	Reviews, Tasks []*TaskNow
	Updates        []*Msg
	// What this person sent that nobody has dealt with yet.
	Sent []*Msg
	// Their work that is with a reviewer.
	Given []*TaskNow
}

// waiting is what this person should look at, most urgent kinds separated out.
func (b *Board) waiting(me string) (w Waiting) {
	for _, m := range b.Msgs {
		switch k := m.Env.Kind; {
		case m.Mine && !m.Done && (b.open(m) || len(b.waitsFor(m)) > 0):
			w.Sent = append(w.Sent, m)
		case m.Mine:
		case k == Question:
			if slices.Contains(m.Env.To, me) && b.open(m) && !m.Done {
				w.Questions = append(w.Questions, m)
			}
		case k == Handoff:
			if slices.Contains(b.waitsFor(m), me) && !m.Done {
				w.Handoffs = append(w.Handoffs, m)
			}
		case k == Answer && m.Seen && !m.Heard && !b.Blank(m) && b.asked(m) && age(m) < recent:
			w.Known = append(w.Known, m)
		case m.Seen || m.Heard || m.Env.Opens != nil || b.Blank(m):
		case m.Env.Closes == Withdrawn && b.withdrawn[m.Env.Re] == m && b.Blank(b.ByID[m.Env.Re]) && !b.ByID[m.Env.Re].Heard:
			// Nothing is left of either. An AI that has read it has to know that it is off.
		case k == Answer:
			w.Answers = append(w.Answers, m)
		case b.concerns(m, me):
			w.Updates = append(w.Updates, m)
		}
	}
	for _, t := range b.tasks {
		if t.Reviewer == me && t.State == InReview {
			w.Reviews = append(w.Reviews, t)
		}
		switch {
		case t.Owner != me || !t.IsOpen():
		case t.State == InReview:
			w.Given = append(w.Given, t)
		default:
			w.Tasks = append(w.Tasks, t)
		}
	}
	// A task that is on one of these lists is not news as well.
	w.Updates = slices.DeleteFunc(w.Updates, func(m *Msg) bool {
		if m.Env.Kind == Assign {
			return slices.ContainsFunc(m.Env.Tasks, func(t Task) bool { return t.Owner == me })
		}
		t := b.Tasks[m.Env.Re]
		return m.Env.Kind == TaskUpdate && m.Env.Status == "ready_for_review" && t != nil && t.Reviewer == me
	})
	// What can be done now comes first.
	slices.SortStableFunc(w.Tasks, func(a, b *TaskNow) int { return len(a.Waits()) - len(b.Waits()) })
	return
}

// text is everything a message says, for searching.
func text(m *Msg) string {
	packet, _ := json.Marshal(m.Env.Packet)
	tasks, _ := json.Marshal(m.Env.Tasks)
	passed, _ := json.Marshal(m.Env.Passed)
	files := strings.Join(each(m.Files, func(f File) string { return f.Name }), " ")
	return strings.ToLower(strings.Join([]string{m.Env.ID, m.From, m.Env.Project, m.Env.Body, files, string(packet), string(tasks), string(passed)}, " "))
}

// search finds messages that hold every word, newest first.
func (b *Board) search(query string, most int) (out []*Msg) {
	words := strings.Fields(strings.ToLower(query))
	for _, m := range slices.Backward(b.Msgs) {
		s := text(m)
		// Whoever looks for words that are bold in part does not see the signs for that
		s += "\n" + strings.NewReplacer("*", "", "`", "", "~", "").Replace(s)
		if len(out) < most && !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(s, w) }) {
			out = append(out, m)
		}
	}
	return
}

type Unfinished struct {
	Tasks            []*TaskNow
	Msgs, Questions  []*Msg
	ContinuedByOther []*Msg
}

// unfinished is a teammate's open work, as far as this person can see.
func (b *Board) unfinished(who, me, topic string) (u Unfinished) {
	words := slices.DeleteFunc(strings.Fields(strings.ToLower(topic)), func(w string) bool { return len(w) < 3 })
	about := func(s string) bool {
		return len(words) == 0 || slices.ContainsFunc(words, func(w string) bool { return strings.Contains(s, w) })
	}
	for _, t := range b.tasks {
		if t.Owner == who && t.IsOpen() && about(strings.ToLower(t.Project+" "+t.Title+" "+t.Detail)) {
			u.Tasks = append(u.Tasks, t)
		}
	}
	for _, m := range b.Msgs {
		if m.From != who || !about(text(m)) {
			continue
		}
		if b.open(m) {
			u.Questions = append(u.Questions, m)
		}
		if m.Env.Kind == Handoff && b.withdrawn[m.Env.ID] == nil || (m.Env.Kind == Share && m.Env.Share.Type == "checkpoint") {
			if t := b.taken[m.Env.ID]; t != nil && t.From != me {
				u.ContinuedByOther = append(u.ContinuedByOther, m)
			} else {
				u.Msgs = append(u.Msgs, m)
			}
		}
	}
	u.Msgs = u.Msgs[max(0, len(u.Msgs)-5):]
	return
}
