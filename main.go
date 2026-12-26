// Baton lets people and their AI agents work together over a private mail server.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/reny1cao/baton/internal/client"
	"github.com/reny1cao/baton/internal/server"
)

// version is set when a release is built.
var version = "0.4.0"

const help = `Baton %s. You, the people you work with, and everybody's AI hand each other work.

To send, ask or reply, tell your AI: "Send this to Alex." "Anything for me?"

Usage: baton COMMAND        More about one: baton help COMMAND
Nobody here yet? Open the link from your invite. To run a server: baton deploy

See it yourself
  baton open                 Open the conversations. "open browser" for the browser
  baton phone                Open them on your phone, with notifications
  baton inbox                Show what waits for you, here in the terminal
  baton read ID              Show one message and everything said about it
  baton search WORDS         Find a message
  baton project [NAME]       Show one project, or list them all
  baton team                 Show who you know here

Bring people in
  baton invite NAME          Create a link to send them
  baton remove USER          Cancel an invite. An admin can also remove a person. It asks first

You and your devices
  baton profile              Show or change what others see about you
  baton notify [on | off]    Turn pop-ups on this computer on or off
  baton devices              List where you are signed in
  baton devices add          Create a link for another computer of yours
  baton devices remove ID    Sign that device out

The server
  baton deploy               Start a server on this computer, or update it

This computer
  baton clients              Choose the AI tools that Baton is set up in
  baton doctor               Check that everything works
  baton resend               Retry messages that failed to send
  baton update               Update Baton here to the version of your server
  baton leave                Sign out and uninstall Baton here. Your account stays. It asks first
`

// more is what a command says about itself when its line above is not enough.
var more = map[string]string{
	"invite": `baton invite NAME          Create a link that lets someone use Baton. It works once.
                           The two of you can write to each other then, and that is all:
                           they see nobody else until somebody adds them to a project.
                           To cancel it: baton remove USER

  NAME                     Their full name
  --role "Backend"         Their job, as others and their AI see it. It gives no permissions
  --knows api,billing      What people can ask them about
  --hours 48               Hours until the link expires (default 48, at most 720)
                           If an invite expired, invite again

Only for admins, who run the server
  NAME                     May also be the username they get, such as alex
  --admin                  They may choose usernames and remove people too
  --again                  For someone who was removed. They get their old messages back

Example: baton invite "Alex Kim" --role Backend --knows api,billing`,
	"profile": `baton profile              Show what others see about you, or change it

  --name "Alex Kim"        Your name
  --role "Backend"         What you do
  --knows api,billing      What people can ask you about`,
	"team": `baton team                 Show who you know here: who invited you, whom you invited,
                           and everyone in the same projects

  --all                    Everyone on the server. Admins only`,
	"notify": `baton notify               Say if pop-ups are on for this computer

  baton notify on          Turn them on, and show one
  baton notify off         Turn them off. New messages still wait in your inbox
  baton notify test        Show one`,
	"clients": `baton clients              Choose the AI tools that Baton is set up in

  --add cursor,codex       Set these up, also when Baton did not find them
  --print                  Show the entry for any other AI tool that speaks MCP`,
	"devices": `baton devices              List where you are signed in

  baton devices add        Create a link for another computer of yours
  baton devices remove ID  Sign that device out. Its name works too
  baton devices USER       List someone else's. Admins only`,
	"revoke":   `baton revoke USER ID       Sign out one device of someone. Admins only. USER alone removes the person`,
	"langmail": `baton langmail             General mail tools (Langmail MCP) for your Baton mailbox. An AI tool runs this, not you`,
	"deploy": `baton deploy               Start a server on this computer. It needs Docker.

  --team "Harbor"          What the server is called
  --owner renyi            Your username. --name "Renyi" if they differ
  --domain team.example.com   A server with a domain, ports 80 and 443 open.
                           It gets its own certificate
  --url https://…          The address people use, behind your own proxy or tunnel
  --port 7460              The port on this computer
  --mail-domain NAME       What comes after the @. It cannot change later
  --dir ~/baton-server     Where the settings are kept

Without --domain or --url only this computer can reach it, which is good for a try.
Run it again to update: people, mail and settings stay.

Example: baton deploy --team Harbor --owner renyi --domain team.example.com`,
}

