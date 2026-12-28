package server

import (
	"context"
	"encoding/json"
	"errors"
	"hash/crc32"
	"hash/fnv"
	"html"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/jmap"
	"github.com/reny1cao/baton/internal/wire"
)

// The conversations, as the program in the browser gets them (site/app.js). It
// draws what it is told here, and works out nothing about messages by itself.

type person struct {
	U string `json:"u"`
	N string `json:"n"`
	H int    `json:"h"`           // see number
	A string `json:"a,omitempty"` // what they do and know about
}

type chat struct {
	ID  string   `json:"id"`
	K   string   `json:"k"` // see client.TalkKind
	N   string   `json:"n"`
	H   int      `json:"h"` // tells it from others with the same people, by its face
	Who []string `json:"who"`
	// What this person has not seen.
	New []string `json:"nw"`
	// In a group: which of these are meant for them, and which call them by name.
	Hits  []string `json:"hits"`
	Named []string `json:"named"`
	T     int64    `json:"t"`
	// There is more than the page has. Only said together with messages.
	More *bool `json:"more,omitempty"`
	// With this it has all from the oldest of these messages on.
	Asked bool `json:"asked,omitempty"`
	// These messages go with those that the page has already, see kept.
	Joins bool `json:"joins,omitempty"`
	// Nobody reads what would be written here.
	Shut bool     `json:"shut,omitempty"`
	Left []string `json:"left,omitempty"`
}

type attached struct {
	N   string `json:"n"`
	S   int    `json:"s"`
	Pic bool   `json:"pic,omitempty"`
	Txt bool   `json:"txt,omitempty"` // it can be read here
	URL string `json:"url"`
	W   int    `json:"w,omitempty"`
	H   int    `json:"h,omitempty"`
	// What it looks like from afar, see pictures.go.
	Tiny string `json:"tiny,omitempty"`
}

type line struct {
	ID    string     `json:"id"`
	C     string     `json:"c"`
	F     string     `json:"f"`
	N     string     `json:"n,omitempty"` // of somebody who is not here any more
	AI    bool       `json:"ai,omitempty"`
	T     int64      `json:"t"`
	X     string     `json:"x"`           // the words, to copy and to search
	H     string     `json:"h,omitempty"` // and as they look, where that is more than text
	Title string     `json:"title,omitempty"`
	Kind  string     `json:"kind,omitempty"` // the word before the title, such as “Handoff”
	Re    string     `json:"re,omitempty"`
	Q     *quoted    `json:"q,omitempty"` // that one, for a page that does not have it
	At    []string   `json:"at,omitempty"`
	Files []attached `json:"files,omitempty"`
	Long  bool       `json:"long,omitempty"`
	Gone  bool       `json:"gone"`
	Fixed bool       `json:"fixed,omitempty"` // it cannot be taken back
	// Of what this person or their AI sent: how many it was for, have got it, and have seen it.
	Of   int `json:"of"`
	Got  int `json:"got"`
	Seen int `json:"seen"`
	// The page may not have it, and then it need not know.
	Old bool   `json:"old,omitempty"`
	V   string `json:"v"` // a fingerprint of all of the above but Old
}

type quoted struct {
	F     string `json:"f"`
	AI    bool   `json:"ai,omitempty"`
	X     string `json:"x"`
	N     string `json:"n,omitempty"`
	Title string `json:"title,omitempty"`
	Gone  bool   `json:"gone,omitempty"`
}

var ends, tags = regexp.MustCompile(`</(p|li|h\d|pre|td|blockquote)>|<br>`), regexp.MustCompile(`<[^>]+>`)

// says is whether these words can be read in it. The signs in what an AI wrote cannot, nor who wrote it.
func (y *line) says(words string) bool {
	text := y.X
	if y.H != "" {
		text = html.UnescapeString(tags.ReplaceAllString(ends.ReplaceAllString(y.H, " "), ""))
	}
	text = strings.ToLower(y.Title + " " + text + " " + strings.Join(each(y.Files, func(f attached) string { return f.N }), " "))
	return !slices.ContainsFunc(strings.Fields(strings.ToLower(words)), func(w string) bool { return !strings.Contains(text, w) })
}

type news struct {
	People []person `json:"people,omitempty"`
	Chats  []chat   `json:"chats,omitempty"`
	Msgs   []line   `json:"msgs"`
	// Conversations that this person is not in any more.
	Gone []string `json:"gone,omitempty"`
	// Who did not get what was just sent, though others did.
	Missed string `json:"missed,omitempty"`
}

// looking is one person's conversations at one moment.
type looking struct {
	*Hub
	v     *view
	b     *client.Board
	team  *client.Team
	talks []*client.Talk
	rooms []string // the ids of all projects here, in the order in which they began
}

func (h *Hub) conversations(v *view, b *client.Board) *looking {
	l := &looking{Hub: h, v: v, b: b, team: h.circle(v.Me.User)}
	l.talks = b.Talks(v.Me.User, l.team)
	h.mu.Lock()
	for _, r := range h.state.Rooms {
		l.rooms = append(l.rooms, r.ID)
	}
	h.mu.Unlock()
	has := func(id string) bool {
		return slices.ContainsFunc(l.talks, func(x *client.Talk) bool { return x.ID == id })
	}
	// One can write to everybody one knows before anything was said.
	for _, m := range l.team.Members {
		if m.User != v.Me.User && !has(m.User) {
			l.talks = append(l.talks, &client.Talk{ID: m.User, Kind: client.Person, Who: []string{m.User, v.Me.User}})
		}
	}
	return l
}

func (l *looking) me() string { return l.v.Me.User }

func (l *looking) talk(id string) *client.Talk {
	if i := slices.IndexFunc(l.talks, func(x *client.Talk) bool { return x.ID == id }); i >= 0 {
		return l.talks[i]
	}
	return nil
}

