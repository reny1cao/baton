package server

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
)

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
	for _, f := range []string{"site.go", "push.go", "hub.go", "../client/notice.go"} {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range inCode.FindAllStringSubmatch(string(data), -1) {
			seen[m[1]+m[2]] = true
		}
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
	for s := range seen {
		if zh, ok := chinese[s]; !ok {
			t.Errorf("not in Chinese: %q", s)
		} else if verbs(s) != verbs(zh) {
			t.Errorf("%q and %q do not fill in the same", s, zh)
		}
	}
}
