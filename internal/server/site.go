package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	gmtext "github.com/yuin/goldmark/text"
	"rsc.io/qr"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/jmap"
	"github.com/reny1cao/baton/internal/wire"
)

// The site: what people see in a browser, on a phone or on a computer.
//
// The hub makes whole pages from the same messages that everyone's AI reads,
// so there is no second program and nothing to keep in step. A browser signs in
// with an invite, like any other device, and gets a password of its own. It
// stays in a cookie that scripts cannot read, and the hub keeps no copy.

//go:embed site
var siteFiles embed.FS

const cookieName = "baton"

type site struct {
	pages  *template.Template
	static map[string][]byte // by address
	zipped map[string][]byte
	mark   string // a fingerprint of all of it, so that browsers may keep each file for good
}

func newSite() (*site, error) {
	s := &site{static: map[string][]byte{}, zipped: map[string][]byte{}}
	var all strings.Builder
	files := map[string][]byte{}
	err := fs.WalkDir(siteFiles, "site", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := siteFiles.ReadFile(p)
		files[strings.TrimPrefix(p, "site/")] = data
		all.WriteString(p + sha(string(data)))
		return err
	})
	if err != nil {
		return nil, err
	}
	s.mark = sha(all.String())[:12]
	s.pages = template.New("").Funcs(template.FuncMap{
		// These need a page, so each page brings its own.
		"t": fmt.Sprintf, "names": func([]face) string { return "" }, "sp": func() string { return " " }, "ago": fmt.Sprint, "left": fmt.Sprint, "face": func(string) face { return face{} }, "size": sizeOf, "md": markdown, "asset": s.asset, "lower": strings.ToLower,
	})
	for name, data := range files {
		if strings.HasSuffix(name, ".html") {
			if _, err := s.pages.New(strings.TrimSuffix(name, ".html")).Parse(string(data)); err != nil {
				return nil, err
			}
			continue
		}
		if ext := path.Ext(name); ext == ".css" || ext == ".js" {
			data = []byte(strings.ReplaceAll(string(data), "@S@", "/static/"+s.mark))
		}
		at := s.asset(name)
		s.static[at] = data
		if ext := path.Ext(name); ext == ".css" || ext == ".js" || ext == ".svg" {
			var b bytes.Buffer
			z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
			_, _ = z.Write(data)
			_ = z.Close()
			s.zipped[at] = b.Bytes()
		}
	}
	return s, nil
}

func (s *site) asset(name string) string { return "/static/" + s.mark + "/" + name }

func (s *site) serve(w http.ResponseWriter, r *http.Request, at string) bool {
	data, ok := s.static[at]
	if !ok {
		return false
	}
	head := w.Header()
	kind := mime.TypeByExtension(path.Ext(at))
	if path.Ext(at) == ".woff2" {
		kind = "font/woff2"
	}
	head.Set("Content-Type", kind)
	head.Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(r.URL.Path, "/static/") {
		head.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		head.Set("Cache-Control", "no-cache")
	}
	if z := s.zipped[at]; z != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		head.Set("Content-Encoding", "gzip")
		head.Set("Vary", "Accept-Encoding")
		data = z
	}
	_, _ = w.Write(data)
	return true
}

// ---- One page -------------------------------------------------------------------

// view is what every page knows.
type view struct {
	Lang, Name, Team, Home string // Home is the team's address
	Path                   string // of this page, to come back to it
	Me                     *client.Member
	Here                   string // which part of the site, for the menu
	Title                  string
	Phone                  bool
	Desk, Claude           bool   // in the app in the menu bar; and Claude Code can be opened from there
	WeChat                 bool   // its own browser shares no sign-in with the phone's
	Push                   string // the key a browser needs to ask for notifications
	Data                   any
	people                 []client.Member
}

func (v *view) say(s string, args ...any) string { return translate(v.Lang, s, args...) }

// Color is the person's number, the same for everyone who looks.
func (v *view) color(user string) int {
	if i := slices.IndexFunc(v.people, func(m client.Member) bool { return m.User == user }); i >= 0 {
		return i % 8
	}
	return 8
}

type face struct {
	User, Name, First, Initials string
	Color                       int
	Me                          bool
}

func (v *view) face(user string) face {
	name := user
	if i := slices.IndexFunc(v.people, func(m client.Member) bool { return m.User == user }); i >= 0 {
		name = v.people[i].Name
	}
	if user == "" {
		name = v.say("Someone outside the team")
	}
	return face{user, name, firstName(name), initials(name), v.color(user), v.Me != nil && v.Me.User == user}
}

// mate is a teammate to name in an example: whoever invited this person, or else whoever came last.
func (v *view) mate() *client.Member {
	var last *client.Member
	for i, m := range v.people {
		if m.User == v.Me.User {
			continue
		}
		if last = &v.people[i]; m.User == v.Me.By {
			break
		}
	}
	return last
}

// names is "Alex Kim, Dana Lee and Mei Chen".
func (v *view) names(f []face) string {
	s := each(f, func(x face) string { return x.Name })
	if more := len(s) - 3; more > 1 {
		return v.say("%s and %d others", strings.Join(s[:3], v.say(", ")), more)
	}
	if len(s) < 2 {
		return strings.Join(s, "")
	}
	return v.say("%s and %s", strings.Join(s[:len(s)-1], v.say(", ")), s[len(s)-1])
}

// tries are things to say to one's AI, with a real teammate in them.
func (v *view) tries() []string {
	m := v.mate()
	if m == nil {
		return []string{v.say("Who is on my team?")}
	}
	name, ask := firstName(m.Name), ""
	for _, x := range append([]client.Member{*m}, v.people...) {
		if len(x.Knows) > 0 && x.User != v.Me.User {
			about := x.Knows[0]
			if strings.EqualFold(about, "api") {
				about = v.say("the API")
			}
			ask = v.say("Ask %s about %s.", firstName(x.Name), about)
			break
		}
	}
	return []string{v.say("Send this to %s.", name), firstOf(ask, v.say("Ask %s what is still open.", name)), v.say("What is my team working on?")}
}

// firstName is what people say, in a language that puts it first.
func firstName(name string) string { return firstOf(append(strings.Fields(name), name)...) }

func initials(name string) string {
	f := strings.Fields(name)
	if len(f) == 0 {
		return "?"
	}
	first := []rune(f[0])
	if first[0] > 0x2e80 { // Chinese, Japanese, Korean: the last character is the given name
		return string(first[len(first)-1:])
	}
	s := string(first[:1])
	if len(f) > 1 {
		s += string([]rune(f[len(f)-1])[:1])
	}
	return strings.ToUpper(s)
}

func (v *view) ago(at any) string {
	var t time.Time
	switch x := at.(type) {
	case time.Time:
		t = x
	case string:
		t, _ = time.Parse(time.RFC3339, x)
	}
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return v.say("just now")
	case d < time.Hour:
		return v.say("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return v.say("%d h ago", int(d.Hours()))
	case d < 48*time.Hour:
		return v.say("yesterday")
	case d < 7*24*time.Hour:
		return v.say("%d days ago", int(d.Hours()/24))
	}
	if v.Lang == "zh" {
		return t.Format("1月2日")
	}
	return t.Format("2 Jan")
}

// left is how long something still works.
func (v *view) left(until string) string {
	t, err := time.Parse(time.RFC3339, until)
	d := time.Until(t)
	switch {
	case err != nil || d <= 0:
		return ""
	case d < 2*time.Hour:
		return v.say("%d minutes", max(1, int(d.Minutes())))
	case d < 48*time.Hour:
		return v.say("%d hours", int((d + 30*time.Minute).Hours()))
	}
	return v.say("%d days", int((d+time.Hour).Hours()/24))
}

