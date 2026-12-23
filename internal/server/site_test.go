package server

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

const iphone = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1"

// surf is a request as a browser makes it.
func surf(t *testing.T, method, url, cookie, body string, headers ...string) (int, string, http.Header) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	req.Header.Set("User-Agent", iphone)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data), res.Header
}

func invitation(t *testing.T, hub, by, body string) (token string) {
	t.Helper()
	_, text := ask(t, "POST", hub+"/api/invites", by+"@t.i", body)
	var i struct{ Link string }
	_ = json.Unmarshal([]byte(text), &i)
	_, token, _ = strings.Cut(i.Link, "#")
	if token == "" {
		t.Fatal(text)
	}
	return token
}

func TestEveryPageSaysWhatToDoNext(t *testing.T) {
	hub, _ := stand(t, false)
	next := regexp.MustCompile(`<(a|button)[^>]* class="btn|class="ways"`)
	for _, c := range []struct {
		path string
		code int
		says string
	}{
		{"/", 200, "Say “send this to"}, {"/join", 200, "R&lt;b&gt;&amp;D"}, {"/m/h-abcdefgh", 401, "baton phone"}, {"/nowhere", 404, "private or gone"}, {"/offline", 200, "No connection"},
	} {
		code, page, head := surf(t, "GET", hub.URL+c.path, "", "")
		if code != c.code || !strings.Contains(page, c.says) || !next.MatchString(page) {
			t.Errorf("%s: %d\n%s", c.path, code, page[strings.Index(page, "<main"):])
		}
		// Nothing on a page may run or load that is not Baton's own.
		if csp := head.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || strings.Contains(csp, "unsafe") {
			t.Error(c.path, csp)
		}
		if regexp.MustCompile(`<script>|<style|\sstyle=|\son[a-z]+=|\{\{|%!`).MatchString(page) {
			t.Error(c.path, "has something the browser will refuse, or an unfilled sentence")
		}
		if head.Get("Referrer-Policy") != "no-referrer" || head.Get("Cache-Control") != "no-store" {
			t.Error(c.path, head)
		}
	}
	_, page, _ := surf(t, "GET", hub.URL+"/join", "", "", "Accept-Language", "zh-CN,zh;q=0.9")
	if !strings.Contains(page, `lang="zh-Hans"`) || strings.Contains(page, "No password") {
		t.Error("not in Chinese:", page)
	}
	if code, text := ask(t, "GET", hub.URL+"/nowhere", "", ""); code != 404 || !strings.HasPrefix(text, "{") {
		t.Error("a program gets JSON:", code, text)
	}
	// What the pages load: fast the second time, because its name changes when it does.
	css := regexp.MustCompile(`/static/\w+/baton\.css`).FindString(page)
	code, text, head := surf(t, "GET", hub.URL+css, "", "")
	if code != 200 || !strings.Contains(head.Get("Cache-Control"), "immutable") || strings.Contains(text, "@S@") {
		t.Error(css, code, head)
	}
}

func TestAnInviteOpensInABrowser(t *testing.T) {
	hub, _ := stand(t, false)
	look := func(token, cookie string) (s seen) {
		t.Helper()
		_, text, _ := surf(t, "POST", hub.URL+"/api/look", cookie, `{"token":"`+token+`"}`)
		if err := json.Unmarshal([]byte(text), &s); err != nil {
			t.Fatal(text)
		}
		return s
	}
	token := invitation(t, hub.URL, "renyi", `{"user":"sam","name":"Sam O'Neil"}`)
	if s := look(token, ""); s.State != "open" || s.First != "Sam" || s.By != "Renyi" || s.Own || s.Here || len(s.People) != 3 || s.Left != "48 hours" {
		t.Errorf("%+v", s)
	}
	if s := look("nonsense", ""); s.State != "gone" || s.Name != "" || s.People != nil {
		t.Errorf("a stranger learns nothing: %+v", s)
	}
	code, text, head := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+token+`"}`)
	set := head.Get("Set-Cookie")
	if code != 200 || !strings.Contains(text, "/start") {
		t.Fatal(code, text)
	}
	for _, want := range []string{"HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(set, want) {
			t.Error("the cookie is not", want, set)
		}
	}
	cookie, _, _ := strings.Cut(set, ";")
	if s := look(token, ""); s.State != "used" || s.By != "Renyi" || s.Here {
		t.Errorf("%+v", s)
	}
	if s := look(token, cookie); !s.Here {
		t.Errorf("used by the one who looks: %+v", s)
	}
	if code, text, _ := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+token+`"}`); code != 403 || !strings.Contains(text, "used already") {
		t.Error(code, text)
	}
	// The one who came may add a device of their own, and nobody else's.
	if code, text, _ := surf(t, "POST", hub.URL+"/api/invites", cookie, `{"user":"sam","use":"open"}`, "Sec-Fetch-Site", "same-origin"); code != 200 || !strings.Contains(text, `"qr":"M`) {
		t.Error(code, text)
	}
	if code, text, _ := surf(t, "POST", hub.URL+"/api/invites", cookie, `{"user":"mallory"}`); code != 403 {
		t.Error(code, text)
	}
	// The team knows who brought them.
	if _, text := ask(t, "GET", hub.URL+"/api/team", "alex@t.i", ""); !strings.Contains(text, `"by":"renyi"`) {
		t.Error(text)
	}
	// Signing in again with an invite of one's own changes nothing about oneself.
	mine := invitation(t, hub.URL, "sam", `{"user":"sam"}`)
	if s := look(mine, ""); !s.Own || s.By != "Sam O'Neil" {
		t.Errorf("%+v", s)
	}
}

