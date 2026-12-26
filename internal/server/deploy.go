package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
	"golang.org/x/text/unicode/norm"

	"github.com/reny1cao/baton/internal/client"
)

// `baton deploy`: writes a small folder, starts it with Docker Compose and sets
// the mail server up. Safe to run again: it keeps secrets, people and mail.

const (
	stalwartImage = "stalwartlabs/stalwart:v1.3.2"
	releases      = "https://github.com/reny1cao/baton/releases/download/v"
)

type DeployOptions struct {
	Dir, Team string
	Port      int
	// Public domain: the hub gets a certificate for it.
	Domain string
	// Address people use when your own proxy, VPN or tunnel provides HTTPS.
	URL        string
	MailDomain string
	// Gets an admin invite. Without it, only a new team's first person does.
	Owner, OwnerName string
	Version          string
	// Asks the person at the keyboard. An empty answer means that there is none.
	Ask func(question string) string
}

// ToUsername makes "Alex Kim" and "Alex@…" into usable usernames.
func ToUsername(s string) string {
	s, _, _ = strings.Cut(strings.ToLower(norm.NFKD.String(s)), "@")
	s = regexp.MustCompile(`[^a-z0-9._-]`).ReplaceAllString(strings.Join(strings.Fields(s), "."), "")
	s = strings.TrimLeft(s, "0123456789._-")
	return s[:min(31, len(s))]
}

func composeFile(domain string) string {
	ports, tls, proxied := `      - "127.0.0.1:${PORT}:8080"`, "", `"${TRUST_PROXY}"`
	if domain != "" {
		ports = "      - \"80:8080\"\n      - \"443:8443\""
		tls = "\n      DOMAIN: \"${PUBLIC_DOMAIN}\""
		proxied = `"0"`
	}
	return `# Written by baton deploy. Settings and secrets are in .env beside this file.
name: baton
services:
  stalwart:
    image: ${STALWART_IMAGE:-` + stalwartImage + `}
    restart: unless-stopped
    # No ports: only the hub can reach it.
    environment:
      STALWART_RECOVERY_ADMIN: "admin:${ADMIN_PASSWORD}"
      STALWART_HOSTNAME: "${MAIL_HOSTNAME}"
      STALWART_PUBLIC_URL: "${PUBLIC_URL}"
    volumes:
      - stalwart-config:/etc/stalwart
      - stalwart-data:/var/lib/stalwart
    networks: [inside]

  hub:
    # The program needs nothing from its image, so it uses the one that is here anyway.
    image: ${STALWART_IMAGE:-` + stalwartImage + `}
    restart: unless-stopped
    entrypoint: ["/app/baton"]
    command: ["hub"]
    user: "${RUN_AS}"
    read_only: true
    # Otherwise Docker makes two empty volumes, which the image asks for, on every deploy.
    tmpfs: [/etc/stalwart, /var/lib/stalwart]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    environment:
      STALWART_URL: "http://stalwart:8080"
      ADMIN_PASSWORD: "${ADMIN_PASSWORD}"
      MAIL_DOMAIN: "${MAIL_DOMAIN}"
      MAIL_HOSTNAME: "${MAIL_HOSTNAME}"
      PUBLIC_URL: "${PUBLIC_URL}"
      TEAM: "${TEAM}"
      TRUST_PROXY: ` + proxied + tls + `
    volumes:
      - ./app:/app:ro
      - ./hub:/data
    ports:
` + ports + `
    healthcheck:
      test: ["CMD", "/app/baton", "healthy"]
      interval: 10s
      start_period: 60s
      start_interval: 1s
    depends_on: [stalwart]
    networks: [inside, outside]

networks:
  # No route out: the mail server cannot reach the internet, or be reached from it.
  inside:
    internal: true
  outside: {}
volumes:
  stalwart-config: {}
  stalwart-data: {}
`
}

func readEnv(path string) (keys []string, env map[string]string, err error) {
	env = map[string]string{}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	for line := range strings.Lines(string(data)) {
		if m := regexp.MustCompile(`^(\w+)=(.*?)\s*$`).FindStringSubmatch(line); m != nil {
			v := m[2]
			if len(v) > 1 && v[0] == '\'' && v[len(v)-1] == '\'' {
				v = v[1 : len(v)-1]
			}
			keys, env[m[1]] = append(keys, m[1]), v
		}
	}
	return
}

