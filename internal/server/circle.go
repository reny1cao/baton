package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/jmap"
	"github.com/reny1cao/baton/internal/wire"
)

// Who knows whom, and who is in which project. Nobody sees more of a server than
// that: whoever invited them, whom they invited, whom they write with, and who is
// in the same projects. The hub decides it, for the pages and for the programs,
// and lets no mail through to anybody else.

// tied are two people who know each other, also when they are in no project together.
type tied [2]string

func pair(a, b string) tied { return tied{min(a, b), max(a, b)} }

// tie needs h.mu. It is true when these two did not know each other before.
func (h *Hub) tie(a, b string) bool {
	if p := pair(a, b); a != "" && b != "" && a != b && !slices.Contains(h.state.Ties, p) {
		h.state.Ties = append(h.state.Ties, p)
		return true
	}
	return false
}

// room needs h.mu.
func (h *Hub) room(id string) *client.Room {
	if i := slices.IndexFunc(h.state.Rooms, func(r client.Room) bool { return r.ID == id }); i >= 0 {
		return &h.state.Rooms[i]
	}
	return nil
}

// knows is everyone that somebody knows, and they themselves. It needs h.mu.
func (h *Hub) knows(user string) map[string]bool {
	all := map[string]bool{user: true}
	for _, p := range h.state.Ties {
		if p[0] == user {
			all[p[1]] = true
		} else if p[1] == user {
			all[p[0]] = true
		}
	}
	for _, r := range h.state.Rooms {
		for _, u := range r.Who {
			if r.Has(user) {
				all[u] = true
			}
		}
	}
	return all
}

// circle is what one person sees of this server.
func (h *Hub) circle(user string) *client.Team {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sees(user)
}

// sees needs h.mu.
func (h *Hub) sees(user string) *client.Team {
	t := &client.Team{Name: h.state.Team, Domain: h.o.Domain, Whole: h.state.Whole, Version: h.o.Version, Members: []client.Member{}, Rooms: []client.Room{}}
	known, wrote := h.knows(user), map[string]bool{}
	for _, r := range h.state.Rooms {
		if r.Has(user) {
			t.Rooms = append(t.Rooms, client.Room{ID: r.ID, Name: r.Name, Who: slices.Clone(r.Who), Was: slices.Clone(r.Was)})
			for _, u := range r.Was {
				wrote[u] = true
			}
		}
	}
	for _, m := range h.state.Members {
		if known[m.User] {
			if m.By != user && !known[m.By] {
				m.By = "" // nobody hears of others through them
			}
			t.Members = append(t.Members, m)
		} else if wrote[m.User] { // of them only what they are called over their messages
			t.Left = append(t.Left, client.Member{User: m.User, Name: m.Name, Knows: []string{}, JoinedAt: m.JoinedAt, LeftAt: m.JoinedAt})
		}
	}
	for _, m := range h.state.Left {
		if known[m.User] || wrote[m.User] {
			t.Left = append(t.Left, m)
		}
	}
	return t
}

// ---- Projects -------------------------------------------------------------------

const notInIt = "You are not in this project."

