package test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The server that follows the builds, with a stand-in for Docker and for the program.

type follower struct {
	t                         *testing.T
	dir, builds, server, auto string
	docker                    string // what Docker was told
	env                       []string
}

func follows(t *testing.T) *follower {
	t.Helper()
	if windows {
		t.Skip("a Baton server runs on Linux")
	}
	dir := t.TempDir()
	f := &follower{t: t, dir: dir, builds: filepath.Join(dir, "builds"), server: filepath.Join(dir, "my server"), auto: filepath.Join(dir, "auto"), docker: filepath.Join(dir, "docker.log")}
	bin := filepath.Join(dir, "bin")
	tool := func(name, text string) {
		write(t, filepath.Join(bin, name), "#!/bin/sh\n"+text)
		_ = os.Chmod(filepath.Join(bin, name), 0o755)
	}
	tool("docker", `echo "$*" >>"$DOCKER_LOG"
case "$*" in
  *" cp "*) [ ! -e "$DOCKER_LOG.broken" ] || exit 1; tar -cf - -C "$DOCKER_LOG.mail" . ;;
esac
`)
	if runtime.GOOS == "darwin" {
		tool("flock", "") // macOS has none
	}
	f.env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "DOCKER_LOG="+f.docker)
	write(t, filepath.Join(f.docker+".mail", "mail"), "Hello")
	write(t, filepath.Join(f.server, ".env"), "SECRET=1")
	write(t, filepath.Join(f.server, "hub", "state.json"), "people")
	f.publish("one", true)
	for name, text := range f.build("one", true) {
		write(t, filepath.Join(f.server, "app", name), text)
	}
	data, err := os.ReadFile("../follow.sh")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.auto, "follow.sh"), string(data))
	return f
}

// build is a program for each system. It deploys what lies beside it, as the real one does.
func (f *follower) build(name string, starts bool) map[string]string {
	files, list := map[string]string{}, ""
	for _, system := range []string{"linux-arm64", "linux-amd64", "windows-amd64.exe"} {
		text := "#!/bin/sh\n# " + name + " " + system + "\n" + `[ "$1 $2" = "deploy --dir" ] || exit 2
cp "$(dirname "$0")"/baton-* "$3/app/"
(cd "$3/app" && for f in baton-*; do printf '%s  %s\n' "$(shasum -a 256 "$f" | cut -c1-64)" "$f"; done >SHA256SUMS)
echo "deploy ` + name + `" >>"$DOCKER_LOG"
` + map[bool]string{true: "exit 0", false: "exit 1"}[starts] + "\n"
		files["baton-"+system] = text
		list += fmt.Sprintf("%x  baton-%s\n", sha256.Sum256([]byte(text)), system)
	}
	files["SHA256SUMS"] = list
	return files
}
func (f *follower) publish(name string, starts bool) {
	for file, text := range f.build(name, starts) {
		write(f.t, filepath.Join(f.builds, file), text)
	}
}

// looks is one minute. It gives what Docker and the programs were told meanwhile.
func (f *follower) looks() []string {
	f.t.Helper()
	_ = os.WriteFile(f.docker, nil, 0o600)
	cmd := exec.Command("bash", filepath.Join(f.auto, "follow.sh"), f.server, "file://"+f.builds)
	cmd.Env, cmd.Dir = f.env, "/"
	if out, _ := cmd.CombinedOutput(); len(out) > 0 { // cron would send it as mail
		f.t.Error("it said", string(out))
	}
	return strings.Split(strings.TrimSpace(read(f.docker)), "\n")
}
func (f *follower) runs() string {
	return strings.Fields(read(f.server, "app", "baton-linux-amd64"))[2]
}
func (f *follower) backups() []string {
	all, _ := filepath.Glob(filepath.Join(f.auto, "backups", "*"))
	return all
}
func (f *follower) is(what string, got, want any) {
	f.t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		f.t.Errorf("%s: got %v, want %v\n%s", what, got, want, read(f.auto, "log"))
	}
}

var saved = []string{"compose stop -t 30", "compose cp -a stalwart:/etc/stalwart -", "compose cp -a stalwart:/var/lib/stalwart -"}

func TestAServerFollowsTheTestedBuilds(t *testing.T) {
	f := follows(t)
	f.is("nothing new", f.looks(), []string{""})
	f.publish("two", true)
	f.is("a new build", f.looks(), append(saved[:3:3], "deploy two"))
	f.is("it runs", f.runs(), "two")
	f.is("and that is all", f.looks(), []string{""})

	// The backup has everything that cannot be made again, and only this user can read it.
	if len(f.backups()) != 1 {
		t.Fatal(f.backups())
	}
	to := f.backups()[0]
	list := func(name string) string {
		out, err := exec.Command("tar", "-tzf", filepath.Join(to, name)).CombinedOutput()
		if err != nil {
			t.Error(err)
		}
		return string(out)
	}
	want(t, list("stalwart-data.tgz")+list("stalwart-config.tgz"), "./mail")
	want(t, list("server.tgz"), "./.env", "./hub/state.json")
	wantNot(t, list("server.tgz"), "app")
	if s, err := os.Stat(filepath.Join(to, "server.tgz")); err != nil || s.Mode().Perm() != 0o600 {
		t.Error("others can read it", s, err)
	}
}

func TestABuildThatDoesNotStartIsTakenBack(t *testing.T) {
	f := follows(t)
	f.publish("bad", false)
	f.is("it goes back", f.looks(), append(saved[:3:3], "deploy bad", "deploy one"))
	f.is("the one before runs", f.runs(), "one")
	f.is("it is not tried every minute", f.looks(), []string{""})
	f.publish("good", true)
	f.is("the next one is", f.looks(), append(saved[:3:3], "deploy good"))
	f.is("it runs", f.runs(), "good")
}

func TestNothingStopsForABuildThatIsNotThere(t *testing.T) {
	f := follows(t)
	f.publish("two", true)
	path := filepath.Join(f.builds, "baton-linux-arm64")
	write(t, path, "damaged")
	f.is("damaged", f.looks(), []string{""})
	_ = os.RemoveAll(f.builds)
	f.is("no build at all", f.looks(), []string{""})
	f.publish("three", true)
	path = filepath.Join(f.builds, "baton-windows-amd64.exe")
	_ = os.Remove(path)
	f.is("not all of it is there", f.looks(), []string{""})
	f.is("still the first", f.runs(), "one")
	f.publish("three", true)
	f.is("now it is", f.looks(), append(saved[:3:3], "deploy three"))
}

func TestWithoutABackupThereIsNoUpdate(t *testing.T) {
	f := follows(t)
	f.publish("two", true)
	write(t, f.docker+".broken", "")
	f.is("the server starts again", f.looks(), []string{saved[0], saved[1], "compose start"})
	f.is("as it was", f.runs(), "one")
	f.is("once", f.looks(), []string{""})

	// The computer went off halfway.
	write(t, filepath.Join(f.auto, "busy"), "")
	f.is("it comes back", f.looks(), []string{"compose up -d"})
	f.is("once", f.looks(), []string{""})
}

func TestTwentyBackupsStay(t *testing.T) {
	f := follows(t)
	for i := range 25 {
		write(t, filepath.Join(f.auto, "backups", fmt.Sprintf("202601%02dT000000Z", i+1), "x"), "")
	}
	f.publish("two", true)
	f.looks()
	left := f.backups()
	f.is("how many", len(left), 20)
	f.is("the oldest", filepath.Base(left[0]), "20260107T000000Z")
}
