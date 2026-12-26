// Package client is Baton on a person's own computer: their mailbox, the team's
// state worked out from it, the tools their AI uses, and the setup of those AI tools.
package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	account "os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
)

// Home is where Baton keeps its things on this computer.
func Home(parts ...string) string {
	dir := os.Getenv("BATON_HOME")
	if dir == "" {
		dir = userHome(".baton")
	}
	return filepath.Join(append([]string{dir}, parts...)...)
}
func userHome(parts ...string) string {
	h, _ := os.UserHomeDir()
	return filepath.Join(append([]string{h}, parts...)...)
}

// trial is true where Baton is only tried: with a folder of its own, or as a user who
// is not the one of this computer. It leaves the app, the clock and the menu bar alone,
// since a computer has them once.
func trial() bool {
	if os.Getenv("BATON_HOME") != "" {
		return true
	}
	u, err := account.Current()
	if err != nil {
		return false
	}
	a, err1 := os.Stat(userHome())
	b, err2 := os.Stat(u.HomeDir)
	return err1 == nil && err2 == nil && !os.SameFile(a, b)
}

// Config is which team this computer is on, and as whom. The password is kept apart from it.
type Config struct {
	URL     string `json:"url"`
	Team    string `json:"team"`
	User    string `json:"user"`
	Address string `json:"address"`
	Device  string `json:"device"`
	// false: no desktop notifications.
	Notify *bool `json:"notify,omitempty"`
	// Patterns the secret check lets through, for false alarms.
	Allow []string `json:"allow,omitempty"`
}

func (c *Config) Quiet() bool { return c.Notify != nil && !*c.Notify }

var ErrNotJoined = errors.New("This computer has not joined a team. Paste the line from your invite in a terminal.")

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s is damaged: %w", path, err)
	}
	return nil
}

// writePrivate replaces a file in one step, readable only by this person.
func writePrivate(path string, data []byte) error {
	return replaceFile(path, data, 0o600)
}
func replaceFile(path string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return rename(tmp.Name(), path)
}

// rename retries on Windows, where a virus scanner may hold a new file for a moment.
func rename(from, to string) error {
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		err := os.Rename(from, to)
		if err == nil || runtime.GOOS != "windows" || time.Now().After(end) {
			return err
		}
	}
}

func LoadConfig() (*Config, error) {
	var c Config
	switch err := readJSON(Home("config.json"), &c); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, ErrNotJoined
	case err != nil:
		return nil, err
	}
	return &c, nil
}
func (c *Config) Save() error {
	data, _ := json.MarshalIndent(c, "", "  ")
	return writePrivate(Home("config.json"), append(data, '\n'))
}

// desktopEnv puts back the variables that lead to the Linux desktop. Some AI
// tools start MCP servers without them, and then the keyring and notifications
// would fail. The addresses are standard ones.
func desktopEnv() []string {
	if runtime.GOOS != "linux" {
		return os.Environ()
	}
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = fmt.Sprintf("/run/user/%d", os.Getuid())
		os.Setenv("XDG_RUNTIME_DIR", dir)
	}
	if bus := filepath.Join(dir, "bus"); os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" && exists(bus) {
		os.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+bus)
	}
	return os.Environ()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// ---- Password ---------------------------------------------------------------

const keyService = "baton"

func passwordFile() string { return Home("password") }

// within gives up on a keyring that waits for a person who is not there.
func within[T any](d time.Duration, fn func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	c := make(chan result, 1)
	go func() {
		v, err := fn()
		c <- result{v, err}
	}()
	select {
	case r := <-c:
		return r.v, r.err
	case <-time.After(d):
		var zero T
		return zero, errors.New("no answer")
	}
}

// SavePassword keeps the password in the system's own store where there is one, and says where it went.
func SavePassword(account, password string) (string, error) {
	screen := runtime.GOOS != "linux" || os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	if os.Getenv("BATON_PASSWORD_STORE") != "file" && screen {
		desktopEnv()
		got, err := within(20*time.Second, func() (string, error) {
			if err := keyring.Set(keyService, account, password); err != nil {
				return "", err
			}
			return keyring.Get(keyService, account)
		})
		if err == nil && got == password {
			os.Remove(passwordFile())
			return map[string]string{"darwin": "the macOS keychain", "windows": "Windows Credential Manager"}[runtime.GOOS] + map[bool]string{true: "your system keyring"}[runtime.GOOS == "linux"], nil
		}
	}
	return passwordFile() + " (readable only by you)", writePrivate(passwordFile(), []byte(password))
}

func LoadPassword(account string) (string, error) {
	if data, err := os.ReadFile(passwordFile()); err == nil {
		return strings.TrimSpace(string(data)), nil
	}
	env := desktopEnv()
	if p, err := within(10*time.Second, func() (string, error) { return keyring.Get(keyService, account) }); err == nil && p != "" {
		return p, nil
	}
	if runtime.GOOS == "linux" { // where the first version of Baton put it
		cmd := exec.Command("secret-tool", "lookup", "service", keyService, "account", account)
		cmd.Env = env
		if out, err := cmd.Output(); err == nil && len(out) > 0 {
			return strings.TrimSpace(string(out)), nil
		}
	}
	return "", errors.New("The password for this device is missing. Ask an admin for a new invite.")
}

func ForgetPassword(account string) {
	os.Remove(passwordFile())
	env := desktopEnv()
	_, _ = within(10*time.Second, func() (bool, error) { return true, keyring.Delete(keyService, account) })
	if runtime.GOOS == "linux" {
		cmd := exec.Command("secret-tool", "clear", "service", keyService, "account", account)
		cmd.Env = env
		_ = cmd.Run()
	}
}
