package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	. "github.com/reny1cao/baton/internal/wire"
)

// Joining, updating and leaving. The program is one file in Baton's own
// folder. AI tools start it there, by its full path.

func exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
func program() string { return Home("bin", exe("baton")) }

// ThisLaunch is how AI tools on this computer start Baton.
func ThisLaunch() *Launch {
	l := &Launch{Command: program()}
	if d := os.Getenv("BATON_HOME"); d != "" {
		l.Env = map[string]string{"BATON_HOME": d}
	}
	return l
}

// installSelf copies the running program into Baton's folder, unless it is
// there already. AI tools may be running the old one, see renew.go.
func installSelf() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	to := program()
	a, _ := os.Stat(self)
	b, err := os.Stat(to)
	if err == nil && os.SameFile(a, b) {
		return nil
	}
	data, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	if b == nil || runtime.GOOS != "windows" {
		return replaceFile(to, data, 0o700)
	}
	// A running program can be moved there, but not replaced. Each gets its own name, because any of them may still run.
	gone, _ := filepath.Glob(to + ".old-*")
	for _, f := range gone {
		os.Remove(f)
	}
	old := fmt.Sprintf("%s.old-%d", to, time.Now().UnixNano())
	if err := rename(to, old); err != nil {
		return err
	}
	if err := replaceFile(to, data, 0o700); err != nil {
		_ = rename(old, to)
		return err
	}
	return nil
}

// ---- The baton command --------------------------------------------------------

// commandDirs are folders on the PATH that this person may write to.
func commandDirs() (out []string) {
	path := filepath.SplitList(os.Getenv("PATH"))
	home := userHome()
	for _, d := range append([]string{filepath.Join(home, ".local", "bin"), filepath.Join(home, "bin")}, path...) {
		mine := strings.HasPrefix(d, home+string(filepath.Separator)) || d == "/usr/local/bin" || d == "/opt/homebrew/bin"
		if d != "" && mine && slices.Contains(path, d) && !slices.Contains(out, d) && !strings.Contains(d, "node_modules") && d != Home("bin") {
			out = append(out, d)
		}
	}
	return
}

// ourCommand is true for a link to this program, and for the script the first version left there.
func ourCommand(dir string) bool {
	p := filepath.Join(dir, "baton")
	if to, err := os.Readlink(p); err == nil {
		return to == program()
	}
	return strings.Contains(readText(p), Home("app", "dist", "baton.mjs"))
}

func installCommand() {
	if runtime.GOOS == "windows" || os.Getenv("BATON_HOME") != "" {
		return
	}
	dirs := commandDirs()
	if i := slices.IndexFunc(dirs, ourCommand); i >= 0 {
		dirs = dirs[i : i+1]
		if _, err := os.Readlink(filepath.Join(dirs[0], "baton")); err != nil {
			os.Remove(filepath.Join(dirs[0], "baton"))
		}
	}
	for _, d := range dirs {
		p := filepath.Join(d, "baton")
		if _, err := os.Lstat(p); err == nil && !ourCommand(d) {
			continue
		} else if err == nil {
			return
		}
		if os.MkdirAll(d, 0o755) == nil && os.Symlink(program(), p) == nil {
			return
		}
	}
}

// CommandName is what this person types to run Baton.
func CommandName() string {
	if slices.ContainsFunc(commandDirs(), ourCommand) {
		return "baton"
	}
	p := program()
	if runtime.GOOS == "windows" {
		if strings.Contains(p, " ") {
			return `& "` + p + `"`
		}
		return p
	}
	if rest, ok := strings.CutPrefix(p, userHome()+"/"); ok && plainPath.MatchString(rest) {
		return "~/" + rest
	}
	return shellQuote(p)
}

// ---- Joining --------------------------------------------------------------------

type Printer func(format string, args ...any)

var (
	inviteLink = regexp.MustCompile(`^(https?://[^#\s]+?)/join#([\w-]{20,})$`)
	loopback   = regexp.MustCompile(`^https?://(?:localhost|127(?:\.\d+){3}|\[::1\])(?::\d+)?(?:/|$)`)
)

// IsLoopback is true for an address that only this computer can reach.
func IsLoopback(u string) bool { return loopback.MatchString(u) }

