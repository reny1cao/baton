package server

import (
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/wire"
)

// TestDemo is not a test. It is a team with a day's work in it, to look at the
// pages and at the app in the menu bar without a server. Everything is made up.
//
//	BATON_DEMO=7999 go test -timeout 0 -run TestDemo ./internal/server
//
// Then http://localhost:7999 is that day, signed in as Renyi. /demo/clear leaves
// nothing waiting, /demo/one a single thing, /demo/more brings a new question,
// and /demo/day is where it starts.
func TestDemo(t *testing.T) {
	port := os.Getenv("BATON_DEMO")
	if port == "" {
		t.Skip("BATON_DEMO is not set")
	}
	s, h, hub := harbor(t)
	h.o.PublicURL = "http://localhost:" + port
	h.state.Members = append(h.state.Members, client.Member{User: "mei", Name: "Mei Chen", JoinedAt: h.state.Members[0].JoinedAt})
	s.boxes["mei"] = &postbox{}
	n := 0
	send := func(old time.Duration, e wire.Envelope) {
		n++
		s.deliver(e)
		s.mu.Lock()
		defer s.mu.Unlock()
		at := time.Now().Add(-old).UTC().Format(time.RFC3339)
		for _, box := range s.boxes {
			for _, p := range box.mail[max(0, len(box.mail)-1):] {
				if p.from == e.From && p.at > at {
					p.at = at
				}
			}
		}
	}
	zh := os.Getenv("BATON_DEMO_LANG") != "en"
	say := func(chinese, english string) string {
		if zh {
			return chinese
		}
		return english
	}
	id := func(kind string) string { return fmt.Sprintf("%s-demo%04d", kind, 2000+n) }
	me := []string{"renyi"}
	question := func() {
		send(50*time.Hour, wire.Envelope{ID: id("q"), Kind: wire.Question, From: "dana", To: me, Project: "login", Body: say("登录页要让人保持登录 30 天，还是每次都问？", "Should the login page keep people signed in for 30 days, or ask each time?"),
			Packet: &wire.Packet{Context: say("银行客户的安全部门倾向每次都问，但测试时一半的人忘了密码。", "The bank's security team would rather ask each time, but half of the people forgot their password in our test.")}})
	}
	day := func() {
		question()
		send(20*time.Hour, wire.Envelope{ID: id("h"), Kind: wire.Handoff, From: "alex", To: me, Project: "checkout", Repo: &wire.Repo{Remote: "https://github.com/harbor/shop", Branch: "retry-queue"},
			Packet: &wire.Packet{Title: say("支付重试的后半部分", "Payment retries, second half"), Intent: say("扣款失败后自动再试，但绝不能重复扣款。", "Try a failed card payment again, and never charge twice."),
				Context: say("前半部分在分支 retry-queue 上，队列已经能跑，还差次数上限。", "The first half is on the branch retry-queue. The queue runs, the limit is missing."),
				Stops:   []wire.Stop{{Stop: say("Dana 同意之前不要合并。", "Do not merge before Dana has agreed.")}}, NextSteps: []string{say("加上最多 3 次的上限", "Add a limit of 3 tries"), say("跑一遍压力测试", "Run the load test")}}})
		task := id("t")
		send(26*time.Hour, wire.Envelope{ID: id("a"), Kind: wire.Assign, From: "renyi", To: []string{"mei"}, Project: "launch", Tasks: []wire.Task{{ID: task, Title: say("落地页", "Landing page"), Owner: "mei", Reviewer: "renyi", Acceptance: say("手机和电脑上都能看", "Works on a phone and on a computer")}}})
		send(3*time.Hour, wire.Envelope{ID: id("u"), Kind: wire.TaskUpdate, From: "mei", To: me, Project: "launch", Re: task, Thread: id("a"), Status: "ready_for_review", Body: say("做完了，手机和电脑都看过。标题还想听听你的意见。", "Done, and looked at on a phone and a computer. I would like your view on the headline.")})
		send(5*time.Hour, wire.Envelope{ID: id("s"), Kind: wire.Share, From: "alex", To: []string{"renyi", "dana", "mei"}, Project: "checkout", Share: &wire.ShareInfo{Type: "research"}, Packet: &wire.Packet{Title: say("三家支付通道的对比", "Three payment providers compared")}})
		send(30*time.Hour, wire.Envelope{ID: id("q"), Kind: wire.Question, From: "renyi", To: []string{"alex"}, Body: say("沙盒环境的密钥什么时候到期？", "When does the sandbox key expire?")})
	}
	wipe := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for user, box := range s.boxes {
			for _, p := range box.mail {
				s.touch(user, p)
			}
			box.mail = nil
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		clear(h.visits)
	}
	day()
	cookie := signedIn(t, hub, "renyi")
	s.logins = append(s.logins, device{"mac", devicePrefix + "Renyi's MacBook Air", "renyi", "mac", h.state.Members[0].JoinedAt})
	t.Log(http.ListenAndServe("127.0.0.1:"+port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/demo/clear":
			wipe()
		case "/demo/one":
			wipe()
			question()
		case "/demo/day":
			wipe()
			day()
		case "/demo/more":
			send(0, wire.Envelope{ID: id("q"), Kind: wire.Question, From: "alex", To: me, Body: say("今天下午能上线吗？", "Can we go live this afternoon?")})
		case "/demo/cookie":
			fmt.Fprint(w, cookie)
		default:
			if _, err := r.Cookie(cookieName); err != nil && r.Header.Get("Authorization") == "" {
				r.Header.Add("Cookie", cookie)
			}
			h.ServeHTTP(w, r)
		}
	})))
}
