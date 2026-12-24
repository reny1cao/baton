package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	dir, _ := os.MkdirTemp("", "baton-unit-")
	os.Setenv("BATON_HOME", dir)
	os.Setenv("BATON_PASSWORD_STORE", "file")
	os.Unsetenv("CLAUDE_CODE_ENTRYPOINT")
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func has(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(s, p) {
			t.Errorf("%q is missing in:\n%s", p, s)
		}
	}
}
func hasNot(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(s, p) {
			t.Errorf("%q should not be in:\n%s", p, s)
		}
	}
}
func same[T any](t *testing.T, got, want T, about ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s\n got: %#v\nwant: %#v", strings.Join(about, " "), got, want)
	}
}

func tool(id string) *Tool {
	for _, t := range Tools {
		if t.ID == id {
			return t
		}
	}
	panic(id)
}
func parsed(t *testing.T, s string) (v any) {
	t.Helper()
	if err := readLoose(s, &v); err != nil {
		t.Fatalf("%v in:\n%s", err, s)
	}
	return
}

var launch = &Launch{Command: "/home/lei/.baton/bin/baton"}

func TestSettingsKeepEverythingThatWasThere(t *testing.T) {
	const before = "{\n  // mine\n  \"mcpServers\": { \"other\": { \"command\": \"x\" } },\n  \"theme\": \"dark\",\n}\n"
	for name, text := range map[string]string{
		"with comments": before, "empty": "", "no servers": "{\n    \"theme\": \"dark\"\n}\n", "one line": `{"mcpServers":{}}`, "BOM": "\ufeff{}\n",
	} {
		added, err := editJSON(text, launch.plain(), "mcpServers", "baton")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		has(t, added, launch.Command, `"args": ["mcp"]`)
		again, _ := editJSON(added, launch.plain(), "mcpServers", "baton")
		same(t, again, added, name, "twice is the same as once")
		gone, _ := editJSON(added, nil, "mcpServers", "baton")
		hasNot(t, gone, "baton")
	}
	added, _ := editJSON(before, launch.plain(), "mcpServers", "baton")
	has(t, added, "// mine", `"other": { "command": "x" }`, `"theme": "dark"`)
	if _, err := editJSON("{ broken", 1, "a"); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Error("a broken file must be left alone", err)
	}
	fresh, _ := editJSON("", launch.plain(), "mcpServers", "baton")
	same(t, fresh, `{
  "mcpServers": {
    "baton": {
      "command": "/home/lei/.baton/bin/baton",
      "args": ["mcp"]
    }
  }
}
`)
}

func codex(t *testing.T, text string, l *Launch) string {
	t.Helper()
	out, err := editCodex(text, l)
	if err != nil {
		t.Fatalf("%v in:\n%s", err, text)
	}
	return out
}

func TestCodexSettings(t *testing.T) {
	const toml = "model = \"x\"\n\n[mcp_servers.other]\ncommand = \"y\"\n\n[profiles.a]\nmodel = \"z\"\n"
	l := &Launch{Command: `C:\Users\Li Lei\baton.exe`, Env: map[string]string{"A": "b"}}
	added := codex(t, toml, l)
	has(t, added, "[mcp_servers.other]", "[profiles.a]", "[mcp_servers.baton.env]", `"C:\\Users\\Li Lei\\baton.exe"`)
	same(t, codex(t, added, l), added, "the same twice")
	same(t, codex(t, added, nil), toml)
	// The entry the first version made, in the middle of the file.
	old := "[mcp_servers.baton]\ncommand = \"/usr/bin/node\"\nargs = [\"/x/baton.mjs\", \"mcp\"]\n\n[profiles.a]\nmodel = \"z\"\n"
	same(t, strings.TrimSpace(codex(t, old, nil)), "[profiles.a]\nmodel = \"z\"")
	has(t, codex(t, old, launch), "command = \"/home/lei/.baton/bin/baton\"\nargs = [\"mcp\"]")
}

