package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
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
	"github.com/yuin/goldmark/parser"
	gmtext "github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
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
	says   []string // what the program in the browser can say
	mark   string   // a fingerprint of all of it, so that browsers may keep each file for good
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
		"t": fmt.Sprintf, "ago": fmt.Sprint, "left": fmt.Sprint, "asset": s.asset,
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
	for said := range chinese {
		if quoted := "'" + strings.ReplaceAll(said, "'", `\'`) + "'"; bytes.Contains(files["app.js"], []byte(quoted)) || bytes.Contains(files["site.js"], []byte(quoted)) || bytes.Contains(files["pictures.js"], []byte(quoted)) {
			s.says = append(s.says, said)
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
	Title                  string
	Phone                  bool
	OS                     string // whose look the page has
	Desk                   bool   // in the app on a computer
	WeChat                 bool   // its own browser shares no sign-in with the phone's
	Push                   string // the key a browser needs to ask for notifications
	Data                   any
	people                 []client.Member // whom this person knows
	numbers                map[string]int  // see number
}

func (v *view) say(s string, args ...any) string { return translate(v.Lang, s, args...) }

// nobody is the number of who is not here, or not known to who looks.
const nobody = -1

// Number says which face and colour a person has. It is the same for everyone who looks.
func (v *view) number(user string) int {
	if slices.ContainsFunc(v.people, func(m client.Member) bool { return m.User == user }) {
		return v.numbers[user]
	}
	return nobody
}

// named is what to call somebody.
func (v *view) named(user string) string {
	if user == "" {
		return v.say("Someone outside Baton")
	}
	if i := slices.IndexFunc(v.people, func(m client.Member) bool { return m.User == user }); i >= 0 {
		return v.people[i].Name
	}
	return user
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

// tries are things to say to one's AI, with a real teammate in them.
func (v *view) tries() []string {
	m := v.mate()
	if m == nil {
		return []string{v.say("Who do I know here?")}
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
	return []string{v.say("Send this to %s.", name), firstOf(ask, v.say("Ask %s what is still open.", name)), v.say("What are my projects about?")}
}

// firstName is what people say, in a language that puts it first.
func firstName(name string) string { return firstOf(append(strings.Fields(name), name)...) }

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
	return t.Format("Jan 2")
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

// system is what the page should feel like. The conversations find out by themselves (site.js).
func system(agent string) string {
	for _, x := range [][2]string{{"iPhone", "ios"}, {"iPad", "ios"}, {"Android", "android"}, {"Mac OS X", "mac"}} {
		if strings.Contains(agent, x[0]) {
			return x[1]
		}
	}
	return "win"
}

var phoneAgent = regexp.MustCompile(`iPhone|iPad|Android|Mobile`)

func (h *Hub) view(r *http.Request, me *client.Member) *view {
	var people []client.Member
	if me != nil {
		people = h.circle(me.User).Members
	}
	numbers := h.numbers()
	h.mu.Lock()
	defer h.mu.Unlock()
	path := "/"
	if r.Method == "GET" {
		path = r.URL.RequestURI()
	}
	return &view{
		OS: system(r.UserAgent()), Lang: language(r), Name: "Baton", Team: h.state.Team, Home: h.o.PublicURL, Me: me, Path: path, Phone: phoneAgent.MatchString(r.UserAgent()), WeChat: strings.Contains(r.UserAgent(), "MicroMessenger"), Desk: strings.Contains(r.UserAgent(), "BatonDesk"),
		Push: h.push.key(), people: people, numbers: numbers,
	}
}

func (h *Hub) render(w http.ResponseWriter, status int, name string, v *view) error {
	page, err := h.site.pages.Clone()
	if err != nil {
		return err
	}
	page.Funcs(template.FuncMap{"t": v.say, "ago": v.ago, "left": v.left})
	var b bytes.Buffer
	if err := page.ExecuteTemplate(&b, name, v); err != nil {
		return err
	}
	out := b.Bytes()
	if v.Lang == "zh" && name != "app" { // which has messages in it, and they stay as written
		out = spaced.ReplaceAll(out, []byte("$1"))
	}
	head := w.Header()
	head.Set("Content-Type", "text/html; charset=utf-8")
	head.Set("Cache-Control", "no-store")
	head.Set("Content-Language", v.Lang)
	head.Set("Referrer-Policy", "no-referrer")
	head.Set("X-Content-Type-Options", "nosniff")
	head.Set("X-Frame-Options", "DENY")
	head.Set("X-Robots-Tag", "noindex")
	reach := "'self'"
	if name == "line" { // line.js asks how far these are
		reach += " https://*.amazonaws.com https://*.aliyuncs.com https://*.myqcloud.com"
	}
	head.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; font-src 'self'; img-src 'self' blob: data:; connect-src "+reach+"; manifest-src 'self'; worker-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_, _ = w.Write(out)
	return nil
}

// spaced is the space between two sentences, which Chinese does not have.
var spaced = regexp.MustCompile(`([，。？！：；]) +`)

// wantsPage is true for a person with a browser, not for a program.
func wantsPage(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html") && !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/jmap") && !strings.HasPrefix(r.URL.Path, "/dl/")
}

type trouble struct {
	Status          int
	Title, Text     string
	Again, SignedIn bool
}

// sorry is a refusal as a page. It always says what to do next.
func (h *Hub) sorry(w http.ResponseWriter, r *http.Request, no *refusal) {
	status := no.status
	me, _, _ := h.browser(r)
	v := h.view(r, me)
	d := trouble{Status: status, Title: v.say("That did not work"), Text: v.say(no.format, no.args...), SignedIn: me != nil}
	switch {
	case status == 404:
		d.Title, d.Text = v.say("This page is private or gone."), v.say("Only the people it was sent to can open it. Ask whoever gave you the address to send it to you with Baton.")
	case status == 401:
		_ = h.render(w, 401, "welcome", h.stranger(v, r))
		return
	case status >= 500:
		d.Title, d.Text, d.Again = v.say("Baton is catching its breath"), v.say("The server is starting or has a problem. Your messages are safe. This page tries again by itself."), true
	}
	v.Title, v.Data = d.Title, d
	if err := h.render(w, status, "trouble", v); err != nil {
		http.Error(w, d.Text, status)
	}
}

// ---- Who is looking ---------------------------------------------------------------

// browser finds the member whose cookie this is.
func (h *Hub) browser(r *http.Request) (*client.Member, string, error) {
	auth := ""
	if c, err := r.Cookie(cookieName); err == nil {
		auth = "Basic " + login64(c.Value)
	} else if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/m/") {
		auth = h.passes.auth(r)
	}
	if auth == "" {
		return nil, "", refuse(401, "Not signed in.")
	}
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
// locks out an address that brings a wrong password too often. What a page
// sends goes through the same gate as what a program does.
type asking struct {
	h        *Hub
	user, ip string
}

func (a asking) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Forwarded-For", a.ip)
	if asksMail(r) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body.Close()
		body, no, err := a.h.gate(r.Context(), a.user, r.Header.Get("Authorization"), body)
		if err != nil {
			return nil, err
		}
		if no != nil {
			return &http.Response{StatusCode: 200, Status: "200 OK", Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(no.answered())), Request: r}, nil
		}
		r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
		r.GetBody = nil
	}
	return http.DefaultTransport.RoundTrip(r)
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
		URL: h.o.StalwartURL, Pages: h.o.PublicURL, HTTP: &http.Client{Transport: asking{h, user, ip}, CheckRedirect: jmap.NoRedirects},
		User: user, Address: address, Password: password, Team: func() *client.Team { return h.circle(user) },
		Past: func(ctx context.Context) ([]*wire.Msg, error) { return h.past(ctx, user) },
		Kept: func(ctx context.Context, m *wire.Msg, f wire.File) ([]byte, error) {
			return h.kept(ctx, user, m.EID, f.BlobID)
		},
		Begins: func(r client.Room) error { return h.begin(user, r) },
		Claim:  func(id, holder string, back bool) error { return h.claim(user, id, holder, back) },
	}
	v := &visit{client.Visiting(c), user, time.Now()}
	h.visits[key] = v
	return v.Baton, nil
}

