package wire

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTheFormatSurvivesARoundTrip(t *testing.T) {
	e := &Envelope{V: 1, ID: "h-aaaaaaaa", Kind: Handoff, At: "2026-01-01T00:00:00Z", From: "alex", To: []string{"dana"}, Thread: "h-aaaaaaaa", Packet: &Packet{
		Title: "设计 ✓", Intent: "Ship", Stops: []Stop{{"Do not merge", "Dana approves"}}, Tried: []Tried{{"Fixed delay", "Overloaded the API"}}, DoneWhen: "Tests pass",
		Evidence: []Evidence{{"c", "a.ts:1"}}, Decisions: []Decision{{"d", "w"}}, OpenQuestions: []string{"?"},
	}, Repo: &Repo{Remote: "https://github.com/a/b", Branch: "retry", Commit: "abc", Changed: 1, Unpushed: 2}}
	data, _ := json.Marshal(e)
	if got := Parse(data); !reflect.DeepEqual(got, e) {
		t.Errorf("%+v", got)
	}
	text := e.Render()
	for _, s := range []string{"## Intent", "Source: a.ts:1", "Why: w", "## Open questions", "Until: Dana approves", "Result: Overloaded the API", "1 changed file not committed and 2 commits not pushed"} {
		if !strings.Contains(text, s) {
			t.Errorf("%q is missing in:\n%s", s, text)
		}
	}
	if !strings.HasPrefix(text, "## Stop") {
		t.Error("what must not be done comes first")
	}
}

func TestWhatOthersSendIsChecked(t *testing.T) {
	ok := func(change string) string {
		return `{"v":1,"id":"h-aaaaaaaa","kind":"handoff","at":"2026-01-01T00:00:00Z","from":"a","to":["b"],"thread":"h-aaaaaaaa"` + change + `}`
	}
	if Parse([]byte(ok(""))) == nil {
		t.Error("this one is fine")
	}
	// The first version sent these, and a newer one may add more.
	if Parse([]byte(ok(`,"plan":"x","packet":{"title":"t","something_new":[1]}`))) == nil {
		t.Error("unknown fields are fine")
	}
	for _, bad := range []string{
		`{"v":2}`, `[]`, `null`, "", ok(`,"kind":"task"`), ok(`,"kind":"exec"`), ok(`,"status":"hacked"`), ok(`,"verdict":"x"`), ok(`,"share":{"type":"x"}`),
		ok(`,"id":"../../x"`), ok(`,"at":"yesterday"`), ok(`,"to":null`), ok(`,"packet":{"title":"` + strings.Repeat("x", 201) + `"}`),
	} {
		if Parse([]byte(bad)) != nil {
			t.Errorf("accepted: %.200s", bad)
		}
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{" API  Gateway / v2 ": "api-gateway-v2", "支付 重构": "支付-重构", "Ａpi": "api", "--": "", "Checkout V2!": "checkout-v2"} {
		if got := Slug(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	if Cut("设计图", 2) != "设计" || Cut("ab", 5) != "ab" {
		t.Error("Cut counts characters")
	}
	seen := map[string]bool{}
	for range 1000 {
		id := NewID(Handoff)
		if !IDFormat.MatchString(id) || seen[id] {
			t.Fatal(id)
		}
		seen[id] = true
	}
	if (&Envelope{Kind: Note, Body: "a"}).Subject() != "Note: a" || strings.ContainsAny((&Envelope{Kind: Note, Packet: &Packet{Title: "a\r\nBcc: x"}}).Subject(), "\r\n") {
		t.Error("a subject is one line")
	}
}

func TestSecretsAreFoundAndOrdinaryTextIsNot(t *testing.T) {
	key := "ghp_" + strings.Repeat("aB3", 12)
	for _, s := range []string{key, "-----BEGIN " + "OPENSSH PRIVATE KEY-----", "DATABASE_PASSWORD=t7Kq9zLm2Xw4Rb8N", "postgres://app:t7Kq9zLm2Xw4@db/x", "sk-ant-" + strings.Repeat("a1B2", 8)} {
		if FindSecret(s) == "" {
			t.Error("missed:", s)
		}
		if err := NoSecret(s, "it", nil); err == nil || strings.Contains(err.Error(), s) {
			t.Error("the refusal must not repeat the secret:", err)
		}
	}
	for _, s := range []string{
		"Set DATABASE_PASSWORD=<your password> first", "password: process.env.DB_PASSWORD", "token = getToken(user1, 2)", `The api_key: see 1Password, item "Stripe test"`,
		"commit 3f2a9c1d7e5b8a6f4c2d1e0b9a8f7c6d5e4b3a2f", "https://user:password@example.com", "max_tokens: 4096, tokenizer: cl100k_base",
	} {
		if what := FindSecret(s); what != "" {
			t.Errorf("%s in: %s", what, s)
		}
	}
	for _, f := range []string{".env", ".env.local", "id_rsa", "x/server.pem"} {
		if !IsSecretFile(f) {
			t.Error("missed:", f)
		}
	}
	for _, f := range []string{".env.example", "environment.ts", "keys.md"} {
		if IsSecretFile(f) {
			t.Error("not a secret:", f)
		}
	}
}