func TestOtherSitesCannotActForSomeone(t *testing.T) {
	hub, _ := stand(t, false)
	_, _, head := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+invitation(t, hub.URL, "renyi", `{"user":"renyi"}`)+`"}`)
	cookie, _, _ := strings.Cut(head.Get("Set-Cookie"), ";")
	form := []string{"Content-Type", "application/x-www-form-urlencoded"}
	for _, c := range []struct {
		path, body string
		headers    []string
	}{
		{"/team/invite", "name=Mallory", append(form, "Origin", "https://evil.example")},
		{"/team/invite", "name=Mallory", append(form, "Sec-Fetch-Site", "cross-site", "Origin", "https://t.example")},
		{"/api/invites", `{"user":"mallory"}`, []string{"Origin", "https://evil.example"}},
		{"/out", "", append(form, "Origin", "null")},
	} {
		if code, text, _ := surf(t, "POST", hub.URL+c.path, cookie, c.body, c.headers...); code != 403 {
			t.Error(c, code, text)
		}
	}
	code, page, _ := surf(t, "POST", hub.URL+"/team/invite", cookie, "name=Mei+Chen", append(form, "Sec-Fetch-Site", "same-origin")...)
	if code != 200 || !strings.Contains(page, "Send this to Mei") || !strings.Contains(page, "https://t.example/join#") {
		t.Error(code, page[strings.Index(page, "<main"):])
	}
	// A second Dana gets a username of their own.
	surf(t, "POST", hub.URL+"/team/invite", cookie, "name=Dana+Two", append(form, "Sec-Fetch-Site", "same-origin")...)
	users := ""
	for _, i := range hub.Config.Handler.(*Hub).state.Invites {
		users += i.User + " "
	}
	if !strings.Contains(users, "mei ") || !strings.Contains(users, "dana.two ") {
		t.Error(users)
	}
}

func TestWhatOthersWroteIsOnlyText(t *testing.T) {
	for in, not := range map[string]string{
		"<script>alert(1)</script>":           "<script",
		"<img src=x onerror=alert(1)>":        "<img",
		"![x](https://evil.example/pixel)":    "<img",
		"[go](javascript:alert(1))":           "javascript:",
		"[go](data:text/html,x)":              "data:",
		"<a href='https://x' style='a'>b</a>": "style",
	} {
		if out := string(markdown(in)); strings.Contains(out, not) {
			t.Errorf("%s became %s", in, out)
		}
	}
	if out := string(markdown("**b** `c` [x](https://ok.example)\n\n- one")); !strings.Contains(out, "<strong>b</strong>") || !strings.Contains(out, "<li>one</li>") || !strings.Contains(out, `<a href="https://ok.example">x</a>`) {
		t.Error(out)
	}
}

// phone is a browser as a push service sees it: it alone can read what comes.
type phone struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newPhone(endpoint string) (*phone, webpush.Subscription) {
	p := &phone{auth: make([]byte, 16)}
	p.key, _ = ecdh.P256().GenerateKey(rand.Reader)
	_, _ = rand.Read(p.auth)
	b := base64.RawURLEncoding.EncodeToString
	return p, webpush.Subscription{Endpoint: endpoint, Keys: webpush.Keys{P256dh: b(p.key.PublicKey().Bytes()), Auth: b(p.auth)}}
}