func hooksOf(t *testing.T, text, event string) (out []string) {
	t.Helper()
	var s struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string
				Args    []string
			}
		}
	}
	if err := readLoose(text, &s); err != nil {
		t.Fatalf("%v in:\n%s", err, text)
	}
	for _, group := range s.Hooks[event] {
		for _, h := range group.Hooks {
			out = append(out, strings.Join(append([]string{h.Command}, h.Args...), "|"))
		}
	}
	return
}

// Versions before 0.2.1 put a hook into some tools. Every way they wrote it goes away without a trace.
func TestTheHookOfEarlierVersionsGoes(t *testing.T) {
	entries := map[string]string{
		"0.2.0":          `{ "type": "command", "command": "/home/lei/.baton/bin/baton notice claude-code", "timeout": 5 }`,
		"with a folder":  `{ "type": "command", "command": "BATON_HOME=/h '/home/li lei/.baton/bin/baton' notice codex", "timeout": 5 }`,
		"on Windows":     `{ "type": "command", "command": "C:\\Users\\Li Lei\\.baton\\bin\\baton.exe", "args": ["notice", "claude-code"], "timeout": 5 }`,
		"on Node, first": `{ "type": "command", "command": "\"/usr/bin/node\" \"/home/lei/.baton/app/dist/baton.mjs\" notice", "timeout": 5 }`,
	}
	for name, entry := range entries {
		for _, id := range []string{"claude-code", "codex", "gemini"} {
			event := tool(id).hook.event
			gone := func(text string) string {
				t.Helper()
				out, err := withoutHook(text, event)
				if err != nil {
					t.Fatal(name, id, err)
				}
				hasNot(t, out, "notice")
				again, _ := withoutHook(out, event)
				same(t, again, out, "the same twice")
				return out
			}
			group := `{ "hooks": [` + entry + `] }`
			same(t, parsed(t, gone(`{ "model": "x", "hooks": { "`+event+`": [`+group+`] } }`)), parsed(t, `{ "model": "x" }`), name, id)
			same(t, parsed(t, gone(`{ "hooks": { "Stop": [], "`+event+`": [`+group+`] } }`)), parsed(t, `{ "hooks": { "Stop": [] } }`), name, id)
			mine := `{ "hooks": [{ "type": "command", "command": "mine" }] }`
			for _, both := range []string{mine + ", " + group, group + ", " + mine, group + ", " + mine + ", " + group} {
				same(t, parsed(t, gone(`{ "hooks": { "`+event+`": [`+both+`] } }`)), parsed(t, `{ "hooks": { "`+event+`": [`+mine+`] } }`), name, id)
			}
			// In one group with a hook of the person's own.
			same(t, hooksOf(t, gone(`{ "hooks": { "`+event+`": [{ "matcher": "x", "hooks": [{ "type": "command", "command": "/me/mine.sh" }, `+entry+`] }] } }`), event), []string{"/me/mine.sh"}, name, id)
		}
	}
}

func TestSettingUpTakesTheOldHookAway(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows reads this one
	t.Setenv("CODEX_HOME", "")
	path := filepath.Join(home, ".codex", "hooks.json")
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(`{ "hooks": { "Stop": [{ "hooks": [{ "type": "command", "command": "mine" }] }], "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "/old/.baton/bin/baton notice codex", "timeout": 5 }] }] } }`), 0o600)
	for range 2 {
		if r := Install(launch, []string{"codex"}); r[0].Err != nil {
			t.Fatal(r[0].Err)
		}
		same(t, parsed(t, readText(path)), parsed(t, `{ "hooks": { "Stop": [{ "hooks": [{ "type": "command", "command": "mine" }] }] } }`))
	}
	has(t, readText(filepath.Join(home, ".codex", "config.toml")), "[mcp_servers.baton]")
	// Someone who never had one gets no file for it.
	os.Remove(path)
	Install(launch, []string{"codex"})
	same(t, exists(path), false)
}

