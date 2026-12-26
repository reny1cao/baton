package server

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/reny1cao/baton/internal/wire"
)

// Who has got what, and has seen it. A message says "delivered" once a device of
// the other person has it, and "seen" once they had it in front of them. Both are
// only ever said when they are certain: a connection that is open may be dead, so
// a page says itself what it got.
//
// Everything else is in people's mailboxes. This cannot be, for nobody can look
// into another's. It is small, and when it is lost the marks start over.

// mark is how far somebody has read in a conversation, and since when. At is
// empty when that was before anyone took note of it.
type mark struct {
	To string `json:"to"` // a Msg.Place
	At string `json:"at,omitempty"`
}

type live struct {
	path string

	mu    sync.Mutex // guards what follows
	saved struct {
		// By conversation and then by person, oldest first.
		Seen map[string]map[string][]mark `json:"seen"`
		// When a program of this person asked for their mail last.
		Got map[string]time.Time `json:"got"`
		// And up to which message a page of theirs has said that it has all, a Msg.Place.
		Had map[string]string `json:"had"`
		// Who was refused a message that others got, by its id, and whether they have it by now.
		Missed map[string]map[string]bool `json:"missed,omitempty"`
	}
	here   map[string]int // open pages and tools, by person
	stir   chan struct{}  // closes when any of this changes
	saving *time.Timer
	tabs   map[string]*tab
}

// tab is one open page: what it was told, so that it is told only what is new, also
// after its connection was gone for a while.
type tab struct {
	user string
	used time.Time
	stop func() // ends the connection that it has
	// The portions of which it has not said yet that they arrived.
	places []portion

	busy sync.Mutex        // guards what follows
	told map[string]string // by what it is about, a fingerprint of what was said
	// What was sent last, and what the page knew before it. A connection that is
	// gone takes a while to be noticed, and what was sent into it never arrived.
	sent []portion
	n    int // of the last portion
	gone int // before this one nothing can be told again
}

type portion struct {
	n   int
	was map[string]string
	to  string // the Msg.Place up to which a page has all with it
}

const (
	keepTabs = 30 * time.Minute
	keepWhen = 60 * 24 * time.Hour // how long it is known when something was seen
)

func newLive(path string) (*live, error) {
	l := &live{path: path, here: map[string]int{}, stir: make(chan struct{}), tabs: map[string]*tab{}}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &l.saved)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if l.saved.Seen == nil {
		l.saved.Seen = map[string]map[string][]mark{}
	}
	if l.saved.Got == nil {
		l.saved.Got = map[string]time.Time{}
	}
	if l.saved.Had == nil {
		l.saved.Had = map[string]string{}
	}
	if l.saved.Missed == nil {
		l.saved.Missed = map[string]map[string]bool{}
	}
	return l, nil
}

// changed needs l.mu. It wakes every open page, and saves within a few seconds.
func (l *live) changed() {
	close(l.stir)
	l.stir = make(chan struct{})
	l.save()
}

// wake is for what changed elsewhere.
func (l *live) wake() {
	l.mu.Lock()
	defer l.mu.Unlock()
	close(l.stir)
	l.stir = make(chan struct{})
}

// save needs l.mu.
func (l *live) save() {
	if l.saving == nil {
		l.saving = time.AfterFunc(3*time.Second, func() {
			if err := l.flush(); err != nil {
				log.Printf("%s: %v", l.path, err)
			}
		})
	}
}

func (l *live) flush() error {
	l.mu.Lock()
	l.saving = nil
	for _, by := range l.saved.Seen {
		for u, marks := range by {
			// Of what was seen long ago only that it was still matters.
			old := 0
			for old < len(marks)-1 && since(marks[old].At) > keepWhen {
				old++
			}
			if by[u] = marks[old:]; since(marks[old].At) > keepWhen {
				by[u] = append([]mark{{To: marks[old].To}}, marks[old+1:]...)
			}
		}
	}
	data, err := json.Marshal(l.saved)
	l.mu.Unlock()
	if err != nil {
		return err
	}
	return put(l.path, data, 0o600)
}

func since(at string) time.Duration {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return 0
	}
	return time.Since(t)
}

func (l *live) stirred() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stir
}

// enter is a device that stays, and waits for news.
func (l *live) enter(user string) (leave func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.here[user]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.here[user]--; l.here[user] <= 0 {
			delete(l.here, user)
		}
	}
}

// watching is whether a page of this person is open somewhere.
func (l *live) watching(user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.here[user] > 0
}

// visited is a program that asked for the mail itself, and so got what there was.
func (l *live) visited(user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	before := l.saved.Got[user]
	if l.saved.Got[user] = time.Now(); time.Since(before) > time.Second {
		l.changed()
	}
}

// got is a device that has everything up to a place.
func (l *live) got(user, place string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if place > l.saved.Had[user] {
		l.saved.Had[user] = place
		l.changed()
	}
}

// gave is a portion that was sent to an open page, and need not arrive.
func (l *live) gave(t *tab, n int, place string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	t.places = append(t.places[max(0, len(t.places)-50):], portion{n: n, to: place})
}