// ---- Addresses --------------------------------------------------------------------

func isPage(p string) bool {
	switch p {
	case "/", "/join", "/in", "/out", "/lang", "/start", "/projects", "/arrivals", "/team", "/team/me", "/search", "/events", "/push", "/sw.js", "/app.webmanifest", "/favicon.ico", "/offline", "/line":
		return true
	}
	return strings.HasPrefix(p, "/p/") || strings.HasPrefix(p, "/c/") || strings.HasPrefix(p, "/m/") || strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/team/devices/") || strings.HasPrefix(p, "/team/invites/")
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
	case p == "/line":
		v := h.view(r, nil)
		v.Title = v.say("How good is the line?")
		return h.render(w, 200, "line", v)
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
		v.Title = v.say("Talk on Baton")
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
	if route == "GET /" && !v.Desk { // the app on a computer has its own, and writes none down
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
	v.Title = "Baton"
	v.Me = nil
	v.Data = map[string]any{"Out": out}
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
	var b struct{ Token, Name string }
	if json.NewDecoder(r.Body).Decode(&b) != nil || b.Token == "" {
		return refuse(400, "That is not the JSON this expects.")
	}
	// One comes to the conversation with whoever invited them. Connecting an AI is what the page with
	// it offers, for whoever has one. Only a link that was sent to a computer for that leads there.
	next := func(user string, i *invite, new bool) (string, error) {
		if i != nil && new {
			return h.leads(*i), nil
		}
		if i == nil || i.Use != "computer" {
			return "/", nil
		}
		have, err := h.computers(r.Context(), user)
		if err != nil || len(have) > 0 {
			return "/", err
		}
		return "/start", nil
	}
	i, _ := h.look(b.Token)
	// Someone who is here already keeps the invite for the device that needs it.
	if i != nil && !expired(*i) && v.Me != nil && i.User == v.Me.User {
		to, err := next(i.User, i, false)
		if err == nil {
			answer(w, 200, map[string]string{"next": to})
		}
		return err
	}
	if i != nil && !expired(*i) && v.Me != nil && i.open() {
		to := "/" // one's own link stays for whom it is for
		if i.By != v.Me.User {
			if err := h.accept(b.Token, v.Me); err != nil {
				return err
			}
			to = h.leads(*i)
		}
		answer(w, 200, map[string]string{"next": to})
		return nil
	}
	new := i != nil && h.is(i.User) == nil
	j, err := h.join(r.Context(), b.Token, browserName(r.UserAgent()), b.Name)
	if err != nil {
		return err
	}
	to, err := next(j["user"], i, new)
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
	By    string `json:"by,omitempty"`
	// The person is here already: this adds a device.
	Own bool `json:"own,omitempty"`
	// It is for whoever has it, and they say who they are.
	Ask    bool   `json:"ask,omitempty"`
	Here   bool   `json:"here,omitempty"` // and signed in, in this browser
	Mine   bool   `json:"mine,omitempty"` // whoever made it looks at it
	Left   string `json:"left,omitempty"`
	Keeper string `json:"keeper,omitempty"` // who runs this server
}

// peek answers POST /api/look. It needs no login: the token is the key.
func (h *Hub) peek(r *http.Request, token string) seen {
	me, _, _ := h.browser(r)
	v := h.view(r, me)
	i, used := h.look(token)
	if i == nil {
		if used != nil {
			return seen{State: "used", By: h.called(used.By), Here: me != nil && me.User == used.User}
		}
		return seen{State: "gone", Here: me != nil}
	}
	if expired(*i) {
		return seen{State: "gone", By: h.called(i.By), Here: me != nil}
	}
	s := seen{State: "open", Name: i.Name, By: h.called(i.By), Left: v.left(i.ExpiresAt), Own: h.is(i.User) != nil, Keeper: h.keeper(), Here: me != nil && me.User == i.User}
	if i.open() {
		s.Ask, s.Own, s.Here = me == nil, false, me != nil
		s.Mine = me != nil && me.User == i.By
	}
	return s
}

func (v *view) name(user string) string {
	if user == "" {
		return ""
	}
	return v.named(user)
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
		"name": "Baton", "short_name": "Baton", "description": v.say("Write to each other and hand work over."), "id": "/", "start_url": start, "scope": "/", "display": "standalone",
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
		d := map[string]any{"Computers": have, "First": len(have) == 0, "Try": v.tries()}
		// To add one more, the page waits for more than there were.
		if had, _ := strconv.Atoi(r.URL.Query().Get("more")); len(have) > had {
			newest := slices.MaxFunc(have, func(a, b client.Device) int { return strings.Compare(a.CreatedAt, b.CreatedAt) })
			d["Done"], d["New"] = true, newest.Name
		}
		v.Title, v.Data = v.say("Connect your computer"), d
		return h.render(w, 200, "start", v)
	case "GET /projects", "GET /search": // where things were before
		return back("/")
	case "GET /team/me", "GET /out":
		return back("/team")
	case "GET /team":
		if r.Header.Get("Baton-Part") != "" { // the conversations show it as one of their pages
			return h.teamPage(w, r, v)
		}
	case "POST /out":
		// Ends this browser's access, not only its cookie.
		http.SetCookie(w, h.cookie("", -time.Second))
		// What was written and not sent. A worker that asks has done it, and could not finish if it went too (sw.js)
		if r.Header.Get("Baton-Kept") == "" {
			w.Header().Set("Clear-Site-Data", `"storage"`)
		}
		if id := thisDevice(r); id != "" {
			if _, err := h.signOut(ctx, me.User, id); err != nil {
				return err
			}
		}
		return back("/")
	case "GET /arrivals":
		return h.arrivalsOf(w, r)
	case "GET /events":
		return h.events(w, r, v, b)
	case "POST /push", "DELETE /push":
		return h.subscribe(w, r, v, auth)
	case "POST /team/me":
		knows := strings.FieldsFunc(field(r, "knows"), func(c rune) bool { return c == ',' || c == '，' || c == '、' })
		name, role := field(r, "name"), field(r, "role")
		if err := h.edit(me, &name, &role, &knows); err != nil {
			return err
		}
		return back("/team")
	}
	if id, ok := strings.CutPrefix(route, "POST /team/devices/"); ok {
		if _, err := h.signOut(ctx, me.User, id); err != nil {
			return err
		}
		return back("/team")
	}
	if user, ok := strings.CutPrefix(route, "POST /team/invites/"); ok {
		if _, err := h.cancel(me, user); err != nil {
			return err
		}
		return back("/team")
	}
	if !strings.HasPrefix(route, "GET ") {
		return refuse(404, "Not found.")
	}
	if name, ok := strings.CutPrefix(route, "GET /p/"); ok { // from before projects were conversations
		return back(place("p/" + wire.Slug(name)))
	}
	if path := strings.Split(route, "/"); len(path) == 4 && path[1] == "m" {
		board, err := h.board(ctx, b)
		if err != nil {
			return err
		}
		return h.file(w, r, b, board, path[2], path[3])
	}
	return h.app(w, r, v, b)
}