// open reads a message by RFC 8291.
func (p *phone) open(t *testing.T, body []byte) string {
	t.Helper()
	salt, id := body[:16], int(body[20])
	sender, err := ecdh.P256().NewPublicKey(body[21 : 21+id])
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := p.key.ECDH(sender)
	info := "WebPush: info\x00" + string(p.key.PublicKey().Bytes()) + string(sender.Bytes())
	ikm, _ := hkdf.Key(sha256.New, shared, p.auth, info, 32)
	key, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	text, err := gcm.Open(nil, nonce, body[21+id:], nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(text[:bytes.LastIndexByte(text, 2)])
}

func TestPhonesAreTold(t *testing.T) {
	hub, _ := stand(t, false)
	h := hub.Config.Handler.(*Hub)
	var bodies [][]byte
	var heads []http.Header
	answers := 201
	service := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		bodies, heads = append(bodies, data), append(heads, r.Header)
		w.WriteHeader(answers)
	}))
	defer service.Close()
	h.push.http, h.push.hosts = service.Client(), []string{strings.TrimPrefix(service.URL, "https://")}
	if h.push.key() == "" || h.push.key() != h.push.key() {
		t.Fatal("no key, or one that changes")
	}
	phone, sub := newPhone(service.URL + "/x")
	s := subscriber{Subscription: sub, User: "renyi", Lang: "zh", Device: "dev1"}
	h.push.saved.Subs = []subscriber{s}
	if err := h.push.deliver(context.Background(), s, h.push.note("zh", "Alex Kim 问你", "用哪家银行？", "/m/q-abcdefgh", "q-abcdefgh", 3)); err != nil {
		t.Fatal(err)
	}
	var n notification
	if err := json.Unmarshal([]byte(phone.open(t, bodies[0])), &n); err != nil || n.WebPush != 8030 || n.Badge != "3" || n.Notification.Navigate != "https://t.example/m/q-abcdefgh" || n.Notification.Title != "Alex Kim 问你" {
		t.Errorf("%v %+v", err, n)
	}
	// The service in between reads who sends, and nothing of what is said.
	if bytes.Contains(bodies[0], []byte("Alex")) || !strings.HasPrefix(heads[0].Get("Authorization"), "vapid ") || heads[0].Get("TTL") != "259200" {
		t.Error(heads[0])
	}
	// A browser that no longer wants them is not asked again.
	answers = 410
	if err := h.push.deliver(context.Background(), s, n); err == nil || len(h.push.of("renyi")) != 0 {
		t.Error("still there after 410", err)
	}
	for address, want := range map[string]bool{"https://web.push.apple.com/x": true, "https://fcm.googleapis.com/fcm/send/x": true, "https://evil.example/x": false, "http://fcm.googleapis.com/x": false, "https://fcm.googleapis.com.evil.example/x": false, "https://169.254.169.254/latest": false, "https://a@fcm.googleapis.com/": false, "https://fcm.googleapis.com:8443/": false} {
		if (&pusher{hosts: pushHosts}).allowed(address) != want {
			t.Error(address)
		}
	}
	// Removing the device ends its notifications.
	h.push.saved.Subs = []subscriber{s}
	if _, err := h.signOut(context.Background(), "renyi", "dev1"); err != nil {
		t.Log(err)
	}
	if len(h.push.of("renyi")) != 0 {
		t.Error("a removed device is still told")
	}
}

