package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
	"github.com/tailscale/hujson"

	"github.com/reny1cao/baton/skill"
)

// Finds the AI tools on this computer and adds Baton to each: one MCP entry,
// one skill and, where the tool has hooks, one that mentions new mail. Touches
// nothing else, keeps a backup, and can undo itself.

const entryName = "baton"

// Launch is how an AI tool starts this program.
type Launch struct {
	Command string
	Env     map[string]string
}

// entry is how a tool's settings name an MCP server, in the order people write it.
type entry struct {
	Type        string            `json:"type,omitempty"`
	Command     any               `json:"command"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Environment map[string]string `json:"environment,omitempty"`
	Enabled     bool              `json:"enabled,omitempty"`
}

func (l *Launch) plain() entry { return entry{Command: l.Command, Args: []string{"mcp"}, Env: l.Env} }
func (l *Launch) typed() entry {
	return entry{Type: "stdio", Command: l.Command, Args: []string{"mcp"}, Env: l.Env}
}
func (l *Launch) opencode() entry {
	return entry{Type: "local", Command: []string{l.Command, "mcp"}, Environment: l.Env, Enabled: true}
}

// Tool is one AI tool that Baton can set up.
type Tool struct {
	ID, Name string
	found    func() bool
	// Settings files. The first is the main one; others are written only if they already exist.
	settings func() []string
	at       string // the key that holds MCP servers. Empty: Codex, whose settings are TOML.
	entry    func(*Launch) entry
	skills   func() string // the folder with skills, for tools that read them
	hook     *hook
}

// hook is where a tool runs a program each time the user sends a message.
type hook struct {
	settings func() string
	event    string
	timeout  int // 5 seconds, in the tool's unit
}

func appData(parts ...string) string {
	switch runtime.GOOS {
	case "darwin":
		return userHome(append([]string{"Library", "Application Support"}, parts...)...)
	case "windows":
		if d := os.Getenv("APPDATA"); d != "" {
			return filepath.Join(append([]string{d}, parts...)...)
		}
		return userHome(append([]string{"AppData", "Roaming"}, parts...)...)
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(append([]string{d}, parts...)...)
	}
	return userHome(append([]string{".config"}, parts...)...)
}
func codexHome() string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return d
	}
	return userHome(".codex")
}
func onPath(cmd string) bool { _, err := exec.LookPath(cmd); return err == nil }
func in(parts ...string) func() string {
	return func() string { return userHome(parts...) }
}
func one(f func() string) func() []string { return func() []string { return []string{f()} } }

var Tools = []*Tool{
	{
		ID: "claude-code", Name: "Claude Code",
		found: func() bool { return onPath("claude") || exists(userHome(".claude.json")) },
		settings: one(func() string {
			if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
				return filepath.Join(d, ".claude.json")
			}
			return userHome(".claude.json")
		}),
		at: "mcpServers", entry: (*Launch).typed, skills: func() string { return filepath.Join(claudeHome(), "skills") },
		hook: &hook{func() string { return filepath.Join(claudeHome(), "settings.json") }, "UserPromptSubmit", 5},
	},
	{
		ID: "codex", Name: "Codex", found: func() bool { return onPath("codex") || exists(codexHome()) },
		settings: one(func() string { return filepath.Join(codexHome(), "config.toml") }), skills: in(".agents", "skills"),
		hook: &hook{func() string { return filepath.Join(codexHome(), "hooks.json") }, "UserPromptSubmit", 5},
	},
	{
		ID: "cursor", Name: "Cursor", found: func() bool { return exists(userHome(".cursor")) || onPath("cursor-agent") },
		settings: one(in(".cursor", "mcp.json")), at: "mcpServers", entry: (*Launch).plain, skills: in(".cursor", "skills"),
	},
	{
		ID: "antigravity", Name: "Antigravity",
		found: func() bool {
			return exists(userHome(".gemini", "antigravity")) || exists(userHome(".gemini", "config")) || exists(userHome(".gemini", "antigravity-cli")) || exists(userHome(".antigravity")) || onPath("agy") || onPath("antigravity")
		},
		// The first is the current location, the second the one early versions used.
		settings: func() []string {
			return []string{userHome(".gemini", "config", "mcp_config.json"), userHome(".gemini", "antigravity", "mcp_config.json")}
		},
		at: "mcpServers", entry: (*Launch).plain, skills: in(".gemini", "skills"),
	},
	{
		ID: "gemini", Name: "Gemini CLI", found: func() bool { return onPath("gemini") || exists(userHome(".gemini", "settings.json")) },
		settings: one(in(".gemini", "settings.json")), at: "mcpServers", entry: (*Launch).plain, skills: in(".gemini", "skills"),
		hook: &hook{in(".gemini", "settings.json"), "BeforeAgent", 5000},
	},
	{
		ID: "vscode", Name: "VS Code", found: func() bool { return exists(appData("Code", "User")) },
		settings: one(func() string { return appData("Code", "User", "mcp.json") }), at: "servers", entry: (*Launch).typed,
	},
	{
		ID: "windsurf", Name: "Windsurf", found: func() bool { return exists(userHome(".codeium", "windsurf")) },
		settings: one(in(".codeium", "windsurf", "mcp_config.json")), at: "mcpServers", entry: (*Launch).plain, skills: in(".codeium", "windsurf", "skills"),
	},
	{
		ID: "claude-desktop", Name: "Claude Desktop", found: func() bool { return exists(appData("Claude")) },
		settings: one(func() string { return appData("Claude", "claude_desktop_config.json") }), at: "mcpServers", entry: (*Launch).plain,
	},
	{
		ID: "opencode", Name: "OpenCode", found: func() bool { return onPath("opencode") || exists(userHome(".config", "opencode")) },
		settings: one(in(".config", "opencode", "opencode.json")), at: "mcp", entry: (*Launch).opencode, skills: in(".agents", "skills"),
	},
}

func readText(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

// readSettings is empty for a file that is not there. A file that cannot be
// read is an error: taken for empty, it would be replaced and lost.
func readSettings(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s cannot be read, so it was left alone: %w", path, errors.Unwrap(err))
	}
	return string(data), nil
}

// backup keeps the first copy: it is the file as it was before Baton.
func backup(path string) error {
	text, err := readSettings(path)
	if err != nil || !exists(path) || exists(path+".before-baton") {
		return err
	}
	return writePrivate(path+".before-baton", []byte(text))
}

// saveSettings keeps the file's permissions, and follows a link to the real
// file: many people keep their settings elsewhere and link to them.
func saveSettings(path, content string) error {
	if err := backup(path); err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	return replaceFile(path, []byte(content), mode)
}

// ---- JSON, with the comments people put in it --------------------------------

func pointer(at ...any) string {
	s := ""
	for _, k := range at {
		s += "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(fmt.Sprint(k))
	}
	return s
}

// editJSON sets one key, or removes it when value is nil. Comments, order and spacing stay.
func editJSON(text string, value any, at ...any) (string, error) {
	start := text
	if strings.TrimSpace(start) == "" {
		start = "{}\n"
	}
	bom := strings.HasPrefix(start, "\ufeff")
	doc, err := hujson.Parse([]byte(strings.TrimPrefix(start, "\ufeff")))
	if _, isObject := doc.Value.(*hujson.Object); err != nil || !isObject {
		return "", errors.New("it is not valid JSON, so it was left alone")
	}
	var patch []map[string]any
	if value == nil {
		if doc.Find(pointer(at...)) == nil {
			return text, nil
		}
		patch = append(patch, map[string]any{"op": "remove", "path": pointer(at...)})
	} else {
		for i := 1; i < len(at); i++ {
			if doc.Find(pointer(at[:i]...)) == nil {
				patch = append(patch, map[string]any{"op": "add", "path": pointer(at[:i]...), "value": map[string]any{}})
			}
		}
		op := "add"
		if have := doc.Find(pointer(at...)); have != nil {
			if op = "replace"; equal(have, value) {
				return text, nil
			}
		}
		patch = append(patch, map[string]any{"op": op, "path": pointer(at...), "value": value})
	}
	data, _ := json.Marshal(patch)
	if err := doc.Patch(data); err != nil {
		return "", fmt.Errorf("it has an unexpected shape, so it was left alone (%w)", err)
	}
	tidy(&doc, text, at, value != nil)
	out := string(doc.Pack())
	if bom {
		out = "\ufeff" + out
	}
	return out, nil
}

// editEntry puts in what Baton needs to start, and keeps what the person added
// to it, such as which of its tools may run without asking.
func editEntry(text string, l *Launch, t *Tool) (string, error) {
	var keys, have map[string]any
	data, _ := json.Marshal(t.entry(l))
	_ = json.Unmarshal(data, &keys)
	if have = jsonEntry(text, t); have == nil {
		return editJSON(text, t.entry(l), t.at, entryName)
	}
	var err error
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if _, there := have[k]; there && k == "enabled" {
			continue // the person may have turned it off
		}
		if env, isMap := keys[k].(map[string]any); isMap && have[k] != nil {
			for _, name := range slices.Sorted(maps.Keys(env)) {
				if err == nil {
					text, err = editJSON(text, env[name], t.at, entryName, k, name)
				}
			}
			continue
		}
		if err == nil {
			text, err = editJSON(text, keys[k], t.at, entryName, k)
		}
	}
	for _, k := range []string{"env", "environment"} {
		if env, _ := have[k].(map[string]any); err == nil && env["BATON_HOME"] != nil && l.Env == nil {
			text, err = editJSON(text, nil, t.at, entryName, k, "BATON_HOME")
		}
	}
	return text, err
}

// jsonEntry is what these settings say about Baton.
func jsonEntry(text string, t *Tool) (entry map[string]any) {
	var all map[string]any
	_ = readLoose(text, &all)
	servers, _ := all[t.at].(map[string]any)
	entry, _ = servers[entryName].(map[string]any)
	return
}

// equal compares what is in a file with what should be there.
func equal(have *hujson.Value, want any) bool {
	raw := have.Clone()
	raw.Standardize()
	var a, b any
	data, _ := json.Marshal(want)
	return json.Unmarshal(raw.Pack(), &a) == nil && json.Unmarshal(data, &b) == nil && reflect.DeepEqual(a, b)
}

// A list of one word, which reads better on one line.
var shortList = regexp.MustCompile(`\[\s+"[^"\s]*"\s+\]`)

// tidy lays out what was added the way the rest of the file is, and leaves everything else as it was.
func tidy(doc *hujson.Value, text string, at []any, added bool) {
	if !added {
		return
	}
	unit := "  "
	if m := regexp.MustCompile(`(?m)^([ \t]+)\S`).FindStringSubmatch(text); m != nil {
		unit = m[1]
	}
	// The outermost part that is new gets laid out whole.
	depth := len(at)
	old, err := hujson.Parse([]byte(strings.TrimPrefix(text, "\ufeff")))
	for err == nil && depth > 1 && old.Find(pointer(at[:depth-1]...)) == nil {
		depth--
	}
	if err != nil {
		depth = 1
	}
	v := doc.Find(pointer(at[:depth]...))
	raw := v.Clone()
	raw.BeforeExtra, raw.AfterExtra = nil, nil
	raw.Standardize()
	prefix := strings.Repeat(unit, depth)
	var data bytes.Buffer
	_ = json.Indent(&data, raw.Pack(), prefix, unit)
	laid, _ := hujson.Parse(shortList.ReplaceAllFunc(data.Bytes(), func(b []byte) []byte {
		return []byte("[" + strings.Join(strings.Fields(strings.Trim(string(b), "[]")), " ") + "]")
	}))
	v.Value = laid.Value
	// below starts a new line, after any comments that are there.
	below := func(have hujson.Extra, indent string) hujson.Extra {
		return hujson.Extra(strings.TrimRight(string(have), " \t\r\n") + "\n" + indent)
	}
	parent := doc.Find(pointer(at[:depth-1]...))
	switch p := parent.Value.(type) {
	case *hujson.Object:
		for i := range p.Members {
			if name, ok := p.Members[i].Name.Value.(hujson.Literal); ok && name.String() == fmt.Sprint(at[depth-1]) {
				v.BeforeExtra = hujson.Extra(" ")
				if b := string(p.Members[i].Name.BeforeExtra); strings.TrimLeft(b, " \t\r\n") != "" || b == "" {
					p.Members[i].Name.BeforeExtra = below(p.Members[i].Name.BeforeExtra, prefix)
				}
				if i == len(p.Members)-1 && !strings.Contains(string(p.AfterExtra), "\n") {
					p.AfterExtra = below(p.AfterExtra, strings.Repeat(unit, depth-1))
				}
			}
		}
	case *hujson.Array:
		if i := len(p.Elements) - 1; i > 0 {
			like := string(p.Elements[i-1].BeforeExtra)
			if at := strings.LastIndexByte(like, '\n'); at >= 0 {
				like = like[at+1:]
				v.BeforeExtra = below(v.BeforeExtra, like[:len(like)-len(strings.TrimLeft(like, " \t"))])
			} else if strings.TrimSpace(string(v.BeforeExtra)) == "" {
				v.BeforeExtra = hujson.Extra(" ")
			}
		} else {
			v.BeforeExtra = below(v.BeforeExtra, prefix)
			p.AfterExtra = below(p.AfterExtra, strings.Repeat(unit, depth-1))
		}
	}
}

// readLoose reads JSON with comments into v.
func readLoose(text string, v any) error {
	data, err := hujson.Standardize([]byte(strings.TrimPrefix(text, "\ufeff")))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// ---- Codex ------------------------------------------------------------------

// statement is one line of config.toml, or several when a value goes on.
type statement struct {
	path     []string // what it is about, from the top of the file
	header   bool     // [a.b]
	note     bool     // a comment on lines of its own
	from, to int
}

func statements(text string) (out []statement, err error) {
	p := unstable.Parser{KeepComments: true}
	p.Reset([]byte(text))
	var in []string
	for p.NextExpression() {
		e := p.Expression()
		s := statement{note: e.Kind == unstable.Comment, header: e.Kind == unstable.Table || e.Kind == unstable.ArrayTable}
		from, to := int(e.Raw.Offset), int(e.Raw.Offset+e.Raw.Length)
		if !s.note {
			for k := e.Key(); k.Next(); {
				s.path = append(s.path, string(k.Node().Data))
				if at := k.Node().Raw; s.header {
					from, to = int(at.Offset), int(at.Offset+at.Length)
				}
			}
			if s.header {
				in = s.path
			} else {
				s.path = slices.Concat(in, s.path)
			}
		}
		s.from, s.to = strings.LastIndexByte(text[:from], '\n')+1, len(text)
		if end := strings.IndexByte(text[to:], '\n'); end >= 0 {
			s.to = to + end + 1
		}
		out = append(out, s)
	}
	return out, p.Error()
}

func quote(s string) string { data, _ := json.Marshal(s); return string(data) }

func belongs(path, in []string) bool { return len(path) >= len(in) && slices.Equal(path[:len(in)], in) }

var codexEntry = []string{"mcp_servers", entryName}

// codexParts reads config.toml: everything but Baton, and Baton.
func codexParts(text string) (rest, ours map[string]any, err error) {
	if err := toml.Unmarshal([]byte(text), &rest); err != nil {
		return nil, nil, errors.New("it is not valid TOML, so it was left alone")
	}
	if servers, _ := rest[codexEntry[0]].(map[string]any); servers != nil {
		ours, _ = servers[entryName].(map[string]any)
		delete(servers, entryName)
		if len(servers) == 0 {
			delete(rest, codexEntry[0])
		}
	}
	return
}

// editCodex adds, updates or removes Baton's entry. Everything else stays as
// it is, letter by letter, and so does what the person added to the entry.
func editCodex(text string, l *Launch) (string, error) {
	mark := ""
	if after, ok := strings.CutPrefix(text, "\ufeff"); ok {
		mark, text = "\ufeff", after
	}
	rest, have, err := codexParts(text)
	if err != nil {
		return "", err
	}
	var want map[string]any
	if l != nil {
		if want = maps.Clone(have); want == nil {
			want = map[string]any{}
		}
		want["command"], want["args"] = l.Command, []any{"mcp"}
		env, _ := want["env"].(map[string]any)
		env = maps.Clone(env)
		delete(env, "BATON_HOME")
		for k, v := range l.Env {
			if env == nil {
				env = map[string]any{}
			}
			env[k] = v
		}
		if want["env"] = env; env == nil {
			delete(want, "env")
		}
	}
	if reflect.DeepEqual(have, want) {
		return mark + text, nil
	}
	ways := []func(string, *Launch, map[string]any) (string, error){changeCodex, rewriteCodex}
	if l == nil {
		ways = ways[1:]
	}
	for _, way := range ways {
		// Whatever people wrote, this must come out: the entry as it should be, and nothing else changed.
		if next, err := way(text, l, want); err == nil {
			if r, o, err := codexParts(next); err == nil && reflect.DeepEqual(r, rest) && reflect.DeepEqual(o, want) {
				return mark + next, nil
			}
		}
	}
	return "", fmt.Errorf("[%s] is written there in a way Baton cannot change safely, so it was left alone. Please change it by hand", strings.Join(codexEntry, "."))
}

// cutOut takes statements out, with the empty lines above them.
func cutOut(text string, all []statement, gone func(statement) bool) string {
	out, at := "", 0
	for i, s := range all {
		if gone(s) {
			above := 0
			if i > 0 {
				above = all[i-1].to
			}
			out, at = out+text[at:max(at, above)], s.to
		}
	}
	return out + text[at:]
}

// changeCodex changes only the lines that are Baton's own.
func changeCodex(text string, l *Launch, _ map[string]any) (string, error) {
	all, err := statements(text)
	if err != nil {
		return "", err
	}
	text = cutOut(text, all, func(s statement) bool {
		if s.note || s.header || !belongs(s.path, codexEntry) {
			return false
		}
		switch p := s.path[2:]; len(p) {
		case 1:
			return p[0] == "command" || p[0] == "args"
		case 2:
			_, ours := l.Env[p[1]]
			return p[0] == "env" && (ours || p[1] == "BATON_HOME")
		}
		return false
	})
	if all, err = statements(text); err != nil {
		return "", err
	}
	under := func(path []string) int { // the end of its header
		if i := slices.IndexFunc(all, func(s statement) bool { return s.header && slices.Equal(s.path, path) }); i >= 0 {
			return all[i].to
		}
		return -1
	}
	line := func(at int) string { // nothing, or what ends the line before
		if strings.HasSuffix(text[:at], "\n") {
			return ""
		}
		return "\n"
	}
	at := under(codexEntry)
	if at < 0 {
		return "", errors.New("it has no header")
	}
	env := ""
	for _, k := range slices.Sorted(maps.Keys(l.Env)) {
		env += k + " = " + quote(l.Env[k]) + "\n"
	}
	entry := "command = " + quote(l.Command) + "\nargs = [\"mcp\"]\n"
	if env == "" {
		return text[:at] + line(at) + entry + text[at:], nil
	}
	at2, title := under(append(slices.Clone(codexEntry), "env")), ""
	if at2 < 0 {
		title = "\n[" + strings.Join(codexEntry, ".") + ".env]\n"
		for _, s := range all { // after the last line of the entry itself
			if s.from >= at && s.header {
				break
			}
			if s.to >= at && !s.note {
				at2 = s.to
			}
		}
	}
	if at2 < at {
		return "", errors.New("its parts are in an unusual order")
	}
	return text[:at] + line(at) + entry + text[at:at2] + line(at2) + title + env + text[at2:], nil
}

// rewriteCodex takes the entry out, however it is written, and puts it at the end.
func rewriteCodex(text string, l *Launch, want map[string]any) (string, error) {
	all, err := statements(text)
	if err != nil {
		return "", err
	}
	text = cutOut(text, all, func(s statement) bool { return !s.note && belongs(s.path, codexEntry) })
	if l == nil {
		return text, nil
	}
	more := maps.Clone(want)
	delete(more, "command")
	delete(more, "args")
	data, err := toml.Marshal(map[string]any{codexEntry[0]: map[string]any{entryName: more}})
	if err != nil {
		return "", err
	}
	title := "[" + strings.Join(codexEntry, ".") + "]\n"
	_, own, _ := strings.Cut(string(data), title)
	if text != "" {
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += "\n"
	}
	if strings.HasPrefix(own, "[") {
		own = "\n" + own
	}
	return text + title + "command = " + quote(l.Command) + "\nargs = [\"mcp\"]\n" + own, nil
}

// ---- Hooks ------------------------------------------------------------------

// Our entry, however old: the first version ran baton.mjs with Node.
var ourHook = regexp.MustCompile(`(?i)baton(?:\.mjs|\.exe)?\W+notice`)

type hookCommand struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Timeout int      `json:"timeout"`
}

func hookEntry(l *Launch, t *Tool, system string) any {
	h := hookCommand{Type: "command", Timeout: t.hook.timeout}
	env := ""
	for k, v := range l.Env {
		env += k + "=" + shellQuote(v) + " "
	}
	switch {
	case system == "windows" && t.ID == "claude-code":
		// It runs hooks in Git Bash, or in PowerShell where that is missing, and no line suits both. With args there is no shell.
		h.Command, h.Args = l.Command, []string{"notice", t.ID}
	default:
		h.Command = env + shellQuote(l.Command) + " notice " + t.ID
	}
	return map[string][]hookCommand{"hooks": {h}}
}

// editHook adds or removes our hook. Other hooks stay as they are.
func editHook(text string, l *Launch, t *Tool, system string) (string, error) {
	var doc struct{ Hooks map[string]json.RawMessage }
	if strings.TrimSpace(text) != "" {
		if err := readLoose(text, &doc); err != nil {
			return "", errors.New("its settings are not valid JSON, so they were left alone")
		}
	}
	var all []json.RawMessage
	_ = json.Unmarshal(doc.Hooks[t.hook.event], &all)
	var want any
	if l != nil && !(system == "windows" && t.ID != "claude-code") {
		want = hookEntry(l, t, system)
	}
	// A group can hold hooks of the person's own beside ours.
	type place struct{ group, hook int }
	var ours []place
	left, alone := len(all), -1 // groups that stay, and one that is ours alone
	for i, raw := range all {
		var group struct{ Hooks []hookCommand }
		_ = readLoose(string(raw), &group)
		before := len(ours)
		for j, h := range group.Hooks {
			if ourHook.MatchString(h.Command + " " + strings.Join(h.Args, " ")) {
				ours = append(ours, place{i, j})
			}
		}
		if n := len(ours) - before; n > 0 && n == len(group.Hooks) {
			ours = append(ours[:before], place{i, -1})
			left, alone = left-1, i
		}
	}
	if want != nil && len(ours) == 1 && alone >= 0 {
		if have, err := hujson.Parse(all[alone]); err == nil && equal(&have, want) {
			return text, nil
		}
	}
	var err error
	for _, at := range slices.Backward(ours) {
		if err != nil {
			return "", err
		}
		if at.hook < 0 {
			text, err = editJSON(text, nil, "hooks", t.hook.event, at.group)
		} else {
			text, err = editJSON(text, nil, "hooks", t.hook.event, at.group, "hooks", at.hook)
		}
	}
	if err != nil {
		return "", err
	}
	if want == nil {
		if len(ours) > 0 && left == 0 {
			// Leave no empty shells behind, unless somebody left a comment in there.
			if now, err := hujson.Parse([]byte(strings.TrimPrefix(text, "\ufeff"))); err != nil || !now.Find(pointer("hooks")).IsStandard() {
				return text, err
			}
			if len(doc.Hooks) == 1 {
				return editJSON(text, nil, "hooks")
			}
			return editJSON(text, nil, "hooks", t.hook.event)
		}
		return text, nil
	}
	if all == nil {
		return editJSON(text, []any{want}, "hooks", t.hook.event)
	}
	return editJSON(text, want, "hooks", t.hook.event, left)
}

// ---- Putting it in, and taking it out ---------------------------------------

func edit(path string, change func(string) (string, error)) error {
	text, err := readSettings(path)
	if err != nil {
		return err
	}
	next, err := change(text)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if next == text {
		return nil
	}
	return saveSettings(path, next)
}

func (t *Tool) set(path string, l *Launch) error {
	if l == nil && !exists(path) {
		return nil
	}
	if t.ID == "claude-code" && onPath("claude") {
		// Running sessions write this file too, so let Claude Code's own command edit it.
		if !strings.Contains(readText(path), `"`+entryName+`"`) && l == nil {
			return nil
		}
		if err := backup(path); err != nil {
			return err
		}
		claude := func(args ...string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "claude", append([]string{"mcp"}, args...)...)
			hideWindow(cmd)
			out, err := cmd.CombinedOutput()
			if err != nil {
				return fmt.Errorf("claude mcp %s: %s", args[0], strings.TrimSpace(string(out)))
			}
			return nil
		}
		var entry map[string]any
		if l != nil {
			text, err := readSettings(path)
			if err != nil {
				return err
			}
			next, err := editEntry(text, l, t)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if next == text {
				return nil
			}
			entry = jsonEntry(next, t)
		}
		_ = claude("remove", "--scope", "user", entryName) // it may not be there
		if l != nil {
			data, _ := json.Marshal(entry)
			_ = claude("add-json", "--scope", "user", entryName, string(data))
		}
		// Whatever that did not do is done here.
		return edit(path, func(text string) (string, error) {
			have := jsonEntry(text, t)
			for k, v := range entry {
				if !reflect.DeepEqual(have[k], v) {
					return editJSON(text, entry, t.at, entryName)
				}
			}
			if l == nil {
				return editJSON(text, nil, t.at, entryName)
			}
			return text, nil
		})
	}
	return edit(path, func(text string) (string, error) {
		if t.at == "" {
			return editCodex(text, l)
		}
		if l == nil {
			return editJSON(text, nil, t.at, entryName)
		}
		return editEntry(text, l, t)
	})
}

