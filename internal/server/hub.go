// Package server is the server's side: the hub, and the command that deploys it.
//
// The hub is the one address people share. It trades invites for mailboxes,
// knows who is in which project, serves what was said there and this program,
// and passes mail requests through to Stalwart, which is never exposed itself.
package server

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/jmap"
	"github.com/reny1cao/baton/internal/wire"
)

var reserved = []string{"admin", "postmaster", "abuse", "root", recordUser, "everyone", "all", "hostmaster", "mailer-daemon"}

func usernameProblem(u string) error {
	if !wire.Username.MatchString(u) {
		return refuse(400, "Usernames are lowercase letters, digits, dot, dash or underscore, starting with a letter.")
	}
	if slices.Contains(reserved, u) {
		return refuse(400, "%q is reserved.", u)
	}
	return nil
}

type invite struct {
	Hash      string   `json:"hash"`
	User      string   `json:"user"`
	Name      string   `json:"name"`
	Role      string   `json:"role,omitempty"`
	Knows     []string `json:"knows"`
	Admin     bool     `json:"admin"`
	ExpiresAt string   `json:"expiresAt"`
	// The member who invited. Empty: whoever runs the server.
	By string `json:"by,omitempty"`
	// What a link that members make for themselves is for. One of each works at a time.
	Use string `json:"use,omitempty"`
	// Somebody looked at it and did not give it to anybody. It is not listed.
	Shown bool `json:"shown,omitempty"`
	// The project that it leads into.
	Room string `json:"room,omitempty"`
}

// spent is an invite that was used, so that its page can say so.
type spent struct {
	Hash string `json:"hash"`
	User string `json:"user"`
	By   string `json:"by,omitempty"`
}

// state is everything the hub keeps on disk.
type state struct {
	Team    string          `json:"team"`
	Members []client.Member `json:"members"`
	Left    []client.Member `json:"left,omitempty"`
	Invites []invite        `json:"invites"`
	Spent   []spent         `json:"spent,omitempty"`
	// The password for reading the record of what was said in projects.
	Record string `json:"record,omitempty"`
	// See circle.go.
	Rooms []client.Room  `json:"rooms,omitempty"`
	Faces map[string]int `json:"faces,omitempty"` // see dress
	Ties  []tied         `json:"ties,omitempty"`
	Whole string         `json:"whole,omitempty"` // when it was no longer one team
}

type Options struct {
	StalwartURL, AdminPassword, Domain, PublicURL, Team, Version string
	// Folder with the hub's state, and folder with the programs people download.
	Data, Programs string
	// Set when a proxy sits in front and adds X-Forwarded-For.
	TrustProxy bool
}

const adminUser = "admin"

type cachedLogin struct {
	user  string
	until time.Time
}
type claim struct {
	by string
	at time.Time
	// It was not taken, but taken back by who sent it.
	back bool
}

type Hub struct {
	o     Options
	mail  *stalwart
	proxy *httputil.ReverseProxy
	http  *http.Client
	// What was said in all projects.
	record *client.Mailbox
	files  map[string][]byte // made at the start: installers, and the package that moves the first version over
	shim   string
	site   *site
	push   *pusher
	live   *live
	// Refuses what another website makes a browser send here.
	sameSite *http.CrossOriginProtection

	says   sync.Map // a lock for each person, see saying
	unsaid sync.Map // when somebody took back what had not arrived yet, by user and message

	mu     sync.Mutex // guards what follows
	state  state
	logins map[string]cachedLogin
	claims map[string]claim
	open   map[*context.CancelFunc]string
	listen map[string]int       // open streams for news, by user: their AI tools
	heard  map[string]time.Time // when the last of these ended
	active map[string]time.Time // when somebody last touched their computer, if it says so
	visits map[string]*visit
	// How many devices joined since the start, and a channel that closes at the next one.
	arrivals int
	arrived  chan struct{}
	outs     int // how often someone was signed out

	joins sync.Mutex // one join or removal at a time, so one invite can never create two devices

	pics   *pictures
	parts  *parts
	passes passes

	wrote sync.Mutex               // guards what follows
	looks map[string]template.HTML // what AI tools wrote, as it looks

	health   sync.Mutex // guards what follows
	healthAt time.Time
	healthy  bool
}

func NewHub(o Options) (*Hub, error) {
	h := &Hub{
		o: o, mail: newStalwart(o.StalwartURL, adminUser, o.AdminPassword), http: &http.Client{Timeout: 10 * time.Second},
		logins: map[string]cachedLogin{}, claims: map[string]claim{}, open: map[*context.CancelFunc]string{}, listen: map[string]int{}, heard: map[string]time.Time{}, active: map[string]time.Time{}, visits: map[string]*visit{}, looks: map[string]template.HTML{}, sameSite: http.NewCrossOriginProtection(), arrived: make(chan struct{}),
		state: state{Team: o.Team, Members: []client.Member{}, Invites: []invite{}},
	}
	data, err := os.ReadFile(h.statePath())
	if err == nil {
		err = json.Unmarshal(data, &h.state)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", h.statePath(), err)
	}
	h.pics = newPictures(filepath.Join(o.Data, "pictures"))
	h.parts = newParts(filepath.Join(o.Data, "uploads"))
	h.passes.all = map[string]pass{}
	h.record = h.readsRecord()
	if h.files, h.shim, err = downloads(o.PublicURL); err != nil {
		return nil, err
	}
	if h.site, err = newSite(); err != nil {
		return nil, err
	}
	if h.push, err = newPusher(h); err != nil {
		return nil, err
	}
	if h.live, err = newLive(filepath.Join(o.Data, "live.json")); err != nil {
		return nil, err
	}
	target, err := url.Parse(o.StalwartURL)
	if err != nil {
		return nil, err
	}
	h.proxy = &httputil.ReverseProxy{
		FlushInterval: -1, // push must arrive at once
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme, r.Out.URL.Host, r.Out.Host = target.Scheme, target.Host, target.Host
			r.Out.Header.Set("X-Forwarded-For", h.clientIP(r.In))
		},
		ModifyResponse: func(r *http.Response) error {
			// Only now is it certain that whoever listens may.
			if opened, ok := r.Request.Context().Value(streamKey{}).(func()); ok && r.StatusCode == 200 {
				opened()
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() == nil {
				answer(w, 502, map[string]string{"error": "The mail server is not running."})
			}
		},
		ErrorLog: log.New(quiet{}, "", 0),
	}
	return h, nil
}

