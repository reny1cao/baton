package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/reny1cao/baton/internal/jmap"
)

// The directory: the people somebody knows, what they know about, and who is in which project.

type Member struct {
	User     string   `json:"user"`
	Name     string   `json:"name"`
	Role     string   `json:"role,omitempty"`
	Knows    []string `json:"knows"`
	Admin    bool     `json:"admin"`
	JoinedAt string   `json:"joinedAt"`
	// Who invited them. Empty: whoever runs the server, or from before this was kept.
	By string `json:"by,omitempty"`
	// Only of somebody who is not on the team any more.
	LeftAt string `json:"leftAt,omitempty"`
}

// Room is a project: a conversation of several people. The Baton server says who is in it.
type Room struct {
	// "p/" and its Slug, or the id of the message that opened it. TeamTalk is one too.
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Who  []string `json:"who"`
	// Who is not in it any more. What they said there stays.
	Was []string `json:"was,omitempty"`
}

func (r *Room) Has(user string) bool { return r != nil && slices.Contains(r.Who, user) }

// Had is true also for who left it.
func (r *Room) Had(user string) bool { return r.Has(user) || r != nil && slices.Contains(r.Was, user) }

// Team is what one person sees of a server: who they know there, and the projects they are in.
type Team struct {
	Name    string   `json:"team"`
	Domain  string   `json:"domain"`
	Members []Member `json:"members"`
	// Who is not here any more, or only wrote in a project before.
	Left  []Member `json:"left,omitempty"`
	Rooms []Room   `json:"rooms"`
	// Until then a server was one team, in which everybody saw everybody. What somebody wrote
	// to all of them was for the team, also when it does not say so.
	Whole string `json:"whole,omitempty"`
	// The version of Baton this server hands out.
	Version string `json:"version,omitempty"`
}

func (m Member) String() string {
	s := fmt.Sprintf("%s (%s)", m.Name, m.User)
	if m.Role != "" {
		s += ", " + m.Role
	}
	if len(m.Knows) > 0 {
		s += ". Knows: " + strings.Join(m.Knows, ", ")
	}
	return s
}

// room is a project that this person is in, or nil.
func (t *Team) room(id string) *Room {
	if i := slices.IndexFunc(t.Rooms, func(r Room) bool { return r.ID == id }); i >= 0 {
		return &t.Rooms[i]
	}
	return nil
}

// Named gives a person's name for a username. An unverified sender has none.
func (t *Team) Named(user string) string {
	for _, m := range t.Members {
		if m.User == user {
			return m.Name
		}
	}
	for _, m := range slices.Backward(t.Left) {
		if m.User == user {
			return m.Name
		}
	}
	if user == "" {
		return "someone outside Baton"
	}
	return user
}

// here is who of these this person can write to.
func (t *Team) here(users []string) []string {
	return slices.DeleteFunc(slices.Clone(users), func(u string) bool {
		return !slices.ContainsFunc(t.Members, func(m Member) bool { return m.User == u })
	})
}

// Find looks a person up by username, address, full name or first name. It never guesses between two.
func (t *Team) Find(who string) (*Member, error) {
	q := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(who)), "@")
	name := func(m *Member) string { return strings.ToLower(m.Name) }
	for i, test := range []func(*Member) bool{
		func(m *Member) bool { return m.User == q || m.User+"@"+t.Domain == q },
		func(m *Member) bool { return name(m) == q },
		func(m *Member) bool {
			for _, w := range strings.Fields(name(m)) {
				if w == q {
					return true
				}
			}
			return false
		},
		func(m *Member) bool {
			return len(q) > 2 && (strings.HasPrefix(name(m), q) || strings.HasPrefix(m.User, q))
		},
	} {
		// Somebody who left is not mistaken for another one whose name begins like theirs, nor for
		// one who is called what their username was.
		if gone := t.gone(q); gone != nil && (i == 1 && gone.User == q || i == 3) {
			return nil, fmt.Errorf("%s is not here any more (username %s). If the user means somebody else, give the username. Who the user knows:\n%s", gone.Name, gone.User, t.list())
		}
		var hits []*Member
		for i := range t.Members {
			if test(&t.Members[i]) {
				hits = append(hits, &t.Members[i])
			}
		}
		if len(hits) == 1 {
			return hits[0], nil
		}
		if len(hits) > 1 {
			names := make([]string, len(hits))
			for i, m := range hits {
				names[i] = m.String()
			}
			return nil, fmt.Errorf("%q could be %s. Ask which one.", who, strings.Join(names, " or "))
		}
	}
	return nil, fmt.Errorf("The user knows nobody called %q here. Who they know:\n%s", who, t.list())
}

