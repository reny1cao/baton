package wire

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strings"
)

// The secret check stops credentials leaving in a message or a file. It applies
// to everything sent, whether a person or an agent wrote it.

var patterns = []struct {
	what string
	re   *regexp.Regexp
}{
	{"a private key", regexp.MustCompile(`-----BEGIN (?:[A-Z]+ )*PRIVATE KEY(?: BLOCK)?-----`)},
	{"an AWS access key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"a GitHub token", regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})\b`)},
	{"a GitLab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{"an API key", regexp.MustCompile(`\bsk-(?:ant-|proj-|live-|or-)?[A-Za-z0-9_-]{24,}`)},
	{"a Stripe key", regexp.MustCompile(`\b[rs]k_live_[A-Za-z0-9]{20,}`)},
	{"a Slack token", regexp.MustCompile(`\bxox[abeoprs]-[A-Za-z0-9-]{10,}`)},
	{"a Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{"an npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
	{"a Baton server password", regexp.MustCompile(`\bapp_[a-z0-9]{30,}\b`)},
	{"a signed token (JWT)", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
}
var (
	inURL       = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s:/@]+:([^\s@/]{6,})@`)
	notInURL    = regexp.MustCompile(`(?i)^(?:\*+$|x+$|<|\$|\{|password$|pass$|secret$)`)
	assigned    = regexp.MustCompile(`(?i)\b[A-Z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key|access[_-]?key)["']?\s*[:=]\s*["']?([^\s"',;]{12,})`)
	placeholder = regexp.MustCompile(`(?i)^(?:[<${*x.]|your|example|changeme|placeholder|process\.|env\.|os\.|config\.|redacted)`)
	digit       = regexp.MustCompile(`\d`)
	letter      = regexp.MustCompile(`(?i)[a-z]`)
)

// Bits per character: random keys score high, words and paths low.
func entropy(s string) float64 {
	n, count := map[rune]float64{}, 0.0
	for _, r := range s {
		n[r]++
		count++
	}
	sum := 0.0
	for _, k := range n {
		sum -= k / count * math.Log2(k/count)
	}
	return sum
}

// FindSecret says what kind of secret the text holds, or "". It never returns the secret.
func FindSecret(text string) string {
	for _, p := range patterns {
		if p.re.MatchString(text) {
			return p.what
		}
	}
	for _, m := range inURL.FindAllStringSubmatch(text, -1) {
		if !notInURL.MatchString(m[1]) {
			return "a password in a URL"
		}
	}
	for _, m := range assigned.FindAllStringSubmatch(text, -1) {
		v := m[1]
		if !placeholder.MatchString(v) && digit.MatchString(v) && letter.MatchString(v) && !strings.ContainsAny(v, "()[]") && entropy(v) > 3.2 {
			return "something that looks like a password or token"
		}
	}
	return ""
}

var (
	secretFile = regexp.MustCompile(`(?i)^(?:\.env(?:\..+)?|\.netrc|\.npmrc|\.pypirc|\.pgpass|id_(?:rsa|dsa|ecdsa|ed25519)|credentials(?:\.json)?|.*\.(?:pem|key|p12|pfx|keystore|jks|kdbx))$`)
	safeFile   = regexp.MustCompile(`(?i)^\.env\.(?:example|sample|template|dist)$`)
)

func IsSecretFile(path string) bool {
	name := filepath.Base(path)
	return secretFile.MatchString(name) && !safeFile.MatchString(name)
}

// NoSecret refuses text that holds a credential. Allowed patterns are removed first, for false alarms.
func NoSecret(text, where string, allow []*regexp.Regexp) error {
	for _, re := range allow {
		text = re.ReplaceAllString(text, "")
	}
	if what := FindSecret(text); what != "" {
		return fmt.Errorf("Not sent: %s contains %s. Remove it and say where the teammate can get their own copy.", where, what)
	}
	return nil
}