type quiet struct{}

func (quiet) Write(p []byte) (int, error) { return len(p), nil }

func (h *Hub) statePath() string { return filepath.Join(h.o.Data, "hub.json") }

// save needs h.mu.
func (h *Hub) save() error {
	data, err := json.MarshalIndent(h.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := h.statePath() + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, h.statePath())
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

type refusal struct {
	status  int
	message string
	// Its parts, to say it in another language.
	format string
	args   []any
}

func (r *refusal) Error() string { return r.message }
func refuse(status int, format string, args ...any) error {
	r := &refusal{status: status, message: format, format: format, args: args}
	if len(args) > 0 {
		r.message = fmt.Sprintf(format, args...)
	}
	return r
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// ---- Invites and members ------------------------------------------------------

type inviteRequest struct {
	User  string    `json:"user"`
	Name  *string   `json:"name"`
	Role  *string   `json:"role"`
	Knows *[]string `json:"knows"`
	Admin *bool     `json:"admin"`
	Hours int       `json:"hours"`
	// The person is meant who has this mailbox already.
	Again bool `json:"again"`
	// For whoever gets the link: they say themselves who they are.
	Open bool `json:"open"`
	// It is only shown so far, and not given to anybody.
	Shown bool `json:"shown"`
	// The project that it leads into.
	Room string `json:"room"`
	// The member who asks. Empty: whoever runs the server.
	by string
	// For a link to oneself.
	use string
}

func short(what, s string, most int) (string, error) {
	// What nobody can see makes two names look like one. Only what joins a picture sign together may stay.
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) && r != '\u200d' {
			return -1
		}
		return r
	}, s)
	if !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsGraphic(r) && !unicode.IsSpace(r) }) {
		s = ""
	}
	if s = strings.TrimSpace(s); len([]rune(s)) > most || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) {
		return "", refuse(400, "%s: one line of at most %d characters.", what, most)
	}
	return s, nil
}

// describe applies what is given to a profile.
func describe(name, role *string, knows *[]string, m *client.Member) (err error) {
	if name != nil {
		if m.Name, err = short("Name", *name, 100); err == nil && m.Name == "" {
			err = refuse(400, "The name is empty.")
		}
	}
	if role != nil && err == nil {
		m.Role, err = short("Role", *role, 200)
	}
	if knows != nil && err == nil {
		if m.Knows = []string{}; len(*knows) > 40 {
			return refuse(400, "Knows: at most 40 topics.")
		}
		for _, k := range *knows {
			if k, err = short("Knows", k, 80); err != nil {
				return err
			}
			if k != "" {
				m.Knows = append(m.Knows, k)
			}
		}
	}
	return err
}

// member needs h.mu.
func (h *Hub) member(user string) *client.Member {
	if i := slices.IndexFunc(h.state.Members, func(m client.Member) bool { return m.User == user }); i >= 0 {
		return &h.state.Members[i]
	}
	return nil
}