func sizeOf(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", (n+1023)/1024)
}

func language(r *http.Request) string {
	if c, err := r.Cookie("lang"); err == nil && (c.Value == "zh" || c.Value == "en") {
		return c.Value
	}
	first, _, _ := strings.Cut(r.Header.Get("Accept-Language"), ",")
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(first)), "zh") {
		return "zh"
	}
	return "en"
}

var phoneAgent = regexp.MustCompile(`iPhone|iPad|Android|Mobile`)

func (h *Hub) view(r *http.Request, me *client.Member) *view {
	h.mu.Lock()
	defer h.mu.Unlock()
	path := "/"
	if r.Method == "GET" {
		path = r.URL.RequestURI()
	}
	return &view{
		Lang: language(r), Name: "Baton", Team: h.state.Team, Home: h.o.PublicURL, Me: me, Path: path, Phone: phoneAgent.MatchString(r.UserAgent()), WeChat: strings.Contains(r.UserAgent(), "MicroMessenger"), Desk: strings.Contains(r.UserAgent(), "BatonDesk"), Claude: strings.Contains(r.UserAgent(), "BatonDesk+Claude"),
		Push: h.push.key(), people: slices.Clone(h.state.Members),
	}
}

func (h *Hub) render(w http.ResponseWriter, status int, name string, v *view) error {
	page, err := h.site.pages.Clone()
	if err != nil {
		return err
	}
	page.Funcs(template.FuncMap{"t": v.say, "ago": v.ago, "face": v.face, "left": v.left, "names": v.names, "sp": v.space})
	var b bytes.Buffer
	if err := page.ExecuteTemplate(&b, name, v); err != nil {
		return err
	}
	head := w.Header()
	head.Set("Content-Type", "text/html; charset=utf-8")
	head.Set("Cache-Control", "no-store")
	head.Set("Content-Language", v.Lang)
	head.Set("Referrer-Policy", "no-referrer")
	head.Set("X-Content-Type-Options", "nosniff")
	head.Set("X-Frame-Options", "DENY")
	head.Set("X-Robots-Tag", "noindex")
	head.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; manifest-src 'self'; worker-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_, _ = w.Write(b.Bytes())
	return nil
}

// wantsPage is true for a person with a browser, not for a program.
func wantsPage(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html") && !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/jmap") && !strings.HasPrefix(r.URL.Path, "/dl/")
}

type trouble struct {
	Status          int
	Title, Text     string
	Again, SignedIn bool
	Ask             bool
}

// sorry is a refusal as a page. It always says what to do next.
func (h *Hub) sorry(w http.ResponseWriter, r *http.Request, status int, message string) {
	me, _, _ := h.browser(r)
	v := h.view(r, me)
	d := trouble{Status: status, Title: v.say("That did not work"), Text: v.say(message), SignedIn: me != nil}
	switch {
	case status == 404:
		d.Ask = true
		d.Title, d.Text = v.say("This page is private or gone."), v.say("Only the people it was sent to can open it. Ask whoever gave you the address to send it to you with Baton.")
	case status == 401:
		_ = h.render(w, 401, "welcome", h.stranger(v, r))
		return
	case status >= 500:
		d.Title, d.Text, d.Again = v.say("Baton is catching its breath"), v.say("The team server is starting or has a problem. Your messages are safe. This page tries again by itself."), true
	}
	v.Title, v.Data = d.Title, d
	if err := h.render(w, status, "trouble", v); err != nil {
		http.Error(w, d.Text, status)
	}
}

// ---- Who is looking ---------------------------------------------------------------

// browser finds the member whose cookie this is.
func (h *Hub) browser(r *http.Request) (*client.Member, string, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, "", refuse(401, "Not signed in.")
	}
	auth := "Basic " + login64(c.Value)
	as := r.Clone(r.Context())
	as.Header.Set("Authorization", auth)
	me, err := h.who(as)
	return me, auth, err
}

// A cookie is the login, and the number of the device it belongs to.
func login64(cookie string) string {
	login, _, _ := strings.Cut(cookie, ".")
	return login
}
func thisDevice(r *http.Request) string {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return ""
	}
	_, device, _ := strings.Cut(c.Value, ".")
	return device
}

func (h *Hub) cookie(value string, age time.Duration) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(h.o.PublicURL, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: int(age.Seconds())}
}

// asking puts the reader's own address on requests to the mail server, which
// locks out an address that brings a wrong password too often.
type asking struct {
	ip   string
	then http.RoundTripper
}

func (a asking) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-For", a.ip)
	return a.then.RoundTrip(r)
}

type visit struct {
	*client.Baton
	user string
	used time.Time
}

func splitLogin(auth string) (address, password string, ok bool) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(auth, "Basic "))
	address, password, ok = strings.Cut(string(raw), ":")
	return address, password, ok && err == nil
}

// visit is this browser's mailbox as the hub last saw it. The first look reads all of it, later ones only what changed.
func (h *Hub) visit(user, auth, ip string) (*client.Baton, error) {
	key := sha(auth)
	h.mu.Lock()
	defer h.mu.Unlock()
	for k, v := range h.visits {
		if time.Since(v.used) > 12*time.Hour {
			delete(h.visits, k)
		}
	}
	if v := h.visits[key]; v != nil {
		v.used = time.Now()
		return v.Baton, nil
	}
	address, password, ok := splitLogin(auth)
	if !ok {
		return nil, refuse(401, "Not signed in.")
	}
	c := client.Visit{
		URL: h.o.StalwartURL, Pages: h.o.PublicURL, HTTP: &http.Client{Transport: asking{ip, http.DefaultTransport}, CheckRedirect: jmap.NoRedirects},
		User: user, Address: address, Password: password, Team: h.team,
		Claim: func(id, holder string, back bool) error { return h.claim(user, id, holder, back) },
	}
	if h.state.Record != "" {
		c.Record = h.recordAuth()
	}
	v := &visit{client.Visiting(c), user, time.Now()}
	h.visits[key] = v
	return v.Baton, nil
}

func (h *Hub) team() *client.Team {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := &client.Team{Name: h.state.Team, Domain: h.o.Domain, Members: slices.Clone(h.state.Members), Version: h.o.Version}
	if h.state.Record != "" {
		t.Record = "/team"
	}
	return t
}

// ---- Addresses --------------------------------------------------------------------

func isPage(p string) bool {
	switch p {
	case "/", "/join", "/in", "/out", "/lang", "/start", "/projects", "/team", "/team/invite", "/team/me", "/search", "/events", "/push", "/sw.js", "/app.webmanifest", "/favicon.ico", "/offline":
		return true
	}
	return strings.HasPrefix(p, "/p/") || strings.HasPrefix(p, "/m/") || strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/team/devices/")
}

func field(r *http.Request, name string) string { return strings.TrimSpace(r.PostFormValue(name)) }