// picture is the type of a picture that is safe to show. It goes by what the file holds, not by its name.
func picture(data []byte) string {
	if kind := http.DetectContentType(data); slices.Contains([]string{"image/png", "image/jpeg", "image/gif", "image/webp"}, kind) {
		return kind
	}
	return ""
}

// written are the files that hold nothing but text, as an AI hands them on. A page is not
// among them: what counts is how it looks, and a browser shows that.
var written = strings.Fields(".md .markdown .txt .log .csv .tsv .patch .diff .json .yaml .yml .toml .ini .conf .xml .css .js .mjs .ts .tsx .jsx .go .py .rb .rs .java .kt .swift .c .h .cpp .cs .php .sh .ps1 .sql")

// readable is true for a file that a page can show as it is. Longer ones are for a program that is made for them.
func readable(f wire.File) bool {
	return f.Size <= 300<<10 && slices.Contains(written, strings.ToLower(path.Ext(f.Name)))
}

// file sends what came with a message. It is a download, for it may be a page with scripts in it. Only pictures can be shown.
func (h *Hub) file(w http.ResponseWriter, r *http.Request, b *client.Baton, board *client.Board, id, which string) error {
	m := board.ByID[id]
	n, err := strconv.Atoi(which)
	if m == nil || err != nil || n < 0 || n >= len(m.Files) || board.TakenBack(m.Env.ID) != nil {
		return refuse(404, "Not found.")
	}
	head := w.Header()
	key, q := pictureKey(m.From, m.Env.ID, n), r.URL.Query()
	show := func(data []byte, kind string) error {
		head.Set("Content-Type", kind)
		head.Set("Content-Security-Policy", "sandbox; default-src 'none'")
		head.Set("X-Content-Type-Options", "nosniff")
		head.Set("Cache-Control", "private, max-age=3600")
		h.piece(w, r, data)
		return nil
	}
	if q.Has("small") {
		if data, kind := h.pics.small(key); kind != "" {
			return show(data, kind)
		}
	}
	data, err := b.File(r.Context(), m, m.Files[n])
	if err != nil {
		return err
	}
	kind := picture(data)
	if kind != "" && isPicture(m.Files[n].Name, len(data)) {
		h.pics.keep(key, data)
	}
	if kind != "" && q.Has("small") {
		if small, as := h.pics.small(key); as != "" {
			data, kind = small, as
		}
		return show(data, kind)
	}
	if kind != "" && q.Has("look") {
		return show(data, kind)
	}
	if r.URL.Query().Has("text") {
		if !readable(m.Files[n]) || !utf8.Valid(data) {
			return refuse(415, "This file cannot be shown here.")
		}
		out := map[string]string{"x": string(data)}
		if e := strings.ToLower(path.Ext(m.Files[n].Name)); e == ".md" || e == ".markdown" {
			out["h"] = string(markdown(string(data)))
		} else if e == ".csv" || e == ".tsv" {
			out["h"] = table(data, map[bool]rune{true: ',', false: '\t'}[e == ".csv"])
		}
		answer(w, 200, out)
		return nil
	}
	head.Set("Content-Type", "application/octet-stream")
	head.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(strings.ReplaceAll(m.Files[n].Name, "\\", "/"))}))
	head.Set("Content-Security-Policy", "sandbox")
	head.Set("X-Content-Type-Options", "nosniff")
	head.Set("Cache-Control", "private, no-store")
	h.piece(w, r, data)
	return nil
}