// Invite returns the join link. The token is stored only as a hash and shown once.
func (h *Hub) Invite(ctx context.Context, r inviteRequest) (string, error) {
	user := strings.ToLower(r.User)
	if m := h.is(r.by); m != nil && !m.Admin && user != m.User && r.Admin == nil && !r.Again && !r.Open {
		// Only an admin chooses a username. For anybody else it says no more than who the link is for.
		if r.Open = true; r.Name == nil && user != "" {
			name := strings.ToUpper(user[:1]) + user[1:]
			r.Name = &name
		}
	}
	if r.Open {
		user, r.Admin, r.Again = openMark+strings.ToLower(rand.Text()[:8]), nil, true
	} else if err := usernameProblem(user); err != nil {
		return "", err
	}
	if r.Hours == 0 {
		r.Hours = 48
	}
	if r.Hours < 1 || r.Hours > 720 {
		return "", refuse(400, "An invite lasts 1 to 720 hours.")
	}
	taken, had := "", ""
	if r.by != "" && r.by != user && !r.Again {
		var err error
		if taken, had, err = h.mail.account(ctx, user, h.o.Domain); err != nil {
			return "", err
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if r.by != "" {
		// Asked here, where nobody can be removed in the meantime.
		me := h.member(r.by)
		if me == nil {
			return "", refuse(403, "You are not here any more.")
		}
		// Anyone may add a device of their own, and bring somebody new. Whoever gets a link with a
		// username on it says nothing any more about who they are, so that takes an admin.
		if !me.Admin && (user != me.User && !r.Open || r.Admin != nil && *r.Admin) {
			return "", refuse(403, "Only an admin can choose a username for somebody.")
		}
		if r.Room != "" && (!r.Open || !h.room(r.Room).Has(me.User)) {
			return "", refuse(404, notInIt)
		}
	}
	who := client.Member{User: user, Name: strings.ToUpper(user[:1]) + user[1:], Knows: []string{}}
	if r.Open {
		who.Name = ""
	}
	if m := h.member(user); m != nil {
		who = *m
	} else if at := slices.IndexFunc(h.state.Invites, func(i invite) bool { return i.User == user && (r.Name == nil || i.Name == *r.Name) }); at >= 0 {
		// The same person again, after an invite they did not use.
		i := h.state.Invites[at]
		who.Name, who.Role, who.Knows = i.Name, i.Role, i.Knows
	}
	if taken != "" {
		if h.member(user) != nil || had == "" {
			had = who.Name
		}
		return "", refuse(409, "%q is taken by %s. Whoever joins with this invite gets that mailbox and reads everything in it. If it is for the same person, add --again. For someone else, pick another username.", user, had)
	}
	if err := describe(r.Name, r.Role, r.Knows, &who); err != nil {
		return "", err
	}
	if r.Admin != nil {
		who.Admin = *r.Admin
	}
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	// A new invite replaces the one before. Of the links that people make for
	// their own devices a few may be on their way at the same time.
	same := 1
	if r.use != "" {
		same = 8
	}
	for at := len(h.state.Invites) - 1; at >= 0; at-- {
		i := h.state.Invites[at]
		if i.User == user && i.Use == r.use {
			same--
		}
		if i.User == user && i.Use == r.use && same <= 0 || expired(i) && (i.Use != "" || i.Shown || h.member(i.User) != nil || longGone(i)) {
			h.state.Invites = slices.Delete(h.state.Invites, at, at+1)
		}
	}
	h.state.Invites = append(h.state.Invites, invite{
		Hash: sha(token), User: user, Name: who.Name, Role: who.Role, Knows: who.Knows, Admin: who.Admin,
		ExpiresAt: time.Now().Add(time.Duration(r.Hours) * time.Hour).UTC().Format(time.RFC3339), By: r.by, Use: r.use, Shown: r.Shown && r.Open, Room: r.Room,
	})
	// After the #, so the token never reaches a server log or a proxy.
	return h.o.PublicURL + "/join#" + token, h.save()
}

// openMark starts what stands for the username in an invite for whoever gets it. No username does.
const openMark = "~"

func (i invite) open() bool { return strings.HasPrefix(i.User, openMark) }

func expired(i invite) bool {
	at, err := time.Parse(time.RFC3339, i.ExpiresAt)
	return err != nil || time.Now().After(at)
}

// longGone is true a month after an invite expired. Until then its pages say what happened to it.
func longGone(i invite) bool {
	at, err := time.Parse(time.RFC3339, i.ExpiresAt)
	return err != nil || time.Since(at) > 30*24*time.Hour
}

func (h *Hub) Empty() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.state.Members) == 0
}

// look finds an invite, which may have expired, or the note that it was used.
func (h *Hub) look(token string) (*invite, *spent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	hash := sha(token)
	for _, i := range h.state.Invites {
		if i.Hash == hash {
			return &i, nil
		}
	}
	for _, s := range h.state.Spent {
		if s.Hash == hash {
			return nil, &s
		}
	}
	return nil, nil
}

func (h *Hub) join(ctx context.Context, token, device, name string) (map[string]string, error) {
	device, err := short("Device", device, 60)
	if err != nil || device == "" {
		return nil, refuse(400, "Give this device a name of at most 60 characters.")
	}
	h.joins.Lock()
	defer h.joins.Unlock()
	h.mu.Lock()
	at := slices.IndexFunc(h.state.Invites, func(i invite) bool { return i.Hash == sha(token) && !expired(i) })
	if at < 0 {
		defer h.mu.Unlock()
		used := slices.ContainsFunc(h.state.Spent, func(s spent) bool { return s.Hash == sha(token) })
		if used {
			return nil, refuse(403, "This invite was used already: each one works once. Ask for a new one.")
		}
		return nil, refuse(403, "This invite has expired, or a newer one replaced it. Ask for a new one.")
	}
	i := h.state.Invites[at]
	h.mu.Unlock()
	if i.open() {
		if name, err = short("Your name", name, 80); err != nil {
			return nil, err
		}
		i.Name = firstOf(name, i.Name)
		if i.Name == "" {
			return nil, refuse(400, "Open this link in a browser first, and write your name there.")
		}
		if i.User, err = h.newUser(ctx, i.Name, i); err != nil {
			return nil, err
		}
	}
	password, id, err := h.mail.addDevice(ctx, login{i.User, i.Name, h.o.Domain, device, devicePermissions})
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Invites = slices.DeleteFunc(h.state.Invites, func(x invite) bool { return x.Hash == i.Hash })
	h.state.Spent = append(h.state.Spent, spent{i.Hash, i.User, i.By})
	h.state.Spent = h.state.Spent[max(0, len(h.state.Spent)-500):]
	who := client.Member{User: i.User, Name: i.Name, Role: i.Role, Knows: i.Knows, Admin: i.Admin, JoinedAt: time.Now().UTC().Format(time.RFC3339), By: i.By}
	if old := h.member(i.User); old != nil {
		if i.By != i.User { // a link for one's own device changes nothing about the person
			who.JoinedAt, who.By = old.JoinedAt, old.By
			*old = who
		}
		if settled(old) {
			go h.push.device(i.User, strings.TrimSuffix(device, browserMark))
		}
	} else {
		h.state.Members = append(h.state.Members, who)
		if i.By != "" {
			go h.push.joined(i.By, who.User, who.Name)
		}
	}
	h.greet(i, i.User)
	h.arrivals++
	close(h.arrived)
	h.arrived = make(chan struct{})
	h.live.wake()
	return map[string]string{"device": id, "user": i.User, "address": i.User + "@" + h.o.Domain, "password": password, "url": h.o.PublicURL, "team": h.state.Team}, h.save()
}