func (l *looking) people() (out []person) {
	for _, m := range l.team.Members {
		out = append(out, person{m.User, m.Name, l.v.number(m.User), wire.Join(" · ", m.Role, strings.Join(m.Knows, l.v.say(", ")))})
	}
	return
}

// canon is the name of a conversation that is the same for everyone in it.
func (l *looking) canon(x *client.Talk) string {
	if x.Kind == client.Person {
		return between(x.ID, l.me())
	}
	return x.ID
}

func (l *looking) chat(x *client.Talk) chat {
	c := chat{ID: x.ID, K: string(x.Kind), N: x.Title(l.team, l.me(), l.v.say), H: slices.Index(l.rooms, x.ID), Who: x.Who, New: []string{}, Hits: []string{}, Named: []string{}}
	switch x.Kind {
	case client.Person:
		c.Who, c.H = []string{x.ID}, l.v.number(x.ID)
		c.Shut = l.v.number(x.ID) == nobody
	case client.Group:
		if c.H < 0 {
			c.H = int(crc32.ChecksumIEEE([]byte(x.ID)) % 24)
		}
		if strings.HasPrefix(x.ID, "g/") { // it is these people, and without one of them it is another conversation
			for _, u := range x.Who {
				if l.v.number(u) == nobody {
					c.Shut, c.Left = true, append(c.Left, l.team.Named(u))
				}
			}
		}
		// Whoever left gets nothing more of it
		c.Who = slices.DeleteFunc(slices.Clone(x.Who), func(u string) bool { return l.v.number(u) == nobody })
	}
	if at, err := time.Parse(time.RFC3339, x.Opened); err == nil {
		c.T = at.UnixMilli()
	}
	small := strings.HasPrefix(x.ID, "g/") // a few people, all of whom are meant
	for _, m := range x.Msgs {
		if !l.b.Unread(m, l.me()) {
			continue
		}
		c.New = append(c.New, m.Env.ID)
		if x.Kind == client.Group && (small || l.b.Calls(m, l.me())) {
			c.Hits = append(c.Hits, m.Env.ID)
			if slices.Contains(m.Env.Mentions, l.me()) || slices.Contains(m.Env.To, l.me()) && (m.Env.Kind == wire.Question || m.Env.Kind == wire.Handoff) ||
				slices.ContainsFunc(m.Env.Tasks, func(t wire.Task) bool { return m.Env.Kind == wire.Assign && t.Owner == l.me() }) {
				c.Named = append(c.Named, m.Env.ID)
			}
		}
	}
	c.New = c.New[max(0, len(c.New)-most):]
	return c
}

// lines are some messages of a conversation, as the page shows them.
func (l *looking) lines(x *client.Talk, from, to int) []line {
	out := make([]line, 0, to-from)
	key, last := l.canon(x), int64(0)
	for i, m := range x.Msgs[:to] {
		// The mail server counts in seconds, and what was said within one still has an order.
		at := m.Time().UnixMilli()
		if wrote, err := time.Parse(time.RFC3339, m.Env.At); err == nil && wrote.Truncate(time.Second).Equal(m.Time()) {
			at = wrote.UnixMilli()
		}
		if at <= last {
			at = last + 1
		}
		if last = at; i < from {
			continue
		}
		var before *wire.Msg
		if i > 0 {
			before = x.Msgs[i-1]
		}
		y := l.line(m, before, x)
		y.T = at
		if m.Mine {
			l.marks(&y, m, key)
		}
		data, _ := json.Marshal(y)
		y.V = sha(string(data))[:8]
		out = append(out, y)
	}
	return out
}

// marks says how far a message of this person got.
func (l *looking) marks(y *line, m *wire.Msg, key string) {
	for _, w := range l.reached(m, key) {
		y.Of++
		if w.Seen != nil {
			y.Got, y.Seen = y.Got+1, y.Seen+1
		} else if w.Got {
			y.Got++
		}
	}
}

type reach struct {
	U   string `json:"u"`
	Got bool   `json:"got"`
	// When: 0 if that is not known, and nil if they have not.
	Seen *int64 `json:"seen,omitempty"`
}

func (l *looking) reached(m *wire.Msg, key string) (out []reach) {
	for _, u := range m.Env.Audience() {
		if u == l.me() || l.v.number(u) == nobody {
			continue // they left the team, and nobody will look any more
		}
		if arrived, missed := l.live.missed(m.Env.ID, u); missed {
			out = append(out, reach{U: u, Got: arrived})
			continue
		}
		r := reach{U: u, Got: l.live.has(u, m)}
		if at, yes := l.live.seen(key, u, m.Place()); yes {
			when := int64(0)
			if t, err := time.Parse(time.RFC3339, at); err == nil {
				when = t.UnixMilli()
			}
			r.Got, r.Seen = true, &when
		}
		out = append(out, r)
	}
	return
}

// line is one message. before is what was said just before it.
func (l *looking) line(m, before *wire.Msg, x *client.Talk) line {
	e := &m.Env
	y := line{ID: e.ID, C: x.ID, F: m.From, AI: e.Origin != nil, At: e.Mentions}
	if y.N = l.left(m.From); m.From == "" {
		y.F, y.N = m.Address, m.Address
	}
	if names := l.team.Calls(m, l.v.say); len(names) > 0 {
		y.At = slices.Concat(names, y.At)
	}
	y.Fixed = m.Mine && !client.CanUnsay(m)
	if y.Gone = l.b.TakenBack(e.ID) != nil; y.Gone {
		l.pics.dropAll(m)
		return y
	}
	for n, f := range m.Files {
		a := attached{N: f.Name, S: f.Size, URL: "/m/" + e.ID + "/" + strconv.Itoa(n)}
		if a.Pic = isPicture(f.Name, f.Size); a.Pic {
			a.URL += "?look"
			if p := l.pics.look(pictureKey(m.From, e.ID, n)); p != nil {
				a.W, a.H, a.Tiny = p.W, p.H, p.Tiny
			}
		}
		a.Txt = readable(f)
		y.Files = append(y.Files, a)
	}
	if l.quotes(m, before, x) {
		y.Re = e.Re
		if o := l.b.ByID[e.Re]; o != nil {
			q := quoted{F: o.From, N: l.left(o.From), AI: o.Env.Origin != nil, Gone: l.b.TakenBack(e.Re) != nil}
			if !q.Gone {
				q.Title, q.X = l.words(o)
				if q.X = wire.Cut(q.X, 200); q.X == "" && len(o.Files) > 0 {
					q.X = o.Files[0].Name
				}
			}
			y.Q = &q
		}
	}
	y.Title, y.X = l.words(m)
	if kind, _, ok := strings.Cut(y.Title, "] "); ok && y.Title[0] == '[' && (e.Packet != nil || e.Kind == wire.Assign) {
		y.Kind = kind[1:]
	}
	if e.Origin != nil || e.Packet != nil || y.X != e.Body {
		y.H = string(l.html(y.X))
	}
	y.Long = len([]rune(y.X)) > 700 || len(strings.FieldsFunc(y.X, func(r rune) bool { return r == '\n' })) > 18
	return y
}