// piece sends a file, or what a page still lacks of it after its connection broke.
func (h *Hub) piece(w http.ResponseWriter, r *http.Request, data []byte) {
	w.Header().Set("ETag", `"`+sha(string(data))[:32]+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// table is a file with values in rows as people read it, or "" when it is none.
func table(data []byte, comma rune) string {
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	r.Comma, r.FieldsPerRecord, r.LazyQuotes = comma, -1, true
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 || len(rows) > 2000 {
		return ""
	}
	var b strings.Builder
	for n, row := range rows {
		tag := map[bool]string{true: "th", false: "td"}[n == 0]
		b.WriteString("<tr>")
		for _, x := range row {
			b.WriteString("<" + tag + ">" + html.EscapeString(x) + "</" + tag + ">")
		}
		b.WriteString("</tr>")
	}
	return "<table>" + b.String() + "</table>"
}

type teamView struct {
	People  []personView
	Devices []deviceView
	Invites []openInvite
	Local   string // why others cannot come yet
	Leaving string // what signing out here means
}
type personView struct {
	client.Member
	Mine  bool
	About string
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

func (h *Hub) teamPage(w http.ResponseWriter, r *http.Request, v *view) error {
	d := &teamView{}
	if client.IsLoopback(h.o.PublicURL) {
		d.Local = onlyHere
	}
	d.People = each(v.people, func(m client.Member) personView {
		return personView{m, m.User == v.Me.User, wire.Join(" · ", m.Role, strings.Join(m.Knows, v.say(", ")))}
	})
	all, err := h.mail.devices(r.Context(), v.Me.User, h.o.Domain)
	if err != nil {
		return err
	}
	this := thisDevice(r)
	for _, x := range all {
		label, web := strings.CutSuffix(x.Name, browserMark)
		if program, system, ok := strings.Cut(label, " on "); web && ok {
			label = v.say("%s on %s", program, system)
		}
		d.Devices = append(d.Devices, deviceView{x, label, web, x.ID == this})
	}
	d.Invites = h.pending(v.Me)
	d.Leaving = v.say("Sign out here?")
	if len(d.Devices) == 1 && d.Devices[0].This {
		d.Leaving = v.say("You are signed in nowhere else. To come back you need the computer that runs the server. Sign out?")
		if name := h.keeper(); !v.Me.Admin && name != "" {
			d.Leaving = v.say("You are signed in nowhere else. To come back you need a new link from %s. Sign out?", name)
		} else if who := each(slices.DeleteFunc(slices.Clone(v.people), func(m client.Member) bool { return !m.Admin || m.User == v.Me.User }), func(m client.Member) string { return m.Name }); len(who) > 0 {
			d.Leaving = v.say("You are signed in nowhere else. To come back you need a new link from %s. Sign out?", strings.Join(who, v.say(" or ")))
		}
	}
	v.Data = d
	return h.render(w, 200, "team", v)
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
	return say("%s invites you to Baton. We write to each other there, and our AI tools hand each other work.", by) + "\n" + link
}

// arrivalsOf tells the page that waits for a computer that one came.
func (h *Hub) arrivalsOf(w http.ResponseWriter, r *http.Request) error {
	h.mu.Lock()
	arrived := h.arrived
	h.mu.Unlock()
	select {
	case <-arrived:
	case <-r.Context().Done():
	case <-time.After(25 * time.Second):
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Hub) problem(w http.ResponseWriter, r *http.Request, err error) {
	var no *refusal
	if !errors.As(err, &no) {
		if r.Context().Err() == nil {
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		}
		no = refuse(500, "Something went wrong on the server.").(*refusal)
	}
	if wantsPage(r) {
		h.sorry(w, r, no)
		return
	}
	message := no.message
	if _, err := r.Cookie(cookieName); err == nil || r.Header.Get("Origin") != "" { // a page asks, and shows it to a person
		message = translate(language(r), no.format, no.args...)
	}
	answer(w, no.status, map[string]string{"error": message})
}

// ---- Text that people and their AI wrote ------------------------------------------------

// A tag is no more than text here: whoever writes about List<String> means that.
var marked = goldmark.New(goldmark.WithExtensions(extension.GFM), goldmark.WithParser(parser.NewParser(
	parser.WithBlockParsers(slices.DeleteFunc(parser.DefaultBlockParsers(), func(p util.PrioritizedValue) bool { return p.Priority == 900 })...),
	parser.WithInlineParsers(slices.DeleteFunc(parser.DefaultInlineParsers(), func(p util.PrioritizedValue) bool { return p.Priority == 400 })...),
	parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
)))

// markdown shows it as a page would. HTML in it is text, and a picture
// becomes a link: loading one would tell its server who reads this.
func markdown(text string) template.HTML {
	// Markdown asks for a space beside **bold** that ends or begins with a mark such as "？",
	// and Chinese has none there. An invisible letter in between does as well.
	text = tightEnd.ReplaceAllString(tightStart.ReplaceAllString(text, "$1$2\u200b$3"), "$1\u200b$2$3")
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
	return template.HTML(strings.ReplaceAll(b.String(), "\u200b", ""))
}

var (
	tightStart = regexp.MustCompile(`([\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}])(\*{1,3}|~~)([^\P{P}*]|[^\P{S}~])`)
	tightEnd   = regexp.MustCompile(`([^\P{P}*]|[^\P{S}~])(\*{1,3}|~~)([\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}])`)
)
