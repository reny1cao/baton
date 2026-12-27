package server

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/wire"
)

// TestDemo is not a test. It is a few people with a day's work, to look at the
// conversations without a server. Everything in it is made up.
//
//	BATON_DEMO=7999 go test -timeout 0 -run TestDemo ./internal/server
//
// BATON_DEMO_ENGLISH=1 has it in English. BATON_DEMO_MANY=1 brings so many projects
// that the list has to be scrolled.
//
// Then http://localhost:7999/demo/as/lin is that day, as Lin sees it, and the same
// goes for dana, alex and mei. /demo/more brings a new question from Alex.
func TestDemo(t *testing.T) {
	port := os.Getenv("BATON_DEMO")
	if port == "" {
		t.Skip("BATON_DEMO is not set")
	}
	say := func(x string) string {
		if to := english[x]; to != "" && os.Getenv("BATON_DEMO_ENGLISH") != "" {
			return to
		}
		return x
	}
	s, h, hub := harbor(t)
	h.o.PublicURL = "http://localhost:" + port
	since := h.state.Members[0].JoinedAt
	h.state.Team = say("海港")
	h.state.Members = []client.Member{{User: "dana", Name: "Dana", Role: say("产品"), JoinedAt: since}, {User: "alex", Name: "Alex", Role: say("后端"), Knows: []string{say("支付")}, JoinedAt: since}, {User: "mei", Name: "Mei", Role: say("设计"), JoinedAt: since}, {User: "lin", Name: say("林一"), Admin: true, JoinedAt: since}}
	s.boxes["mei"], s.boxes["lin"] = &postbox{}, &postbox{}

	acquainted(h, "p/jie-zhang", "p/guan-wang")
	h.state.Rooms[1].Name, h.state.Rooms[2].Name = say("结账改版"), say("官网首页")

	names := map[string]string{"dana": "Dana", "alex": "Alex", "mei": "Mei", "lin": say("林一")}
	pay, web := "p/jie-zhang", "p/guan-wang"
	who := map[string][]string{pay: {"dana", "alex", "mei", "lin"}, web: {"dana", "alex", "mei", "lin"}}
	type said struct {
		id, c, f, at, x string
		ai, open        bool // open: Lin has not seen it
		re              string
		to              []string
		files           []string
	}
	clock := func(at string) time.Time { // "1 15:04" is yesterday, "0 9:30" today, with the day ending now
		day, hm, _ := strings.Cut(at, " ")
		x, _ := time.Parse("15:04", hm)
		end, _ := time.Parse("15:04", "17:40")
		return time.Now().Add(x.Sub(end) - map[string]time.Duration{"1": 24 * time.Hour, "2": 48 * time.Hour}[day])
	}
	shot, _ := os.ReadFile("testdata/" + say("empty.png"))
	put := func(m said, e wire.Envelope) {
		m.x, m.files = say(m.x), each(m.files, say)
		e.ID, e.From, e.Body, e.Re, e.Mentions, e.Quote = m.id, m.f, m.x, m.re, m.to, m.re != ""
		if e.Kind == "" {
			e.Kind = wire.Note
		}
		if m.ai {
			e.Origin = &wire.Origin{Client: "claude-code"}
		}
		switch {
		case who[m.c] != nil:
			e.In, e.Project = wire.Everyone, m.c[2:]
			for _, u := range who[m.c] {
				if u != m.f {
					if e.Kind == wire.Handoff {
						e.Cc = append(e.Cc, u)
					} else {
						e.To = append(e.To, u)
					}
				}
			}
		default:
			if e.To = []string{m.c}; m.f != "lin" {
				e.To = []string{"lin"}
			}
		}
		s.deliver(e)
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, box := range s.boxes {
			for _, p := range box.mail {
				if !strings.Contains(p.data, `"id":"`+m.id+`"`) {
					continue
				}
				if m.at != "" {
					p.at = clock(m.at).UTC().Format(time.RFC3339)
				}
				p.keywords["$seen"] = m.at != "" && !m.open
				p.keywords["baton-heard"] = m.at != "" // what comes later rings
				for _, name := range m.files {
					data := []byte(strings.Repeat("x", 12000+len(name)*900))
					switch {
					case strings.HasSuffix(name, ".png"):
						data = shot
					case strings.HasSuffix(name, ".md"):
						data = []byte(say("# 导出报表，做到这里\n\n按月筛选好了，在 `orders/export.go`。\n\n## 试过\n\n| 行数 | 结果 |\n|---|---|\n| 1,000 | 2 秒 |\n| 10,000 | 28 秒 |\n| 12,400 | 超时 |\n\n## 没定\n\n- 金额含不含运费，**等 Dana 定**\n- 分批以后，要不要合成一个文件\n"))
					case strings.HasSuffix(name, ".patch"):
						data = []byte("diff --git a/orders/export.go b/orders/export.go\n@@ -41,6 +41,9 @@ func Export(w io.Writer, month time.Month) error {\n \trows, err := db.Query(byMonth, month)\n \tif err != nil {\n \t\treturn err\n \t}\n+\tif rows.Len() > 10_000 {\n+\t\treturn errTooMany // in parts\n+\t}\n \treturn write(w, rows)\n")
					}
					s.blobs[name] = data
					p.files = append(p.files, obj{"type": "application/octet-stream", "name": name, "disposition": "attachment", "blobId": name, "size": len(data)})
				}
			}
		}
	}
	put(said{id: "n-openweb00", c: web, f: "dana", at: "2 9:00"}, wire.Envelope{Opens: &wire.Opening{Name: say("官网首页")}})
	put(said{id: "n-openpay00", c: pay, f: "dana", at: "2 9:20"}, wire.Envelope{Opens: &wire.Opening{Name: say("结账改版")}})
	for _, m := range []said{
		{id: "n-day00001", c: pay, f: "dana", at: "1 16:20", x: "这周把新的结账页放上去。目标：少一步。"},
		{id: "n-day00002", c: pay, f: "alex", at: "1 16:41", x: "支付那块我来，退款接口先让我的 AI 写。"},
		{id: "n-day00003", c: web, f: "mei", at: "1 17:30", x: "首页的大图我换了一版，更亮一点。"},
		{id: "n-day00004", c: "alex", f: "alex", at: "1 17:52", x: "明天见。"},
		{id: "n-day00005", c: pay, f: "mei", at: "0 9:38", x: "@Dana 付款按钮用蓝色还是品牌红？", to: []string{"dana"}},
		{id: "n-day00006", c: pay, f: "dana", at: "0 9:46", x: "品牌红，和官网一致。", re: "n-day00005"},
		{id: "n-day00007", c: pay, f: "lin", at: "0 9:52", x: "早。优惠码今天我来。"},
		{id: "n-day00008", c: pay, f: "dana", at: "0 10:10", x: "@林一 周五上线前，要不要先把优惠码入口关掉？关了少一处会出错的地方，但老客户会来问。", to: []string{"lin"}},
		{id: "n-day00012", c: pay, f: "alex", at: "0 11:05", x: "新的测试卡下来了。"},
		{id: "n-day00013", c: pay, f: "mei", at: "0 11:48", x: "@林一 购物袋空着的时候，那句话你来写？一句就行。", to: []string{"lin"}},
		{id: "n-day00014", c: pay, f: "alex", at: "0 12:15", x: "@Dana 退款要不要支持只退一部分？", to: []string{"dana"}},
		{id: "n-day00015", c: pay, f: "dana", at: "0 12:21", x: "先不支持，只做整单退。", re: "n-day00014"},
		{id: "n-day00016", c: web, f: "dana", at: "0 12:40", x: "新的大图好看，就用这版。"},
		{id: "n-day00017", c: pay, f: "alex", ai: true, at: "0 13:28", x: "退款接口写好了，只做整单退。重复点两次只退一次。\n\n- 42 条测试都过\n- **还没在真的银行卡上试**", files: []string{"refund.patch"}},
		{id: "n-day00018", c: pay, f: "dana", at: "0 13:50", x: "好，我从头走一遍。"},
		{id: "n-day00019", c: pay, f: "lin", at: "0 14:03", x: "先关掉。给老客户的说明我来写。", re: "n-day00008"},
		{id: "n-day00020", c: pay, f: "lin", at: "0 14:08", x: "“还没有选东西”，按钮写“去逛逛”。", re: "n-day00013"},
		{id: "h-day00022", c: "alex", f: "alex", at: "0 15:00", x: "报表交给你，我做到一半。", files: []string{"导出报表-做到这里.md", "orders-export.patch"}, open: true},
		{id: "n-day00023", c: pay, f: "mei", at: "0 16:20", x: "@林一 空状态画好了。话是不是你要的意思？按钮用品牌红会不会抢？", to: []string{"lin"}, files: []string{"空状态.png"}},
		{id: "n-day00024", c: pay, f: "lin", at: "0 16:26", x: "可以。按钮不抢，因为这时没有付款按钮。", re: "n-day00023"},
		{id: "n-day00025", c: "dana", f: "dana", at: "0 16:40", x: "明天 10 点和财务过一遍金额，你在吗？"},
		{id: "n-day00026", c: "dana", f: "lin", at: "0 16:42", x: "在。"},
		{id: "n-day00027", c: "dana", f: "dana", at: "0 17:05", x: "好。顺便问一下，导出报表的金额含不含运费？", open: true},
		{id: "n-day00028", c: "dana", f: "dana", at: "0 17:06", x: "财务那边两种都用过，我想统一成含运费。", open: true},
		{id: "n-day00029", c: pay, f: "alex", at: "0 17:20", x: "测试环境重启完了。", open: true},
		{id: "n-day00030", c: pay, f: "dana", at: "0 17:31", x: "@林一 老客户的说明今天能给我看一眼吗？", to: []string{"lin"}, open: true},
	} {
		e := wire.Envelope{}
		if strings.HasPrefix(m.id, "h-") {
			e.Kind = wire.Handoff
			e.Packet = &wire.Packet{Title: say("订单导出报表"), Intent: say("财务每月能自己导出一份订单表。"), Context: say("按月筛选好了。超过一万行会超时。"), NextSteps: each([]string{"分批导出", "加一个进度条"}, say), Stops: []wire.Stop{{Stop: say("先别上线"), Until: say("Dana 看过金额那一列")}}}
			e.Repo = &wire.Repo{Remote: "https://github.com/harbor/shop", Branch: "orders-export"}
		}
		put(m, e)
	}
	for _, u := range []string{"dana", "alex", "mei"} {
		for _, c := range []string{pay, between("lin", u)} {
			h.live.saw(c, u, clock("0 16:30").UTC().Format(time.RFC3339), true)
		}
		h.live.visited(u)
	}
	if os.Getenv("BATON_DEMO_MANY") != "" {
		all := h.state.Rooms[1].Who
		for i, name := range []string{"sysbuilder-github", "客服工单", "会员积分", "物流对接", "发票", "sysbuilder-github-enterprise-migration-2027", "小程序", "数据看板", "年终大促", "权限", "短信验证", "招聘页", "帮助中心", "支付宝接入", "库存同步", "退货流程", "英文站"} {
			c, by := fmt.Sprintf("p/many-%02d", i), []string{"alex", "dana", "mei"}[i%3]
			h.state.Rooms = append(h.state.Rooms, client.Room{ID: c, Name: name, Who: all})
			who[c] = all
			put(said{id: fmt.Sprintf("n-many%04d", i), c: c, f: by, ai: i%2 == 0, at: fmt.Sprintf("1 %d:%02d", 15-i/2, 59-i), x: []string{"第一版放上去了，明天一起看。", "测试都过了，等你有空合并。", "这周先不动它，下周再说。"}[i%3], open: i%5 == 0}, wire.Envelope{})
		}
	}
	n := 0
	cookies := map[string]string{}
	for u := range names {
		cookies[u] = signedIn(t, hub, u)
	}
	s.logins = append(s.logins, device{"mac", devicePrefix + say("林一的 MacBook Air"), "lin", "mac", since})
	t.Log(http.ListenAndServe("127.0.0.1:"+port, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, ok := strings.CutPrefix(r.URL.Path, "/demo/as/"); ok {
			w.Header().Set("Set-Cookie", cookies[user]+"; Path=/")
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		switch n++; r.URL.Path {
		case "/demo/more":
			// Whatever the time is, only the question is new, and no older handoff stands above it.
			(&page{t: t, hub: hub, cookie: cookies["lin"]}).ask("/api/seen", map[string]any{"c": "alex", "ids": []string{"h-day00022"}})
			put(said{id: fmt.Sprintf("n-more%04d", n), c: "alex", f: "alex", x: "今天下午能上线吗？"}, wire.Envelope{})
		default:
			h.ServeHTTP(w, r)
		}
	})))
}