func TestALateInviteSaysWhoCanMakeANewOne(t *testing.T) {
	hub, _ := stand(t, false)
	h := hub.Config.Handler.(*Hub)
	token := invitation(t, hub.URL, "renyi", `{"user":"mei","name":"Mei Chen","role":"Research","knows":["users"]}`)
	h.mu.Lock()
	for i := range h.state.Invites {
		h.state.Invites[i].ExpiresAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	}
	h.mu.Unlock()
	if s := h.peek(httptest.NewRequest("POST", "/api/look", nil), token); s.State != "gone" || s.By != "Renyi" || s.Name != "" {
		t.Errorf("%+v", s)
	}
	if code, text, _ := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+token+`"}`); code != 403 {
		t.Error("a late invite opens nothing", code, text)
	}
	_, _, head := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+invitation(t, hub.URL, "renyi", `{"user":"renyi"}`)+`"}`)
	cookie, _, _ := strings.Cut(head.Get("Set-Cookie"), ";")
	if _, page, _ := surf(t, "GET", hub.URL+"/team", cookie, ""); !strings.Contains(page, "invite expired") {
		t.Error("the inviter does not learn that Mei never came")
	}
	// The new one is for the same person, with what was said about them.
	surf(t, "POST", hub.URL+"/team/invite", cookie, "name=Mei+Chen&user=mei", "Content-Type", "application/x-www-form-urlencoded", "Sec-Fetch-Site", "same-origin")
	h.mu.Lock()
	defer h.mu.Unlock()
	var mei []invite
	for _, i := range h.state.Invites {
		if i.User == "mei" {
			mei = append(mei, i)
		}
	}
	if len(mei) != 1 || expired(mei[0]) || mei[0].Role != "Research" || len(mei[0].Knows) != 1 {
		t.Errorf("%+v", mei)
	}
}

func TestOnlyRealPicturesAreShown(t *testing.T) {
	for data, want := range map[string]string{"\x89PNG\r\n\x1a\n....": "image/png", "\xff\xd8\xff\xe0": "image/jpeg", "<svg xmlns='http://www.w3.org/2000/svg'><script>1</script></svg>": "", "<html><script>1</script>": "", "hello": ""} {
		if got := picture([]byte(data)); got != want {
			t.Errorf("%q is %q", data, got)
		}
	}
}

// A sentence that names whoever invited stays hidden until a name is known, so that nobody ever reads "§".
func TestANameIsNeverMissingFromASentence(t *testing.T) {
	page, err := siteFiles.ReadFile("site/join.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range regexp.MustCompile(`<[a-z]+ [^>]*data-if="by"[^>]*>`).FindAllString(string(page), -1) {
		if !strings.Contains(tag, "hidden") {
			t.Errorf("%s shows before the name is known", tag)
		}
	}
	none := string(page)[strings.Index(string(page), `data-state="none"`):]
	if none = none[:strings.Index(none, `data-state="off"`)]; strings.Contains(none, "§") {
		t.Error("a link without its key cannot know who invited")
	}
}

func TestAnInviteCanBeTakenBack(t *testing.T) {
	hub, _ := stand(t, false)
	h := hub.Config.Handler.(*Hub)
	token := invitation(t, hub.URL, "renyi", `{"user":"mei","name":"Mei Chen"}`)
	if code, _ := ask(t, "DELETE", hub.URL+"/api/invites/mei", "alex@t.i", ""); code != 403 {
		t.Error("only an admin may", code)
	}
	if code, _ := ask(t, "GET", hub.URL+"/api/invites", "alex@t.i", ""); code != 403 {
		t.Error("only an admin sees who is invited", code)
	}
	if _, text := ask(t, "GET", hub.URL+"/api/invites", "renyi@t.i", ""); strings.TrimSpace(text) != `{"invites":[{"late":false,"name":"Mei Chen","user":"mei"}]}` {
		t.Error("who is invited, and nothing that opens the invite:", text)
	}
	if code, text := ask(t, "DELETE", hub.URL+"/api/invites/mei", "renyi@t.i", ""); code != 200 || !strings.Contains(text, "Mei Chen") {
		t.Error(code, text)
	}
	if s := h.peek(httptest.NewRequest("POST", "/api/look", nil), token); s.State != "gone" || s.Name != "" {
		t.Errorf("the link still says %+v", s)
	}
	if code, text, _ := surf(t, "POST", hub.URL+"/in", "", `{"token":"`+token+`"}`); code != 403 {
		t.Error("the link still works", code, text)
	}
	// It is for invites only. People who are in are removed another way.
	if code, _ := ask(t, "DELETE", hub.URL+"/api/invites/alex", "renyi@t.i", ""); code != 404 {
		t.Error(code)
	}
}

func TestATeamIsCalledATeamOnce(t *testing.T) {
	for name, want := range map[string]string{"Harbor": "the Harbor team", "My team": "My team", "The Lab": "The Lab", "设计组": "设计组"} {
		if v := (&view{Team: name, Lang: "en"}); v.TheTeam() != want {
			t.Errorf("%q", v.TheTeam())
		}
	}
}
