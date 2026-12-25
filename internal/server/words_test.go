package server

import (
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// What only a program or a terminal is told, in English.
var programs = []string{"zh", "%s", "Only an AI can report.", "%q is reserved.", "An invite lasts 1 to 720 hours.", "Give this device a name of at most 60 characters.", "That is not the JSON this expects.", "Say what to claim.", "Bad path.",
	"%q is taken by %s. Whoever joins with this invite gets that mailbox and reads everything in it. If it is for the same person, add --again. For someone else, pick another username."}

// These are said through a name in the code.
var also = []string{onlyHere}

// Every sentence the pages and notifications can say is there in Chinese, with the same things filled in.
func TestEverySentenceIsInChinese(t *testing.T) {
	sentence := `"((?:[^"\\]|\\.)*)"`
	inPages := regexp.MustCompile(`\bt ` + sentence)
	inCode := regexp.MustCompile("(?:say|translate)\\((?:s\\.Lang, |v\\.Lang, )?(?:" + sentence + "|`([^`]*)`)")
	seen := map[string]bool{}
	_ = fs.WalkDir(siteFiles, "site", func(p string, d fs.DirEntry, _ error) error {
		if strings.HasSuffix(p, ".html") {
			data, _ := siteFiles.ReadFile(p)
			for _, m := range inPages.FindAllStringSubmatch(string(data), -1) {
				seen[m[1]] = true
			}
		}
		return nil
	})
	// What went wrong with something that a person did in a conversation is said to them as well.
	inErrors := regexp.MustCompile(`(?:refuse\(\d+, |errors\.New\(|&Plain\{)` + sentence)
	inPrograms := regexp.MustCompile(`\bt\('((?:[^'\\]|\\.)*)'`)
	for f, how := range map[string][]*regexp.Regexp{"site.go": {inCode}, "push.go": {inCode, inErrors}, "hub.go": {inCode, inErrors}, "chat.go": {inCode, inErrors}, "../client/notice.go": {inCode}, "../client/chat.go": {inCode}, "../client/say.go": {inErrors}, "../client/baton.go": {regexp.MustCompile(`&Plain\{` + sentence)}, "site/app.js": {inPrograms}, "site/site.js": {inPrograms}} {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, find := range how {
			for _, m := range find.FindAllStringSubmatch(string(data), -1) {
				if s := strings.Join(m[1:], ""); !slices.Contains(programs, s) {
					seen[s] = true
				}
			}
		}
	}
	for _, s := range also {
		seen[s] = true
	}
	for _, s := range []string{"Not sent", "Not sent yet", "Seen", "Delivered", "Sent"} { // app.js: said
		seen[s] = true
	}
	if len(seen) < 200 {
		t.Fatal("too few found:", len(seen))
	}
	verb := regexp.MustCompile(`%(?:\[\d\])?([sd])`)
	verbs := func(s string) string {
		n, said := map[string]int{}, map[string]bool{}
		for _, m := range verb.FindAllStringSubmatch(s, -1) {
			if strings.Contains(m[0], "[") && said[m[0]] {
				continue // the same word, said twice
			}
			said[m[0]] = true
			n[m[1]]++
		}
		return strings.Repeat("s", n["s"]) + strings.Repeat("d", n["d"])
	}
	for s := range chinese {
		if !seen[s] {
			t.Errorf("nobody says this any more: %q", s)
		}
	}
	for s := range seen {
		if zh, ok := chinese[s]; !ok {
			t.Errorf("not in Chinese: %q", s)
		} else if verbs(s) != verbs(zh) {
			t.Errorf("%q and %q do not fill in the same", s, zh)
		}
	}
}