func (h *Hub) page(w http.ResponseWriter, r *http.Request) error {
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/static/"):
		if !h.site.serve(w, r, p) {
			// A page from before an update asks for its old files. The new ones will do.
			if parts := strings.SplitN(p, "/", 4); len(parts) == 4 && h.site.static[h.site.asset(parts[3])] != nil {
				http.Redirect(w, r, h.site.asset(parts[3]), http.StatusFound)
				return nil
			}
			return refuse(404, "Not found.")
		}
		return nil
	case p == "/favicon.ico":
		h.site.serve(w, r, h.site.asset("icon.svg"))
		return nil
	case p == "/sw.js":
		h.site.serve(w, r, h.site.asset("sw.js"))
		return nil
	case p == "/offline":
		return h.render(w, 200, "offline", h.view(r, nil))
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		// Another site must not act with this person's cookie.
		if err := h.sameSite.Check(r); err != nil {
			return refuse(403, "This came from another website, so nothing was done.")
		}
		r.Body = http.MaxBytesReader(w, r.Body, 200_000)
	}
	me, auth, err := h.browser(r)
	var no *refusal
	if err != nil && !(errors.As(err, &no) && (no.status == 401 || no.status == 403)) {
		return err
	}
	v := h.view(r, me)
	route := r.Method + " " + p
	if r.Method == "HEAD" {
		route = "GET " + p
	}
	// What needs no sign-in.
	switch route {
	case "GET /join":
		v.Title = v.say("Join %s", v.Team)
		return h.render(w, 200, "join", v)
	case "POST /in":
		return h.signIn(w, r, v)
	case "POST /lang":
		to := map[bool]string{true: "zh", false: "en"}[field(r, "to") == "zh"]
		http.SetCookie(w, &http.Cookie{Name: "lang", Value: to, Path: "/", MaxAge: 400 * 86400, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, inside(field(r, "back")), http.StatusSeeOther)
		return nil
	case "GET /app.webmanifest":
		return h.manifest(w, r, v)
	}
	if p == "/join" {
		return refuse(405, "Not allowed.")
	}
	if me == nil {
		if p == "/" && r.Method != "POST" {
			return h.render(w, 200, "welcome", h.stranger(v, r))
		}
		return refuse(401, "Not signed in.")
	}
	if route == "GET /" {
		// Browsers forget a cookie after 400 days without a visit at most.
		http.SetCookie(w, h.cookie(strings.TrimPrefix(auth, "Basic ")+"."+thisDevice(r), 400*24*time.Hour))
	}
	b, err := h.visit(me.User, auth, h.clientIP(r))
	if err != nil {
		return err
	}
	return h.members(w, r, route, v, b, auth)
}

// inside keeps a redirect on this site.
func inside(to string) string {
	if u, err := url.Parse(to); err != nil || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") || strings.Contains(to, "\\") {
		return "/"
	}
	return to
}

func (h *Hub) stranger(v *view, r *http.Request) *view {
	_, had := r.Cookie(cookieName)
	out := had == nil
	v.Title = v.say("%s on Baton", v.Team)
	v.Me = nil
	v.Data = map[string]any{"Out": out, "Private": !out && r.URL.Path != "/"}
	return v
}

// ---- Signing in ---------------------------------------------------------------------

const browserMark = " (browser)"

// browserName is what the list of devices calls it.
func browserName(agent string) string {
	has := func(s string) bool { return strings.Contains(agent, s) }
	system := ""
	switch {
	case has("iPhone"):
		return "iPhone" + browserMark
	case has("iPad"):
		return "iPad" + browserMark
	case has("Android"):
		return "Android phone" + browserMark
	case has("Mac OS X"):
		system = " on Mac"
	case has("Windows"):
		system = " on Windows"
	case has("Linux"):
		system = " on Linux"
	}
	for _, b := range [][2]string{{"Edg/", "Edge"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if has(b[0]) {
			return b[1] + system + browserMark
		}
	}
	return "Browser" + system + browserMark
}

// computers are the devices with AI tools, as far as the hub can tell.
func (h *Hub) computers(ctx context.Context, user string) ([]client.Device, error) {
	all, err := h.mail.devices(ctx, user, h.o.Domain)
	return slices.DeleteFunc(all, func(d client.Device) bool { return strings.HasSuffix(d.Name, browserMark) }), err
}

// signIn trades an invite for a cookie. The token comes in the body, sent by the page, so that it is in no log.
func (h *Hub) signIn(w http.ResponseWriter, r *http.Request, v *view) error {
	var b struct{ Token string }
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.Token == "" {
		return refuse(400, "That is not the JSON this expects.")
	}
	next := func(user string) (string, error) {
		have, err := h.computers(r.Context(), user)
		if err != nil || len(have) > 0 {
			return "/", err
		}
		return "/start", nil
	}
	// Someone who is here already keeps the invite for the device that needs it.
	if i, _ := h.look(b.Token); i != nil && !expired(*i) && v.Me != nil && i.User == v.Me.User {
		to, err := next(i.User)
		if err == nil {
			answer(w, 200, map[string]string{"next": to})
		}
		return err
	}
	j, err := h.join(r.Context(), b.Token, browserName(r.UserAgent()))
	if err != nil {
		return err
	}
	to, err := next(j["user"])
	if err != nil {
		return err
	}
	http.SetCookie(w, h.cookie(strings.TrimPrefix(jmap.Basic(j["address"], j["password"]), "Basic ")+"."+j["device"], 400*24*time.Hour))
	answer(w, 200, map[string]string{"next": to})
	return nil
}

// seen is what an invite says to whoever holds it.
type seen struct {
	State string `json:"state"` // open, used or gone
	Name  string `json:"name,omitempty"`
	First string `json:"first,omitempty"`
	User  string `json:"user,omitempty"`
	By    string `json:"by,omitempty"`
	// The person is on the team already: this adds a device.
	Own    bool   `json:"own,omitempty"`
	Here   bool   `json:"here,omitempty"` // and signed in, in this browser
	Left   string `json:"left,omitempty"`
	People []face `json:"people,omitempty"`
}

// peek answers POST /api/look. It needs no login: the token is the key.
func (h *Hub) peek(r *http.Request, token string) seen {
	me, _, _ := h.browser(r)
	v := h.view(r, me)
	i, used := h.look(token)
	if i == nil {
		if used != nil {
			return seen{State: "used", By: v.name(used.By), Here: me != nil && me.User == used.User}
		}
		return seen{State: "gone", Here: me != nil}
	}
	if expired(*i) {
		return seen{State: "gone", By: v.name(i.By), Here: me != nil}
	}
	s := seen{State: "open", Name: i.Name, First: firstName(i.Name), User: i.User, By: v.name(i.By), Left: v.left(i.ExpiresAt), Own: v.color(i.User) < 8, Here: me != nil && me.User == i.User}
	for _, m := range v.people {
		if m.User != i.User && len(s.People) < 6 {
			s.People = append(s.People, v.face(m.User))
		}
	}
	return s
}

func (v *view) name(user string) string {
	if user == "" {
		return ""
	}
	return v.face(user).Name
}

// manifest makes the site an app on the Home Screen. On an iPhone that app does
// not share the browser's cookie, so its first start brings an invite of its own.
func (h *Hub) manifest(w http.ResponseWriter, r *http.Request, v *view) error {
	start := "/"
	if v.Me != nil && (r.URL.Query().Has("own") || strings.Contains(r.UserAgent(), "iPhone")) {
		link, err := h.Invite(r.Context(), inviteRequest{User: v.Me.User, Hours: 1, by: v.Me.User, use: "home"})
		if err != nil {
			return err
		}
		start = "/join?app" + link[strings.Index(link, "#"):]
	}
	icon := func(name, size, purpose string) map[string]string {
		return map[string]string{"src": h.site.asset(name), "sizes": size, "type": "image/png", "purpose": purpose}
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "no-store")
	return json.NewEncoder(w).Encode(map[string]any{
		"name": "Baton", "short_name": "Baton", "description": v.say("What waits for you on %s", v.Team), "id": "/", "start_url": start, "scope": "/", "display": "standalone",
		"background_color": "#ffffff", "theme_color": "#cc3a22", "lang": v.Lang,
		"icons": []any{icon("icon-192.png", "192x192", "any"), icon("icon-512.png", "512x512", "any"), icon("icon-mask.png", "512x512", "maskable")},
	})
}

// square is a QR code as one path in a drawing of size n.
func square(text string) (string, int, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", 0, err
	}
	var b strings.Builder
	for y := range c.Size {
		for x := range c.Size {
			if c.Black(x, y) {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x, y)
			}
		}
	}
	return b.String(), c.Size, nil
}