var platforms = [][2]string{{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}, {"windows", "amd64"}, {"windows", "arm64"}}

// gatherPrograms puts the program for every system into dir, for people to
// download, and the one the hub runs. They come from beside this program when
// it was built from source, and otherwise from its release.
func gatherPrograms(ctx context.Context, dir, version, dockerArch string, say client.Printer) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	var sums []byte
	released := func() (string, error) {
		if sums != nil {
			return string(sums), nil
		}
		say("Getting Baton %s for the other systems", version)
		sums, err = client.Fetch(ctx, releases+version+"/SHA256SUMS")
		return string(sums), err
	}
	files := make([][]byte, len(platforms))
	var missing []int
	for i, p := range platforms {
		name := client.PlatformFile(p[0], p[1])
		from := filepath.Join(filepath.Dir(self), name)
		if p[0] == runtime.GOOS && p[1] == runtime.GOARCH {
			from = self
		}
		if files[i], err = os.ReadFile(from); err != nil {
			missing = append(missing, i)
		}
	}
	if missing != nil {
		list, err := released()
		if err != nil {
			return fmt.Errorf("%w. If you built Baton yourself, run build.sh first: it makes the program for every system", err)
		}
		errs := make([]error, len(platforms))
		var all sync.WaitGroup
		for _, i := range missing {
			all.Go(func() {
				name := client.PlatformFile(platforms[i][0], platforms[i][1])
				if files[i], errs[i] = client.Fetch(ctx, releases+version+"/"+name); errs[i] == nil {
					errs[i] = client.Checked(list, name, files[i])
				}
			})
		}
		all.Wait()
		if err := errors.Join(errs...); err != nil {
			return err
		}
	}
	list := ""
	for i, p := range platforms {
		name := client.PlatformFile(p[0], p[1])
		if err := put(filepath.Join(dir, name), files[i], 0o644); err != nil {
			return err
		}
		sum := sha256.Sum256(files[i])
		list += hex.EncodeToString(sum[:]) + "  " + name + "\n"
		if p[0] == "linux" && p[1] == dockerArch {
			if err := put(filepath.Join(dir, "baton"), files[i], 0o755); err != nil {
				return err
			}
		}
	}
	return put(filepath.Join(dir, "SHA256SUMS"), []byte(list), 0o644)
}

