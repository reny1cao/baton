// Package server is the team's side: the hub, and the command that deploys it.
//
// The hub is the one address a team shares. It trades invites for mailboxes,
// serves the directory, the shared record and this program, and passes mail
// requests through to Stalwart, which is never exposed itself.
package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
}

// state is everything the hub keeps on disk.
type state struct {
	Team    string          `json:"team"`
	Members []client.Member `json:"members"`
	Invites []invite        `json:"invites"`
	// The password for reading the team's shared record.
	Record string `json:"record,omitempty"`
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
}

type Hub struct {
	o     Options
	mail  *stalwart
	proxy *httputil.ReverseProxy
	http  *http.Client
	files map[string][]byte // made at the start: installers, and the package that moves the first version over
	shim  string

	mu     sync.Mutex // guards what follows
	state  state
	logins map[string]cachedLogin
	claims map[string]claim
	open   map[*context.CancelFunc]string
	outs   int // how often someone was signed out

	joins sync.Mutex // one join or removal at a time, so one invite can never create two devices

	health   sync.Mutex // guards what follows
	healthAt time.Time
	healthy  bool
}

func NewHub(o Options) (*Hub, error) {
	h := &Hub{
		o: o, mail: newStalwart(o.StalwartURL, adminUser, o.AdminPassword), http: &http.Client{Timeout: 10 * time.Second},
		logins: map[string]cachedLogin{}, claims: map[string]claim{}, open: map[*context.CancelFunc]string{},
		state: state{Team: o.Team, Members: []client.Member{}, Invites: []invite{}},
	}
	data, err := os.ReadFile(h.statePath())
	if err == nil {
		err = json.Unmarshal(data, &h.state)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", h.statePath(), err)
	}
	if h.files, h.shim, err = downloads(o.PublicURL); err != nil {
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
}

func (r *refusal) Error() string { return r.message }
func refuse(status int, format string, args ...any) error {
	return &refusal{status, fmt.Sprintf(format, args...)}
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
	// The member who asks. Empty: whoever runs the server.
	by string
}

func short(what, s string, most int) (string, error) {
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
	if err := usernameProblem(user); err != nil {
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
			return "", refuse(403, "You are not on this team.")
		}
		// Anyone may add a device of their own. Adding people takes an admin.
		if !me.Admin && (user != me.User || r.Admin != nil && *r.Admin) {
			return "", refuse(403, "Only a team admin can invite people.")
		}
	}
	who := client.Member{User: user, Name: strings.ToUpper(user[:1]) + user[1:], Knows: []string{}}
	if m := h.member(user); m != nil {
		who = *m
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
	h.state.Invites = slices.DeleteFunc(h.state.Invites, func(i invite) bool { return i.User == user || expired(i) })
	h.state.Invites = append(h.state.Invites, invite{
		Hash: sha(token), User: user, Name: who.Name, Role: who.Role, Knows: who.Knows, Admin: who.Admin,
		ExpiresAt: time.Now().Add(time.Duration(r.Hours) * time.Hour).UTC().Format(time.RFC3339),
	})
	// After the #, so the token never reaches a server log or a proxy.
	return h.o.PublicURL + "/join#" + token, h.save()
}

func expired(i invite) bool {
	at, err := time.Parse(time.RFC3339, i.ExpiresAt)
	return err != nil || time.Now().After(at)
}

func (h *Hub) Empty() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.state.Members) == 0
}

func (h *Hub) join(ctx context.Context, token, device string) (any, error) {
	device, err := short("Device", device, 60)
	if err != nil || device == "" {
		return nil, refuse(400, "Give this device a name of at most 60 characters.")
	}
	h.joins.Lock()
	defer h.joins.Unlock()
	h.mu.Lock()
	at := slices.IndexFunc(h.state.Invites, func(i invite) bool { return i.Hash == sha(token) && !expired(i) })
	if at < 0 {
		h.mu.Unlock()
		return nil, refuse(403, "This invite was already used or has expired. Ask for a new one.")
	}
	i := h.state.Invites[at]
	h.mu.Unlock()
	password, err := h.mail.addDevice(ctx, login{i.User, i.Name, h.o.Domain, device, devicePermissions})
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Invites = slices.DeleteFunc(h.state.Invites, func(x invite) bool { return x.Hash == i.Hash })
	who := client.Member{User: i.User, Name: i.Name, Role: i.Role, Knows: i.Knows, Admin: i.Admin, JoinedAt: time.Now().UTC().Format(time.RFC3339)}
	if old := h.member(i.User); old != nil {
		who.JoinedAt = old.JoinedAt
		*old = who
	} else {
		h.state.Members = append(h.state.Members, who)
	}
	return map[string]string{"user": i.User, "address": i.User + "@" + h.o.Domain, "password": password, "url": h.o.PublicURL, "team": h.state.Team}, h.save()
}

// setUpRecord gives the team its shared record, once.
func (h *Hub) setUpRecord(ctx context.Context) error {
	if h.state.Record != "" {
		c := &jmap.Client{Base: h.o.StalwartURL, Auth: h.recordAuth(), Using: jmap.MailUsing, HTTP: h.http}
		if _, err := c.Session(ctx); !jmap.Is(err, "auth") {
			return err
		}
	}
	password, err := h.mail.addDevice(ctx, login{recordUser, "Shared record", h.o.Domain, recordDevice, readPermissions})
	if err != nil {
		return err
	}
	h.state.Record = password
	return h.save()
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
		return nil, refuse(403, "You are not on this team.")
	}
	me := *m
	return &me, nil
}