// ---- What a member sees ----------------------------------------------------------------

type lane struct {
	From, To face
	At       int // 0 to 4: start, blocked, on the way, with the reviewer, done
	State    string
	Late     bool
}

type row struct {
	ID, What, Title, More, At, Tag string
	Who                            face
	Unread                         bool
	Until                          int64 // when it comes back
	Lane                           *lane
}

var laneAt = map[client.State]int{client.Open: 0, client.Blocked: 1, client.InProgress: 2, client.ChangesRequested: 2, client.InReview: 3, client.Done: 4, client.Cancelled: 0}

func (v *view) lane(t *client.TaskNow) *lane {
	l := &lane{From: v.face(t.Owner), At: laneAt[t.State]}
	if t.Reviewer != "" {
		l.To = v.face(t.Reviewer)
	}
	switch {
	case len(t.Waits()) > 0:
		l.State = v.say("Waits for %s", v.name(t.Waits()[0].Owner))
	case t.State == client.Open && len(t.After) > 0:
		l.State = v.say("Ready to start")
	case t.State == client.InReview:
		l.State = v.say("With %s for review", v.name(t.Reviewer))
		if v.Me != nil && t.Reviewer == v.Me.User {
			l.State = v.say("With you for review")
		}
	default:
		l.State = v.say(map[client.State]string{client.Open: "Not started", client.InProgress: "Under way", client.Blocked: "Stuck", client.ChangesRequested: "Changes asked for", client.Done: "Done", client.Cancelled: "Cancelled"}[t.State])
	}
	return l
}

// task is a row for a list. Pages about the work itself draw its lane; elsewhere the words are enough.
func (v *view) task(t *client.TaskNow) row {
	return row{ID: t.ID, Title: t.Title, Lane: v.lane(t), Who: v.face(t.Owner), At: t.History[len(t.History)-1].ReceivedAt, Tag: t.Project}
}

func (v *view) row(m *wire.Msg, b *client.Board, team *client.Team) row {
	what, about := client.Happened(m, team, b, v.Me.User, v.say)
	x := row{ID: m.Env.ID, What: what, Title: about, At: m.ReceivedAt, Who: v.face(m.From), Unread: !m.Seen, Tag: m.Env.Project}
	if m.Env.Kind == wire.Answer || m.Env.Kind == wire.Note {
		x.Title, x.More = m.Env.Body, about
	}
	if x.Title == "" {
		x.Title = m.Env.Body
	}
	if p := m.Env.Packet; p != nil && p.NeededBy != "" {
		x.More = v.say("Needed by %s", p.NeededBy)
	}
	x.Title = wire.Cut(strings.Join(strings.Fields(x.Title), " "), 220)
	return x
}

// TheTeam is the team's name in a sentence, for readers who have never heard of it: "the Harbor team", but "My team".
func (v *view) TheTeam() string {
	if name := strings.ToLower(v.Team); strings.Contains(name, "team") || strings.HasPrefix(name, "the ") || strings.ContainsAny(name, "队组部") {
		return v.Team
	}
	return v.say("the %s team", v.Team)
}

// space goes after a sentence or a colon. Chinese full stops and colons bring their own.
func (v *view) space() string {
	if v.Lang == "zh" {
		return ""
	}
	return " "
}

func each[T, R any](items []T, f func(T) R) []R {
	out := make([]R, len(items))
	for i, x := range items {
		out[i] = f(x)
	}
	return out
}