// left is the name of somebody who is not on the team any more, whom the page does not know.
func (l *looking) left(user string) string {
	if user == "" || l.v.number(user) != nobody {
		return ""
	}
	return l.team.Named(user)
}

// quotes is whether to show above a message what it is about. Not when that stands
// right there, nor when it only came to be about it because it answers the last question.
func (l *looking) quotes(m, before *wire.Msg, x *client.Talk) bool {
	e := &m.Env
	if e.Quote || e.Kind == wire.Claim {
		return true
	}
	if e.Re == "" || before != nil && before.Env.ID == e.Re || e.Origin == nil && strings.HasPrefix(e.ID, "n-") {
		return false
	}
	return slices.ContainsFunc(x.Msgs, func(o *wire.Msg) bool { return o.Env.ID == e.Re })
}

// words is a message in the reader's language: what it is called in the list, and what it says.
func (l *looking) words(m *wire.Msg) (title, text string) {
	e, say := &m.Env, l.v.say
	head, words := l.b.Says(m, l.me(), say)
	if e.Origin == nil && e.Packet == nil && head == "" {
		return "", words
	}
	part := func(name, text string) string {
		if text == "" {
			return ""
		}
		return "#### " + name + "\n" + text
	}
	list := func(items []string) string {
		return strings.Join(each(items, func(s string) string { return "- " + strings.ReplaceAll(s, "\n", "\n  ") }), "\n")
	}
	and := func(a, b string) string { return wire.Join(say(": "), a, b) }
	parts, body := []string{}, e.Body
	if names := l.team.Calls(m, say); len(names) > 0 {
		call := "@" + strings.Join(names, " @")
		on := func(s string) string {
			if first, _ := utf8.DecodeRuneInString(s); unicode.IsLetter(first) {
				return call + " " + s
			}
			return wire.Join("\n\n", call, s) // s may begin with a list or a heading
		}
		body, words = on(body), on(words)
	}
	switch e.Kind {
	case wire.Handoff, wire.Share:
		title = head
		if e.Packet != nil {
			parts = append(parts, "# "+strings.Join(strings.Fields(e.Packet.Title), " "))
		}
		parts = append(parts, body)
	case wire.Assign:
		title = head
		parts = append(parts, body, strings.Join(each(e.Tasks, func(t wire.Task) string {
			who := say("%s does it", l.v.name(t.Owner))
			if t.Reviewer != "" {
				who += say(", ") + say("%s reviews it", l.v.name(t.Reviewer))
			}
			return wire.Join("\n\n", "**"+t.Title+"**\\\n"+who, t.Detail, part(say("Finished when"), t.Acceptance))
		}), "\n\n"))
	default:
		if head != "" {
			head = "**" + strings.ReplaceAll(head, "\n", "**\\\n**") + "**"
		}
		parts = append(parts, head, words)
	}
	if p := e.Packet; p != nil {
		intent, context := p.Intent, p.Context
		if e.Kind != wire.Handoff && e.Kind != wire.Share && words != body {
			intent, context = "", "" // that is what words are
		}
		// Where the work stands, only something that goes on has. What was found out is what is shared.
		stands := part(say("Background"), context)
		if e.Kind == wire.Handoff || e.Kind == wire.Share && e.Share.Type == "checkpoint" {
			stands = part(say("Where it stands"), context)
		} else if e.Kind == wire.Share {
			stands = context
		}
		// First what decides whether and how somebody begins, because a long message is folded.
		parts = append(parts,
			part(say("Goal"), intent),
			part(say("Needed by"), p.NeededBy),
			part(say("Limits"), list(each(p.Stops, func(s wire.Stop) string {
				if s.Until == "" {
					return s.Stop
				}
				return say("%s (until %s)", strings.TrimRight(s.Stop, ".。"), strings.TrimRight(s.Until, ".。"))
			}))),
			l.away(m),
			part(say("Open questions"), list(p.OpenQuestions)),
			stands,
			part(say("What comes next"), list(p.NextSteps)),
			part(say("Finished when"), p.DoneWhen),
			part(say("Decided"), list(each(p.Decisions, func(d wire.Decision) string { return and(d.Decision, d.Why) }))),
			part(say("Facts"), list(each(p.Evidence, func(f wire.Evidence) string { return and(f.Claim, f.Source) }))),
			part(say("Tried already"), list(each(p.Tried, func(t wire.Tried) string { return and(t.What, t.Result) }))),
		)
	}
	if len(e.Passed) > 0 {
		parts = append(parts, part(say("What this work came with"), strings.Join(each(e.Passed, func(p wire.Envelope) string {
			_, text := l.words(&wire.Msg{Env: p, From: p.From})
			return "> **" + l.v.name(p.From) + "**\n>\n> " + strings.ReplaceAll(text, "\n", "\n> ")
		}), "\n\n")))
	}
	return title, wire.Join("\n\n", parts...)
}