// settled is true once someone has had time to add their first devices.
func settled(m *client.Member) bool {
	at, err := time.Parse(time.RFC3339, m.JoinedAt)
	return err == nil && time.Since(at) > time.Hour
}

// setUpRecord gives the team its shared record, once.
func (h *Hub) setUpRecord(ctx context.Context) error {
	if h.state.Record != "" {
		c := &jmap.Client{Base: h.o.StalwartURL, Auth: h.recordAuth(), Using: jmap.MailUsing, HTTP: h.http}
		if _, err := c.Session(ctx); !jmap.Is(err, "auth") {
			return err
		}
	}
	password, _, err := h.mail.addDevice(ctx, login{recordUser, "Shared record", h.o.Domain, recordDevice, readPermissions})
	if err != nil {
		return err
	}
	h.state.Record = password
	h.record = h.readsRecord()
	return h.save()
}
func (h *Hub) readsRecord() *client.Mailbox {
	return client.Record(&jmap.Client{Base: h.o.StalwartURL, Auth: h.recordAuth(), Using: jmap.MailUsing, HTTP: &http.Client{CheckRedirect: jmap.NoRedirects}}, recordUser+"@"+h.o.Domain)
}
func (h *Hub) recordAuth() string {
	return jmap.Basic(recordUser+"@"+h.o.Domain, h.state.Record)
}

// ---- Who is asking --------------------------------------------------------------

func (h *Hub) clientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer := net.ParseIP(host)
	if h.o.TrustProxy {
		all := r.Header.Values("X-Forwarded-For")
		if len(all) > 0 {
			parts := strings.Split(all[len(all)-1], ",")
			// Someone on the proxy's own machine shows up as 127.0.0.1, and the mail server refuses that here.
			if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil && !ip.IsLoopback() {
				peer = ip
			}
		}
	}
	return peer.String() // without ::ffff:
}

// who finds the member asking. The mail server checks the password: the hub keeps none.
func (h *Hub) who(r *http.Request) (*client.Member, error) {
	auth := r.Header.Get("Authorization")
	if _, _, ok := r.BasicAuth(); !ok {
		return nil, refuse(401, "Not signed in.")
	}
	key := sha(auth)
	h.mu.Lock()
	l, ok := h.logins[key]
	outs := h.outs
	h.mu.Unlock()
	if !ok || time.Now().After(l.until) {
		req, _ := http.NewRequestWithContext(r.Context(), "GET", h.o.StalwartURL+"/jmap/session", nil)
		req.Header.Set("Authorization", auth)
		req.Header.Set("X-Forwarded-For", h.clientIP(r))
		res, err := h.http.Do(req)
		if err != nil {
			return nil, refuse(502, "The mail server is not running.")
		}
		defer res.Body.Close()
		if res.StatusCode == 429 {
			return nil, refuse(429, "Too many attempts. Wait a little.")
		}
		if res.StatusCode >= 500 { // that says nothing about the password, and a page that hears 401 forgets everything
			return nil, refuse(502, "The mail server is not running.")
		}
		var s struct{ Username string }
		if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&s) != nil {
			return nil, refuse(401, "Not signed in.")
		}
		user, domain, _ := strings.Cut(strings.ToLower(s.Username), "@")
		if domain != "" && domain != h.o.Domain {
			return nil, refuse(401, "Not signed in.")
		}
		l = cachedLogin{user, time.Now().Add(30 * time.Second)}
		h.mu.Lock()
		if len(h.logins) > 1000 {
			clear(h.logins)
		}
		if outs == h.outs { // or this device may have been signed out by now
			h.logins[key] = l
		}
		h.mu.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.member(l.user)
	if m == nil {
		return nil, refuse(403, "You are not here any more.")
	}
	if page := r.Header.Get("Baton-Me"); page != "" && page != m.User {
		return nil, refuse(401, "Not signed in.") // somebody else signed in since this page was opened
	}
	me := *m
	return &me, nil
}

// ---- Claims ---------------------------------------------------------------------

// Mail reaches people in different orders, so two who take the same work at the
// same moment would both see themselves first. The hub decides, and remembers
// for as long as the news may need to arrive.
const claimMemory = 10 * time.Minute

