package main

import (
	"strings"
	"testing"
)

func TestHelpIsShortAndToThePoint(t *testing.T) {
	for typed, meant := range map[string]string{"invit": "invite", "stauts": "", "inobx": "inbox", "Open": "open", "teams": "team", "devic": "devices"} {
		got := unknown(typed).Error()
		if has := strings.Contains(got, `"baton `+meant+`"`); (meant != "") != has && meant != "" {
			t.Errorf("%s: %s", typed, got)
		}
		if strings.Count(got, "\n") > 1 {
			t.Error("too long:", got)
		}
	}
	for _, cmd := range []string{"open", "phone", "inbox", "read", "search", "project", "team", "invite", "deploy", "profile", "notify", "clients", "device", "devices", "remove", "revoke", "doctor", "resend", "update", "leave", "langmail"} {
		if text := about(cmd); !strings.HasPrefix(text, "baton "+cmd) || len(strings.Fields(text)) < 4 {
			t.Errorf("%s has no help of its own: %q", cmd, text)
		}
	}
	for _, line := range strings.Split(help, "\n") {
		if len([]rune(line)) > 100 {
			t.Error("too wide:", line)
		}
	}
}