func TestADifferentSkillWithTheSameNameIsLeftAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // Windows reads this one
	mine := filepath.Join(home, ".cursor", "skills", "baton", "SKILL.md")
	_ = os.MkdirAll(filepath.Dir(mine), 0o755)
	_ = os.WriteFile(mine, []byte("mine"), 0o644)
	r := Install(launch, []string{"cursor"})
	if len(r) != 1 || r[0].Err == nil {
		t.Error("it should say so", r)
	}
	Uninstall()
	same(t, readText(mine), "mine")
	if !exists(filepath.Join(home, ".cursor", "mcp.json")) {
		t.Error("the settings file is gone")
	}
}

func TestSettingsBehindALinkStayALink(t *testing.T) {
	dir := t.TempDir()
	real, link := filepath.Join(dir, "dotfiles.json"), filepath.Join(dir, "mcp.json")
	_ = os.WriteFile(real, []byte("{}"), 0o640)
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no links here:", err)
	}
	if err := saveSettings(link, `{"a":1}`); err != nil {
		t.Fatal(err)
	}
	same(t, readText(real), `{"a":1}`)
	if i, _ := os.Lstat(link); i.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced by a file")
	}
	same(t, readText(link+".before-baton"), "{}")
}

func TestGenericEntry(t *testing.T) {
	var v map[string]map[string]entry
	if err := json.Unmarshal([]byte(Generic(launch)), &v); err != nil || v["mcpServers"]["baton"].Args[0] != "mcp" {
		t.Error(err, Generic(launch))
	}
}