// put replaces a file whole: the hub that is running keeps the old one until it restarts.
func put(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := errors.Join(os.Chmod(tmp, mode), os.Rename(tmp, path)); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

var domainName = regexp.MustCompile(`(?i)^(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

// Deployed is the Baton server. Link and Unix, the line for a terminal, are for
// its first member, and empty when the team has people already.
type Deployed struct{ Team, URL, Link, Unix string }

func Deploy(ctx context.Context, o DeployOptions, say client.Printer) (*Deployed, error) {
	o.Domain, o.MailDomain = strings.ToLower(o.Domain), strings.ToLower(o.MailDomain)
	if o.Domain != "" && !domainName.MatchString(o.Domain) {
		return nil, fmt.Errorf("%q is not a domain name.", o.Domain)
	}
	if o.URL != "" && !strings.HasPrefix(o.URL, "https://") && !client.IsLoopback(o.URL) {
		return nil, errors.New("--url must start with https://, because passwords travel over it. Put a proxy, Tailscale Serve or a tunnel in front.")
	}
	if o.Owner != "" {
		if err := usernameProblem(o.Owner); err != nil {
			return nil, fmt.Errorf("--owner: %w", err)
		}
	}
	if exec.Command("docker", "compose", "version").Run() != nil {
		return nil, errors.New("Docker with Compose is needed, and it is not installed.")
	}
	arch, err := exec.Command("docker", "version", "--format", "{{.Server.Arch}}").Output()
	if err != nil {
		return nil, errors.New("Docker is installed but not running, or you are not allowed to use it.")
	}
	dockerArch := strings.TrimSpace(string(arch))
	if dockerArch != "amd64" && dockerArch != "arm64" {
		return nil, fmt.Errorf("There is no version for a %s server.", dockerArch)
	}

	dir, err := filepath.Abs(o.Dir)
	if err != nil {
		return nil, err
	}
	envPath := filepath.Join(dir, ".env")
	keys, env, err := readEnv(envPath)
	if err != nil {
		return nil, fmt.Errorf("The settings of this Baton server cannot be read. Run this as the user who set it up. (%w)", err)
	}
	known := len(keys) > 0
	if !known {
		if err := alreadyHere(dir); err != nil {
			return nil, err
		}
		// The name is on every page and in every invite.
		if o.Team == "" && o.Ask != nil {
			o.Team = o.Ask("This starts a Baton server on this computer. What is your team called?")
		}
	}
	url := o.URL
	local := url == "" && o.Domain == "" && (env["PUBLIC_URL"] == "" || client.IsLoopback(env["PUBLIC_URL"]))
	moved := o.Port != 0
	if !moved {
		if o.Port, _ = strconv.Atoi(env["PORT"]); o.Port == 0 {
			o.Port = 7460
		}
	}
	switch {
	case o.Domain != "":
		url = "https://" + o.Domain
	case url == "" && env["PUBLIC_URL"] != "" && !(local && moved):
		url = env["PUBLIC_URL"]
	case url == "":
		url = fmt.Sprintf("http://localhost:%d", o.Port)
	}
	// Run again without --domain, the team keeps the one it has.
	if o.Domain == "" && o.URL == "" && env["PUBLIC_DOMAIN"] != "" {
		o.Domain = env["PUBLIC_DOMAIN"]
	}
	mail := firstOf(strings.ToLower(env["MAIL_DOMAIN"]), o.MailDomain, o.Domain, "team.internal")
	if o.MailDomain != "" && o.MailDomain != mail {
		return nil, fmt.Errorf("This team already uses %s. The mail domain cannot change after the first deploy.", mail)
	}
	if err := errors.Join(os.MkdirAll(filepath.Join(dir, "app"), 0o755), os.MkdirAll(filepath.Join(dir, "hub"), 0o700)); err != nil {
		return nil, err
	}
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
	set := func(k, v string) {
		if _, ok := env[k]; !ok {
			keys = append(keys, k)
		}
		env[k] = v
	}
	// Values set by hand, such as another image, stay.
	set("TEAM", strings.NewReplacer("'", "", "\n", "", "$", "").Replace(firstOf(o.Team, env["TEAM"], "Our team")))
	set("PUBLIC_URL", strings.TrimRight(url, "/"))
	set("PORT", fmt.Sprint(o.Port))
	set("MAIL_DOMAIN", mail)
	set("MAIL_HOSTNAME", "mail."+mail)
	set("ADMIN_PASSWORD", firstOf(env["ADMIN_PASSWORD"], base64.RawURLEncoding.EncodeToString(secret)))
	runAs := "1000:1000"
	if runtime.GOOS != "windows" {
		runAs = fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	}
	// The hub's files belong to whoever deployed first.
	set("RUN_AS", firstOf(env["RUN_AS"], runAs))
	set("TRUST_PROXY", map[bool]string{true: "1", false: "0"}[o.Domain == "" && !client.IsLoopback(url)])
	set("PUBLIC_DOMAIN", o.Domain)
	text := "# Secrets for this Baton server. Keep private and back up with the volumes.\n"
	for _, k := range keys {
		text += k + "='" + env[k] + "'\n"
	}
	if err := put(envPath, []byte(text), 0o600); err != nil {
		return nil, err
	}
	// After a deploy with sudo, whoever set this up must still be able to read it.
	if user, group := 0, 0; os.Getuid() == 0 {
		if _, err := fmt.Sscanf(env["RUN_AS"], "%d:%d", &user, &group); err == nil {
			_ = os.Chown(envPath, user, group)
		}
	}
	if err := put(filepath.Join(dir, "compose.yaml"), []byte(composeFile(o.Domain)), 0o644); err != nil {
		return nil, err
	}
	if err := gatherPrograms(ctx, filepath.Join(dir, "app"), o.Version, dockerArch, say); err != nil {
		return nil, err
	}

	docker := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "docker", append([]string{"compose"}, args...)...)
		cmd.Dir = dir
		var problem strings.Builder
		cmd.Stderr = &problem
		out, err := cmd.Output()
		if err != nil {
			lines := strings.Split(strings.TrimSpace(problem.String()+string(out)), "\n")
			return "", fmt.Errorf("docker compose %s failed:\n%s", args[0], strings.Join(lines[max(0, len(lines)-8):], "\n"))
		}
		return strings.TrimSpace(string(out)), nil
	}
	inHub := func(args ...string) (string, error) {
		return docker(append([]string{"run", "--rm", "-T", "--no-deps", "hub", "hub-setup"}, args...)...)
	}
	owner, step := o.Owner, "invite"
	if owner == "" {
		owner, step = defaultOwner(), "first-invite"
	}
	invitation := ""
	for _, s := range []struct {
		say string
		run func() (string, error)
	}{
		// The first version had a third container, for certificates. Orphans are what is left of it.
		{"Starting the mail server", func() (string, error) { return docker("up", "-d", "--remove-orphans", "stalwart") }},
		{"Setting it up", func() (string, error) {
			out, err := inHub("first")
			if err == nil && out == "restart" {
				_, err = docker("restart", "stalwart")
			}
			return "", err
		}},
		{"", func() (string, error) { return inHub("configure") }},
		{"", func() (string, error) { return docker("restart", "stalwart") }},
		// Stopped first, so its state file has one writer.
		{"", func() (string, error) { return docker("rm", "--stop", "--force", "hub") }},
		{"", func() (out string, err error) {
			invitation, err = inHub(step, owner, o.OwnerName)
			return
		}},
		{"Starting the hub", func() (string, error) { return docker("up", "-d", "--wait", "--wait-timeout", "120", "hub") }},
	} {
		if s.say != "" {
			say("· %s", s.say)
		}
		if _, err := s.run(); err != nil {
			// The team may have had a hub that worked: do not leave it without one.
			if known {
				_, _ = docker("up", "-d", "--no-deps", "hub")
			}
			return nil, err
		}
	}
	// Written by the first version, which ran on Node.
	for _, f := range []string{"baton.mjs", "baton.tgz"} {
		os.Remove(filepath.Join(dir, "app", f))
	}
	if o.Domain != "" {
		say("· Getting a certificate for %s", o.Domain)
		if err := answers(ctx, env["PUBLIC_URL"], 90*time.Second); err != nil {
			say("  %s does not answer yet (%v). Check that %s points to this server and that ports 80 and 443 are open. Logs: docker compose --project-directory %s logs hub", url, err, o.Domain, dir)
		}
	}
	d := &Deployed{Team: env["TEAM"], URL: env["PUBLIC_URL"]}
	d.Unix, d.Link, _ = strings.Cut(invitation, "\n")
	return d, nil
}

// alreadyHere stops a second deploy from another folder: it would take over the containers and mail of the first.
func alreadyHere(dir string) error {
	project := firstOf(os.Getenv("COMPOSE_PROJECT_NAME"), "baton")
	volume := project + "_stalwart-data"
	if exec.Command("docker", "volume", "inspect", volume).Run() != nil {
		return nil
	}
	where := "another folder"
	out, _ := exec.Command("docker", "ps", "-a", "--filter", "label=com.docker.compose.project="+project, "--format", `{{.Label "com.docker.compose.project.working_dir"}}`).Output()
	if first, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); first != "" && first != dir {
		where = first
	}
	return fmt.Errorf("This computer already has a Baton server, set up in %s. To update it, run this again with --dir and that folder. Nothing was changed. (Its mail is in the Docker volume %s.)", where, volume)
}

func firstOf(s ...string) string {
	return s[max(0, slices.IndexFunc(s, func(x string) bool { return x != "" }))]
}

func answers(ctx context.Context, url string, d time.Duration) (err error) {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second) {
		if _, err = client.Fetch(ctx, url+"/healthz"); err == nil {
			return nil
		}
	}
	if inner := errors.Unwrap(err); inner != nil {
		return inner
	}
	return err
}

func defaultOwner() string {
	if u, err := user.Current(); err == nil {
		_, name, found := strings.Cut(u.Username, `\`)
		if !found {
			name = u.Username
		}
		if name = ToUsername(name); usernameProblem(name) == nil {
			return name
		}
	}
	return "owner"
}

// ---- Inside the container -----------------------------------------------------

func options(version string) (Options, error) {
	o := Options{Version: version, Data: firstOf(os.Getenv("DATA_DIR"), "/data"), Programs: firstOf(os.Getenv("PROGRAMS_DIR"), "/app"), Team: firstOf(os.Getenv("TEAM"), "Team"), TrustProxy: os.Getenv("TRUST_PROXY") == "1"}
	for k, v := range map[string]*string{"STALWART_URL": &o.StalwartURL, "ADMIN_PASSWORD": &o.AdminPassword, "MAIL_DOMAIN": &o.Domain, "PUBLIC_URL": &o.PublicURL} {
		if *v = os.Getenv(k); *v == "" {
			return o, fmt.Errorf("%s is not set.", k)
		}
	}
	return o, nil
}

// Run serves the hub until it is told to stop.
func Run(version string) error {
	o, err := options(version)
	if err != nil {
		return err
	}
	h, err := NewHub(o)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := h.split(ctx); err != nil { // Setup did it, unless the hub was started without that
		return err
	}
	h.push.start(ctx)
	plain := &http.Server{Addr: ":8080", Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	servers := []*http.Server{plain}
	failed := make(chan error, 2)
	if domain := os.Getenv("DOMAIN"); domain != "" {
		certs, err := certificates(domain, filepath.Join(o.Data, "certificates"))
		if err != nil {
			return err
		}
		// Port 80 proves the domain is ours and sends browsers to https.
		toHTTPS := certs.HTTPHandler(nil)
		plain.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" {
				h.ServeHTTP(w, r)
			} else {
				toHTTPS.ServeHTTP(w, r)
			}
		})
		secure := &http.Server{Addr: ":8443", Handler: h, TLSConfig: certs.TLSConfig(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute, ErrorLog: log.New(quiet{}, "", 0)}
		servers = append(servers, secure)
		go func() { failed <- secure.ListenAndServeTLS("", "") }()
	}
	go func() { failed <- plain.ListenAndServe() }()
	log.Print("The hub is ready.")
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
		for _, s := range servers {
			_ = s.Close()
		}
		return nil
	}
}

// certificates come from Let's Encrypt, and are kept and renewed. ACME_DIRECTORY names another authority.
func certificates(domain, dir string) (*autocert.Manager, error) {
	m := &autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(dir), HostPolicy: autocert.HostWhitelist(domain)}
	if d := os.Getenv("ACME_DIRECTORY"); d != "" {
		m.Client = &acme.Client{DirectoryURL: d}
		if ca := os.Getenv("ACME_CA"); ca != "" {
			pem, err := os.ReadFile(ca)
			if err != nil {
				return nil, err
			}
			pool := x509.NewCertPool()
			pool.AppendCertsFromPEM(pem)
			m.Client.HTTPClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
		}
	}
	return m, nil
}

// Healthy is what Docker asks.
func Healthy() error {
	_, err := client.Fetch(context.Background(), "http://127.0.0.1:8080/healthz")
	return err
}

// Setup is one step of a deployment.
func Setup(ctx context.Context, version, step string, args ...string) (string, error) {
	o, err := options(version)
	if err != nil {
		return "", err
	}
	mail := newStalwart(o.StalwartURL, adminUser, o.AdminPassword)
	if err := mail.waitReady(ctx, 90*time.Second); err != nil {
		return "", err
	}
	switch step {
	case "first":
		restart, err := mail.bootstrap(ctx, os.Getenv("MAIL_HOSTNAME"), o.Domain)
		if restart {
			return "restart", err
		}
		return "", err
	case "configure":
		return "", mail.configure(ctx)
	}
	h, err := NewHub(o)
	if err != nil {
		return "", err
	}
	if err := h.setUpRecord(ctx); err != nil {
		return "", err
	}
	if err := h.split(ctx); err != nil {
		return "", err
	}
	if step == "first-invite" && !h.Empty() {
		return "", nil
	}
	yes, r := true, inviteRequest{User: args[0]}
	r.Admin = &yes
	if len(args) > 1 && args[1] != "" {
		r.Name = &args[1]
	}
	link, err := h.Invite(ctx, r)
	if err != nil {
		return "", err
	}
	unix, _ := h.commands(link)
	return unix + "\n" + link, nil
}
