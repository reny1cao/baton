package client

import (
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http/httpproxy"

	"github.com/reny1cao/baton/internal/jmap"
)

// Some computers reach the internet only through a proxy. The variables that
// curl reads come first, then the system's own setting on macOS: apps opened
// from the desktop see no variables.

// parseScutil reads what `scutil --proxy` prints: the proxy in macOS System Settings.
func parseScutil(text string) *httpproxy.Config {
	get := func(key string) string {
		if m := regexp.MustCompile(`(?m)^ *` + key + ` : (.+)$`).FindStringSubmatch(text); m != nil {
			return strings.TrimSpace(m[1])
		}
		return ""
	}
	if get("HTTPSEnable") != "1" || get("HTTPSProxy") == "" || get("HTTPSPort") == "" {
		return nil
	}
	skip := []string{"localhost", "127.0.0.1", "::1"}
	if m := regexp.MustCompile(`ExceptionsList : <array> \{([^}]*)\}`).FindStringSubmatch(text); m != nil {
		for _, x := range regexp.MustCompile(`(?m)^ *\d+ : (.+)$`).FindAllStringSubmatch(m[1], -1) {
			// macOS writes "every name under it" with a star, and may shorten an address range.
			name := strings.TrimPrefix(strings.TrimSpace(x[1]), "*")
			if !strings.Contains(name, "/") {
				skip = append(skip, name)
			}
		}
	}
	return &httpproxy.Config{HTTPSProxy: "http://" + get("HTTPSProxy") + ":" + get("HTTPSPort"), NoProxy: strings.Join(skip, ",")}
}

var proxy struct {
	sync.Mutex
	at   time.Time
	find func(*url.URL) (*url.URL, error)
}

// People turn proxies on and off while their AI tools stay open, so it looks again every 10 seconds.
func proxyFor(r *http.Request) (*url.URL, error) {
	proxy.Lock()
	defer proxy.Unlock()
	if proxy.find == nil || time.Since(proxy.at) > 10*time.Second {
		c := httpproxy.FromEnvironment()
		if c.HTTPSProxy == "" && runtime.GOOS == "darwin" {
			if out, err := exec.Command("/usr/sbin/scutil", "--proxy").Output(); err == nil {
				if s := parseScutil(string(out)); s != nil {
					c = s
				}
			}
		}
		proxy.find, proxy.at = c.ProxyFunc(), time.Now()
	}
	return proxy.find(r.URL)
}

var web = func() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = proxyFor
	return &http.Client{Transport: t, CheckRedirect: jmap.NoRedirects}
}()
