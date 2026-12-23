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
		Hooks map[string][]struct{ Hooks []hookCommand }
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

func TestHookIsAddedOnceAndRemovedWithoutATrace(t *testing.T) {
	const mine = "{\n  \"model\": \"x\",\n  \"hooks\": {\n    \"UserPromptSubmit\": [\n      { \"hooks\": [{ \"type\": \"command\", \"command\": \"mine\" }] }\n    ],\n    \"Stop\": []\n  }\n}\n"
	const old = `{ "hooks": { "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "\"/usr/bin/node\" \"/home/lei/.baton/app/dist/baton.mjs\" notice", "timeout": 5 }] }] } }`
	for _, id := range []string{"claude-code", "codex", "gemini"} {
		tl := tool(id)
		edit := func(text string, l *Launch) string {
			out, err := editHook(text, l, tl, "linux")
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		want := "/home/lei/.baton/bin/baton notice " + id
		for _, before := range []string{mine, "{\n  \"model\": \"x\"\n}\n", ""} {
			added := edit(before, launch)
			got := hooksOf(t, added, tl.hook.event)
			same(t, got[len(got)-1], want)
			same(t, edit(added, launch), added, "the same twice")
			same(t, len(hooksOf(t, edit(added, &Launch{Command: "/new/baton"}), tl.hook.event)), len(got), "a new path replaces the old one")
			if before != "" {
				same(t, parsed(t, edit(added, nil)), parsed(t, before))
			}
		}
		same(t, edit(mine, nil), mine)
	}
	// The hook of the first version, which ran on Node, is replaced.
	out, _ := editHook(old, launch, tool("claude-code"), "linux")
	same(t, hooksOf(t, out, "UserPromptSubmit"), []string{"/home/lei/.baton/bin/baton notice claude-code"})
	// Another program whose name only starts the same is not ours.
	other := `{ "hooks": { "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "batonpass-notice.sh" }] }] } }`
	out, _ = editHook(other, nil, tool("claude-code"), "linux")
	same(t, out, other)
}

func TestHookOnWindowsNeedsNoShell(t *testing.T) {
	l := &Launch{Command: `C:\Users\Li Lei\.baton\bin\baton.exe`}
	cc := tool("claude-code")
	added, err := editHook(`{ "model": "x" }`, l, cc, "windows")
	if err != nil {
		t.Fatal(err)
	}
	same(t, hooksOf(t, added, "UserPromptSubmit"), []string{l.Command + "|notice|claude-code"})
	again, _ := editHook(added, l, cc, "windows")
	same(t, again, added)
	gone, _ := editHook(added, nil, cc, "windows")
	same(t, parsed(t, gone), any(map[string]any{"model": "x"}))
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

func TestAHookBesideOursStays(t *testing.T) {
	const both = `{ "hooks": { "UserPromptSubmit": [{ "matcher": "x", "hooks": [{ "type": "command", "command": "/me/mine.sh" }, { "type": "command", "command": "/old/baton notice claude-code", "timeout": 5 }] }] } }`
	cc := tool("claude-code")
	next, err := editHook(both, launch, cc, "linux")
	if err != nil {
		t.Fatal(err)
	}
	same(t, hooksOf(t, next, "UserPromptSubmit"), []string{"/me/mine.sh", launch.Command + " notice claude-code"})
	again, _ := editHook(next, launch, cc, "linux")
	same(t, again, next)
	gone, _ := editHook(next, nil, cc, "linux")
	same(t, hooksOf(t, gone, "UserPromptSubmit"), []string{"/me/mine.sh"})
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
	cc := tool("claude-code")
	for _, text := range []string{
		"{ \"hooks\": { \"UserPromptSubmit\": [\n    // NOTE\n    { \"hooks\": [{ \"command\": \"mine\" }] }\n] } }\n",
		"{ \"hooks\": { \"UserPromptSubmit\": [\n    { \"hooks\": [{ \"command\": \"mine\" }] } // NOTE\n] } }\n",
		"{ \"hooks\": { \"UserPromptSubmit\": [\n    { \"hooks\": [{ \"command\": \"mine\" }] }, // NOTE\n] } }\n",
		"{ \"hooks\": { \"UserPromptSubmit\": [\n    // NOTE { \"hooks\": [] }\n] } }\n",
		"{ \"hooks\": { \"UserPromptSubmit\": [\n    /* NOTE */ { \"hooks\": [{ \"command\": \"mine\" }] }\n] } }\n",
		"{ \"hooks\": { /* NOTE */ } }\n", "{ // NOTE\n}\n", "{ \"a\": 1 // NOTE\n}\n", "{ \"a\": 1, // NOTE\n \"b\": 2 /* NOTE2 */ }\n",
	} {
		next, err := editHook(text, launch, cc, "linux")
		if err != nil {
			t.Fatal(err)
		}
		gone, err := editHook(next, nil, cc, "linux")
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range []string{next, gone} {
			same(t, strings.Count(x, "NOTE"), strings.Count(text, "NOTE"), text, "became", x)
		}
		hasNot(t, gone, "notice")
		same(t, len(hooksOf(t, next, "UserPromptSubmit")), 1+strings.Count(text, "mine"), next)
	}
}

func TestNoHookMeansNoChange(t *testing.T) {
	for _, text := range []string{"", "{}", "{ \"model\": \"x\" } // mine\n", "{ \"hooks\": {} }", "{ \"hooks\": { \"Stop\": [] /* mine */ } }", "\ufeff{ \"hooks\": { \"UserPromptSubmit\": [] } }"} {
		for _, tl := range Tools {
			if tl.hook == nil {
				continue
			}
			for _, system := range []string{"linux", "windows"} {
				out, err := editHook(text, nil, tl, system)
				if err != nil {
					t.Error(tl.ID, system, text, err)
				}
				same(t, out, text, tl.ID, system)
			}
			if tl.ID != "claude-code" { // on Windows only Claude Code gets one
				out, err := editHook(text, launch, tl, "windows")
				if err != nil {
					t.Error(tl.ID, text, err)
				}
				same(t, out, text, tl.ID)
			}
		}
	}
}