// begin makes a project of these people.
func (h *Hub) begin(user string, r client.Room) error {
	name, err := short("The name", r.Name, 80)
	if err != nil || name == "" {
		return errors.Join(err, map[bool]error{true: refuse(400, "Give the project a name.")}[err == nil])
	}
	if !strings.HasPrefix(r.ID, "n-") || !wire.IDFormat.MatchString(r.ID) {
		return refuse(400, "This project has no id.")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.room(r.ID) != nil {
		return refuse(409, "This project has no id.")
	}
	who, err := h.reach(user, append(slices.Clone(r.Who), user))
	if err != nil {
		return err
	}
	h.state.Rooms = append(h.state.Rooms, client.Room{ID: r.ID, Name: name, Who: who})
	return h.changed()
}

// reach is these people, each once, if this person can write to all of them. It needs h.mu.
func (h *Hub) reach(user string, who []string) ([]string, error) {
	known := h.knows(user)
	for _, u := range who {
		if !known[u] || h.member(u) == nil {
			return nil, refuse(403, "You can only add people you know.")
		}
	}
	slices.Sort(who)
	return slices.Compact(who), nil
}

// add brings people into a project that this person is in.
func (h *Hub) add(user, id string, who []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.room(id)
	if !r.Has(user) {
		return refuse(404, notInIt)
	}
	who, err := h.reach(user, slices.Clone(who))
	if err != nil {
		return err
	}
	for _, u := range who {
		h.enter(r, u)
	}
	return h.changed()
}

// enter needs h.mu.
func (h *Hub) enter(r *client.Room, user string) {
	if !r.Has(user) {
		r.Who = append(r.Who, user)
		slices.Sort(r.Who)
	}
	r.Was = slices.DeleteFunc(r.Was, func(u string) bool { return u == user })
}

// quit is somebody who leaves a project. What they said there stays.
func (h *Hub) quit(user, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	r := h.room(id)
	if !r.Has(user) {
		return refuse(404, notInIt)
	}
	h.part(r, user)
	return h.changed()
}

// part needs h.mu.
func (h *Hub) part(r *client.Room, user string) {
	if r.Has(user) {
		r.Who = slices.DeleteFunc(r.Who, func(u string) bool { return u == user })
		r.Was = append(r.Was, user)
	}
}

// changed keeps who is where, and tells every open page. It needs h.mu.
func (h *Hub) changed() error {
	h.live.wake()
	return h.save()
}

// ---- What was said in them --------------------------------------------------------

// past is what was said in somebody's projects, in the order in which it came.
func (h *Hub) past(ctx context.Context, user string) ([]*wire.Msg, error) {
	all, err := h.record.Sync(ctx)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	rooms := map[string]*client.Room{}
	for _, r := range h.sees(user).Rooms {
		rooms[r.ID] = &r
	}
	h.mu.Unlock()
	mine := slices.DeleteFunc(slices.Clone(all), func(m *wire.Msg) bool {
		return m.From == "" || !rooms[client.RoomOf(&m.Env)].Had(m.From)
	})
	slices.SortFunc(mine, func(a, b *wire.Msg) int {
		return strings.Compare(a.ReceivedAt+" "+a.EID, b.ReceivedAt+" "+b.EID)
	})
	return mine, nil
}

// kept is a file that came with something said in one of them.
func (h *Hub) kept(ctx context.Context, user, id, blob string) ([]byte, error) {
	all, err := h.past(ctx, user)
	if err != nil {
		return nil, err
	}
	for _, m := range all {
		if i := slices.IndexFunc(m.Files, func(f wire.File) bool { return f.BlobID == blob }); m.EID == id && i >= 0 {
			return h.record.Download(ctx, blob, m.Files[i].Type)
		}
	}
	return nil, refuse(404, "Not found.")
}

// ---- The gate for mail --------------------------------------------------------------

const (
	moved    = "Nothing was sent. Either somebody came to this project or left it a moment ago, and it works when you try again. Or this Baton is too old to know who is in which project. Then run: baton update"
	notKnown = "Somebody this is for cannot be reached any more, or is not somebody you know. Nothing was sent."
	apart    = "They do not all know each other. Nothing was sent. Write to each of them alone, or begin a project with them."
)

const sends = "EmailSubmission/set"

type denied struct{ kind, why string }

var badJSON = refuse(400, "That is not the JSON this expects.")

// gate looks at what a program asks of the mail server, and gives what the server gets to
// see. Mail goes only to people the sender knows, and what is said in a project only to
// those in it, whatever version wrote it. A copy of that goes to the record.
func (h *Hub) gate(ctx context.Context, user, auth string, body []byte) ([]byte, *denied, error) {
	var in struct {
		Using       json.RawMessage      `json:"using,omitempty"`
		MethodCalls [][3]json.RawMessage `json:"methodCalls"`
		CreatedIDs  json.RawMessage      `json:"createdIds,omitempty"`
	}
	if json.Unmarshal(body, &in) != nil {
		return nil, nil, badJSON
	}
	written := map[string]*wire.Envelope{} // what is sent here, by how it is referred to
	for n, c := range in.MethodCalls {
		var name string
		if json.Unmarshal(c[0], &name) != nil {
			return nil, nil, badJSON
		}
		// What is sent on is what was read here, or two programs might read one text differently.
		in.MethodCalls[n][0], _ = json.Marshal(name)
		if name != sends && strings.EqualFold(name, sends) {
			return nil, nil, badJSON
		}
		switch name {
		case "Email/set":
			var set struct {
				Create map[string]struct {
					BodyValues    map[string]struct{ Value string }
					BodyStructure any
					Attachments   any
				}
			}
			_ = json.Unmarshal(c[1], &set)
			for id, m := range set.Create {
				if hides(m.BodyStructure) || hides(m.Attachments) {
					return nil, nil, badJSON
				}
				for _, v := range m.BodyValues {
					if e := wire.Parse([]byte(v.Value)); e != nil && e.From == user {
						if written["#"+id] != nil {
							return nil, nil, badJSON // it would say one thing here and another there
						}
						written["#"+id] = e
					}
				}
			}
		case sends:
			args, no, err := h.submission(ctx, user, auth, c[1], written)
			if no != nil || err != nil {
				return nil, no, err
			}
			in.MethodCalls[n][1] = args
		}
	}
	out, err := json.Marshal(in)
	return out, nil, err
}

// hides is true when what Baton reads comes from a file, which nobody has looked into here.
func hides(part any) bool {
	switch x := part.(type) {
	case []any:
		return slices.ContainsFunc(x, hides)
	case map[string]any:
		kind, _ := x["type"].(string)
		return strings.EqualFold(kind, wire.DataType) && x["blobId"] != nil || hides(x["subParts"])
	}
	return false
}

// stored is a message that somebody wrote before, and sends to whoever missed it.
func (h *Hub) stored(ctx context.Context, user, auth, id string) (*wire.Envelope, error) {
	c := &jmap.Client{Base: h.o.StalwartURL, Auth: auth, Using: jmap.MailUsing, HTTP: h.http}
	var r struct {
		List []struct {
			BodyValues map[string]struct{ Value string }
		}
	}
	err := c.Do(ctx, jmap.Call{Method: "Email/get", Args: object{"ids": []string{id}, "properties": []string{"bodyValues"}, "fetchAllBodyValues": true}, Out: &r})
	for _, m := range r.List {
		for _, v := range m.BodyValues {
			if e := wire.Parse([]byte(v.Value)); e != nil && e.From == user {
				return e, err
			}
		}
	}
	return nil, err
}

func (h *Hub) submission(ctx context.Context, user, auth string, data json.RawMessage, written map[string]*wire.Envelope) (json.RawMessage, *denied, error) {
	args := map[string]json.RawMessage{}
	if json.Unmarshal(data, &args) != nil {
		return nil, nil, badJSON
	}
	for k := range args {
		// What comes from another call, or is written another way, nobody would look at.
		if strings.HasPrefix(k, "#") || k != "create" && strings.EqualFold(k, "create") {
			return nil, nil, badJSON
		}
	}
	type address struct {
		Email string `json:"email"`
	}
	type sending struct {
		IdentityID string `json:"identityId"`
		EmailID    string `json:"emailId"`
		Envelope   *struct {
			MailFrom address   `json:"mailFrom"`
			RcptTo   []address `json:"rcptTo"`
		} `json:"envelope"`
	}
	create := map[string]*sending{}
	if args["create"] != nil && json.Unmarshal(args["create"], &create) != nil {
		return nil, nil, badJSON
	}
	for _, s := range create {
		if s == nil || s.Envelope == nil {
			return nil, nil, badJSON
		}
		if written[s.EmailID] == nil && !strings.HasPrefix(s.EmailID, "#") {
			e, err := h.stored(ctx, user, auth, s.EmailID)
			if err != nil {
				return nil, nil, refused(err)
			}
			written[s.EmailID] = e
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	met := false
	for _, s := range create {
		var to []string
		for _, a := range s.Envelope.RcptTo {
			u, domain, _ := strings.Cut(strings.ToLower(a.Email), "@")
			if domain != h.o.Domain {
				return nil, &denied{"forbidden", notKnown}, nil
			}
			to = append(to, u)
		}
		// One that is sent again, to those who missed it, names the record when that missed it too.
		again := !strings.HasPrefix(s.EmailID, "#") && !slices.Contains(to, recordUser)
		to = slices.DeleteFunc(to, func(u string) bool { return u == recordUser })
		known, room := h.knows(user), ""
		if e := written[s.EmailID]; e != nil {
			room = client.RoomOf(e)
		}
		if room != "" {
			r := h.room(room)
			if !r.Has(user) || slices.ContainsFunc(to, func(u string) bool { return !r.Has(u) }) {
				return nil, &denied{"moved", moved}, nil
			}
		}
		for _, u := range to {
			if !known[u] || h.member(u) == nil {
				return nil, &denied{"forbidden", notKnown}, nil
			}
			if room != "" || len(to) == 1 {
				continue
			}
			theirs := h.knows(u)
			if slices.ContainsFunc(to, func(x string) bool { return !theirs[x] }) {
				return nil, &denied{client.Strangers, apart}, nil
			}
		}
		if room == "" {
			for _, u := range to {
				met = h.tie(user, u) || met // whoever wrote to each other goes on doing so, without a project too
			}
		}
		if room != "" && !again {
			to = append(to, recordUser)
		}
		s.Envelope.RcptTo = nil
		for _, u := range to {
			s.Envelope.RcptTo = append(s.Envelope.RcptTo, address{u + "@" + h.o.Domain})
		}
	}
	if args["create"] != nil {
		args["create"], _ = json.Marshal(create)
	}
	out, _ := json.Marshal(args)
	if met {
		return out, nil, h.save()
	}
	return out, nil, nil
}

// answered is a refusal as the mail server would say it.
func (d *denied) answered() []byte {
	data, _ := json.Marshal(map[string]any{"methodResponses": []any{[]any{"error", map[string]string{"type": d.kind, "description": d.why}, "0"}}, "sessionState": "0"})
	return data
}

// asksMail is true for a request with calls in it, and not for a file.
func asksMail(r *http.Request) bool {
	return r.Method == "POST" && !strings.Contains(r.URL.Path, "/upload")
}

// ---- From one team to people who know each other --------------------------------------

// split makes people who know each other out of a server that was one team. They all go on
// knowing each other, and what was for the whole team has them in it, and nobody who comes
// later. It is done once, before an update runs, and nothing is changed unless all of it worked.
func (h *Hub) split(ctx context.Context) (err error) {
	if h.state.Whole != "" {
		return nil
	}
	at := time.Now().UTC().Format(time.RFC3339)
	all := slices.Concat(h.state.Members, h.state.Left)
	if len(all) == 0 {
		h.state.Whole = at
		return h.save()
	}
	var here []string
	for i, a := range all {
		for _, b := range all[:i] {
			h.tie(a.User, b.User)
		}
		if h.member(a.User) != nil && !slices.Contains(here, a.User) {
			here = append(here, a.User)
		}
	}
	slices.Sort(here)
	rooms := map[string]*client.Room{client.TeamTalk: {ID: client.TeamTalk, Name: h.state.Team, Who: here}}
	msgs, err := h.record.Sync(ctx)
	if err != nil {
		return err
	}
	has := map[string]bool{}
	slices.SortFunc(msgs, func(a, b *wire.Msg) int { return strings.Compare(a.Place(), b.Place()) })
	for _, m := range msgs {
		has[m.Env.ID] = true
		id := client.RoomOf(&m.Env)
		if m.From == "" || id == "" {
			continue
		}
		if rooms[id] == nil {
			rooms[id] = &client.Room{ID: id, Name: strings.TrimPrefix(id, "p/"), Who: slices.Clone(here)}
		}
		if o := m.Env.Opens; o != nil && o.Name != "" && m.Env.Project != "" {
			rooms[id].Name = o.Name
		}
	}
	for _, r := range rooms {
		for _, m := range msgs { // also who left before anybody noted that
			if client.RoomOf(&m.Env) == r.ID && m.From != "" && !r.Had(m.From) {
				r.Was = append(r.Was, m.From)
			}
		}
		for _, m := range h.state.Left {
			if !r.Had(m.User) {
				r.Was = append(r.Was, m.User)
			}
		}
	}
	// Projects for a few people were only in the mailboxes of these. Each message is taken from
	// whoever wrote it, for only there it is certain that they did.
	mover := &mover{h: h, has: has}
	defer func() { err = errors.Join(err, mover.done(ctx)) }()
	for i, m := range all {
		if slices.ContainsFunc(all[:i], func(x client.Member) bool { return x.User == m.User }) {
			continue
		}
		opened, err := mover.move(ctx, m)
		if err != nil {
			return err
		}
		for _, e := range opened {
			r := &client.Room{ID: e.ID, Name: e.Opens.Name}
			for _, u := range append(slices.Clone(e.Opens.People), e.From) {
				if r.Had(u) {
					continue
				} else if h.member(u) != nil {
					r.Who = append(r.Who, u)
				} else {
					r.Was = append(r.Was, u)
				}
			}
			slices.Sort(r.Who)
			rooms[r.ID] = r
		}
	}
	h.state.Rooms = nil
	for _, id := range slices.Sorted(maps.Keys(rooms)) {
		if rooms[id].Name = strings.Join(strings.Fields(rooms[id].Name), " "); len(rooms[id].Who) > 0 {
			h.state.Rooms = append(h.state.Rooms, *rooms[id])
		}
	}
	h.state.Whole = at
	return h.save()
}

// mover copies messages to the record, with logins that are only there meanwhile.
type mover struct {
	h     *Hub
	has   map[string]bool // what is in the record
	to    *jmap.Client
	inbox string
	made  [][2]string // user and device
}

func (v *mover) login(ctx context.Context, user, name string, permissions ...string) (*jmap.Client, error) {
	h := v.h
	password, id, err := h.mail.addDevice(ctx, login{user, name, h.o.Domain, "update", append(permissions, devicePermissions...)})
	if err != nil {
		return nil, err
	}
	v.made = append(v.made, [2]string{user, id})
	return &jmap.Client{Base: h.o.StalwartURL, Auth: jmap.Basic(user+"@"+h.o.Domain, password), Using: jmap.MailUsing, HTTP: h.http}, nil
}

func (v *mover) done(ctx context.Context) (err error) {
	for _, x := range v.made {
		err = errors.Join(err, v.h.mail.revoke(ctx, x[0], v.h.o.Domain, x[1]))
	}
	return err
}

// move copies what somebody wrote in projects for a few, and gives those they opened.
func (v *mover) move(ctx context.Context, who client.Member) (opened []*wire.Envelope, err error) {
	from, err := v.login(ctx, who.User, who.Name)
	if err != nil {
		return nil, err
	}
	address := who.User + "@" + v.h.o.Domain
	msgs, err := client.Mail(from, address).Sync(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range msgs {
		if id := client.RoomOf(&m.Env); !m.Mine || !strings.HasPrefix(id, "n-") {
			continue
		}
		if o := m.Env.Opens; o != nil && o.People != nil && m.Env.In == m.Env.ID {
			opened = append(opened, &m.Env)
		}
		if v.has[m.Env.ID] {
			continue
		}
		if v.to == nil {
			if v.to, err = v.login(ctx, recordUser, "Shared record", "jmapEmailImport"); err != nil {
				return nil, err
			}
			var boxes struct{ List []struct{ ID, Role string } }
			if err := v.to.Do(ctx, jmap.Call{Method: "Mailbox/get", Args: object{"ids": nil}, Out: &boxes}); err != nil {
				return nil, err
			}
			for _, b := range boxes.List {
				if b.Role == "inbox" {
					v.inbox = b.ID
				}
			}
		}
		var r struct{ List []struct{ BlobID string } }
		if err := from.Do(ctx, jmap.Call{Method: "Email/get", Args: object{"ids": []string{m.EID}, "properties": []string{"blobId"}}, Out: &r}); err != nil {
			return nil, err
		}
		if len(r.List) == 0 {
			continue // they deleted it just now
		}
		raw, err := from.Download(ctx, r.List[0].BlobID, "message/rfc822")
		if err != nil {
			return nil, err
		}
		// What was delivered has this from the mail server. This is their own copy, which has none.
		blob, err := v.to.Upload(ctx, append([]byte("Return-Path: <"+address+">\r\n"), raw...), "message/rfc822")
		if err != nil {
			return nil, err
		}
		var made struct{ NotCreated map[string]setProblem }
		err = v.to.Do(ctx, jmap.Call{Method: "Email/import", Args: object{"emails": object{"m": object{"blobId": blob, "mailboxIds": object{v.inbox: true}, "receivedAt": m.ReceivedAt}}}, Out: &made})
		if no, bad := made.NotCreated["m"]; err == nil && bad {
			err = fmt.Errorf("%s was not copied: %s %s", m.Env.ID, no.Type, no.Description)
		}
		if err != nil {
			return nil, err
		}
		v.has[m.Env.ID] = true
	}
	return opened, nil
}
