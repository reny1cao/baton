package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/reny1cao/baton/internal/jmap"
)

// The directory: who is on the team and what they know.

type Member struct {
	User     string   `json:"user"`
	Name     string   `json:"name"`
	Role     string   `json:"role,omitempty"`
	Knows    []string `json:"knows"`
	Admin    bool     `json:"admin"`
	JoinedAt string   `json:"joinedAt"`
	// Who invited them. Empty: whoever runs the server, or from before this was kept.
	By string `json:"by,omitempty"`
}
type Team struct {
	Name    string   `json:"team"`
	Domain  string   `json:"domain"`
	Members []Member `json:"members"`
	// Where the shared project record can be read, on servers that keep one.
	Record string `json:"record,omitempty"`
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

// Named gives a person's name for a username. An unverified sender has none.
func (t *Team) Named(user string) string {
	for _, m := range t.Members {
		if m.User == user {
			return m.Name
		}
	}
	if user == "" {
		return "someone outside the team"
	}
	return user
}

// Find looks a person up by username, address, full name or first name. It never guesses between two.
func (t *Team) Find(who string) (*Member, error) {
	q := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(who)), "@")
	name := func(m *Member) string { return strings.ToLower(m.Name) }
	for _, test := range []func(*Member) bool{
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
	return nil, fmt.Errorf("Nobody called %q is on the team. The team:\n%s", who, t.list())
}

func (t *Team) list() string {
	return strings.Join(each(t.Members, func(m Member) string { return "- " + m.String() }), "\n")
}

// HubError is a refusal by the team server.
type HubError struct {
	Status  int
	Message string
}

func (e *HubError) Error() string { return e.Message }

type Hub struct{ url, auth string }

// Call makes one request to the team server. out may be nil.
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
	res, err := web.Do(req)
	if err != nil {
		return jmap.Unreachable(h.url, err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		var e struct{ Error string }
		if json.NewDecoder(res.Body).Decode(&e) != nil || e.Error == "" {
			e.Error = fmt.Sprintf("The team server answered %d.", res.StatusCode)
		}
		return &HubError{res.StatusCode, e.Error}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

var teamMu sync.Mutex
var teamDown time.Time // when the team server last did not answer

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