func (h *Hub) members(w http.ResponseWriter, r *http.Request, route string, v *view, b *client.Baton, auth string) error {
	ctx, me := r.Context(), v.Me
	back := func(to string) error {
		http.Redirect(w, r, to, http.StatusSeeOther)
		return nil
	}
	switch route {
	case "GET /start":
		have, err := h.computers(ctx, me.User)
		if err != nil {
			return err
		}
		d := map[string]any{"Computers": have, "First": len(have) == 0, "Try": v.tries(), "Lane": nil}
		// To add one more, the page waits for more than there are.
		if q := r.URL.Query(); len(have) > 0 && !q.Has("more") {
			newest := slices.MaxFunc(have, func(a, b client.Device) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
			d["Done"], d["New"] = true, newest.Name
			if m := v.mate(); m != nil {
				d["Lane"] = &lane{From: v.face(m.User), To: v.face(v.Me.User), At: 4}
			}
		}
		v.Here, v.Title, v.Data = "start", v.say("Connect your computer"), d
		return h.render(w, 200, "start", v)
	case "GET /team/invite", "GET /team/me", "GET /out":
		return back("/team")
	case "POST /out":
		// Ends this browser's access, not only its cookie.
		http.SetCookie(w, h.cookie("", -time.Second))
		if id := thisDevice(r); id != "" {
			if _, err := h.signOut(ctx, me.User, id); err != nil {
				return err
			}
		}
		return back("/")
	case "GET /events":
		return h.events(w, r, b, me.User)
	case "POST /push", "DELETE /push":
		return h.subscribe(w, r, v, auth)
	case "POST /team/me":
		knows := strings.FieldsFunc(field(r, "knows"), func(c rune) bool { return c == ',' || c == '，' || c == '、' })
		name, role := field(r, "name"), field(r, "role")
		if err := h.edit(me, &name, &role, &knows); err != nil {
			return err
		}
		return back("/team")
	case "POST /team/invite":
		return h.inviteForm(w, r, v)
	}
	if id, ok := strings.CutPrefix(route, "POST /team/devices/"); ok {
		if _, err := h.signOut(ctx, me.User, id); err != nil {
			return err
		}
		return back("/team")
	}

	if user, ok := strings.CutPrefix(route, "POST /team/invites/"); ok {
		if !me.Admin {
			return refuse(403, "Only a team admin can manage other people.")
		}
		if _, err := h.cancel(user); err != nil {
			return err
		}
		return back("/team")
	}

	board, err := b.Board(ctx)
	if err != nil {
		if jmap.Is(err, "auth") {
			return refuse(401, "Not signed in.")
		}
		if jmap.Is(err, "unreachable") {
			return refuse(502, "The mail server is not running.")
		}
		return err
	}
	team := h.team()
	path := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
	switch {
	case route == "GET /":
		return h.home(w, r, v, b, board, team)
	case route == "GET /projects":
		return h.render(w, 200, "projects", v.projects(board, team))
	case route == "GET /team":
		return h.teamPage(w, r, v, board, nil)
	case route == "GET /search":
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		var found []row
		if q != "" {
			found = each(board.Search(q), func(m *wire.Msg) row { return v.row(m, board, team) })
		}
		v.Here, v.Title, v.Data = "search", v.say("Search"), map[string]any{"Q": q, "Rows": found}
		return h.render(w, 200, "search", v)
	case path[0] == "p" && len(path) == 2 && r.Method != "POST":
		p := board.Projects[wire.Slug(path[1])]
		if p == nil {
			return refuse(404, "Not found.")
		}
		return h.render(w, 200, "project", v.project(p, board, team))
	case path[0] == "m" && len(path) == 2 && r.Method != "POST":
		return h.message(w, r, v, b, board, team, path[1])
	case path[0] == "m" && len(path) == 3 && r.Method != "POST":
		return h.file(w, r, b, board, path[1], path[2])
	case path[0] == "m" && len(path) == 3:
		id, m := path[1], board.ByID[path[1]]
		if m == nil && board.Tasks[id] == nil {
			return refuse(404, "Not found.")
		}
		text := field(r, "text")
		waited := slices.ContainsFunc(board.Now(me.User, time.Now()).Things, func(t client.Thing) bool { return t.ID == id })
		switch path[2] {
		case "later":
			at, no := until(r, time.Now())
			if no != nil {
				return no
			}
			if err = b.PutOff(ctx, board, id, at); err == nil && at.IsZero() {
				return back("/m/" + id)
			} else if err == nil {
				return back("/?later=" + id)
			}
		case "read":
			if err = b.Read(ctx, board.About(id)); err == nil {
				return back("/")
			}
		case "reply":
			if field(r, "no") == "" {
				err = b.Write(ctx, id, text)
			} else if m == nil {
				return refuse(404, "Not found.")
			} else if err = b.Decline(ctx, m, strings.TrimSpace(v.say("I cannot take this.")+" "+text)); err == nil {
				return back("/?no=" + id)
			}
		case "back":
			err = b.TakeBack(ctx, id, v.say("This is no longer needed."))
		case "seen":
			// The page changed by itself, and only now is somebody there to see it.
			ids := strings.Fields(field(r, "ids"))
			if err = b.Read(ctx, slices.DeleteFunc(board.About(id), func(m *wire.Msg) bool { return !slices.Contains(ids, m.Env.ID) })); err == nil {
				w.WriteHeader(http.StatusNoContent)
				return nil
			}
		case "review":
			if text == "" && field(r, "verdict") == "approve" {
				text = v.say("Approved.") // and not a word that they did not say
			}
			err = b.Judge(ctx, id, field(r, "verdict"), text)
		case "done":
			if m == nil {
				return refuse(404, "Not found.")
			}
			if r.URL.Query().Has("back") {
				err = b.NotHandled(ctx, m)
			} else {
				err = b.Handled(ctx, m)
			}
		default:
			return refuse(404, "Not found.")
		}
		if err != nil && !jmap.Is(err, "partly") {
			return refuse(400, "%s", err.Error())
		}
		if path[2] == "done" && r.URL.Query().Has("back") {
			return back("/m/" + id)
		}
		if path[2] == "done" {
			return back("/?off=" + id)
		}
		// What waited is dealt with: on to the next one. A reply to work that still waits leaves it there.
		if now, err := b.Board(ctx); err == nil && waited && !slices.ContainsFunc(now.Now(me.User, time.Now()).Things, func(t client.Thing) bool { return t.ID == id }) {
			return back("/?did=" + id)
		}
		return back("/m/" + id + "?sent#last")
	}
	return refuse(404, "Not found.")
}

type home struct {
	Count           int
	Open            *view // the first thing that waits, in full
	Rows            []row // and the others
	Later           []row
	Mine            []row // their own work that is under way
	Sent            []row // what is with others
	News            []row // what needs nothing from them
	Older           int   // news that is not shown
	Computer, Alone bool
	Fresh           bool     // nobody has sent them anything yet
	Try             []string // things to say to one's AI
	Joined          []face
	Did             *row // what was just dealt with
	How             string
	Devices         []deviceView // that can read this person's mail since yesterday
}

// thing is a row for something that waits.
func (v *view) thing(t client.Thing, b *client.Board, team *client.Team) row {
	x := v.row(t.Msg, b, team)
	x.Unread = false // everything that waits needs them, read or not
	if t.Task != nil {
		x.ID, x.Title, x.More = t.ID, t.Task.Title, ""
		if t.Task.Reviewer == v.Me.User && t.Task.State == client.InReview {
			x.What = v.say("%s wants your review", v.name(t.Task.Owner))
		} else if t.Task.State == client.Open && t.Msg.Env.Kind == wire.Assign {
			x.What = v.say("%s gives you a task", v.name(t.Msg.From))
		}
	}
	if !t.Until.IsZero() {
		x.Until = t.Until.Unix()
	}
	return x
}

func (h *Hub) home(w http.ResponseWriter, r *http.Request, v *view, baton *client.Baton, b *client.Board, team *client.Team) error {
	have, err := h.mail.devices(r.Context(), v.Me.User, h.o.Domain)
	if err != nil {
		return err
	}
	x, now := b.For(v.Me.User), b.Now(v.Me.User, time.Now())
	d := home{Count: len(now.Things), Computer: slices.ContainsFunc(have, func(d client.Device) bool { return !strings.HasSuffix(d.Name, browserMark) }), Alone: len(v.people) < 2}
	for i, t := range now.Things {
		if i > 0 {
			d.Rows = append(d.Rows, v.thing(t, b, team))
			continue
		}
		open, _, err := h.talk(r, v, baton, b, team, t.ID)
		if err != nil {
			return err
		}
		row := v.thing(t, b, team)
		open.What, open.Who, open.At, open.Act = row.What, row.Who, row.At, t.Act
		inside := *v
		inside.Data = *open
		d.Open = &inside
	}
	d.Later = each(now.Later, func(t client.Thing) row { return v.thing(t, b, team) })
	waits := func(id string) bool {
		return slices.ContainsFunc(slices.Concat(now.Things, now.Later), func(t client.Thing) bool { return t.ID == id })
	}
	for _, t := range x.Tasks {
		if !waits(t.ID) {
			d.Mine = append(d.Mine, v.task(t))
		}
	}
	for _, t := range x.Given {
		n := v.task(t)
		n.What, n.Who, n.Lane = v.say("%s has your work to review", v.name(t.Reviewer)), v.face(t.Reviewer), nil
		d.Sent = append(d.Sent, n)
	}
	for _, m := range x.Sent {
		to := m.Env.To
		if m.Env.Kind == wire.Handoff {
			to = b.WaitsFor(m)
		}
		n := v.row(m, b, team)
		n.Who = v.face(to[0])
		n.What = v.say(map[bool]string{true: "%s has not answered yet", false: "%s has not picked it up yet"}[m.Env.Kind == wire.Question], n.Who.Name)
		n.Unread = false
		d.Sent = append(d.Sent, n)
	}
	quiet := b.Meanwhile(v.Me.User, time.Now())
	d.News = each(quiet[:min(5, len(quiet))], func(m *wire.Msg) row { return v.row(m, b, team) })
	d.Older = len(quiet) - len(d.News)
	for _, m := range slices.Backward(v.people) { // whoever came last, first
		if at, err := time.Parse(time.RFC3339, m.JoinedAt); err == nil && m.User != v.Me.User && time.Since(at) < 24*time.Hour && m.JoinedAt > v.Me.JoinedAt {
			d.Joined = append(d.Joined, v.face(m.User))
		}
	}
	for _, how := range []string{"did", "off", "no", "later"} {
		id := r.URL.Query().Get(how)
		m, t := b.ByID[id], b.Tasks[id]
		if t != nil {
			did := v.task(t)
			d.Did, d.How = &did, how
		} else if m != nil {
			did := v.row(m, b, team)
			d.Did, d.How = &did, how
		}
		if i := slices.IndexFunc(d.Later, func(x row) bool { return x.ID == id }); i >= 0 && how == "later" {
			d.Did = &d.Later[i]
		}
		// The address may be opened again when that is no longer so.
		if how == "off" && (m == nil || !m.Done) || how == "no" && !b.Declined(id, v.Me.User) || how == "later" && !slices.ContainsFunc(now.Later, func(t client.Thing) bool { return t.ID == id }) {
			if d.How == how {
				d.Did = nil
			}
		}
	}
	this := thisDevice(r)
	if settled(v.Me) {
		for _, x := range have {
			if at, err := time.Parse(time.RFC3339, x.CreatedAt); err == nil && time.Since(at) < 24*time.Hour && x.ID != this {
				label, web := strings.CutSuffix(x.Name, browserMark)
				d.Devices = append(d.Devices, deviceView{x, label, web, false})
			}
		}
	}
	d.Fresh = !slices.ContainsFunc(b.Msgs, func(m *wire.Msg) bool {
		return (m.Env.Kind == wire.Handoff || m.Env.Kind == wire.Question || m.Env.Kind == wire.Review) && slices.Contains(m.Env.To, v.Me.User)
	})
	d.Try = v.tries()
	v.Here, v.Title, v.Data = "home", v.say("Waiting for you"), d
	if err := h.render(w, 200, "home", v); err != nil {
		return err
	}
	// News that was on the page once is not new any more. It stays there for a day.
	if r.Method == "GET" && r.Header.Get("Baton-Refresh") == "" && !strings.Contains(r.Header.Get("Sec-Purpose"), "prefetch") {
		if err := baton.Read(r.Context(), quiet[:len(d.News)]); err != nil {
			log.Printf("news: %v", err)
		}
	}
	return nil
}

var github = regexp.MustCompile(`github\.com[:/]([\w.-]+/[\w.-]+?)(?:\.git)?/?$`)

// openAI is a link that opens Claude Code with this sentence written in it, not
// sent. Only the app in the menu bar knows whether this computer has it.
func (v *view) openAI(tell string, m *wire.Msg) template.URL {
	if tell == "" || !v.Claude {
		return ""
	}
	q := "claude-cli://open?q=" + strings.ReplaceAll(url.QueryEscape(tell), "+", "%20")
	if m.Env.Repo != nil {
		if at := github.FindStringSubmatch(m.Env.Repo.Remote); at != nil {
			q += "&repo=" + at[1]
		}
	}
	return template.URL(q)
}

// until reads when something should come back. The page says how far its clock is from UTC.
func until(r *http.Request, now time.Time) (time.Time, error) {
	off, _ := strconv.Atoi(field(r, "tz")) // minutes, as browsers count: negative in the east
	here := now.In(time.FixedZone("", -max(-14*60, min(off, 12*60))*60))
	morning := func(days int) time.Time {
		return time.Date(here.Year(), here.Month(), here.Day()+days, 9, 0, 0, 0, here.Location())
	}
	switch field(r, "until") {
	case "now":
		return time.Time{}, nil
	case "hour":
		return now.Add(time.Hour), nil
	case "tomorrow":
		if here.Hour() < 4 { // still up: tomorrow is after they have slept
			return morning(0), nil
		}
		return morning(1), nil
	case "monday":
		return morning((8-int(here.Weekday()))%7 + map[bool]int{true: 7}[here.Weekday() == time.Monday]), nil
	}
	return time.Time{}, refuse(400, "Choose when this should come back.")
}

type projectView struct {
	*client.Project
	Lanes, Closed, Shared, Questions []row
	Handed                           []row // and nobody has gone on with it yet
	Plan                             *row
	Final                            bool
	PlanText                         string
	Decisions                        []decision
	Missing                          []face
	Open                             int
	Last                             string
}
type decision struct {
	wire.Decision
	Who face
	ID  string
}

func (v *view) projectView(p *client.Project, b *client.Board, team *client.Team) projectView {
	d := projectView{Project: p}
	for _, t := range p.Tasks {
		if t.IsOpen() {
			d.Lanes = append(d.Lanes, v.task(t))
			d.Open++
		} else {
			d.Closed = append(d.Closed, v.task(t))
		}
	}
	gave := map[string]bool{}
	for _, m := range b.Msgs {
		if m.Env.Project != p.Name || m.From == "" {
			continue
		}
		d.Last = max(d.Last, m.ReceivedAt)
		if x := m.Env.Packet; x != nil && (m.Env.Kind == wire.Share || m.Env.Kind == wire.Handoff) {
			for _, y := range x.Decisions {
				// A design that was replaced no longer counts.
				if m.Env.Kind == wire.Share && m.Env.Share.Type == "design" && m != p.Design {
					continue
				}
				if !slices.ContainsFunc(d.Decisions, func(z decision) bool { return z.Decision.Decision == y.Decision }) {
					d.Decisions = append(d.Decisions, decision{y, v.face(m.From), m.Env.ID})
				}
			}
		}
		if b.Open(m) {
			d.Questions = append(d.Questions, v.row(m, b, team))
		}
		if to := b.WaitsFor(m); len(to) > 0 {
			x := v.row(m, b, team)
			if !slices.Contains(to, v.Me.User) {
				x.What = v.say("%s handed this to %s", v.name(m.From), strings.Join(each(to, v.name), ", "))
			}
			d.Handed = append(d.Handed, x)
		}
	}
	for _, m := range slices.Backward(p.Shares) {
		if m.Env.Share.Type == "research" {
			gave[m.From] = true
		}
		if m != p.Design {
			d.Shared = append(d.Shared, v.row(m, b, team))
		}
	}
	if p.Design != nil {
		x := v.row(p.Design, b, team)
		d.Plan, d.Final = &x, p.Design.Env.Share.Final
		if y := p.Design.Env.Packet; y != nil {
			d.PlanText = firstOf(y.Context, y.Intent)
		}
	}
	for _, m := range v.people {
		if !gave[m.User] && len(gave) > 0 {
			d.Missing = append(d.Missing, v.face(m.User))
		}
	}
	return d
}

func (v *view) projects(b *client.Board, team *client.Team) *view {
	all := each(b.AllProjects(), func(p *client.Project) projectView { return v.projectView(p, b, team) })
	slices.SortFunc(all, func(a, b projectView) int { return strings.Compare(b.Last, a.Last) })
	v.Here, v.Title, v.Data = "projects", v.say("Projects"), all
	return v
}
func (v *view) project(p *client.Project, b *client.Board, team *client.Team) *view {
	v.Here, v.Title, v.Data = "projects", p.Name, v.projectView(p, b, team)
	return v
}

// said is one message of a conversation, in full.
type said struct {
	*wire.Msg
	Who    face
	To     []face
	What   string
	P      *wire.Packet
	Body   string
	Repo   string
	Tasks  []row
	Passed []said
	Read   []face // who has picked it up
	Shown  []shownFile
}

type talk struct {
	ID, Title, Project string
	Task               *client.TaskNow
	Lane               *lane
	First              *said
	What, At           string // what brought it to this person, for the front page
	Who                face
	Work               *said // what the owner says is ready, for the reviewer
	Rest               []said
	After              []row
	CanAnswer          bool // it asks this person
	CanTake            bool // it is handed to this person
	CanReview          bool
	IsOff              bool // this person took it off their list
	CanReply           bool
	Tell               string // what to say to one's AI
	Waiting            []face
	Sent               bool
	Goes               string       // who gets what is added
	Undo               string       // who is told when this person takes it back
	Gone               string       // that it was taken back
	Unread             string       // what nobody has seen yet, because the page changed by itself
	CanWait            bool         // it waits for this person, who can put it off
	Until              int64        // until when they did
	OpenAI             template.URL // opens this person's AI with Tell written in it
	Act                bool         // it asks something of them, and is not only to be read
}

func (v *view) said(m *wire.Msg, b *client.Board, team *client.Team) said {
	what, _ := client.Happened(m, team, b, v.Me.User, v.say)
	if m.Mine {
		what = v.say("You wrote")
	}
	s := said{Msg: m, Who: v.face(m.From), To: each(m.Env.To, v.face), What: what, P: m.Env.Packet, Body: m.Env.Body}
	if m.Env.Repo != nil {
		_, s.Repo, _ = strings.Cut(m.Env.Repo.Render(), "\n")
	}
	for _, t := range m.Env.Tasks {
		if now := b.Tasks[t.ID]; now != nil {
			s.Tasks = append(s.Tasks, v.task(now))
		}
	}
	for _, e := range m.Env.Passed {
		s.Passed = append(s.Passed, said{Msg: &wire.Msg{Env: e, From: e.From, ReceivedAt: e.At}, Who: v.face(e.From), What: v.say("%s wrote", v.name(e.From)), P: e.Packet, Body: e.Body})
	}
	return s
}

func (h *Hub) message(w http.ResponseWriter, r *http.Request, v *view, b *client.Baton, board *client.Board, team *client.Team, id string) error {
	d, shown, err := h.talk(r, v, b, board, team, id)
	if err != nil {
		return err
	}
	// A browser that only guesses this page may be next has not read it. Neither has
	// a page that changed by itself, perhaps in a tab that nobody looks at: it says
	// what is new on it, and the browser tells when somebody is there.
	switch {
	case strings.Contains(r.Header.Get("Sec-Purpose"), "prefetch"):
	case r.Header.Get("Baton-Refresh") != "":
		for _, x := range shown {
			if !x.Seen && !x.Mine {
				d.Unread = strings.TrimSpace(d.Unread + " " + x.Env.ID)
			}
		}
	default:
		if err := b.Read(r.Context(), shown); err != nil {
			return err
		}
	}
	v.Here, v.Title, v.Data = "home", d.Title, *d
	return h.render(w, 200, "message", v)
}

// talk is a message or a task with everything said about it, and what this person can do about it.
func (h *Hub) talk(r *http.Request, v *view, b *client.Baton, board *client.Board, team *client.Team, id string) (*talk, []*wire.Msg, error) {
	m, t := board.ByID[id], board.Tasks[id]
	if m == nil && t == nil {
		return nil, nil, refuse(404, "Not found.")
	}
	if m == nil {
		m = t.History[0]
	}
	all := board.About(id)
	shown := slices.Clone(all) // what follows takes things out of all
	d := talk{ID: id, Task: t, Project: m.Env.Project, CanReply: m.From != "", Sent: r.URL.Query().Has("sent")}
	if t != nil {
		d.Title, d.Lane = t.Title, v.lane(t)
		d.After = each(t.After, v.task)
		d.CanReview = t.Reviewer == v.Me.User && t.State == client.InReview
		if t.Owner == v.Me.User && t.IsOpen() && t.State != client.InReview && len(t.Waits()) == 0 {
			d.Tell = v.say("Start on my task ‘%s’ in Baton.", t.Title)
		}
		if d.CanReview {
			d.Tell = v.say("Look at %s’s work on ‘%s’ in Baton and tell me what you find. Do not send a review yet.", v.name(t.Owner), t.Title)
		}
		all = slices.DeleteFunc(all, func(x *wire.Msg) bool { return x.Env.Kind == wire.Assign })
	} else {
		x := v.row(m, board, team)
		d.Title = x.Title
		if (m.Env.Kind == wire.Answer || m.Env.Kind == wire.Note) && x.More != "" {
			d.Title = x.More
		}
		first := v.said(m, board, team)
		if m.Env.Kind == wire.Question && d.Title == first.Body {
			first.Body = "" // it is the title
		}
		d.First = &first
		all = slices.DeleteFunc(all, func(x *wire.Msg) bool { return x == m })
		mine := slices.Contains(m.Env.To, v.Me.User)
		d.CanAnswer = mine && board.Open(m)
		if m.Env.Kind == wire.Handoff {
			mine = slices.Contains(board.WaitsFor(m), v.Me.User)
			d.CanTake = mine && !m.Done
			if d.CanTake {
				d.Tell = v.say("Continue %s’s work on ‘%s’ from Baton.", v.name(m.From), d.Title)
			}
			if m.Mine {
				d.Waiting = each(board.WaitsFor(m), v.face)
			}
		}
		d.IsOff = m.Done && mine && (m.Env.Kind != wire.Question || board.Open(m))
		if m.Mine && (board.Open(m) || len(d.Waiting) > 0) {
			d.Undo = strings.Join(each(m.Env.To, v.name), v.say(", "))
		}
		if board.TakenBack(id) != nil {
			d.Gone = v.say("%s took this back, so there is nothing left to do.", v.name(m.From))
			if m.Mine {
				d.Gone = v.say("You took this back. Nobody has to do anything about it.")
			}
		}
	}
	if t != nil || m.Mine {
		// To add something to a message of one's own, one has to know who reads it.
		to, err := b.Hears(r.Context(), board, id)
		if err != nil {
			return nil, nil, err
		}
		to = slices.DeleteFunc(to, func(u string) bool { return u == v.Me.User }) // alone on the team
		d.CanReply = len(to) > 0
		d.Goes = v.say("This goes to %s.", strings.Join(each(to, v.name), v.say(", ")))
		if len(to) > 1 && !slices.ContainsFunc(v.people, func(p client.Member) bool { return p.User != v.Me.User && !slices.Contains(to, p.User) }) {
			d.Goes = v.say("This goes to the whole team.")
		}
	}
	if d.CanReview {
		// The work comes first, then the question whether it is good.
		for i, x := range slices.Backward(all) {
			if x.From == t.Owner {
				work := v.said(x, board, team)
				d.Work, all = &work, slices.Delete(slices.Clone(all), i, i+1)
				break
			}
		}
	}
	d.Rest = each(all, func(x *wire.Msg) said { return v.said(x, board, team) })
	open := 6 // files to show on the page
	for _, x := range append([]*said{d.Work, d.First}, pointers(d.Rest)...) {
		if x != nil {
			x.Shown = h.shown(r.Context(), b, x.Msg, &open)
		}
	}
	now := board.Now(v.Me.User, time.Now())
	is := func(t client.Thing) bool { return t.ID == id }
	if i := slices.IndexFunc(now.Later, is); i >= 0 {
		d.Until = now.Later[i].Until.Unix()
	}
	d.CanWait = slices.ContainsFunc(now.Things, is) || d.Until > 0
	d.OpenAI = v.openAI(d.Tell, m)
	return &d, shown, nil
}

// shownFile is a file that came with a message, as the page shows it.
type shownFile struct {
	Name, Text string
	N, Size    int
	Picture    bool
	Markdown   bool
}

// shown reads the files that a person can look at right here: text, as nothing but text, and pictures.
func (h *Hub) shown(ctx context.Context, b *client.Baton, m *wire.Msg, open *int) (out []shownFile) {
	for n, f := range m.Files {
		x := shownFile{Name: f.Name, N: n, Size: f.Size}
		ext := strings.ToLower(path.Ext(f.Name))
		switch {
		case *open <= 0:
		case slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp"}, ext):
			x.Picture = f.Size <= 10<<20
			*open--
		case f.Size <= 100<<10 && !slices.Contains([]string{".zip", ".gz", ".pdf", ".woff2"}, ext):
			if data, err := b.File(ctx, m, f); err == nil && utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
				x.Text, x.Markdown = string(data), ext == ".md"
			}
			*open--
		}
		out = append(out, x)
	}
	return
}