type JoinOptions struct {
	// The invite link, or the team's address when the invite comes separately.
	Link, Invite, Device string
	Tools                []string
}

func JoinTeam(ctx context.Context, o JoinOptions, say Printer) error {
	url, token := strings.TrimRight(o.Link, "/"), o.Invite
	if m := inviteLink.FindStringSubmatch(strings.Trim(strings.TrimSpace(o.Link), `'"`)); m != nil {
		url, token = m[1], m[2]
	}
	if token == "" || !strings.HasPrefix(url, "http") {
		return errors.New("That is not an invite link. It looks like https://team.example.com/join#…, and needs quotes in a terminal.")
	}
	if !strings.HasPrefix(url, "https://") && !IsLoopback(url) {
		return errors.New("This link is not https, so your password could be read on the way. Ask the admin for an https address.")
	}
	before, err := LoadConfig()
	if err != nil && !errors.Is(err, ErrNotJoined) {
		return err
	}
	if before != nil && before.URL != url {
		return fmt.Errorf("This computer is already on %s (%s). Run \"%s leave\" first.", before.Team, before.URL, CommandName())
	}
	device := o.Device
	if device == "" {
		device = computerName()
	}
	device = Cut(first(strings.TrimSpace(device), "computer"), 60)
	var j struct{ User, Address, Password, Team string }
	if err := (&Hub{url: url}).Call(ctx, "POST", "/api/join", map[string]string{"token": token, "device": device}, &j); err != nil {
		return err
	}
	// Save first: the invite works once, so nothing after this may lose the password.
	if _, err := SavePassword(j.Address, j.Password); err != nil {
		return err
	}
	c := &Config{URL: url, Team: j.Team, User: j.User, Address: j.Address, Device: device}
	if before != nil {
		c.Notify, c.Allow = before.Notify, before.Allow
	}
	if err := c.Save(); err != nil {
		return err
	}
	b, err := Connect(c, j.Password)
	if err != nil {
		return err
	}
	name := j.User
	if t, err := b.Team(ctx); err == nil {
		name = firstWord(t.Named(j.User))
	}
	say("%s\n", Headline(fmt.Sprintf("You're in, %s.", name)))
	tools, err := setUp(o.Tools, say)
	if err != nil {
		return err
	}
	// The first look reads all mail there is, so that the first question is answered at once.
	if _, err := b.Board(ctx); err != nil {
		return err
	}
	if !c.Quiet() {
		say("")
		TestPopup(say)
	}
	say("\n%s %s", bold("Restart "+tools+"."), `Then say: "Who do I know on Baton?"`)
	say("%s", dim("To see it in a browser: "+CommandName()+" open. On your phone: "+CommandName()+" phone."))
	return nil
}

func hostName() string {
	host, _ := os.Hostname()
	name, _, _ := strings.Cut(host, ".")
	return name
}

func firstWord(s string) string { f, _, _ := strings.Cut(strings.TrimSpace(s), " "); return f }