func (h *Hub) claim(user, id, holder string, back bool) error {
	if id == "" || len(id) > 100 {
		return refuse(400, "Say what to claim.")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, c := range h.claims {
		if time.Since(c.at) > claimMemory {
			delete(h.claims, k)
		}
	}
	if c, ok := h.claims[id]; ok && c.by != user && (back || c.back || c.by != holder) {
		name := c.by
		if m := h.member(c.by); m != nil {
			name = m.Name
		}
		switch {
		case c.back:
			return refuse(409, "%s took this back a moment ago, so there is nothing to pick up.", name)
		case back:
			return refuse(409, "%s picked this up a moment ago. Write to them instead.", name)
		}
		return refuse(409, "%s took this a moment ago. Ask them before you start on it too.", name)
	}
	h.claims[id] = claim{user, time.Now(), back}
	return nil
}

// ---- Requests -------------------------------------------------------------------

func (h *Hub) api(w http.ResponseWriter, r *http.Request) (any, error) {
	path := r.URL.Path
	route := r.Method + " " + path
	// All of it is read before asking who this is. Otherwise someone could be
	// let in, hold back the rest, and go on after being taken off the team.
	c := http.NewResponseController(w)
	_ = c.SetReadDeadline(time.Now().Add(15 * time.Second))
	most := int64(100_000)
	if path == "/api/send" {
		most = 1 << 20 // whoever writes too much hears that, and not that something went wrong
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, most))
	if err != nil {
		return nil, refuse(400, "The request did not arrive whole.")
	}
	_ = c.SetReadDeadline(time.Time{})
	readBody := func(v any) error {
		if json.Unmarshal(body, v) != nil {
			return refuse(400, "That is not the JSON this expects.")
		}
		return nil
	}
	if route == "POST /api/join" {
		var b struct{ Token, Device string }
		if err := readBody(&b); err != nil {
			return nil, err
		}
		return h.join(r.Context(), b.Token, b.Device, "")
	}
	if route == "POST /api/look" {
		var b struct{ Token string }
		if err := readBody(&b); err != nil {
			return nil, err
		}
		return h.peek(r, b.Token), nil
	}
	if c, err := r.Cookie(cookieName); err == nil && r.Header.Get("Authorization") == "" {
		if err := h.sameSite.Check(r); err != nil {
			return nil, refuse(403, "This came from another website, so nothing was done.")
		}
		r.Header.Set("Authorization", "Basic "+login64(c.Value))
	}
	me, err := h.who(r)
	if err != nil {
		return nil, err
	}
	switch route {
	case "GET /api/team":
		h.mu.Lock()
		defer h.mu.Unlock()
		return struct {
			client.Team
			// Where the first version of Baton looks for a newer one.
			Program string `json:"program"`
		}{*h.sees(me.User), h.shim}, nil
	case "GET /api/members":
		// Whoever runs the server can remove anybody, and has to know what they are called for that.
		if !me.Admin {
			return nil, refuse(403, "Only an admin can manage other people.")
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		return map[string]any{"members": slices.Clone(h.state.Members)}, nil
	case "GET /api/past":
		q := r.URL.Query()
		n, _ := strconv.Atoi(q.Get("n"))
		all, err := h.past(r.Context(), me.User)
		if err != nil {
			return nil, refused(err)
		}
		return client.After(all, n, q.Get("mark")), nil
	case "POST /api/rooms":
		var b client.Room
		if err := readBody(&b); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, h.begin(me.User, b)
	case "POST /api/rooms/add", "POST /api/rooms/leave":
		var b struct {
			ID  string
			Who []string
		}
		if err := readBody(&b); err != nil {
			return nil, err
		}
		if route == "POST /api/rooms/leave" {
			return map[string]bool{"ok": true}, h.quit(me.User, b.ID)
		}
		return map[string]bool{"ok": true}, h.add(me.User, b.ID, b.Who)
	case "GET /api/now":
		return h.now(r, me)
	case "PATCH /api/me":
		var b struct {
			Name, Role *string
			Knows      *[]string
		}
		if err := readBody(&b); err != nil {
			return nil, err
		}
		return me, h.edit(me, b.Name, b.Role, b.Knows)
	case "POST /api/invites":
		var b inviteRequest
		// What a link for oneself is for: "phone", "open" or "computer". Whoever has it is this person, so it lasts an hour.
		var more struct{ Use string }
		if err := errors.Join(readBody(&b), readBody(&more)); err != nil {
			return nil, err
		}
		if b.by = me.User; strings.ToLower(b.User) == me.User && slices.Contains([]string{"phone", "open", "computer"}, more.Use) {
			b.use, b.Hours = more.Use, 1
		}
		if b.use == "phone" && client.IsLoopback(h.o.PublicURL) {
			return nil, refuse(400, onlyHere)
		}
		link, err := h.Invite(r.Context(), b)
		if err != nil {
			return nil, err
		}
		if b.Hours == 0 {
			b.Hours = 48
		}
		unix, windows := h.commands(link)
		code, size, err := square(link)
		if err != nil {
			return nil, err
		}
		name := b.User
		if i, _ := h.look(link[strings.Index(link, "#")+1:]); i != nil {
			name = i.Name
		}
		return map[string]any{
			"link": link, "command": unix, "windows": windows, "user": b.User, "name": name, "hours": b.Hours, "qr": code, "size": size,
			"text": h.inviteText(client.English, me.Name, link),
		}, nil
	case "POST /api/invites/given":
		var b struct{ Link string }
		if err := readBody(&b); err != nil {
			return nil, err
		}
		_, token, _ := strings.Cut(b.Link, "#")
		h.mu.Lock()
		defer h.mu.Unlock()
		for n, i := range h.state.Invites {
			if i.Hash == sha(token) && i.By == me.User {
				h.state.Invites[n].Shown = false
			}
		}
		return map[string]bool{"ok": true}, h.save()
	case "GET /api/invites":
		list := []map[string]any{}
		for _, i := range h.pending(me) { // never with the hash
			list = append(list, map[string]any{"user": i.User, "name": firstOf(i.Name, "whoever gets the link"), "late": i.Late})
		}
		return map[string]any{"invites": list}, nil
	case "POST /api/claims":
		var b struct {
			ID, Holder string
			Back       bool
		}
		if err := readBody(&b); err != nil {
			return nil, err
		}
		return map[string]bool{"yours": true}, h.claim(me.User, b.ID, b.Holder, b.Back)
	}
	if out, err := h.chatAPI(r, me, readBody); out != nil || err != nil {
		return out, err
	}
	if user, ok := strings.CutPrefix(route, "DELETE /api/invites/"); ok {
		return h.cancel(me, user)
	}
	if parts := strings.Split(path, "/"); len(parts) >= 4 && parts[2] == "members" && parts[3] != "" {
		user := parts[3]
		if !me.Admin && user != me.User {
			return nil, refuse(403, "Only an admin can manage other people.")
		}
		devices := len(parts) >= 5 && parts[4] == "devices"
		switch {
		case r.Method == "GET" && devices && len(parts) == 5:
			d, err := h.mail.devices(r.Context(), user, h.o.Domain)
			return map[string]any{"devices": d}, err
		case r.Method == "DELETE" && devices && len(parts) == 6 && parts[5] != "":
			return h.signOut(r.Context(), user, parts[5])
		case r.Method == "DELETE" && len(parts) == 4:
			return h.signOut(r.Context(), user, "")
		}
	}
	return nil, refuse(404, "Not found.")
}

// edit changes what a person says about themselves.
func (h *Hub) edit(me *client.Member, name, role *string, knows *[]string) error {
	if err := describe(name, role, knows, me); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.member(me.User)
	if m == nil {
		return refuse(403, "You are not here any more.")
	}
	if me.Name != m.Name {
		if err := h.oneOf(me.Name, me.User, h.knows(me.User)); err != nil {
			return err
		}
	}
	m.Name, m.Role, m.Knows = me.Name, me.Role, me.Knows
	return h.save()
}

// faces is how many differ. See app.js.
const faces = 288

// numbers are those of all people. Whoever has none yet gets the first that is free, in the order in which they came.
// Whoever leaves keeps theirs, so a face only ever changes when its person chooses another.
func (h *Hub) numbers() map[string]int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return maps.Clone(h.dress())
}