func TestAFileThatCannotBeReadIsLeftAlone(t *testing.T) {
	// A folder cannot be read as a file by anyone, not even by root.
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.MkdirAll(filepath.Join(path, "mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"codex", "cursor"} {
		if err := tool(id).set(path, launch); err == nil || !strings.Contains(err.Error(), "left alone") {
			t.Error(id, err)
		}
	}
	if !exists(filepath.Join(path, "mine")) {
		t.Error("it is gone")
	}
}

func TestWhatPeopleAddedToBatonsEntryStays(t *testing.T) {
	const toml = "developer_instructions = \"\"\"\nRule one.\n\n\n\n[mcp_servers.baton]\nis only text here\n\"\"\"\n\n# Work\n[mcp_servers.baton] # mine\ncommand = \"/old\"\nargs = [\n  # only this\n  \"mcp\",\n]\n# slow machine\nstartup_timeout_sec = 20\n\n[mcp_servers.baton.tools.inbox]\napproval_mode = \"approve\"\n\n# KEEP: the work profile\n# model = \"o3\"\n[profiles.work]\nmodel = \"z\"\n\n# the end\n"
	next := codex(t, toml, launch)
	same(t, next, strings.Replace(toml, "command = \"/old\"\nargs = [\n  # only this\n  \"mcp\",\n]", "command = \"/home/lei/.baton/bin/baton\"\nargs = [\"mcp\"]", 1))
	same(t, codex(t, next, nil), "developer_instructions = \"\"\"\nRule one.\n\n\n\n[mcp_servers.baton]\nis only text here\n\"\"\"\n\n# Work\n# slow machine\n\n# KEEP: the work profile\n# model = \"o3\"\n[profiles.work]\nmodel = \"z\"\n\n# the end\n")
	same(t, codex(t, "a = 1", nil), "a = 1")
	same(t, codex(t, codex(t, "a = 1\r\n", launch), nil), "a = 1\r\n")

	out, err := editEntry(`{ "mcpServers": { "baton": { "command": "/old", "args": ["mcp"], "autoApprove": ["inbox"], "env": { "BATON_HOME": "/gone", "X": "1" } } } }`, launch, tool("cursor"))
	if err != nil {
		t.Fatal(err)
	}
	same(t, parsed(t, out), any(map[string]any{"mcpServers": map[string]any{"baton": map[string]any{"command": launch.Command, "args": []any{"mcp"}, "autoApprove": []any{"inbox"}, "env": map[string]any{"X": "1"}}}}))
	path := filepath.Join(t.TempDir(), "mcp.json")
	_ = os.WriteFile(path, []byte(`{ "mcpServers": { "baton": { "command": "/old", "autoApprove": ["inbox"] } } }`), 0o600)
	if err := tool("cursor").set(path, launch); err != nil {
		t.Fatal(err)
	}
	has(t, readText(path), "autoApprove", launch.Command)
	out, _ = editEntry(`{ "mcp": { "baton": { "type": "local", "command": ["/old", "mcp"], "enabled": false } } }`, launch, tool("opencode"))
	has(t, out, launch.Command, `"enabled": false`)
}

// Files that people really could have. Baton has to come and go without
// touching anything else, and what they added to its entry has to stay.
func TestCodexSettingsOfEveryKind(t *testing.T) {
	const entry = "[mcp_servers.baton]\ncommand = \"/old\"\nargs = [\"mcp\"]\n"
	for name, c := range map[string]struct {
		text  string
		added map[string]any // by the person, to Baton's entry
	}{
		"brackets in a project":   {entry + "\n[projects.\"/home/u/[client] app\"]\ntrust_level = \"trusted\"\n", nil},
		"a server named alike":    {"[mcp_servers.\"baton.dev\"]\ncommand = \"x\"\n\n" + entry + "\n[mcp_servers.baton2]\ncommand = \"y\"\n", nil},
		"dotted keys":             {entry + "env.HTTPS_PROXY = \"http://p\"\ntools.inbox.approval_mode = \"approve\"\n", map[string]any{"env": map[string]any{"HTTPS_PROXY": "http://p"}, "tools": map[string]any{"inbox": map[string]any{"approval_mode": "approve"}}}},
		"inline":                  {"[mcp_servers]\nother = { command = \"x\" }\nbaton = { command = \"/old\", args = [\"mcp\"], startup_timeout_sec = 20 }\n\n[profiles.a]\nmodel = \"z\"\n", map[string]any{"startup_timeout_sec": int64(20)}},
		"dotted in the servers":   {"[mcp_servers]\nbaton.command = \"/old\"\nbaton.args = [\"mcp\"]\n\n[mcp_servers.x]\ncommand = \"x\"\n", nil},
		"dotted at the top":       {"mcp_servers.baton.command = \"/old\"\nmcp_servers.x.command = \"x\"\nmodel = \"m\"\n", nil},
		"env in one line":         {entry + "env = { HTTPS_PROXY = \"http://p\" }\n\n[a]\nb = 1\n", map[string]any{"env": map[string]any{"HTTPS_PROXY": "http://p"}}},
		"quotes in odd places":    {"a = 1 # \"\"\" \nb = 'x \"\"\" y'\nc = \"\"\"\nz \\\"\"\" [mcp_servers.baton]\n\"\"\"\n\n" + entry, nil},
		"no end to the last line": {"a = 1\n[mcp_servers.baton]", nil},
		"a list over many lines":  {"[mcp_servers.baton]\ncommand = '/old'\nargs = [\n  \"x=1\", # why\n  \"]\",\n]\n# mine\nnote = '''\ncommand = 1\n'''\n", map[string]any{"note": "command = 1\n"}},
		"Windows line ends":       {"a = 1\r\n\r\n[mcp_servers.baton]\r\ncommand = 'C:\\old'\r\nargs = ['mcp']\r\n\r\n[b]\r\nc = 2\r\n", nil},
		"a mark at the start":     {"\ufeffa = 1\n", nil},
		"parts far apart":         {"[mcp_servers.baton.env]\nX = \"1\"\n\n[b]\nc = 2\n\n" + entry, map[string]any{"env": map[string]any{"X": "1"}}},
		"lists of tables":         {"[[hooks.x]]\ncommand = \"mine\"\n\n" + entry + "\n[[hooks.x]]\ncommand = \"mine too\"\n", nil},
	} {
		rest, _, err := codexParts(strings.TrimPrefix(c.text, "\ufeff"))
		if err != nil {
			t.Fatal(name, err)
		}
		for _, l := range []*Launch{launch, {Command: launch.Command, Env: map[string]string{"BATON_HOME": "/h"}}} {
			next := codex(t, c.text, l)
			r, have, err := codexParts(strings.TrimPrefix(next, "\ufeff"))
			if err != nil {
				t.Fatalf("%s: %v in:\n%s", name, err, next)
			}
			same(t, r, rest, name, "the rest")
			same(t, codex(t, next, l), next, name, "the same twice")
			same(t, have["command"], any(launch.Command), name)
			same(t, have["args"], any([]any{"mcp"}), name)
			env, _ := have["env"].(map[string]any)
			if l.Env != nil {
				same(t, env["BATON_HOME"], any("/h"), name)
				// And with the usual folder again, that goes, and only that.
				_, again, _ := codexParts(strings.TrimPrefix(codex(t, next, launch), "\ufeff"))
				env, _ = again["env"].(map[string]any)
				same(t, env["BATON_HOME"], nil, name)
			}
			for k, v := range c.added {
				if k == "env" {
					same(t, env, v.(map[string]any), name, k)
				} else {
					same(t, have[k], v, name, k)
				}
			}
			for _, note := range []string{"# why", "# mine", "[client]"} {
				if strings.Contains(c.text, note) && note != "# why" && !strings.Contains(next, note) {
					t.Errorf("%s: %s is gone", name, note)
				}
			}
			gone := codex(t, next, nil)
			r, have, _ = codexParts(strings.TrimPrefix(gone, "\ufeff"))
			same(t, r, rest, name, "the rest, after leaving")
			same(t, have, nil, name)
		}
	}
	for _, bad := range []string{"a = = 1\n", "mcp_servers = { baton = { command = \"x\" }, y = { command = \"y\" } }\n"} {
		if out, err := editCodex(bad, launch); err == nil || !strings.Contains(err.Error(), "left alone") {
			t.Errorf("%q became %q, %v", bad, out, err)
		}
	}
}

func TestCommentsBesideHooksStay(t *testing.T) {
	const ours = `{ "hooks": [{ "command": "/b/baton notice claude-code" }] }`
	for _, text := range []string{
		"{ \"hooks\": { \"UserPromptSubmit\": [\n    // NOTE\n    { \"hooks\": [{ \"command\": \"mine\" }] },\n    " + ours + "\n] } }\n",
		"{ \"hooks\": { \"UserPromptSubmit\": [\n    { \"hooks\": [{ \"command\": \"mine\" }] }, // NOTE\n    " + ours + "\n] } }\n",
		"{ \"hooks\": { \"UserPromptSubmit\": [\n    " + ours + ",\n    /* NOTE */ { \"hooks\": [{ \"command\": \"mine\" }] }\n] } }\n",
		"{ \"hooks\": { /* NOTE */ \"UserPromptSubmit\": [" + ours + "] } }\n",
		"{ // NOTE\n \"hooks\": { \"UserPromptSubmit\": [" + ours + "] } }\n",
		"{ \"a\": 1, // NOTE\n \"hooks\": { \"UserPromptSubmit\": [" + ours + "] }, \"b\": 2 /* NOTE2 */ }\n",
	} {
		gone, err := withoutHook(text, "UserPromptSubmit")
		if err != nil {
			t.Fatal(err)
		}
		same(t, strings.Count(gone, "NOTE"), strings.Count(text, "NOTE"), text, "became", gone)
		hasNot(t, gone, "notice")
		same(t, len(hooksOf(t, gone, "UserPromptSubmit")), strings.Count(text, "mine"), gone)
	}
}

func TestNoHookMeansNoChange(t *testing.T) {
	for _, text := range []string{
		"", "{}", "{ \"model\": \"x\" } // mine\n", "{ \"hooks\": {} }", "{ \"hooks\": { \"Stop\": [] /* mine */ } }", "\ufeff{ \"hooks\": { \"UserPromptSubmit\": [] } }", "not JSON",
		// Another program whose name only starts the same is not ours.
		`{ "hooks": { "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "batonpass-notice.sh" }] }] } }`,
	} {
		out, err := withoutHook(text, "UserPromptSubmit")
		if err != nil {
			t.Error(text, err)
		}
		same(t, out, text)
	}
	if out, err := withoutHook(`{ "hooks": baton notice`, "UserPromptSubmit"); err == nil {
		t.Errorf("broken settings became %q", out)
	}
}