// andList is "Cursor", "Cursor and Codex" or "Cursor, Codex and Gemini CLI".
func andList(s []string) string {
	if len(s) < 2 {
		return strings.Join(s, "")
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}

// setUp puts Baton into the AI tools, and says which ones have to be restarted.
func setUp(only []string, say Printer) (restart string, err error) {
	if err := installSelf(); err != nil {
		return "", fmt.Errorf("Baton could not be copied to %s: %w", program(), err)
	}
	installCommand()
	results := Install(ThisLaunch(), only)
	ShowTools(results, say)
	var names []string
	for _, r := range results {
		if r.Err == nil {
			names = append(names, r.Tool.Name)
		}
	}
	// The first version was a Node program in this folder. Nothing starts it any more.
	if exists(Home("app", "dist", "baton.mjs")) {
		os.RemoveAll(Home("app"))
	}
	if on, err := startDesk(); err != nil {
		say("  ✗ %s: %v", deskPlace, err)
	} else if on {
		say("  %s %s: your conversations, and how many messages are new", paint("32", "✓"), deskPlace)
	}
	restart = first(andList(names), "your AI tool")
	return restart, nil
}

// SetUp puts the running program in place: after an update, or before there is a team.
func SetUp(version string, say Printer) error {
	if _, err := LoadConfig(); errors.Is(err, ErrNotJoined) {
		if err := installSelf(); err != nil {
			return err
		}
		installCommand()
		say("%s\n\nJoin somebody:  open the link in your invite\nRun a server:   %s deploy --help", Headline("Baton "+version+" is here."), CommandName())
		return nil
	}
	before := each(Tools, (*Tool).starts)
	if _, err := setUp(nil, say); err != nil {
		return err
	}
	say("\n%s", Headline("Baton "+version+" is ready."))
	// Since 0.2.2 a running copy changes to the new program by itself, see renew.go.
	apps, certain := oldCopies(func(v string) bool { return v == "" })
	for i, t := range Tools {
		if before[i] == "" && t.starts() != "" { // one that has never heard of Baton
			apps = append(apps, t.Name)
		}
	}
	switch {
	case len(apps) > 0:
		say("\n%s Others that are open change to it by themselves.", bold("Restart "+andList(apps)+"."))
	case certain:
		say("\nAI tools that are open change to it by themselves.")
	default:
		say("\nAI tools that are open change to it by themselves. Only what is open since before version 0.2.2 needs a restart.")
	}
	return nil
}

func ShowTools(results []Result, say Printer) {
	for _, r := range results {
		if r.Err != nil {
			say("  ✗ %s: %v", r.Tool.Name, r.Err)
			continue
		}
		say("  %s %s", paint("32", "✓"), r.Tool.Name)
	}
	if len(results) == 0 {
		say("  No AI tools found. For any MCP client, add:\n%s", Generic(ThisLaunch()))
	}
}

// TestPopup: the person is looking at the terminal now, so this is the moment to find out that notifications are blocked.
func TestPopup(say Printer) {
	if Popup("Notifications are on", "You will see this when somebody needs you.") {
		say("A test notification should be on your screen now. %s", PopupHelp())
	} else {
		say("This computer cannot show notifications here. Get them on your phone: %s phone. Or ask your AI: \"Anything for me?\"", CommandName())
	}
}

// ---- Updating -------------------------------------------------------------------

// newer compares versions like 0.2.10. Anything else is not newer.
func newer(a, b string) bool {
	parse := func(s string) (v [3]int, ok bool) {
		n, err := fmt.Sscanf(s, "%d.%d.%d", &v[0], &v[1], &v[2])
		return v, err == nil && n == 3
	}
	x, ok := parse(a)
	y, ok2 := parse(b)
	return ok && ok2 && slices.Compare(x[:], y[:]) > 0
}

// PlatformFile is the name of the program for a system, as the Baton server and the releases offer it.
func PlatformFile(system, arch string) string {
	name := "baton-" + system + "-" + arch
	if system == "windows" {
		name += ".exe"
	}
	return name
}

// Fetch downloads a file.
func Fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	res, err := (&http.Client{Transport: web.Transport}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("Cannot download %s: %w", url, err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("Cannot download %s: the server answered %d", url, res.StatusCode)
	}
	return io.ReadAll(res.Body)
}

// Checked finds a file's checksum in a list and compares it.
func Checked(sums, name string, data []byte) error {
	sum := sha256.Sum256(data)
	for line := range strings.Lines(sums) {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			if f[0] == hex.EncodeToString(sum[:]) {
				return nil
			}
			return fmt.Errorf("%s arrived damaged: its checksum is wrong", name)
		}
	}
	return fmt.Errorf("%s has no checksum in the list", name)
}

// Update gets the program the Baton server has, checks it and lets it put itself in place.
func Update(ctx context.Context, say Printer) error {
	c, err := LoadConfig()
	if err != nil {
		return err
	}
	name := PlatformFile(runtime.GOOS, runtime.GOARCH)
	sums, err := Fetch(ctx, c.URL+"/dl/SHA256SUMS")
	if err != nil {
		return err
	}
	if now, err := os.ReadFile(program()); err == nil && Checked(string(sums), name, now) == nil {
		say("You already have the version your Baton server has.")
		return nil
	}
	data, err := Fetch(ctx, c.URL+"/dl/"+name)
	if err != nil {
		return err
	}
	if err := Checked(string(sums), name, data); err != nil {
		return err
	}
	next := Home("bin", exe(fmt.Sprintf("baton-new-%d", os.Getpid())))
	if err := replaceFile(next, data, 0o700); err != nil {
		return err
	}
	defer os.Remove(next)
	if out, err := exec.Command(next, "--version").CombinedOutput(); err != nil {
		return fmt.Errorf("The new version does not start on this computer, so nothing changed: %s %w", out, err)
	}
	cmd := exec.Command(next, "setup")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// ---- Leaving --------------------------------------------------------------------

type Device struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
}