// What stands in code is a package or an address, and calls nobody.
var inCode = regexp.MustCompile("(?s)```.*?(```|$)|`[^`\n]+`")

// atAll finds a call to everyone.
var atAll = regexp.MustCompile(`(?i)(^|[^\p{Latin}\d_])@(everyone\b|所有人)`)

// calledIn are those of who whose names stand in a text with an @ before them, as a page finds them (app.js).
func (t *Team) calledIn(text string, who []string) (called []string) {
	word := func(r rune) bool { return r == '_' || unicode.IsDigit(r) || unicode.Is(unicode.Latin, r) }
	who, text = slices.Clone(who), inCode.ReplaceAllString(text, " ")
	slices.SortStableFunc(who, func(a, b string) int { return len(t.Named(b)) - len(t.Named(a)) })
	for i := range text {
		if before, _ := utf8.DecodeLastRuneInString(text[:i]); text[i] != '@' || word(before) {
			continue
		}
		rest := text[i+1:]
		for _, u := range who {
			name := t.Named(u)
			if len(rest) < len(name) || !strings.EqualFold(rest[:len(name)], name) {
				continue
			}
			last, _ := utf8.DecodeLastRuneInString(name)
			if next, _ := utf8.DecodeRuneInString(rest[len(name):]); word(last) && word(next) {
				continue
			}
			if !slices.Contains(called, u) {
				called = append(called, u)
			}
			break
		}
	}
	return
}

// gone is who left and did not come back, by username or full name.
func (t *Team) gone(who string) *Member {
	for _, by := range []func(m Member) string{func(m Member) string { return m.User }, func(m Member) string { return m.Name }} {
		for _, m := range slices.Backward(t.Left) {
			if strings.EqualFold(who, by(m)) && len(t.here([]string{m.User})) == 0 {
				return &m
			}
		}
	}
	return nil
}

func (t *Team) list() string {
	return strings.Join(each(t.Members, func(m Member) string { return "- " + m.String() }), "\n")
}

// HubError is a refusal by the Baton server.
type HubError struct {
	Status  int
	Message string
}

func (e *HubError) Error() string { return e.Message }

type Hub struct{ url, auth string }

// Call makes one request to the Baton server. out may be nil.
func (h *Hub) Call(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.url+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if h.auth != "" {
		req.Header.Set("Authorization", h.auth)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	data, err = answered(req, h.url)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// get is a file.
func (h *Hub) get(ctx context.Context, path string, limit time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", h.url+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", h.auth)
	return answered(req, h.url)
}

func answered(req *http.Request, base string) ([]byte, error) {
	res, err := web.Do(req)
	if err != nil {
		return nil, jmap.Unreachable(base, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, jmap.Unreachable(base, err)
	}
	if res.StatusCode/100 != 2 {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = fmt.Sprintf("The Baton server answered %d.", res.StatusCode)
		}
		return nil, &HubError{res.StatusCode, e.Error}
	}
	return data, nil
}

var teamMu sync.Mutex
var teamDown time.Time // when the Baton server last did not answer

type savedTeam struct {
	At   int64 `json:"at"`
	Team Team  `json:"team"`
}

// Team asks the hub, or remembers for a few seconds. When the hub cannot be reached, it is the team as last seen.
func (h *Hub) Team(ctx context.Context) (*Team, error) { return h.team(ctx, 5*time.Second) }

// NewTeam does not trust what it remembers: someone may have joined just now.
func (h *Hub) NewTeam(ctx context.Context) (*Team, error) { return h.team(ctx, 0) }

func (h *Hub) team(ctx context.Context, trust time.Duration) (*Team, error) {
	teamMu.Lock()
	defer teamMu.Unlock()
	var s savedTeam
	known := readJSON(Home("team.json"), &s) == nil && s.Team.Domain != ""
	if known && (time.Since(time.UnixMilli(s.At)) < trust || time.Since(teamDown) < 30*time.Second) {
		return &s.Team, nil
	}
	if known {
		// There is something to fall back on, so do not keep the person waiting.
		short, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		ctx = short
	}
	var t Team
	if err := h.Call(ctx, "GET", "/api/team", nil, &t); err != nil {
		var refused *HubError
		if known && !errors.As(err, &refused) {
			teamDown = time.Now()
			return &s.Team, nil
		}
		return nil, err
	}
	data, _ := json.Marshal(savedTeam{time.Now().UnixMilli(), t})
	_ = writePrivate(Home("team.json"), data)
	return &t, nil
}