// took is an open page that says up to which portion it was told everything.
func (l *live) took(id, user string, n int) {
	t := l.tab(id, user)
	if t == nil {
		return
	}
	l.mu.Lock()
	place := ""
	for _, p := range t.places {
		if p.n <= n {
			place = max(place, p.to)
		}
	}
	t.places = slices.DeleteFunc(t.places, func(p portion) bool { return p.n <= n })
	l.mu.Unlock()
	l.got(user, place)
}

// has says whether somebody has got a message. The mail server counts in whole seconds,
// and whoever asked for their mail within the same one is just about to have it.
func (l *live) has(user string, m *wire.Msg) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.saved.Had[user] >= m.Place() || !l.saved.Got[user].Before(m.Time())
}

// saw notes how far somebody has read. now is false when that was not seen to happen.
func (l *live) saw(talk, user, to string, now bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	by := l.saved.Seen[talk]
	if by == nil {
		by = map[string][]mark{}
		l.saved.Seen[talk] = by
	}
	if marks := by[user]; len(marks) > 0 && marks[len(marks)-1].To >= to {
		return
	}
	m := mark{To: to}
	if now {
		m.At = time.Now().UTC().Format(time.RFC3339)
	}
	marks := by[user]
	if n := len(marks); n > 0 && marks[n-1].At == "" && m.At == "" {
		marks = marks[:n-1] // it says nothing that the new one does not
	}
	by[user] = append(marks, m)
	l.changed()
}

// seen says whether somebody has seen what is at this place, and when, if that is known.
func (l *live) seen(talk, user, place string) (at string, yes bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	marks := l.saved.Seen[talk][user]
	i := slices.IndexFunc(marks, func(m mark) bool { return m.To >= place })
	if i < 0 {
		return "", false
	}
	return marks[i].At, true
}

// refused notes who did not get a message. How far they have read says nothing about it then.
func (l *live) refused(id string, users []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	by := map[string]bool{}
	for _, u := range users {
		by[u] = false
	}
	l.saved.Missed[id] = by
	l.changed()
}

// missed is true for somebody who was refused a message, and has not seen it since. arrived is
// whether it was sent to them again.
func (l *live) missed(id, user string) (arrived, missed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	arrived, missed = l.saved.Missed[id][user]
	return
}

// reached is somebody who has a message after all.
func (l *live) reached(id, user string, seen bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	by := l.saved.Missed[id]
	if had, missed := by[user]; !missed || had && !seen {
		return
	}
	if by[user] = true; seen {
		if delete(by, user); len(by) == 0 {
			delete(l.saved.Missed, id)
		}
	}
	l.changed()
}

// between is a name for a conversation of two that is the same for both.
func between(a, b string) string { return min(a, b) + "+" + max(a, b) }

// ---- Open pages

// open keeps what a page was told at first, and up to which message that was all.
func (l *live) open(user string, told map[string]string, to string) (id string) {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	id = base64.RawURLEncoding.EncodeToString(b)
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, t := range l.tabs {
		if time.Since(t.used) > keepTabs {
			delete(l.tabs, k)
		}
	}
	l.tabs[id] = &tab{user: user, used: time.Now(), told: told, places: []portion{{to: to}}}
	return id
}

func (l *live) tab(id, user string) *tab {
	l.mu.Lock()
	defer l.mu.Unlock()
	t := l.tabs[id]
	if t == nil || t.user != user {
		return nil
	}
	t.used = time.Now()
	return t
}

// hold gives an open page the one connection it can have. It is nil when the hub
// does not know the page, or not how much of what it was told has arrived.
func (l *live) hold(id, user string, last int, stop func()) *tab {
	t := l.tab(id, user)
	if t == nil {
		return nil
	}
	l.mu.Lock()
	before := t.stop
	t.stop = stop
	l.mu.Unlock()
	if before != nil {
		before()
	}
	t.busy.Lock()
	for len(t.sent) > 0 && t.sent[len(t.sent)-1].n > last {
		for key, was := range t.sent[len(t.sent)-1].was {
			if t.told[key] = was; was == "" {
				delete(t.told, key)
			}
		}
		t.sent = t.sent[:len(t.sent)-1]
	}
	if last < t.gone {
		t.busy.Unlock()
		return nil
	}
	t.sent, t.gone = nil, last
	return t
}

// forget is for somebody who was signed out or left the team.
func (l *live) forget(user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, t := range l.tabs {
		if t.user == user {
			delete(l.tabs, k)
		}
	}
}

// news is what has another fingerprint than when the page heard of it last, and
// whether the page knew of it before.
func (t *tab) news(key string, what any) (data json.RawMessage, before, changed bool) {
	data, err := json.Marshal(what)
	if err != nil {
		return nil, false, false
	}
	now := sha(string(data))[:16]
	old, before := t.told[key]
	if t.told[key] = now; old != now && len(t.sent) > 0 {
		t.sent[len(t.sent)-1].was[key] = old
	}
	return data, before, old != now
}