func (b *Baton) Devices(ctx context.Context, user string) ([]Device, error) {
	var r struct{ Devices []Device }
	err := b.Hub.Call(ctx, "GET", "/api/members/"+user+"/devices", nil, &r)
	return r.Devices, err
}

// Leave undoes everything on this computer.
func Leave(ctx context.Context, say Printer) error {
	c, err := LoadConfig()
	if err != nil {
		return err
	}
	revoke := func() error {
		b, err := Load()
		if err != nil {
			return err
		}
		devices, err := b.Devices(ctx, c.User)
		if err != nil {
			return err
		}
		devices = slices.DeleteFunc(devices, func(d Device) bool { return d.Name != c.Device })
		if len(devices) != 1 {
			return fmt.Errorf("%d devices are called %s.", len(devices), c.Device)
		}
		return b.Hub.Call(ctx, "DELETE", "/api/members/"+c.User+"/devices/"+devices[0].ID, nil, nil)
	}
	if err := revoke(); err != nil {
		say("The server did not confirm: %v Ask an admin to revoke this device.", err)
	}
	ShowTools(Uninstall(), say)
	forgetPopups()
	ForgetPassword(c.Address)
	for _, d := range commandDirs() {
		if ourCommand(d) {
			os.Remove(filepath.Join(d, "baton"))
		}
	}
	if err := removeHome(); err != nil {
		return fmt.Errorf("%s could not be removed: %w", Home(), err)
	}
	say("Removed from this computer. Your messages are still on the server.")
	return nil
}

func removeHome() error {
	if runtime.GOOS == "windows" {
		// Windows does not delete a program that is running, but lets it be moved.
		// This one runs, and so may those that AI tools have open.
		away := fmt.Sprintf("baton-removed-%d-", os.Getpid())
		programs, _ := filepath.Glob(filepath.Join(Home("bin"), "*.exe*"))
		for i, f := range programs {
			_ = os.Rename(f, filepath.Join(os.TempDir(), fmt.Sprintf("%s%d.exe", away, i)))
		}
		cmd := exec.Command("cmd.exe", "/d", "/c", "ping -n 4 127.0.0.1 >nul & del /q "+away+"*.exe")
		cmd.Dir = os.TempDir() // its path may have spaces
		hideWindow(cmd)
		_ = cmd.Start()
	}
	err := os.RemoveAll(Home())
	for range 20 { // the app and its browser may need a moment to be gone
		if err == nil || runtime.GOOS != "windows" {
			break
		}
		time.Sleep(250 * time.Millisecond)
		err = os.RemoveAll(Home())
	}
	return err
}

// ---- Small commands ---------------------------------------------------------------

func SetNotify(to string, say Printer) error {
	c, err := LoadConfig()
	if err != nil {
		return err
	}
	switch to {
	case "":
		if c.Quiet() {
			say("Pop-ups are off on this computer. Turn them on: %s notify on", CommandName())
		} else {
			say("Pop-ups are on for this computer. See one: %s notify test     Turn them off: %s notify off", CommandName(), CommandName())
		}
		return nil
	case "test":
	case "on", "off":
		on := to == "on"
		if c.Notify = &on; on {
			c.Notify = nil
		}
		if err := c.Save(); err != nil {
			return err
		}
	default:
		return errors.New("Usage: baton notify [on | off | test]")
	}
	switch {
	case to == "off":
		say("Off. New messages still wait in your inbox.")
	case c.Quiet():
		say("Off. Turn it on with: %s notify on", CommandName())
	default:
		TestPopup(say)
	}
	return nil
}

func SetTools(add []string, print bool, say Printer) error {
	if _, err := LoadConfig(); err != nil {
		return err
	}
	if print {
		say("%s", Generic(ThisLaunch()))
		return nil
	}
	known := each(Tools, func(t *Tool) string { return t.ID })
	for _, id := range add {
		if !slices.Contains(known, id) {
			return fmt.Errorf("Unknown: %s. Known: %s. For anything else: baton clients --print", id, strings.Join(known, ", "))
		}
	}
	tools, err := setUp(add, say)
	if err == nil {
		say("\n%s", bold("Restart "+tools+"."))
	}
	return err
}