func pointers[T any](items []T) (out []*T) {
	for i := range items {
		out = append(out, &items[i])
	}
	return
}

// picture is the type of a picture that is safe to show. It goes by what the file holds, not by its name.
func picture(data []byte) string {
	if kind := http.DetectContentType(data); slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, kind) {
		return kind
	}
	return ""
}

// file sends what came with a message. It is a download, for it may be a page with scripts in it. Only pictures can be shown.
func (h *Hub) file(w http.ResponseWriter, r *http.Request, b *client.Baton, board *client.Board, id, which string) error {
	m := board.ByID[id]
	n, err := strconv.Atoi(which)
	if m == nil || err != nil || n < 0 || n >= len(m.Files) {
		return refuse(404, "Not found.")
	}
	data, err := b.File(r.Context(), m, m.Files[n])
	if err != nil {
		return err
	}
	head := w.Header()
	if kind := picture(data); kind != "" && r.URL.Query().Has("look") {
		head.Set("Content-Type", kind)
		head.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		head.Set("X-Content-Type-Options", "nosniff")
		head.Set("Cache-Control", "private, max-age=3600")
		_, _ = w.Write(data)
		return nil
	}
	head.Set("Content-Type", "application/octet-stream")
	head.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(strings.ReplaceAll(m.Files[n].Name, "\\", "/"))}))
	head.Set("Content-Security-Policy", "sandbox")
	head.Set("X-Content-Type-Options", "nosniff")
	head.Set("Cache-Control", "private, no-store")
	_, _ = w.Write(data)
	return nil
}