// dress needs h.mu. What it adds is the same each time until it is saved.
func (h *Hub) dress() map[string]int {
	all := slices.Concat(h.state.Members, h.state.Left)
	slices.SortStableFunc(all, func(a, b client.Member) int {
		return cmp.Or(strings.Compare(a.JoinedAt, b.JoinedAt), strings.Compare(a.User, b.User))
	})
	if h.state.Faces == nil {
		h.state.Faces = map[string]int{}
	}
	used := map[int]bool{}
	for _, n := range h.state.Faces {
		used[n] = true
	}
	free := 0
	for _, m := range all {
		if _, there := h.state.Faces[m.User]; there {
			continue
		}
		for used[free] {
			free++
		}
		h.state.Faces[m.User], used[free] = free, true
	}
	return h.state.Faces
}

// wear gives somebody the face they chose. No two people have the same.
func (h *Hub) wear(user string, n int) error {
	if n < 0 || n >= faces {
		return refuse(400, "There is no such face.")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	all := h.dress()
	for u, x := range all {
		if x == n && u != user {
			return refuse(409, "Somebody has just taken this one.")
		}
	}
	all[user] = n
	h.live.wake()
	return h.save()
}

const onlyHere = "Only the computer that runs this server can reach it for now. To let phones and other people in, run deploy there again with --domain or --url."

// oneOf refuses a name that one of these people has. It needs h.mu.
func (h *Hub) oneOf(name, user string, among map[string]bool) error {
	if slices.ContainsFunc(h.state.Members, func(m client.Member) bool {
		return m.User != user && among[m.User] && strings.EqualFold(m.Name, name)
	}) {
		return refuse(409, "Somebody you know here is called %s already. Add something to your name, so that people can tell you apart.", name)
	}
	return nil
}

// newUser is a username for somebody new, that belongs to nobody and never did.
func (h *Hub) newUser(ctx context.Context, name string, i invite) (string, error) {
	h.mu.Lock()
	known := h.knows(i.By)
	if r := h.room(i.Room); r.Has(i.By) {
		for _, u := range r.Who {
			known[u] = true
		}
	}
	err := h.oneOf(name, "", known)
	h.mu.Unlock()
	if err != nil {
		return "", refuse(409, "There is a %s here already. If that is you, add this device from the menu where you are signed in. If not, add something to your name.", name)
	}
	try := usernamesFor(name)
	last := firstOf(append(try, "member")...)
	for n := 2; n < 40; n++ {
		try = append(try, fmt.Sprintf("%s%d", last[:min(len(last), 28)], n))
	}
	for _, user := range try {
		h.mu.Lock()
		used := h.member(user) != nil || slices.ContainsFunc(h.state.Invites, func(i invite) bool { return i.User == user })
		h.mu.Unlock()
		if used || usernameProblem(user) != nil {
			continue
		}
		taken, _, err := h.mail.account(ctx, user, h.o.Domain)
		if err != nil {
			return "", err
		}
		if taken == "" {
			return user, nil
		}
	}
	return "", refuse(409, "Baton found no free username for that name. Try it with a last name.")
}

// greet needs h.mu. Somebody came with an invite, and now knows whoever made it. One that whoever
// runs the server made there is from the admins.
func (h *Hub) greet(i invite, user string) {
	if i.By != "" {
		h.tie(i.By, user)
	} else {
		for _, m := range h.state.Members {
			if m.Admin {
				h.tie(m.User, user)
			}
		}
	}
	if r := h.room(i.Room); r.Has(i.By) {
		h.enter(r, user)
	}
}

// accept is an invite in the hands of somebody who is here already.
func (h *Hub) accept(token string, me *client.Member) error {
	h.joins.Lock()
	defer h.joins.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	at := slices.IndexFunc(h.state.Invites, func(i invite) bool { return i.Hash == sha(token) && !expired(i) })
	if at < 0 {
		return refuse(403, "This invite has expired, or a newer one replaced it. Ask for a new one.")
	}
	i := h.state.Invites[at]
	h.state.Invites = slices.Delete(h.state.Invites, at, at+1)
	h.state.Spent = append(h.state.Spent, spent{i.Hash, me.User, i.By})
	h.greet(i, me.User)
	return h.changed()
}

// is gives what is known of somebody now, or nil.
func (h *Hub) is(user string) *client.Member {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.member(user); m != nil {
		m := *m
		return &m
	}
	return nil
}

// called is the name of somebody, for whoever holds a link from them and knows nobody here.
func (h *Hub) called(user string) string {
	if m := h.is(user); m != nil {
		return m.Name
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if i := slices.IndexFunc(h.state.Left, func(m client.Member) bool { return m.User == user }); i >= 0 {
		return h.state.Left[i].Name
	}
	return ""
}

// keeper is the name of whoever runs this server: the first admin.
func (h *Hub) keeper() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if i := slices.IndexFunc(h.state.Members, func(m client.Member) bool { return m.Admin }); i >= 0 {
		return h.state.Members[i].Name
	}
	return ""
}

// leads is the conversation that an invite leads to.
func (h *Hub) leads(i invite) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.room(i.Room).Has(i.By):
		return place(i.Room)
	case i.By != i.User && h.member(i.By) != nil:
		return place(i.By)
	}
	return "/"
}