// Show is what the reading commands print.
func (b *Baton) Show(ctx context.Context, what, arg string) (string, error) {
	s, err := b.show(ctx, what, arg)
	if what != "inbox" {
		s = plain(s)
	}
	return s, err
}

func (b *Baton) show(ctx context.Context, what, arg string) (string, error) {
	board, err := b.Board(ctx)
	if err != nil {
		return "", err
	}
	t, err := b.Team(ctx)
	if err != nil {
		return "", err
	}
	switch {
	case what == "inbox":
		return t.unread(board, b.Me()), nil
	case what == "search" && arg != "":
		if hits := board.search(arg, 20); len(hits) > 0 {
			return strings.Join(each(hits, t.line(board)), "\n"), nil
		}
		return "No message holds all of those words.", nil
	case what == "read" && arg != "":
		if _, err := b.find(ctx, arg); err != nil {
			return "", err
		}
		s := t.thread(board, arg, b.Me())
		if old := sessionFor(arg, board); old != nil {
			s += "\n\nThis is about work you did in another session. Open a copy of it:\n" + old.Reopen()
		}
		// When this fails, it only comes up once more. What was asked for is here.
		_ = b.mailbox.Mark(ctx, board.about(arg), "$seen")
		return s, nil
	case what == "project" && arg == "":
		return board.projectList(), nil
	case what == "project":
		board, p, err := b.known(ctx, board, arg)
		if err == nil {
			t, err = b.Team(ctx)
		}
		if err != nil {
			return "", err
		}
		s, _ := t.project(board, p, b.Me())
		return s, nil
	}
	return "", fmt.Errorf("Usage: baton %s …", what)
}

// List is these people as a person reads them, one to a line.
func (t *Team) List(invited ...Invited) string {
	wide := 0
	for _, m := range t.Members {
		wide = max(wide, cells(m.Name))
	}
	for _, i := range invited {
		wide = max(wide, cells(i.Name))
	}
	line := func(name, painted, about string) string {
		return "  " + painted + strings.Repeat(" ", wide-cells(name)+3) + dim(plain(about))
	}
	rows := each(t.Members, func(m Member) string {
		admin, knows := "", ""
		if m.Admin {
			admin = "admin"
		}
		if len(m.Knows) > 0 {
			knows = "ask about " + strings.Join(m.Knows, ", ")
		}
		return line(m.Name, t.paint(m.User, plain(m.Name)), Join(" · ", m.User, admin, m.Role, knows))
	})
	for _, i := range invited {
		state := "invited, not here yet"
		if i.Late {
			state = "invite expired. For a new one: baton invite " + i.User
		}
		rows = append(rows, line(i.Name, plain(i.Name), i.User+" · "+state))
	}
	return strings.Join(rows, "\n")
}

// Invited is someone who has not come yet.
type Invited struct {
	User, Name string
	Late       bool
}

// Invited lists those whom this person invited.
func (b *Baton) Invited(ctx context.Context) []Invited {
	var open struct{ Invites []Invited }
	_ = b.Hub.Call(ctx, "GET", "/api/invites", nil, &open)
	return open.Invites
}

// Everybody is all people on the server. Only an admin gets that.
func (b *Baton) Everybody(ctx context.Context) (*Team, error) {
	t, err := b.Team(ctx)
	if err != nil {
		return nil, err
	}
	all := *t
	all.Members = nil
	return &all, b.Hub.Call(ctx, "GET", "/api/members", nil, &all)
}

// Anybody is Person, and for an admin also somebody they do not know.
func (b *Baton) Anybody(ctx context.Context, who string) (*Member, error) {
	m, err := b.Person(ctx, who)
	if err != nil {
		if t, no := b.Everybody(ctx); no == nil {
			return t.Find(who)
		}
	}
	return m, err
}

// cells is how many columns a terminal needs: Chinese, Japanese and Korean letters take two.
func cells(s string) (n int) {
	for _, r := range plain(s) {
		n++
		if r >= 0x1100 && r < 0x20000 && !(r > 0x2000 && r < 0x2E80) {
			n++
		}
	}
	return n
}
