package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/reny1cao/baton/internal/jmap"
	. "github.com/reny1cao/baton/internal/wire"
)

// The mail server answers "created" even for a message it did not deliver.
func TestNobodyIsSaidToHaveWhatTheyDidNotGet(t *testing.T) {
	const ok, full, gone = `{"delivered":"yes"}`, `{"delivered":"no","smtpReply":"452 4.4.5 Rate limit exceeded, try again later."}`, `{"delivered":"no","smtpReply":"550 5.1.1 Mailbox does not exist."}`
	for _, c := range []struct {
		status string
		kind   string
		says   []string
		undone bool
	}{
		{`{"alex@t.i":` + ok + `,"dana@t.i":` + ok + `,"team@t.i":` + ok + `}`, "", nil, false},
		{`{"alex@t.i":` + ok + `,"dana@t.i":` + full + `,"team@t.i":` + gone + `}`, "partly", []string{"dana (too many messages", "the team's shared record (no mailbox)", "Do not send it to everyone again"}, false},
		{`{"alex@t.i":` + full + `,"dana@t.i":` + full + `,"team@t.i":` + full + `}`, "refused", []string{"Not sent: alex, dana, the team's shared record (too many messages"}, true},
	} {
		undone, busy := false, c.kind == ""
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/jmap/session" {
				fmt.Fprint(w, `{"accounts":{"a":{}},"apiUrl":"/jmap"}`)
				return
			}
			if busy { // once
				busy = false
				w.WriteHeader(429)
				return
			}
			var in struct{ MethodCalls [][3]json.RawMessage }
			_ = json.NewDecoder(r.Body).Decode(&in)
			var out []string
			for i, m := range in.MethodCalls {
				a := map[string]string{
					`"Mailbox/get"`:         `{"list":[{"id":"d","role":"drafts"},{"id":"s","role":"sent"}]}`,
					`"Identity/get"`:        `{"list":[{"id":"i","email":"renyi@t.i"}]}`,
					`"Email/set"`:           `{"created":{"m":{"id":"e"}}}`,
					`"EmailSubmission/set"`: `{"created":{"s":{"id":"x"}}}`,
					`"EmailSubmission/get"`: `{"list":[{"deliveryStatus":` + c.status + `}]}`,
				}[string(m[0])]
				undone = undone || strings.Contains(string(m[1]), "destroy")
				out = append(out, fmt.Sprintf(`[%s,%s,"%d"]`, m[0], a, i))
			}
			fmt.Fprintf(w, `{"methodResponses":[%s]}`, strings.Join(out, ","))
		}))
		b := newMailbox(&jmap.Client{Base: s.URL, Using: jmap.MailUsing, HTTP: s.Client()}, "renyi@t.i", filepath.Join(t.TempDir(), "x.json"), false)
		err := b.Send(t.Context(), &Envelope{V: 1, ID: "s-aaaaaaaa", Kind: Share, From: "renyi", To: []string{"alex", "dana"}, Thread: "s-aaaaaaaa"}, nil, recordUser)
		s.Close()
		if (c.kind == "" && err != nil) || (c.kind != "" && !jmap.Is(err, c.kind)) {
			t.Errorf("%s: %v", c.status, err)
		}
		for _, x := range c.says {
			if !strings.Contains(fmt.Sprint(err), x) {
				t.Errorf("%q is missing in: %v", x, err)
			}
		}
		if undone != c.undone {
			t.Errorf("%s: taken back out of Sent: %v", c.status, undone)
		}
	}
}