// away is what of the sender's code nobody else can get yet.
func (l *looking) away(m *wire.Msg) string {
	r, say := m.Env.Repo, l.v.say
	if r == nil || r.Missing() == "" || m.Env.Kind != wire.Handoff {
		return ""
	}
	s := "#### " + say("Code you cannot get yet")
	if r.Changed > 0 {
		s += "\n- " + say("%d changed files that are not committed", r.Changed)
	}
	if r.Unpushed > 0 {
		s += "\n- " + say("%d commits that are not pushed", r.Unpushed)
	} else if r.Unpushed < 0 {
		s += "\n- " + say("a branch that was never pushed")
	}
	return s
}

// html is what an AI wrote, as it is meant to look. The same text comes up each time a page asks.
func (h *Hub) html(text string) template.HTML {
	h.wrote.Lock()
	defer h.wrote.Unlock()
	out, ok := h.looks[text]
	if !ok {
		if len(h.looks) > 5000 {
			clear(h.looks)
		}
		out = markdown(text)
		h.looks[text] = out
	}
	return out
}

// isPicture is whether a file is shown as a picture. Larger ones are for a program that is made for them.
func isPicture(name string, size int) bool {
	return slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp"}, strings.ToLower(path.Ext(name))) && size <= 10<<20
}

// ---- What an open page is told ------------------------------------------------------

const (
	recent = 80  // so many of each conversation are kept up to date on an open page
	first  = 40  // so many it gets when it opens one
	most   = 300 // and so many when all of that is new to them
)

// note passes on how far this person has read. now is true when they are reading at this moment,
// and what they have before them is then not marked yet.
func (l *looking) note(now bool, only string, before ...*wire.Msg) {
	for _, x := range l.talks {
		if only != "" && x.ID != only {
			continue
		}
		to, sure := "", true
		for _, m := range x.Msgs {
			seen := !l.b.Unread(m, l.me()) || slices.Contains(before, m)
			if !m.Missed && !m.Mine {
				l.live.reached(m.Env.ID, l.me(), seen)
			}
			if sure = sure && seen; sure && !m.Missed { // more than this is not certain
				to = max(to, m.Place())
			}
		}
		if to != "" {
			l.live.saw(l.canon(x), l.me(), to, now)
		}
	}
}

// start is all that a page needs to show the list, and the name it asks for news with.
func (l *looking) start() (string, news) {
	n := news{People: l.people(), Msgs: []line{}}
	t := &tab{told: map[string]string{}}
	t.news("people", n.People)
	for _, x := range l.talks {
		c := l.chat(x)
		t.news("c "+x.ID, c)
		more := len(x.Msgs) > 1
		c.More = &more
		n.Chats = append(n.Chats, c)
		from := max(0, len(x.Msgs)-recent)
		l.past(x, from, func(_ int, key, still string) { t.news(key, still) })
		all := l.lines(x, from, len(x.Msgs))
		for i, y := range all {
			t.news(y.ID, y)
			if i == len(all)-1 {
				n.Msgs = append(n.Msgs, y)
			}
		}
	}
	return l.live.open(l.me(), t.told, l.newest()), n
}

// kept is what a page still has of a conversation from the last time: its first and
// last message, and a fingerprint of all from the one to the other.
type kept struct {
	First string `json:"first"`
	Last  string `json:"last"`
	Sum   uint32 `json:"sum"`
}

// opened is what a page starts with. One conversation in it may be there with all that is to be seen first.
// Of those that the page has already, it gets only what it does not have.
func (l *looking) opened(talk, reach string, have map[string]kept) (string, news) {
	tab, n := l.start()
	for i, c := range n.Chats {
		x := l.talk(c.ID)
		p, ok := l.joins(x, reach, have[c.ID])
		if !ok {
			if c.ID != talk {
				continue
			}
			p = l.part(x, "", reach) // it is there at once, and need not be asked for
		}
		n.Chats[i] = p.Chats[0]
		n.Msgs = append(slices.DeleteFunc(n.Msgs, func(y line) bool { return y.C == x.ID }), p.Msgs...)
	}
	return tab, n
}

// joins is what a page lacks of a conversation that it has kept. It is not ok when that does not go together.
func (l *looking) joins(x *client.Talk, reach string, k kept) (n news, ok bool) {
	at := func(id string) int { return slices.IndexFunc(x.Msgs, func(m *wire.Msg) bool { return m.Env.ID == id }) }
	from, last := at(k.First), at(k.Last)
	unread := slices.IndexFunc(x.Msgs, func(m *wire.Msg) bool { return l.b.Unread(m, l.me()) })
	if i := at(reach); from < 0 || last < from || len(x.Msgs)-from > most || i >= 0 && i < from || unread >= 0 && unread < from {
		return n, false
	}
	all, sum := l.lines(x, from, len(x.Msgs)), fnv.New32a()
	for _, y := range all[:last+1-from] {
		_, _ = sum.Write([]byte(y.V))
	}
	if sum.Sum32() == k.Sum {
		all = all[last+1-from:]
	}
	c, more := l.chat(x), from > 0
	c.More, c.Asked, c.Joins = &more, true, true
	return news{Chats: []chat{c}, Msgs: all}, true
}

// leads is the conversation, and maybe the message in it, that an address is about.
func (l *looking) leads(id string) (talk, message string) {
	m := l.b.ByID[id]
	if t := l.b.Tasks[id]; t != nil {
		m = t.History[0]
	}
	if m == nil {
		return "", ""
	}
	return l.b.TalkOf(m, l.me(), l.team), m.Env.ID
}

// newest is the place up to which whoever is told now has everything.
func (l *looking) newest() string {
	if len(l.b.Msgs) == 0 {
		return ""
	}
	return l.b.Msgs[len(l.b.Msgs)-1].Place()
}

