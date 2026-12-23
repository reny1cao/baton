package client

import (
	"regexp"
	"strings"
	"testing"

	"rsc.io/qr"

	. "github.com/reny1cao/baton/internal/wire"
)

// What a camera sees must be the link, dot for dot, with light around it.
func TestTheSquareIsTheLink(t *testing.T) {
	link := "https://team.example.com/join#" + strings.Repeat("aB3_", 11)
	s, err := square(link)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := qr.Encode(link, qr.L)
	rows := strings.Split(strings.TrimSpace(regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(s, "")), "\n")
	for y, row := range rows {
		for x, r := range []rune(row) {
			top, bottom := r == '▄' || r == ' ', r == '▀' || r == ' '
			if top != code.Black(x-2, 2*y-2) || bottom != code.Black(x-2, 2*y-1) {
				t.Fatalf("dot %d, %d is wrong", x-2, 2*y-2)
			}
		}
	}
	if len(rows) != (code.Size+5)/2 || len([]rune(rows[0])) > 60 {
		t.Error("does not fit in a small window:", len(rows), len([]rune(rows[0])))
	}
}

// Other people's words must not be able to give this terminal orders.
func TestTheInboxInATerminalIsPlainText(t *testing.T) {
	team := &Team{Name: "T", Members: []Member{{User: "alex", Name: "Alex\x1b[2J Kim"}, {User: "lei", Name: "李雷", Knows: []string{"ui"}}, {User: "renyi", Name: "Renyi", Admin: true}}}
	q := msg("alex", Question, Envelope{Body: "Delete it?\x1b]0;evil\a\x1b[31m red"})
	b := newBoard([]*Msg{q})
	out := team.forPerson(b, b.waiting("renyi"), "renyi")
	if strings.ContainsAny(out, "\x1b\a") || !strings.Contains(out, "Waiting for you: 1") || !strings.Contains(out, "Delete it?") || !strings.Contains(out, "asks you") {
		t.Errorf("%q", out)
	}
	if s := team.List(); strings.Contains(s, "\x1b") || !strings.Contains(s, "  李雷") || !strings.Contains(s, "ask about ui") {
		t.Errorf("%q", s)
	}
	if out := team.forPerson(newBoard(nil), Waiting{}, "renyi"); !strings.Contains(out, "Nobody waits for you.") {
		t.Error(out)
	}
}