func (t *Tool) setHook(l *Launch) error {
	if t.hook == nil {
		return nil
	}
	path := t.hook.settings()
	if l == nil && !exists(path) {
		return nil
	}
	return edit(path, func(text string) (string, error) { return editHook(text, l, t, runtime.GOOS) })
}

func (t *Tool) skillDir() string {
	if t.skills == nil {
		return ""
	}
	return filepath.Join(t.skills(), entryName)
}

// ourSkill is true for a skill this program wrote.
func ourSkill(dir string) bool {
	return dir != "" && strings.Contains(readText(filepath.Join(dir, "SKILL.md")), "written-by: baton-team")
}

type Result struct {
	Tool *Tool
	Err  error
}

func (t *Tool) install(l *Launch) error {
	paths := t.settings()
	if err := t.set(paths[0], l); err != nil {
		return err
	}
	for _, p := range paths[1:] {
		if exists(p) {
			if err := t.set(p, l); err != nil {
				return err
			}
		}
	}
	if err := t.setHook(l); err != nil {
		return err
	}
	dir := t.skillDir()
	if dir == "" {
		return nil
	}
	if exists(dir) && !ourSkill(dir) {
		return fmt.Errorf("%s is a different skill with the same name, so it was left alone", dir)
	}
	return replaceFile(filepath.Join(dir, "SKILL.md"), skill.Text, 0o644)
}

// Install sets up every AI tool found, or only those named.
func Install(l *Launch, only []string) (out []Result) {
	for _, t := range Tools {
		if (only == nil && t.found()) || slices.Contains(only, t.ID) {
			out = append(out, Result{t, t.install(l)})
		}
	}
	return
}

func Uninstall() (out []Result) {
	for _, t := range Tools {
		here := ourSkill(t.skillDir())
		for _, p := range t.settings() {
			here = here || strings.Contains(readText(p), entryName)
		}
		if !here {
			continue
		}
		var errs []error
		for _, p := range t.settings() {
			errs = append(errs, t.set(p, nil))
		}
		errs = append(errs, t.setHook(nil))
		if d := t.skillDir(); ourSkill(d) {
			errs = append(errs, os.RemoveAll(d))
		}
		out = append(out, Result{t, errors.Join(errs...)})
	}
	return
}

// Generic is the entry for any other MCP client.
func Generic(l *Launch) string {
	data, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{entryName: l.plain()}}, "", "  ")
	return string(data)
}