// pending are the invites that nobody has used yet: one's own, and for an admin those of everybody.
func (h *Hub) pending(me *client.Member) (out []openInvite) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, i := range h.state.Invites {
		if h.member(i.User) == nil && !longGone(i) && !i.Shown && (me.Admin || i.By == me.User) {
			out = append(out, openInvite{i, expired(i)})
		}
	}
	return
}

// cancel takes back an invite that nobody has used yet.
func (h *Hub) cancel(me *client.Member, user string) (any, error) {
	// An invite that is being used at this moment is no longer open.
	h.joins.Lock()
	defer h.joins.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	at := slices.IndexFunc(h.state.Invites, func(i invite) bool { return i.User == user && h.member(user) == nil && (me.Admin || i.By == me.User) })
	if at < 0 {
		return nil, refuse(404, "Not found.")
	}
	name := h.state.Invites[at].Name
	h.state.Invites = slices.DeleteFunc(h.state.Invites, func(i invite) bool { return i.User == user })
	return map[string]string{"name": name}, h.save()
}

// signOut ends one device's access, or takes a person off the team.
func (h *Hub) signOut(ctx context.Context, user, device string) (any, error) {
	if user == recordUser {
		return nil, refuse(404, "Not found.")
	}
	// An invite that is being used at this moment must not outlive this.
	h.joins.Lock()
	defer h.joins.Unlock()
	ids := []string{device}
	if device == "" {
		all, err := h.mail.devices(ctx, user, h.o.Domain)
		if err != nil {
			return nil, err
		}
		ids = nil
		for _, d := range all {
			ids = append(ids, d.ID)
		}
	}
	for _, id := range ids {
		if err := h.mail.revoke(ctx, user, h.o.Domain, id); err != nil {
			return nil, err
		}
	}
	h.push.drop(func(s subscriber) bool { return s.User == user && (device == "" || s.Device == device) })
	h.live.forget(user)
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.logins)
	for k, v := range h.visits {
		if v.user == user {
			delete(h.visits, k)
		}
	}
	h.outs++
	for stop, who := range h.open {
		if who == user {
			(*stop)()
		}
	}
	if device == "" {
		// The mailbox stays, so the team keeps the history and an admin can restore access.
		if m := h.member(user); m != nil {
			gone := *m
			gone.LeftAt = time.Now().UTC().Format(time.RFC3339)
			h.state.Left = append(h.state.Left, gone)
		}
		h.state.Members = slices.DeleteFunc(h.state.Members, func(m client.Member) bool { return m.User == user })
		for i := range h.state.Rooms {
			h.part(&h.state.Rooms[i], user)
		}
		h.live.wake()
		// The invites they made go with them. Whoever should still come gets one from someone who is here.
		h.state.Invites = slices.DeleteFunc(h.state.Invites, func(i invite) bool { return i.User == user || i.By == user })
	}
	return map[string]int{"revoked": len(ids)}, h.save()
}

// pass sends a mail request on, streaming both ways.
func (h *Hub) pass(w http.ResponseWriter, r *http.Request, user string) error {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	h.mu.Lock()
	h.open[&cancel] = user
	known := h.member(user) != nil
	h.mu.Unlock()
	stream := false
	leave := func() {}
	defer func() {
		leave()
		h.mu.Lock()
		delete(h.open, &cancel)
		if stream {
			h.heard[user] = time.Now()
			if h.listen[user]--; h.listen[user] <= 0 {
				delete(h.listen, user)
			}
		}
		h.mu.Unlock()
	}()
	if strings.Contains(r.URL.Path, "eventsource") {
		ctx = context.WithValue(ctx, streamKey{}, func() {
			leave = h.live.enter(user)
			h.mu.Lock()
			defer h.mu.Unlock()
			stream = true
			h.listen[user]++
		})
	} else {
		ctx = context.WithValue(ctx, streamKey{}, func() { h.live.visited(user) })
	}
	if !known {
		return refuse(401, "Not signed in.")
	}
	if asksMail(r) {
		if r.Header.Get("Content-Encoding") != "" {
			return refuse(400, "The request did not arrive whole.")
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 40<<20))
		if err != nil {
			return refuse(400, "The request did not arrive whole.")
		}
		body, no, err := h.gate(r.Context(), user, r.Header.Get("Authorization"), body)
		if err != nil {
			return err
		}
		if no != nil {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(no.answered())
			return nil
		}
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		r.Header.Set("Content-Length", strconv.Itoa(len(body)))
	}
	h.proxy.ServeHTTP(w, r.WithContext(ctx))
	return nil
}

type streamKey struct{}

// away is how long a computer may be gone before it counts as off. When mail
// comes, its stream ends. It gets the mail, shows it, and only then listens again.
const away = 30 * time.Second

// listening is true while one of this person's AI tools waits for news.
func (h *Hub) listening(user string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listen[user] > 0 || time.Since(h.heard[user]) < away
}