type teamView struct {
	People  []personView
	Devices []deviceView
	Invites []openInvite
	New     *newInvite
	Problem string
	Taken   bool
	Local   string // why others cannot come yet
	First   bool   // the invite is what this page is about now
	Name    string
}
type personView struct {
	client.Member
	Face face
	On   []row
}
type deviceView struct {
	client.Device
	Label   string
	Browser bool
	This    bool
}
type openInvite struct {
	invite
	Late bool
}
type newInvite struct{ Name, Link, Text, Left string }

func (h *Hub) teamPage(w http.ResponseWriter, r *http.Request, v *view, b *client.Board, d *teamView) error {
	if d == nil {
		d = &teamView{}
	}
	if client.IsLoopback(h.o.PublicURL) {
		d.Local = onlyHere
	}
	for _, m := range v.people {
		p := personView{Member: m, Face: v.face(m.User)}
		for _, t := range b.AllTasks() {
			if t.Owner == m.User && t.IsOpen() && t.State != client.Open {
				p.On = append(p.On, v.task(t))
			}
		}
		d.People = append(d.People, p)
	}
	all, err := h.mail.devices(r.Context(), v.Me.User, h.o.Domain)
	if err != nil {
		return err
	}
	this := thisDevice(r)
	for _, x := range all {
		label, web := strings.CutSuffix(x.Name, browserMark)
		d.Devices = append(d.Devices, deviceView{x, label, web, x.ID == this})
	}
	if v.Me.Admin {
		d.Invites = h.pending()
	}
	v.Here, v.Title, v.Data = "team", v.Team, d
	return h.render(w, 200, "team", v)
}