// still is what can change about a message long after it was said: that it was taken
// back, and who has seen it. It is all that is looked at in what is no longer recent.
func (l *looking) still(m *wire.Msg, key string) string {
	y := line{Gone: l.b.TakenBack(m.Env.ID) != nil}
	if m.Mine && !y.Gone {
		l.marks(&y, m, key)
	}
	return strconv.FormatBool(y.Gone) + strconv.Itoa(y.Got) + "/" + strconv.Itoa(y.Seen)
}

// past goes through what is no longer recent in a conversation, as far as a page may show it.
func (l *looking) past(x *client.Talk, from int, do func(i int, key, still string)) {
	canon := l.canon(x)
	for i := max(0, from-most); i < from; i++ {
		do(i, "still "+x.Msgs[i].Env.ID, l.still(x.Msgs[i], canon))
	}
}

// since is what changed for this page after it was told the last time, and the
// number of this portion. There is nothing when that is 0.
func (l *looking) since(t *tab) (n news, id int) {
	n.Msgs = []line{}
	t.sent = append(t.sent, portion{n: t.n + 1, was: map[string]string{}})
	if _, _, changed := t.news("people", l.people()); changed {
		n.People = l.people()
	}
	for key, was := range t.told {
		if id, ok := strings.CutPrefix(key, "c "); ok && was != "" && l.talk(id) == nil {
			t.sent[len(t.sent)-1].was[key], t.told[key] = was, ""
			n.Gone = append(n.Gone, id)
		}
	}
	for _, x := range l.talks {
		c, from := l.chat(x), max(0, len(x.Msgs)-recent)
		_, known, changed := t.news("c "+x.ID, c)
		if known {
			// Much may have been said while the page was away, and it must have no gap.
			for from > 0 && t.told[x.Msgs[from].Env.ID] == "" {
				from--
			}
		} else {
			more := from > 0
			c.More = &more
			for _, m := range x.Msgs[from:] { // the page forgot these when this person left
				delete(t.told, m.Env.ID)
			}
		}
		if changed {
			n.Chats = append(n.Chats, c)
		}
		l.past(x, from, func(i int, key, still string) {
			// What was recent when the page heard of it last is news here only when it differs.
			if _, before, changed := t.news(key, still); changed && (before || t.told[x.Msgs[i].Env.ID] != "") {
				y := l.lines(x, i, i+1)[0]
				if _, _, changed := t.news(y.ID, y); changed {
					y.Old = true
					n.Msgs = append(n.Msgs, y)
				}
			}
		})
		for _, y := range l.lines(x, from, len(x.Msgs)) {
			if _, before, changed := t.news(y.ID, y); changed {
				y.Old = before
				n.Msgs = append(n.Msgs, y)
			}
		}
	}
	if len(t.sent[len(t.sent)-1].was) == 0 {
		t.sent = t.sent[:len(t.sent)-1]
		return n, 0
	}
	t.n++
	if len(t.sent) > 50 {
		t.gone, t.sent = t.sent[0].n, t.sent[1:]
	}
	return n, t.n
}

// part is the end of a conversation, or what comes before a message. With reach it goes back to that one.
func (l *looking) part(x *client.Talk, before, reach string) news {
	all := x.Msgs
	at := func(id string) int { return slices.IndexFunc(all, func(m *wire.Msg) bool { return m.Env.ID == id }) }
	from, to := max(0, len(all)-first), len(all)
	if before != "" {
		if to = at(before); to < 0 {
			to = len(all)
		}
		from = max(0, to-first)
	} else if i := slices.IndexFunc(all, func(m *wire.Msg) bool { return l.b.Unread(m, l.me()) }); i >= 0 {
		from = max(0, min(from, i-5), len(all)-most)
	}
	if i := at(reach); i >= 0 {
		from = max(0, min(from, i-10))
	}
	c, more := l.chat(x), from > 0
	c.More, c.Asked = &more, true
	return news{Chats: []chat{c}, Msgs: l.lines(x, from, to)}
}

func (h *Hub) board(ctx context.Context, b *client.Baton) (*client.Board, error) {
	board, err := b.Board(ctx)
	return board, refused(err)
}

// refused is what a person hears when something did not work. The words of the client are for them.
func refused(err error) error {
	switch {
	case err == nil || jmap.Is(err, "partly"):
		return nil
	case jmap.Is(err, "auth"):
		return refuse(401, "Not signed in.")
	case jmap.Is(err, "unreachable") || jmap.Is(err, "http-502") || jmap.Is(err, "http-503") || jmap.Is(err, "http-504"):
		return refuse(502, "The mail server is not running.")
	case jmap.Is(err, "forbidden"):
		return refuse(403, "Somebody this is for cannot be reached any more, or is not somebody you know. Nothing was sent.")
	case jmap.Is(err, "moved"):
		return refuse(409, "Somebody came or left a moment ago, so nothing was sent. Send it again.")
	}
	return err
}