// ---- Claims ---------------------------------------------------------------------

// Mail reaches people in different orders, so two who take the same work at the
// same moment would both see themselves first. The hub decides, and remembers
// for as long as the news may need to arrive.
const claimMemory = 10 * time.Minute

func (h *Hub) claim(me *client.Member, id, holder string) error {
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
	if c, ok := h.claims[id]; ok && c.by != me.User && c.by != holder {
		name := c.by
		if m := h.member(c.by); m != nil {
			name = m.Name
		}
		return refuse(409, "%s took this a moment ago. Ask them before you start on it too.", name)
	}
	h.claims[id] = claim{me.User, time.Now()}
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
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 100_000))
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
		return h.join(r.Context(), b.Token, b.Device)
	}
	me, err := h.who(r)
	if err != nil {
		return nil, err
	}
	switch route {
	case "GET /api/team":
		h.mu.Lock()
		defer h.mu.Unlock()
		t := struct {
			client.Team
			// Where the first version of Baton looks for a newer one.
			Program string `json:"program"`
		}{client.Team{Name: h.state.Team, Domain: h.o.Domain, Members: slices.Clone(h.state.Members), Version: h.o.Version}, h.shim}
		if h.state.Record != "" {
			t.Record = "/team"
		}
		return t, nil
	case "PATCH /api/me":
		var b struct {
			Name, Role *string
			Knows      *[]string
		}
		if err := readBody(&b); err != nil {
			return nil, err
		}
		if err := describe(b.Name, b.Role, b.Knows, me); err != nil {
			return nil, err
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if m := h.member(me.User); m != nil {
			m.Name, m.Role, m.Knows = me.Name, me.Role, me.Knows
		}
		return me, h.save()
	case "POST /api/invites":
		var b inviteRequest
		if err := readBody(&b); err != nil {
			return nil, err
		}
		b.by = me.User
		link, err := h.Invite(r.Context(), b)
		if err != nil {
			return nil, err
		}
		if b.Hours == 0 {
			b.Hours = 48
		}
		unix, windows := h.commands(link)
		return map[string]any{"link": link, "command": unix, "windows": windows, "user": b.User, "hours": b.Hours}, nil
	case "POST /api/claims":
		var b struct{ ID, Holder string }
		if err := readBody(&b); err != nil {
			return nil, err
		}
		return map[string]bool{"yours": true}, h.claim(me, b.ID, b.Holder)
	}
	if parts := strings.Split(path, "/"); len(parts) >= 4 && parts[2] == "members" && parts[3] != "" {
		user := parts[3]
		if !me.Admin && user != me.User {
			return nil, refuse(403, "Only a team admin can manage other people.")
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
	h.mu.Lock()
	defer h.mu.Unlock()
	clear(h.logins)
	h.outs++
	for stop, who := range h.open {
		if who == user {
			(*stop)()
		}
	}
	if device == "" {
		// The mailbox stays, so the team keeps the history and an admin can restore access.
		h.state.Members = slices.DeleteFunc(h.state.Members, func(m client.Member) bool { return m.User == user })
		h.state.Invites = slices.DeleteFunc(h.state.Invites, func(i invite) bool { return i.User == user })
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
	defer func() {
		h.mu.Lock()
		delete(h.open, &cancel)
		h.mu.Unlock()
	}()
	if !known {
		return refuse(401, "Not signed in.")
	}
	h.proxy.ServeHTTP(w, r.WithContext(ctx))
	return nil
}

func isMail(path string) bool {
	return path == "/jmap" || strings.HasPrefix(path, "/jmap/") || path == "/.well-known/jmap"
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
		me, err := h.who(r)
		if err != nil {
			return err
		}
		h.mu.Lock()
		auth := h.recordAuth()
		h.mu.Unlock()
		r = r.Clone(r.Context())
		r.URL.Path, r.URL.RawPath = rest, ""
		r.Header.Set("Authorization", auth)
		return h.pass(w, r, me.User)
	}
	if strings.HasPrefix(path, "/api/") {
		body, err := h.api(w, r)
		if err == nil {
			answer(w, 200, body)
		}
		return err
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
	case path == "/join" || path == "/":
		h.mu.Lock()
		team := h.state.Team
		h.mu.Unlock()
		joinPage(w, team)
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
	err := h.handle(w, r)
	if err == nil {
		return
	}
	var no *refusal
	if errors.As(err, &no) {
		answer(w, no.status, map[string]string{"error": no.message})
		return
	}
	if r.Context().Err() == nil {
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	answer(w, 500, map[string]string{"error": "Something went wrong on the team server."})
}

// InviteLines invites someone and returns the lines they paste, for a Unix shell and for PowerShell.
func (h *Hub) InviteLines(user string) (unix, windows string, err error) {
	link, err := h.Invite(context.Background(), inviteRequest{User: user})
	unix, windows = h.commands(link)
	return
}