// inviteForm invites someone from the page, so that nobody needs a terminal for it.
func (h *Hub) inviteForm(w http.ResponseWriter, r *http.Request, v *view) error {
	name, user := field(r, "name"), field(r, "user")
	try := []string{user}
	if user == "" {
		try = usernamesFor(name)
	}
	d := &teamView{Name: name, First: true}
	link, err := "", error(refuse(400, "Choose a username in letters a to z, such as lei."))
	for _, user = range try {
		q := inviteRequest{User: user, Again: field(r, "again") != "", by: v.Me.User}
		if name != "" {
			q.Name = &name
		}
		link, err = h.Invite(r.Context(), q)
		// A second Alex on the team gets the last name in their username. Someone who left may be coming back: ask.
		if no := (*refusal)(nil); !errors.As(err, &no) || no.status != 409 || v.color(user) == 8 {
			break
		}
	}
	var no *refusal
	if errors.As(err, &no) {
		d.Problem = v.say(no.message)
		if no.status == 409 {
			d.Problem, d.Taken = v.say("“%s” is taken. Is this someone else? Then choose another username.", user), v.color(user) == 8
		}
	} else if err != nil {
		return err
	} else {
		d.Name = ""
		d.New = &newInvite{Name: firstName(firstOf(name, user)), Link: link, Text: h.inviteText(v.say, v.Me.Name, link), Left: v.say("%d hours", 48)}
	}
	_, auth, err := h.browser(r)
	if err != nil {
		return err
	}
	b, err := h.visit(v.Me.User, auth, h.clientIP(r))
	if err != nil {
		return err
	}
	board, err := b.Board(r.Context())
	if err != nil {
		return err
	}
	return h.teamPage(w, r, v, board, d)
}

// usernamesFor is the first name, and then the whole name, as people would write an address.
func usernamesFor(name string) (out []string) {
	f := strings.Fields(name)
	for n := range f {
		if u := ToUsername(strings.Join(f[:n+1], ".")); u != "" && usernameProblem(u) == nil && !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return
}

// inviteText is what the invited person reads, in whatever app it is sent with.
func (h *Hub) inviteText(say client.Say, by, link string) string {
	return say("%s invites you to %s on Baton, where our AI tools hand each other work.", by, h.state.Team) + "\n" + link
}

// events tells a page that something changed. It says nothing about what: the page asks again.
func (h *Hub) events(w http.ResponseWriter, r *http.Request, b *client.Baton, user string) error {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	h.mu.Lock()
	h.open[&cancel] = user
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
	last := ""
	for ctx.Err() == nil {
		board, err := b.Board(ctx)
		if err != nil {
			return nil // the browser comes back by itself
		}
		h.mu.Lock()
		arrivals, arrived := h.arrivals, h.arrived
		h.mu.Unlock()
		say, now := ": still here\n\n", fmt.Sprint(len(board.Msgs), " ", arrivals, " ", standing(board.Now(user, time.Now())))
		if last != "" && now != last {
			say = "data: new\n\n"
		}
		last = now
		if _, err := w.Write([]byte(say)); err != nil || c.Flush() != nil {
			return nil
		}
		// Until there is mail, or a device joins.
		wait, stop := context.WithCancel(ctx)
		go func() {
			select {
			case <-arrived:
				stop()
			case <-wait.Done():
			}
		}()
		b.WaitAfter(wait, 25*time.Second, board)
		stop()
	}
	return nil
}

// standing changes whenever something starts or stops waiting.
func standing(n client.Now) string {
	id := func(t client.Thing) string { return t.ID }
	return strings.Join(each(n.Things, id), " ") + "|" + strings.Join(each(n.Later, id), " ")
}

func (h *Hub) problem(w http.ResponseWriter, r *http.Request, err error) {
	var no *refusal
	if !errors.As(err, &no) {
		if r.Context().Err() == nil {
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		}
		no = &refusal{500, "Something went wrong on the team server."}
	}
	if wantsPage(r) {
		h.sorry(w, r, no.status, no.message)
		return
	}
	answer(w, no.status, map[string]string{"error": no.message})
}

// ---- Text that people and their AI wrote ------------------------------------------------

var marked = goldmark.New(goldmark.WithExtensions(extension.GFM))

// markdown shows it as a page would. HTML in it is left out, and a picture
// becomes a link: loading one would tell its server who reads this.
func markdown(text string) template.HTML {
	source := []byte(text)
	doc := marked.Parser().Parse(gmtext.NewReader(source))
	var pictures []*ast.Image
	_ = ast.Walk(doc, func(n ast.Node, in bool) (ast.WalkStatus, error) {
		if x, ok := n.(*ast.Image); ok && in {
			pictures = append(pictures, x)
		}
		return ast.WalkContinue, nil
	})
	for _, x := range pictures {
		link := ast.NewLink()
		link.Destination = x.Destination
		if x.FirstChild() == nil {
			link.AppendChild(link, ast.NewString(x.Destination))
		}
		for c := x.FirstChild(); c != nil; c = x.FirstChild() {
			link.AppendChild(link, c)
		}
		x.Parent().ReplaceChild(x.Parent(), x, link)
	}
	var b bytes.Buffer
	if marked.Renderer().Render(&b, source, doc) != nil {
		return template.HTML("<p>" + template.HTMLEscapeString(text) + "</p>")
	}
	return template.HTML(b.String())
}