// events tells an open page what is new, for as long as it is there.
func (h *Hub) events(w http.ResponseWriter, r *http.Request, v *view, b *client.Baton) error {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	h.mu.Lock()
	h.open[&cancel] = v.Me.User
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.open, &cancel)
		h.mu.Unlock()
	}()
	head := w.Header()
	head.Set("Content-Type", "text/event-stream")
	head.Set("Cache-Control", "no-store")
	head.Set("X-Accel-Buffering", "no")
	c := http.NewResponseController(w)
	write := func(s string) bool {
		_, err := w.Write([]byte(s))
		return err == nil && c.Flush() == nil
	}
	id := r.URL.Query().Get("tab")
	last, err := strconv.Atoi(r.Header.Get("Last-Event-ID"))
	if err != nil {
		last, _ = strconv.Atoi(r.URL.Query().Get("last"))
	}
	t := h.live.hold(id, v.Me.User, last, cancel)
	if t == nil { // the hub was started again, or the page slept for long
		write("event: again\ndata: 1\n\n")
		return nil
	}
	defer t.busy.Unlock()
	h.live.took(id, v.Me.User, last)
	defer h.live.enter(v.Me.User)()
	for ctx.Err() == nil {
		stir := h.live.stirred()
		board, err := h.board(ctx, b)
		if err != nil {
			return nil // the browser comes back by itself
		}
		h.mu.Lock()
		arrived := h.arrived
		h.mu.Unlock()
		v.people, v.numbers = h.circle(v.Me.User).Members, h.numbers()
		l := h.conversations(v, board)
		l.note(false, "")
		say := "event: here\ndata: 1\n\n"
		if n, number := l.since(t); number > 0 {
			data, err := json.Marshal(n)
			if err != nil {
				return nil
			}
			h.live.gave(t, number, l.newest())
			say = "id: " + strconv.Itoa(number) + "\ndata: " + string(data) + "\n\n"
		}
		if !write(say) {
			return nil
		}
		h.live.tab(id, v.Me.User) // still in use
		// A page that hears nothing takes the connection for dead, and makes another.
		still, quiet := context.WithCancel(ctx)
		beats := make(chan struct{})
		go func() {
			defer close(beats)
			for t := time.NewTicker(9 * time.Second); ; {
				select {
				case <-t.C:
					if !write("event: here\ndata: 1\n\n") {
						cancel()
					}
				case <-still.Done():
					t.Stop()
					return
				}
			}
		}()
		// Until there is mail, somebody has read something, or a device joins.
		wait, stop := context.WithCancel(ctx)
		go func() {
			select {
			case <-stir:
				stop()
			case <-arrived:
				stop()
			case <-wait.Done():
			}
		}()
		b.WaitAfter(wait, 25*time.Second, board)
		stop()
		quiet()
		<-beats
	}
	return nil
}

// ---- What the page does -----------------------------------------------------------------

type saying struct {
	ID    string      `json:"id"`
	C     string      `json:"c"`
	X     string      `json:"x"`
	Re    string      `json:"re"`
	At    []string    `json:"at"`
	Files []wire.File `json:"files"`
	Seen  string      `json:"seen"` // answered from a notification about this message, so it was read
	// Several at once, in this order, from a page that is about to go.
	All []saying `json:"all"`
}

