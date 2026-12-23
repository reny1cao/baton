package client

import (
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

var (
	// A remote others can use. A folder on this computer is not one, and would show its path.
	remoteURL  = regexp.MustCompile(`^(?:https?|ssh|git)://|^[\w.-]+@[\w.-]+:`)
	remoteAuth = regexp.MustCompile(`^(https?://)[^/@]+@`)
)

// readRepo reads the state of the code in dir, or nil when it is not in a git
// repository. Models forget to say what was not pushed, so the program does.
func readRepo(dir string) *Repo {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	git := func(args ...string) string {
		out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "--no-optional-locks"}, args...)...).Output()
		if err != nil {
			return ""
		}
		return strings.TrimRight(string(out), "\n")
	}
	status := git("status", "--porcelain=v2", "--branch")
	if status == "" {
		return nil
	}
	r, upstream := &Repo{}, ""
	for line := range strings.SplitSeq(status, "\n") {
		if v, ok := strings.CutPrefix(line, "# branch.oid "); ok && len(v) >= 10 && v != "(initial)" {
			r.Commit = v[:10]
		} else if v, ok := strings.CutPrefix(line, "# branch.head "); ok && v != "(detached)" {
			r.Branch = v
		} else if v, ok := strings.CutPrefix(line, "# branch.upstream "); ok {
			upstream, _, _ = strings.Cut(v, "/")
		} else if !strings.HasPrefix(line, "#") {
			r.Changed++
		}
	}
	if r.Commit != "" {
		r.Subject = Cut(git("log", "-1", "--format=%s"), 100)
		r.Unpushed, _ = strconv.Atoi(git("rev-list", "--count", "HEAD", "--not", "--remotes"))
	}
	if upstream == "" {
		upstream = "origin"
	}
	if u := git("remote", "get-url", upstream); remoteURL.MatchString(u) {
		r.Remote = remoteAuth.ReplaceAllString(u, "$1")
	}
	return r
}