var headings = regexp.MustCompile(`(?m)^[A-Z][A-Za-z ]+$`)

// about finds what the help says about one command.
func about(cmd string) string {
	if cmd == "device" { // its name before 0.2
		cmd = "devices"
	}
	if text := more[cmd]; text != "" {
		return text
	}
	var out []string
	for _, line := range strings.Split(help, "\n") {
		mine := strings.HasPrefix(line, "  baton "+cmd+" ")
		if mine || len(out) > 0 && strings.HasPrefix(line, "       ") {
			out = append(out, strings.TrimPrefix(line, "  "))
		} else if len(out) > 0 {
			break
		}
	}
	return strings.Join(out, "\n")
}

// unknown says what the person may have meant, not everything there is.
func unknown(cmd string) error {
	best, off := "", 3
	for _, m := range regexp.MustCompile(`(?m)^  baton (\w+)`).FindAllStringSubmatch(help, -1) {
		if d := distance(strings.ToLower(cmd), m[1]); d < off {
			best, off = m[1], d
		}
	}
	if best != "" {
		return fmt.Errorf("Unknown command %q. Did you mean \"baton %s\"?\nAll commands: baton help", cmd, best)
	}
	return fmt.Errorf("Unknown command %q.\nAll commands: baton help", cmd)
}

// distance counts the letters to add, take away or change to get from a to b.
func distance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diagonal := row[0]
		row[0] = i + 1
		for j := range len(b) {
			change := diagonal
			if a[i] != b[j] {
				change++
			}
			diagonal = row[j+1]
			row[j+1] = min(change, row[j]+1, diagonal+1)
		}
	}
	return row[len(b)]
}

type options struct {
	yes, admin, again, all, print, help, version                                           bool
	dir, domain, url, mailDomain, team, owner, name, role, knows, device, clients, addTool string
	port, hours                                                                            int
	given                                                                                  map[string]bool
}