// chatAPI answers what the page asks for a person's conversations. It is nil, nil when this is something else.
func (h *Hub) chatAPI(r *http.Request, me *client.Member, readBody func(any) error) (any, error) {
	route, q := r.Method+" "+r.URL.Path, r.URL.Query()
	if !slices.Contains([]string{"GET /api/chat", "POST /api/send", "POST /api/seen", "POST /api/unsay", "GET /api/files", "GET /api/find", "GET /api/who", "POST /api/got", "POST /api/project", "POST /api/project/add", "POST /api/project/leave", "GET /api/open", "POST /api/open", "POST /api/pass", "POST /api/missed", "GET /api/face", "POST /api/face"}, route) {
		return nil, nil
	}
	switch route {
	case "POST /api/pass":
		return map[string]string{"pass": h.passes.give(r.Header.Get("Authorization"))}, nil
	case "GET /api/face": // which are taken, but not by whom
		all := h.numbers()
		delete(all, me.User)
		return map[string]any{"taken": slices.Sorted(maps.Values(all))}, nil
	case "POST /api/face":
		var s struct{ N int }
		if err := readBody(&s); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, h.wear(me.User, s.N)
	}
	ctx, v := r.Context(), h.view(r, me)
	b, err := h.visit(me.User, r.Header.Get("Authorization"), h.clientIP(r))
	if err != nil {
		return nil, err
	}
	now := func() (*looking, error) {
		board, err := h.board(ctx, b)
		if err != nil {
			return nil, err
		}
		return h.conversations(v, board), nil
	}
	// saw marks some of a conversation as seen, and lets the others know.
	saw := func(talk string, which func(all []*wire.Msg) []*wire.Msg) error {
		l, err := now()
		if err != nil {
			return err
		}
		x := l.talk(talk)
		if x == nil {
			return refuse(404, "Not found.")
		}
		seen := l.with(x, which(x.Msgs))
		l.note(true, talk, seen...)
		return refused(b.Saw(ctx, seen))
	}
	// told is a message that was just sent, as everybody sees it.
	told := func(e *wire.Envelope, err error) (any, error) {
		var missed []string
		if some := (*jmap.Error)(nil); errors.As(err, &some) && some.Missed != nil {
			missed = some.Missed
			h.live.refused(e.ID, missed)
		}
		if err = refused(err); err != nil {
			return nil, plain(err)
		}
		l, err := now()
		if err != nil {
			return nil, err
		}
		for _, x := range l.talks {
			if i := slices.IndexFunc(x.Msgs, func(m *wire.Msg) bool { return m.Env.ID == e.ID }); i >= 0 {
				return news{Msgs: l.lines(x, i, i+1), Missed: strings.Join(each(missed, l.team.Named), v.say(", "))}, nil
			}
		}
		return news{Msgs: []line{}}, nil
	}
	switch route {
	case "GET /api/open", "POST /api/open":
		// A page goes on after the hub was started again, or begins with what was kept of the last time (sw.js).
		s := struct {
			C, To string
			M     string // or the message that its address is about
			Have  map[string]kept
		}{C: q.Get("c"), To: q.Get("to")}
		if r.Method == "POST" {
			if err := readBody(&s); err != nil {
				return nil, err
			}
		}
		l, err := now()
		if err != nil {
			return nil, err
		}
		l.note(false, "")
		if s.M != "" {
			if s.C, s.To = l.leads(s.M); s.C == "" {
				return nil, refuse(404, "Not found.")
			}
		}
		tab, n := l.opened(s.C, s.To, s.Have)
		return map[string]any{"tab": tab, "news": n, "now": time.Now().UnixMilli(), "version": h.site.mark, "lang": v.Lang, "pass": h.passes.give(r.Header.Get("Authorization")), "open": map[string]string{"c": s.C, "m": s.To}}, nil
	case "GET /api/chat":
		l, err := now()
		if err != nil {
			return nil, err
		}
		x := l.talk(q.Get("id"))
		if x == nil {
			return nil, refuse(404, "Not found.")
		}
		return l.part(x, q.Get("before"), q.Get("to")), nil
	case "GET /api/files":
		l, err := now()
		if err != nil {
			return nil, err
		}
		x := l.talk(q.Get("id"))
		if x == nil {
			return nil, refuse(404, "Not found.")
		}
		return news{Msgs: slices.DeleteFunc(l.lines(x, 0, len(x.Msgs)), func(y line) bool { return len(y.Files) == 0 })}, nil
	case "GET /api/find":
		l, err := now()
		if err != nil {
			return nil, err
		}
		found := map[string]bool{}
		for _, m := range l.b.Search(q.Get("q")) {
			found[m.Env.ID] = l.b.TakenBack(m.Env.ID) == nil
		}
		n := news{Msgs: []line{}}
		for _, x := range l.talks {
			if !slices.ContainsFunc(x.Msgs, func(m *wire.Msg) bool { return found[m.Env.ID] }) {
				continue
			}
			for _, y := range l.lines(x, 0, len(x.Msgs)) {
				if found[y.ID] && y.says(q.Get("q")) {
					n.Msgs = append(n.Msgs, y)
				}
			}
		}
		slices.SortFunc(n.Msgs, func(a, b line) int { return int(min(1, max(-1, b.T-a.T))) })
		return n, nil
	case "GET /api/who":
		l, err := now()
		if err != nil {
			return nil, err
		}
		m := l.b.ByID[q.Get("id")]
		if m == nil || !m.Mine {
			return nil, refuse(404, "Not found.")
		}
		x := l.talk(l.b.TalkOf(m, me.User, l.team))
		return map[string]any{"who": l.reached(m, l.canon(x))}, nil
	case "POST /api/missed":
		// Somebody's AI sent something that not everybody got.
		var s struct {
			ID  string
			Who []string
		}
		if err := readBody(&s); err != nil {
			return nil, err
		}
		l, err := now()
		if err != nil {
			return nil, err
		}
		m := l.b.ByID[s.ID]
		if m == nil || !m.Mine {
			return nil, refuse(404, "Not found.")
		}
		all := m.Env.Audience()
		h.live.refused(s.ID, slices.DeleteFunc(s.Who, func(u string) bool { return !slices.Contains(all, u) }))
		return map[string]bool{"ok": true}, nil
	case "POST /api/got":
		// A page says that a portion of news arrived, or its worker that a notification did.
		var s struct {
			Tab, ID string
			N       int
		}
		if err := readBody(&s); err != nil {
			return nil, err
		}
		if s.Tab != "" {
			h.live.took(s.Tab, me.User, s.N)
			return map[string]bool{"ok": true}, nil
		}
		l, err := now()
		if err != nil {
			return nil, err
		}
		if m := l.b.ByID[s.ID]; m != nil {
			h.live.got(me.User, m.Place())
		}
		return map[string]bool{"ok": true}, nil
	case "POST /api/seen":
		var s struct {
			C   string
			IDs []string
		}
		if err := readBody(&s); err != nil {
			return nil, err
		}
		if err := saw(s.C, func(all []*wire.Msg) []*wire.Msg {
			return slices.DeleteFunc(slices.Clone(all), func(m *wire.Msg) bool { return !slices.Contains(s.IDs, m.Env.ID) })
		}); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	case "POST /api/send":
		var s saying
		if err := readBody(&s); err != nil {
			return nil, err
		}
		// Two of their pages may send the same words at once.
		defer h.saying(me.User)()
		say := func(s saying) (*wire.Envelope, error) {
			if _, no := h.unsaid.Load(me.User + " " + s.ID); no {
				return nil, refuse(410, "This was taken back.")
			}
			if slices.ContainsFunc(s.Files, func(f wire.File) bool { return f.BlobID == "" }) {
				return nil, refuse(400, "That is not the JSON this expects.")
			}
			for n, f := range s.Files {
				h.pics.sent(uploadKey(me.User, f.BlobID), pictureKey(me.User, s.ID, n))
			}
			return b.Say(ctx, client.Said{ID: s.ID, Talk: s.C, Text: s.X, Re: s.Re, Names: s.At, Files: s.Files})
		}
		if len(s.All) > 0 {
			for _, one := range s.All {
				_, _ = say(one) // the page asks about each of them when it is there again
			}
			return news{Msgs: []line{}}, nil
		}
		e, err := say(s)
		if err == nil && s.Seen != "" {
			_ = saw(s.C, func(all []*wire.Msg) []*wire.Msg {
				return all[:1+slices.IndexFunc(all, func(m *wire.Msg) bool { return m.Env.ID == s.Seen })]
			})
		}
		return told(e, err)
	case "POST /api/unsay":
		var s struct{ ID string }
		if err := readBody(&s); err != nil {
			return nil, err
		}
		defer h.saying(me.User)()
		l, err := now()
		if err != nil {
			return nil, err
		}
		if l.b.ByID[s.ID] == nil && strings.HasPrefix(s.ID, "n-") && len(s.ID) < 60 {
			// It did not arrive. It may still be on its way, and then it does not get in any more.
			h.unsaid.Range(func(k, at any) bool {
				if time.Since(at.(time.Time)) > time.Hour {
					h.unsaid.Delete(k)
				}
				return true
			})
			h.unsaid.Store(me.User+" "+s.ID, time.Now())
			return map[string]bool{"ok": true}, nil
		}
		if _, err := b.Unsay(ctx, s.ID); refused(err) != nil {
			return nil, plain(refused(err))
		}
		return map[string]bool{"ok": true}, nil
	}
	var s struct {
		ID   string // of the project, when there is one already
		Name string
		Who  []string
	}
	if err := readBody(&s); err != nil {
		return nil, err
	}
	if route == "POST /api/project/leave" {
		return map[string]bool{"ok": true}, h.quit(me.User, s.ID)
	}
	id := s.ID
	if route == "POST /api/project/add" {
		err = h.add(me.User, id, s.Who)
	} else {
		id, err = b.Begin(ctx, s.Name, s.Who)
	}
	if err = refused(err); err != nil {
		return nil, plain(err)
	}
	l, err := now()
	if err != nil {
		return nil, err
	}
	if x := l.talk(id); x != nil {
		return map[string]any{"id": id, "chats": []chat{l.chat(x)}}, nil
	}
	return nil, refuse(500, "Something went wrong on the server.")
}