// atComputer is true while one of these tells the person, and they are there to notice.
func (h *Hub) atComputer(user string) bool {
	h.mu.Lock()
	last, says := h.active[user]
	h.mu.Unlock()
	return h.listening(user) && (!says || time.Since(last) < 90*time.Second)
}

func isMail(path string) bool {
	// Not what comes over a socket: nobody could look at that, see gate.
	return (path == "/jmap" || strings.HasPrefix(path, "/jmap/") || path == "/.well-known/jmap") && !strings.HasPrefix(path, "/jmap/ws")
}

var climbs = regexp.MustCompile(`(?i)%2e|%2f|%5c|/\.\.?(?:/|$)|//|\\`)

func (h *Hub) handle(w http.ResponseWriter, r *http.Request) error {
	// Refuse anything that could resolve to another path further in.
	raw, _, _ := strings.Cut(r.RequestURI, "?")
	if climbs.MatchString(raw) || climbs.MatchString(r.URL.Path) {
		return refuse(400, "Bad path.")
	}
	path := r.URL.Path
	if isMail(path) {
		// The server's admin interface is the same endpoint with an admin login. Keep it inside.
		user, _, ok := r.BasicAuth()
		name, _, _ := strings.Cut(strings.ToLower(user), "@")
		// Only what a teammate can be called: the server also reads names like " admin".
		if !ok || !wire.Username.MatchString(name) || name == adminUser || name == recordUser {
			return refuse(401, "Not signed in.")
		}
		return h.pass(w, r, name)
	}
	if rest, ok := strings.CutPrefix(path, "/team"); ok && isMail(rest) {
		// Where versions before 0.4 read what was said in every project
		return refuse(410, "This Baton is too old to know who is in which project. Get the new one with: baton update")
	}
	if r.Method == "POST" && path == "/api/upload" {
		return h.upload(w, r)
	}
	if path == "/api/past/file" && r.Method == "GET" {
		me, err := h.who(r)
		if err != nil {
			return err
		}
		data, err := h.kept(r.Context(), me.User, r.URL.Query().Get("id"), r.URL.Query().Get("blob"))
		if err != nil {
			return err
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
		return nil
	}
	if strings.HasPrefix(path, "/api/") {
		body, err := h.api(w, r)
		if err == nil {
			answer(w, 200, body)
		}
		return err
	}
	if isPage(path) {
		return h.page(w, r)
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		return refuse(405, "Not allowed.")
	}
	switch {
	case path == "/healthz":
		if !h.isHealthy() {
			return refuse(503, "The mail server is down.")
		}
		_, _ = w.Write([]byte("ok"))
	case strings.HasPrefix(path, "/dl/") && (path == "/dl/SHA256SUMS" || programName.MatchString(path[4:])):
		w.Header().Set("Content-Type", "application/octet-stream")
		http.ServeFile(w, r, filepath.Join(h.o.Programs, path[4:]))
	case h.files[path] != nil:
		w.Header().Set("Content-Type", map[string]string{".sh": "text/plain; charset=utf-8", ".ps1": "text/plain; charset=utf-8", ".tgz": "application/gzip"}[filepath.Ext(path)])
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(h.files[path])
	default:
		return refuse(404, "Not found.")
	}
	return nil
}

// isHealthy asks the mail server at most once a second, however many strangers want to know.
func (h *Hub) isHealthy() bool {
	h.health.Lock()
	defer h.health.Unlock()
	if time.Since(h.healthAt) > time.Second {
		res, err := h.http.Get(h.o.StalwartURL + "/healthz/live")
		h.healthy = err == nil && res.StatusCode == 200
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 10_000))
			res.Body.Close()
		}
		h.healthAt = time.Now()
	}
	return h.healthy
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && !isMail(r.URL.Path) {
		z := &zipping{ResponseWriter: w}
		defer z.close()
		w = z
	}
	if err := h.handle(w, r); err != nil {
		h.problem(w, r, err)
	}
}

// zipping makes pages and answers a quarter of their size on the way, which counts on a phone with a bad connection.
type zipping struct {
	http.ResponseWriter
	to     *gzip.Writer
	status int
	begun  bool
}

func (z *zipping) WriteHeader(status int) {
	if !z.begun {
		z.status = status // it goes out with the first words, when it is certain how they are written
	}
}

func (z *zipping) begin(size int) {
	if z.begun {
		return
	}
	z.begun = true
	head := z.Header()
	kind, _, _ := strings.Cut(head.Get("Content-Type"), ";")
	if (kind == "text/html" || kind == "application/json") && size > 1000 && head.Get("Content-Encoding") == "" {
		head.Set("Content-Encoding", "gzip")
		head.Add("Vary", "Accept-Encoding")
		head.Del("Content-Length")
		z.to = gzip.NewWriter(z.ResponseWriter)
	}
	if z.status != 0 {
		z.ResponseWriter.WriteHeader(z.status)
	}
}

func (z *zipping) Write(p []byte) (int, error) {
	z.begin(len(p))
	if z.to != nil {
		return z.to.Write(p)
	}
	return z.ResponseWriter.Write(p)
}

// FlushError is for what is told little by little, see events.
func (z *zipping) FlushError() error {
	z.begin(0)
	return http.NewResponseController(z.ResponseWriter).Flush()
}

func (z *zipping) Unwrap() http.ResponseWriter { return z.ResponseWriter }

func (z *zipping) close() {
	z.begin(0)
	if z.to != nil {
		_ = z.to.Close()
	}
}

// InviteLines invites someone and returns the lines they paste, for a Unix shell and for PowerShell.
func (h *Hub) InviteLines(user string) (unix, windows string, err error) {
	link, err := h.Invite(context.Background(), inviteRequest{User: user})
	unix, windows = h.commands(link)
	return
}