func parse(args []string) (words []string, o options, err error) {
	f := flag.NewFlagSet("baton", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	for name, to := range map[string]*bool{"yes": &o.yes, "y": &o.yes, "admin": &o.admin, "again": &o.again, "all": &o.all, "print": &o.print, "help": &o.help, "h": &o.help, "version": &o.version, "v": &o.version} {
		f.BoolVar(to, name, false, "")
	}
	home, _ := os.UserHomeDir()
	for name, to := range map[string]*string{
		"domain": &o.domain, "url": &o.url, "mail-domain": &o.mailDomain, "team": &o.team, "owner": &o.owner, "name": &o.name,
		"role": &o.role, "knows": &o.knows, "device": &o.device, "clients": &o.clients, "add": &o.addTool,
	} {
		f.StringVar(to, name, "", "")
	}
	f.StringVar(&o.dir, "dir", filepath.Join(home, "baton-server"), "")
	f.IntVar(&o.port, "port", 0, "")
	f.IntVar(&o.hours, "hours", 0, "")
	for err = f.Parse(args); err == nil && f.NArg() > 0; err = f.Parse(f.Args()[1:]) {
		words = append(words, f.Arg(0)) // options may also come after words
	}
	o.given = map[string]bool{}
	f.Visit(func(x *flag.Flag) { o.given[x.Name] = true })
	return
}

func say(format string, args ...any) { fmt.Printf(format+"\n", args...) }

func split(s string) (out []string) {
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return
}

func usage(s string) error { return errors.New("Usage: baton " + s) }

func confirm(question string, yes bool) bool {
	if yes {
		return true
	}
	if i, err := os.Stdin.Stat(); err != nil || i.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	fmt.Print(question + " [y/N] ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return slices.Contains([]string{"y", "yes"}, strings.ToLower(strings.TrimSpace(line)))
}

// ask is for what only the person knows. Without a person there, the answer is empty.
func ask(question string) string {
	if i, err := os.Stdin.Stat(); err != nil || i.Mode()&os.ModeCharDevice == 0 {
		return ""
	}
	fmt.Print(question + " ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line)
}

const unchanged = "Nothing changed. Add --yes to do it without asking."

// here is a warning for a server that others cannot reach yet.
func here(url string) string {
	if !client.IsLoopback(url) {
		return ""
	}
	return "\n\nOnly this computer can open that for now. To let others in, run deploy again with --domain or --url (see the README)."
}

func run(ctx context.Context, cmd string, args []string, o options) error {
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}
	// Commands that need no account.
	switch cmd {
	case "mcp":
		return client.ServeMCP(version)
	case "resumes": // a running copy asks this before a new program takes over from it
		fmt.Println(client.Resumes)
		return nil
	case "hub":
		return server.Run(version)
	case "healthy":
		return server.Healthy()
	case "hub-setup":
		if len(args) == 0 {
			return usage("hub-setup STEP")
		}
		out, err := server.Setup(ctx, version, args[0], args[1:]...)
		fmt.Print(out)
		return err
	case "notice":
		// Versions before 0.2.1 had AI tools run this each time the user sent a
		// message. A tool that still does must not see an error.
		return nil
	case "desk": // what Baton.app runs on a Mac
		return client.RunDesk(version)
	case "say":
		return client.SayFromApp()
	case "popup": // for seeing what one looks like
		if !client.Popup(arg(0), arg(1)) {
			return errors.New("this computer cannot show desktop notifications here")
		}
		return nil
	case "setup":
		return client.SetUp(version, say)
	case "join":
		if arg(0) == "" {
			return usage("join 'LINK'")
		}
		return client.JoinTeam(ctx, client.JoinOptions{Link: arg(0), Invite: os.Getenv("BATON_INVITE"), Device: o.device, Tools: split(o.clients)}, say)
	case "deploy":
		i, err := server.Deploy(ctx, server.DeployOptions{
			Dir: o.dir, Team: o.team, Ask: ask, Port: o.port, Domain: o.domain, URL: o.url, MailDomain: o.mailDomain,
			Owner: server.ToUsername(o.owner), OwnerName: o.name, Version: version,
		}, say)
		if err != nil {
			return err
		}
		if i.Link == "" {
			say("\n%s\n\nPeople, mail and settings were kept. Everyone gets this version with: baton update%s", client.Headline(i.Team+" is up to date."), here(i.URL))
			return nil
		}
		say("\n%s\n\nOpen this link to be its first member. Then invite others from the page.\n\n%s\n\nIt works once, for 48 hours. No browser at hand? Paste this into a terminal instead:\n%s%s", client.Headline(i.Team+" is running."), i.Link, i.Unix, here(i.URL))
		return nil
	case "doctor":
		bad, err := client.Doctor(ctx, version, say)
		if err == nil && bad > 0 {
			os.Exit(1)
		}
		return err
	case "update":
		return client.Update(ctx, say)
	case "leave":
		c, err := client.LoadConfig()
		if err != nil {
			return err
		}
		if !confirm(fmt.Sprintf("Remove Baton and this device's access to %s?", c.Team), o.yes) {
			say(unchanged)
			return nil
		}
		return client.Leave(ctx, say)
	case "notify":
		return client.SetNotify(arg(0), say)
	case "clients":
		return client.SetTools(split(o.addTool), o.print, say)
	case "langmail":
		return langmail()
	}
	// The words of the help, and the older ones for the same.
	switch {
	case cmd == "devices" && arg(0) == "add":
		cmd, args = "device", args[1:]
	case cmd == "devices" && arg(0) == "remove":
		if cmd = "sign out"; arg(1) == "" {
			return usage("devices remove ID")
		}
		args = args[1:]
	case cmd == "remove":
		if cmd = "revoke"; len(args) != 1 {
			return usage("remove USER")
		}
	}
	known := []string{"sign out", "resend", "open", "phone", "invite", "device", "team", "profile", "inbox", "read", "search", "project", "devices", "revoke"}
	if !slices.Contains(known, cmd) {
		return unknown(cmd)
	}

	b, err := client.Load()
	if err != nil {
		return err
	}
	switch cmd {
	case "open":
		if arg(0) == "browser" {
			return b.Open(ctx, say)
		}
		return b.Look(ctx, say)
	case "phone":
		return b.Phone(ctx, say)
	case "invite", "device":
		body := map[string]any{"user": b.Me()}
		if cmd == "invite" {
			if arg(0) == "" {
				return usage(`invite "Alex Kim" [--role …] [--knows a,b] [--admin] [--again]`)
			}
			// "Alex Kim" is a name, and "alex" a username.
			if first, _, more := strings.Cut(strings.TrimSpace(strings.Join(args, " ")), " "); more {
				body["user"], body["name"] = server.ToUsername(first), strings.Join(args, " ")
			} else {
				body["user"] = server.ToUsername(first)
			}
			for k, v := range map[string]any{"name": o.name, "role": o.role, "knows": split(o.knows), "admin": o.admin, "hours": o.hours, "again": o.again} {
				if o.given[k] {
					body[k] = v
				}
			}
		}
		var i client.Link
		if err := b.Hub.Call(ctx, "POST", "/api/invites", body, &i); err != nil {
			return err
		}
		if cmd == "device" {
			say("%s\n\n%s\n\nOr paste this into its terminal:\n%s\n\nEither works once, for %d hours.%s", client.Headline("Open this on your other computer."), i.Link, i.Command, i.Hours, here(i.Link))
			return nil
		}
		if i.Text == "" { // a server from before invites had words
			i.Text = i.Link
		}
		if i.Name == "" {
			i.Name = strings.Join(args, " ")
		}
		as := ""
		if o.role != "" {
			as = " (" + o.role + ")"
		}
		say("%s\n\n%s\n\nIt works once, for %d hours, on a phone or a computer. You get a notification when they are in.\nSent it to the wrong person? Cancel it: baton remove %s%s", client.Headline("An invite for "+i.Name+as+". Send these two lines privately:"), i.Text, i.Hours, i.User, here(i.Link))
	case "resend":
		return b.Resend(ctx, say)
	case "team":
		t, err := b.Team(ctx)
		if o.all {
			t, err = b.Everybody(ctx)
		}
		if err != nil {
			return err
		}
		say("%s\n\n%s", client.Headline(t.Name), t.List(b.Invited(ctx)...))
	case "profile":
		change := map[string]any{}
		for k, v := range map[string]any{"name": o.name, "role": o.role, "knows": split(o.knows)} {
			if o.given[k] {
				change[k] = v
			}
		}
		me, err := b.Person(ctx, b.Me())
		if err == nil && len(change) > 0 {
			err = b.Hub.Call(ctx, "PATCH", "/api/me", change, me)
		}
		if err != nil {
			return err
		}
		say("%s", me)
	case "inbox", "read", "search", "project":
		text, err := b.Show(ctx, cmd, strings.Join(args, " "))
		if err != nil {
			return err
		}
		say("%s", text)
	case "devices":
		who := b.Me()
		if arg(0) != "" {
			m, err := b.Anybody(ctx, arg(0))
			if err != nil {
				return err
			}
			who = m.User
		}
		all, err := b.Devices(ctx, who)
		if err != nil {
			return err
		}
		for _, d := range all {
			say("%s", client.Row(d.Name, d.ID+" · added "+fmt.Sprintf("%.10s", d.CreatedAt)))
		}
		if len(all) == 0 {
			say("No devices.")
		} else if who == b.Me() {
			say("\nAdd one: baton devices add     Sign one out: baton devices remove ID")
		}
	case "sign out":
		all, err := b.Devices(ctx, b.Me())
		if err != nil {
			return err
		}
		id := strings.Join(args, " ")
		i := slices.IndexFunc(all, func(d client.Device) bool { return d.ID == id || strings.EqualFold(d.Name, id) })
		if i < 0 {
			return fmt.Errorf("You have no device %q. See them all: baton devices", id)
		}
		if err := b.Hub.Call(ctx, "DELETE", "/api/members/"+b.Me()+"/devices/"+all[i].ID, nil, nil); err != nil {
			return err
		}
		say("%s is signed out.", all[i].Name)
	case "revoke":
		if arg(0) == "" {
			return usage("revoke USER [DEVICE-ID]")
		}
		m, err := b.Anybody(ctx, arg(0))
		if err != nil && arg(1) == "" {
			// Someone who was invited and has not come yet.
			var i struct{ Name string }
			if !confirm(fmt.Sprintf("%s has not joined. Cancel their invite?", arg(0)), o.yes) {
				say(unchanged)
				return nil
			}
			if b.Hub.Call(ctx, "DELETE", "/api/invites/"+url.PathEscape(strings.ToLower(arg(0))), nil, &i) == nil {
				say("The invite for %s is cancelled. The link no longer works.", i.Name)
				return nil
			}
		}
		if err != nil {
			return err
		}
		path := "/api/members/" + m.User
		if arg(1) != "" {
			path += "/devices/" + arg(1)
		} else if !confirm(fmt.Sprintf("Remove %s from this server and sign out all their devices? Their mail stays on the server.", m), o.yes) {
			say(unchanged)
			return nil
		}
		var r struct{ Revoked int }
		if err := b.Hub.Call(ctx, "DELETE", path, nil, &r); err != nil {
			return err
		}
		say("Signed out %d device(s).", r.Revoked)
	}
	return nil
}

// langmail starts Langmail with the saved password, so it is in no settings
// file. It may not send by itself: sending goes through Baton's checks.
func langmail() error {
	c, err := client.LoadConfig()
	if err != nil {
		return err
	}
	password, err := client.LoadPassword(c.Address)
	if err != nil {
		return err
	}
	npx, err := exec.LookPath("npx")
	if err != nil {
		return errors.New("Langmail is a Node program, and npx is not on this computer. Baton itself does not need it.")
	}
	cmd := exec.Command(npx, "-y", "langmail-mcp@3.1.0")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "STALWART_URL="+c.URL, "STALWART_USERNAME="+c.Address, "STALWART_PASSWORD="+password, "MCP_ACCESS=no-send")
	return cmd.Run()
}

func main() {
	if client.InApp() && !slices.Contains([]string{"say"}, append(os.Args, "")[1]) {
		os.Args = []string{os.Args[0], "desk"} // Windows and macOS add words of their own
	}
	words, o, err := parse(os.Args[1:])
	if err == nil {
		switch {
		case o.version:
			fmt.Println(version)
			return
		case len(words) > 0 && words[0] == "help":
			words, o.help = words[1:], true
			fallthrough
		case o.help || len(words) == 0:
			if len(words) > 0 {
				if text := about(words[0]); text != "" {
					fmt.Println(text)
					return
				}
				err = unknown(words[0])
				break
			}
			fmt.Print(headings.ReplaceAllStringFunc(fmt.Sprintf(help, version), client.Bold))
			return
		}
	}
	if err == nil {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		err = run(ctx, words[0], words[1:], o)
		stop()
	}
	if name, isOption := strings.CutPrefix(fmt.Sprint(err), "flag provided but not defined: -"); isOption {
		err = fmt.Errorf("Unknown option --%s. What there is: %s --help", name, strings.TrimSpace("baton "+strings.Join(words, " ")))
	}
	if err != nil {
		text := err.Error()
		fmt.Fprintln(os.Stderr, strings.ToUpper(text[:1])+text[1:])
		os.Exit(1)
	}
}