// with adds what was new to this person and more than their pages are told of. Whoever comes back
// to that much begins with the end of it, as one does.
func (l *looking) with(x *client.Talk, seen []*wire.Msg) []*wire.Msg {
	if len(seen) == 0 {
		return seen
	}
	var all []*wire.Msg
	for _, m := range x.Msgs {
		if l.b.Unread(m, l.me()) {
			all = append(all, m)
		}
	}
	return append(slices.Clone(seen), all[:max(0, len(all)-most)]...)
}

// saying makes sure that only one thing at a time is said in a person's name.
func (h *Hub) saying(user string) (done func()) {
	lock, _ := h.says.LoadOrStore(user, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	return lock.(*sync.Mutex).Unlock
}

// plain is an error whose words are for the person who caused it.
func plain(err error) error {
	if no := (*refusal)(nil); errors.As(err, &no) {
		return no
	}
	if said := (*client.Plain)(nil); errors.As(err, &said) {
		return refuse(400, said.Sentence, said.Args...)
	}
	return &refusal{status: 400, message: err.Error(), format: err.Error()}
}

// ---- The page itself ---------------------------------------------------------------------

// place is where a conversation is, as an address.
func place(id string) string {
	return "/c/" + strings.Join(each(strings.Split(id, "/"), url.PathEscape), "/")
}

// app is the page with the conversations. Whatever address it is opened at, it
// starts with the list, and goes from there to where the address leads.
func (h *Hub) app(w http.ResponseWriter, r *http.Request, v *view, b *client.Baton) error {
	board, err := h.board(r.Context(), b)
	if err != nil {
		return err
	}
	l := h.conversations(v, board)
	l.note(false, "")
	open := map[string]string{}
	p := r.URL.Path
	if p == "/team" {
		open["p"] = "team"
	}
	if id, ok := strings.CutPrefix(p, "/m/"); ok {
		if open["c"], open["m"] = l.leads(id); open["c"] == "" {
			return refuse(404, "Not found.")
		}
	} else if id, ok := strings.CutPrefix(p, "/c/"); ok {
		if open["c"] = id; l.talk(id) == nil {
			return refuse(404, "Not found.")
		}
	}
	tab, n := l.opened(open["c"], open["m"], nil)
	have, err := h.computers(r.Context(), v.Me.User)
	if err != nil {
		return err
	}
	words := map[string]string{}
	if v.Lang == "zh" {
		for _, s := range h.site.says {
			words[s] = translate("zh", s)
		}
	}
	data, err := json.Marshal(map[string]any{
		"me": v.Me.User, "lang": map[string]string{"zh": "zh-CN"}[v.Lang], "words": words,
		"now": time.Now().UnixMilli(), "tab": tab, "news": n, "open": open, "push": v.Push, "computers": len(have), "version": h.site.mark,
	})
	if err != nil {
		return err
	}
	v.Title, v.Data = "Baton", template.JS(data)
	w.Header().Set("Baton-App", "1") // see sw.js
	return h.render(w, 200, "app", v)
}

// now answers GET /api/now for the app on a computer. With ?seen=MARK it waits
// until there is something else to say than what had that mark, for half a minute at most.
func (h *Hub) now(r *http.Request, me *client.Member) (any, error) {
	v := h.view(r, me)
	if lang := r.URL.Query().Get("lang"); lang != "" {
		v.Lang = map[bool]string{true: "zh", false: "en"}[strings.HasPrefix(lang, "zh")]
	}
	b, err := h.visit(me.User, r.Header.Get("Authorization"), h.clientIP(r))
	if err != nil {
		return nil, err
	}
	// While it waits here this computer tells the person, so the phone may hold back. Not when nobody is there to hear it.
	h.mu.Lock()
	h.listen[me.User]++
	if idle, err := strconv.Atoi(r.URL.Query().Get("idle")); err == nil {
		if last := time.Now().Add(-time.Duration(idle) * time.Second); last.After(h.active[me.User]) {
			h.active[me.User] = last
		}
	}
	h.mu.Unlock()
	defer h.live.enter(me.User)()
	defer func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.heard[me.User] = time.Now()
		if h.listen[me.User]--; h.listen[me.User] <= 0 {
			delete(h.listen, me.User)
		}
	}()
	for again := false; ; again = true {
		board, err := h.board(r.Context(), b)
		if err != nil {
			return nil, err
		}
		l := h.conversations(v, board)
		out := l.desk()
		if again || out.Mark != r.URL.Query().Get("seen") {
			return out, nil
		}
		h.live.got(me.User, l.newest()) // it has shown this already
		b.WaitAfter(r.Context(), 25*time.Second, board)
	}
}

// count is what the red numbers in the list come to, and the number on the icon.
func (l *looking) count() (n int) {
	for _, x := range l.talks {
		if c := l.chat(x); x.Kind != client.Group || len(c.Hits) > 0 {
			n += len(c.New)
		}
	}
	return
}

func (l *looking) desk() client.Desk {
	d := client.Desk{Count: l.count(), Rings: []client.DeskRing{}}
	for _, m := range l.b.Rings(l.me(), l.team) {
		title, body := l.b.Heard(m, l.team, l.me(), l.v.say)
		d.Rings = append(d.Rings, client.DeskRing{ID: m.Env.ID, Talk: l.b.TalkOf(m, l.me(), l.team), Title: title, Body: body})
	}
	d.Rings = d.Rings[max(0, len(d.Rings)-20):]
	data, _ := json.Marshal(d)
	d.Mark = sha(string(data))[:12]
	return d
}
