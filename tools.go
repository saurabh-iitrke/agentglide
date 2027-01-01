package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Tool is one coding agent. All that agentglide knows about a tool is listed
// here; its session reader is in transcript.go and its limits reader in
// limits.go.
type Tool struct {
	ID, Name string
	Names    []string // what people may type for it
	Colour   string   // SGR code, and the same colour for Codex's status line
	Hex      string
	Bin      string
	Also     []string // where its command may be when it is not on the PATH
	Install  string   // the maker's own install command
	Login    []string // the tool's own command to sign in, and the one to see
	Check    []string // whether you are, unless SignedIn is set
	QuitKeys bool     // closes properly on ctrl+c, not on a signal

	Parse  func(s *Session, r io.Reader, when period) error
	Limits func(ctx context.Context, t *Tool) (Usage, error)
	Offer  func(ctx context.Context, t *Tool) (offer, error) // its models
	Use    func(u, own use) []string                         // options for one of them; own is what it takes without
	Once   map[string]int                                    // its options that count only when it is opened first, and how many values each has
	// SignedIn answers for a tool whose own command for it is not enough.
	SignedIn func(ctx context.Context, t *Tool) (yes, known bool)
	Rules    []string                         // files with a project's rules that it reads by itself
	Flags    func(setup) []string             // for one run; no settings file is changed
	Open     func(prompt string) []string     // arguments for a new session
	Resume   func(id, prompt string) []string // arguments for an earlier one
	Latest   func(cwd string) []SessionRef    // the last few sessions in a folder, newest first
	File     func(cwd, id string) string      // where a session is kept

	Mark  string                                  // a variable that only its own commands have
	Key   string                                  // one with a key that it takes without a window, and does not ask
	Alone func(o *order, model []string) []string // arguments for one task without a window, up to the text
	Heard func(out []byte) heard                  // and what it has said then

	of *Tool // for a helper: the tool that it is open for a second time
}

// real is the tool itself. Its limits, its models and its sign-in are the same for a
// helper.
func (t *Tool) real() *Tool {
	if t.of != nil {
		return t.of
	}
	return t
}

// helpers are the same tools once more. In auto mode they do small work next to what
// the user has open, each with a session and a model of its own.
var helpers = map[*Tool]*Tool{}

func init() {
	for _, t := range tools {
		h := *t
		h.ID, h.Names, h.of = t.ID+"-helper", nil, t
		helpers[t] = &h
	}
}

const maybeOne = -1

// setup is what a tool is opened with, besides its session.
type setup struct {
	self, run string
	id        string // what the tool is called in the folder of this run
	helper    bool   // it does a part of the work of another tool
	reads     bool   // and changes no file for it
	letters   string // the folder with agentglide's files for the tools
	rules     string // the project's rules, if the tool does not read them by itself
	note      string // what it should know from the start
	tell      bool   // after a limit, do not go on by itself
}

// said is what the tool is told without a message in the conversation.
func (s setup) said() string {
	if s.rules == "" {
		return s.note
	}
	return strings.TrimSpace(fmt.Sprintf("The rules for this project are in %s. Read them before you start, and follow them.\n\n%s", s.rules, s.note))
}

// sharedRules finds the rules of a project for a tool that does not read them by
// itself. Most projects have them for one tool only.
func sharedRules(t *Tool, cwd string) string {
	dirs := []string{cwd}
	for d := cwd; d != filepath.Dir(d); d = filepath.Dir(d) {
		if exists(filepath.Join(d, ".git")) { // the top of the repository
			if d != cwd {
				dirs = append(dirs, d)
			}
			break
		}
	}
	for _, d := range dirs {
		if slices.ContainsFunc(t.Rules, func(name string) bool { return exists(filepath.Join(d, name)) }) {
			return ""
		}
	}
	for _, d := range dirs {
		for _, name := range []string{"AGENTS.md", "CLAUDE.md", ".claude/CLAUDE.md", "GEMINI.md"} {
			if f := filepath.Join(d, name); exists(f) {
				return f
			}
		}
	}
	return ""
}

var tools = []*Tool{claude, codex, antigravity}

func toolByName(name string) *Tool {
	for _, t := range tools {
		if slices.Contains(t.Names, name) {
			return t
		}
	}
	return nil
}

func toolByID(id string) *Tool {
	for _, t := range tools {
		if t.ID == id {
			return t
		} else if helpers[t].ID == id {
			return helpers[t]
		}
	}
	return nil
}

// path is where the tool's command is, or "" when it is not installed.
func (t *Tool) path() string {
	if p, err := exec.LookPath(t.Bin); err == nil {
		return p
	}
	for _, p := range t.Also {
		if strings.HasPrefix(p, "~/") {
			p = filepath.Join(userHome(), p[2:])
		}
		if p, err := exec.LookPath(p); err == nil {
			return p
		}
	}
	return ""
}

func (t *Tool) dot() string { return paint(t.Colour, "●") }

type object = map[string]any

func encode(v any) string { b, _ := json.Marshal(v); return string(b) }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// callback is a hook or status line entry that runs agentglide itself.
func callback(self, verb, tool, run string) object {
	return object{"type": "command", "command": strings.Join([]string{shellQuote(self), verb, tool, shellQuote(run)}, " ")}
}

func maybe(args []string, prompt string) []string {
	if prompt == "" {
		return args
	}
	return append(args, prompt)
}

func claudeConfig() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	return filepath.Join(userHome(), ".claude")
}

func agyConfig() string { return filepath.Join(userHome(), ".gemini", "antigravity-cli") }

func codexConfig() string {
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return d
	}
	return filepath.Join(userHome(), ".codex")
}

var notAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

var claude = &Tool{
	ID: "claude", Name: "Claude Code", Names: []string{"claude", "cc", "claude-code"},
	Colour: "38;5;173", Hex: "#d7875f",
	Bin: "claude", Also: []string{"~/.local/bin/claude", "~/.claude/local/claude"},
	Install: "curl -fsSL https://claude.ai/install.sh | bash",
	Check:   []string{"auth", "status"}, Login: []string{"auth", "login"},
	Parse: parseClaude, Limits: claudeLimits, Offer: claudeOffer,
	Use: func(u, _ use) []string {
		return append([]string{"--model", u.Model}, pick(u.Effort == "", nil, []string{"--effort", u.Effort})...)
	},
	Once:  map[string]int{"-c": 0, "--continue": 0, "--fork-session": 0, "-r": maybeOne, "--resume": maybeOne, "--from-pr": maybeOne, "--session-id": 1},
	Rules: []string{"CLAUDE.md", ".claude/CLAUDE.md", "AGENTS.md"},
	Flags: func(s setup) []string {
		status := callback(s.self, "_status", s.id, s.run)
		status["refreshInterval"] = 30
		hook := []object{callback(s.self, "_hook", s.id, s.run)}
		set := object{"statusLine": status, "hooks": object{
			"SessionStart": []object{{"hooks": hook}},
			"StopFailure":  []object{{"matcher": "rate_limit", "hooks": hook}},
			// Only to read, and only there. A folder added with --add-dir would bring a
			// question at every start.
		}, "permissions": object{"allow": []string{"Read(/" + s.letters + "/**)", "mcp__" + app}}}
		if s.tell || s.helper {
			set["autoContinueAtUsageLimit"] = false
		}
		// First, because it takes all that follows it up to the next option.
		args := []string{"--mcp-config", encode(object{"mcpServers": object{app: object{"command": s.self, "args": []string{"_tools", s.id, s.run}}}})}
		if s.reads { // what it would have to ask for is refused
			set["permissions"] = object{"allow": []string{"Read(/" + s.letters + "/**)", "WebSearch"}, "deny": []string{"Edit", "Write", "NotebookEdit"}}
			args = []string{"--permission-mode", "dontAsk"}
		}
		args = append(args, "--settings", encode(set))
		if said := s.said(); said != "" {
			args = append(args, "--append-system-prompt", said)
		}
		return args
	},
	Open:   func(prompt string) []string { return maybe(nil, prompt) },
	Resume: func(id, prompt string) []string { return maybe([]string{"--resume", id}, prompt) },
	File: func(cwd, id string) string {
		return filepath.Join(claudeConfig(), "projects", notAlnum.ReplaceAllString(cwd, "-"), id+".jsonl")
	},
	Mark: "CLAUDECODE", Key: "ANTHROPIC_API_KEY",
	Alone: func(o *order, model []string) []string {
		mode, set := "acceptEdits", object{"sandbox": object{"enabled": true, "autoAllowBashIfSandboxed": true}} // its commands can write only in the folder then
		if o.Reads {
			mode, set = "dontAsk", object{"permissions": object{"allow": []string{"WebSearch"}, "deny": []string{"Edit", "Write", "NotebookEdit"}}}
		}
		args := append([]string{"-p", "--output-format", "json", "--permission-mode", mode, "--settings", encode(set)}, model...)
		return append(args, pick(o.Talk == "", nil, []string{"--resume", o.Talk})...)
	},
	Heard: hearClaude,
	Latest: func(cwd string) (out []SessionRef) {
		files, _ := filepath.Glob(filepath.Join(claudeConfig(), "projects", notAlnum.ReplaceAllString(cwd, "-"), "*.jsonl"))
		at := map[string]time.Time{}
		for _, f := range files {
			if st, err := os.Stat(f); err == nil {
				at[f] = st.ModTime()
			}
		}
		slices.SortFunc(files, func(a, b string) int { return at[b].Compare(at[a]) })
		for _, f := range files[:min(len(files), fewSessions)] {
			out = append(out, SessionRef{strings.TrimSuffix(filepath.Base(f), ".jsonl"), f})
		}
		return out
	},
}

const fewSessions = 20 // the newest can be ones in which nothing was said, or of helpers

var antigravity = &Tool{
	ID: "agy", Name: "Antigravity", Names: []string{"agy", "antigravity"},
	Colour: "38;5;33", Hex: "#0087ff",
	Bin: "agy", Also: []string{"~/.local/bin/agy"},
	Install: "curl -fsSL https://antigravity.google/cli/install.sh | bash",
	Check:   []string{"login", "--status"}, Login: []string{"login"},
	Parse: parseAntigravity, Limits: agyLimits, Offer: agyOffer,
	Use:   func(u, _ use) []string { return []string{"--model", u.Model + pick(u.Effort == "", "", "-"+u.Effort)} },
	Once:  map[string]int{"-c": 0, "--continue": 0, "-r": 1, "--resume": 1, "--conversation": 1, "-i": 1, "--prompt-interactive": 1},
	Rules: []string{"GEMINI.md", "AGENTS.md"},
	Flags: func(s setup) []string {
		status := callback(s.self, "_status", s.id, s.run)
		// Keep Antigravity's own line unless the user replaced it.
		status["stack_with_default"] = true
		var own struct {
			StatusLine struct {
				Command string `json:"command"`
				Stack   bool   `json:"stack_with_default"`
			} `json:"statusLine"`
		}
		if readJSON(filepath.Join(agyConfig(), "settings.json"), &own) && own.StatusLine.Command != "" {
			status["stack_with_default"] = own.StatusLine.Stack
		}
		allow, deny := []any{}, []any{}
		mine := func(verb string) string { return "command(" + shellQuote(s.self) + " " + verb + ")" }
		switch {
		case s.reads:
			deny = append(deny, "write_file(*)")
		case s.helper:
			allow = append(allow, mine("ask"))
		default: // to give work away
			allow = append(allow, mine("share"), mine("answers"), mine("decide"), mine(tellTool), mine(replyTool))
		}
		set := object{"statusLine": status, "permissions": agyMay(allow, deny)}
		// With the shared server, work could go on after the window is closed,
		// while the next tool is editing the same files.
		args := []string{"--no-server", "--settings", encode(set), "--add-dir", s.letters}
		if !s.helper {
			s.note = strings.TrimSpace(s.note + "\n\n" + tellNote(s.self) + pick(exists(autoPath(s.run)), "\n\n"+shareNote(s.self, s.run), ""))
		}
		if s.said() == "" {
			return args
		}
		// It reads the AGENTS.md of every folder that it is given.
		about, err := os.MkdirTemp(s.run, "about-")
		if err != nil {
			return args
		}
		text := s.note
		if rules, err := os.ReadFile(s.rules); err == nil {
			text = fmt.Sprintf("# The rules for this project, from %s\n\n%s\n\n%s", s.rules, rules, s.note)
		}
		os.WriteFile(filepath.Join(about, "AGENTS.md"), []byte(text), 0o600)
		return append(args, "--add-dir", about)
	},
	Open: antigravityOpen,
	Resume: func(id, prompt string) []string {
		return append([]string{"--conversation", id}, antigravityOpen(prompt)...)
	},
	File: func(_, id string) string { return agyFile(id) },
	Mark: "ANTIGRAVITY_CONVERSATION_ID",
	Alone: func(o *order, model []string) []string {
		args := []string{"--no-server", "--output-format", "json"}
		if o.Reads {
			git := []any{"command(git status)", "command(git diff)", "command(git log)", "command(git show)"} // to see what has changed
			args = append(args, "--mode", "accept-edits", "--settings", encode(object{"permissions": agyMay(git, []any{"write_file(*)"})}))
		} else if o.edits {
			args = append(args, "--mode", "accept-edits")
		}
		args = append(args, model...)
		return append(append(args, pick(o.Talk == "", nil, []string{"--conversation", o.Talk})...), "-p")
	},
	Heard: hearAntigravity,
	Latest: func(cwd string) []SessionRef {
		var by map[string]string
		if !readJSON(filepath.Join(agyConfig(), "cache", "last_conversations.json"), &by) || by[cwd] == "" {
			return nil
		}
		id := by[cwd]
		out := []SessionRef{{id, agyFile(id)}}
		var kept map[string]SessionRef // from before a helper took the place
		if readJSON(latestPath(), &kept); kept[cwd].ID != "" && kept[cwd].ID != id {
			out = append(out, kept[cwd])
		}
		return out
	},
}

func agyFile(id string) string {
	return filepath.Join(agyConfig(), "brain", id, ".system_generated", "logs", "transcript.jsonl")
}

// agyMay adds to the user's own permissions, in case these take their place.
func agyMay(allow, deny []any) object {
	var own struct{ Permissions object }
	readJSON(filepath.Join(agyConfig(), "settings.json"), &own)
	may := object{}
	for list, had := range own.Permissions {
		may[list] = had
	}
	for list, more := range map[string][]any{"allow": allow, "deny": deny} {
		if had, _ := may[list].([]any); len(more) > 0 {
			may[list] = append(slices.Clone(had), more...)
		}
	}
	return may
}

func antigravityOpen(prompt string) []string {
	if prompt == "" {
		return nil
	}
	return []string{"--prompt-interactive", prompt}
}

var codex = &Tool{
	ID: "codex", Name: "Codex", Names: []string{"codex", "chatgpt"},
	Colour: "38;5;36", Hex: "#00af87",
	// The ChatGPT app for Mac comes with the same command.
	Bin: "codex", Also: []string{"/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex",
		"/Applications/Codex.app/Contents/Resources/codex"},
	Install: "npm install -g @openai/codex",
	Login:   []string{"login"}, QuitKeys: true,
	Parse: parseCodex, Limits: codexLimits, SignedIn: codexSignedIn, Offer: codexOffer,
	Use: func(u, own use) []string {
		// Codex has no other option for the effort, and warns about this one.
		return append([]string{"-m", u.Model}, pick(u.Effort == own.Effort, nil, []string{"-c", "model_reasoning_effort=" + encode(u.Effort)})...)
	},
	Once:  map[string]int{"resume": maybeOne, "fork": maybeOne, "--last": 0, "--all": 0, "-i": 1, "--image": 1},
	Rules: []string{"AGENTS.override.md", "AGENTS.md"},
	Flags: func(s setup) []string {
		// Codex starts the status line's server with few of its own variables.
		var env []string
		for _, name := range []string{"CODEX_HOME", strings.ToUpper(app) + "_HOME", strings.ToUpper(app) + "_KEY"} {
			if v := os.Getenv(name); v != "" {
				env = append(env, name+"="+encode(v))
			}
		}
		args := []string{
			// The shared background server would keep working after the window
			// is closed, while the next tool is editing the same files.
			"--no-daemon",
			"-c", "mcp_servers." + app + "={command=" + encode(s.self) + ",args=" + encode([]string{"_tools", s.id, s.run}) +
				",env={" + strings.Join(env, ",") + "},tool_timeout_sec=7200,default_tools_approval_mode=\"approve\"}",
			"-c", "tui.status_line_provider={server=" + encode(app) + ",tool=" + encode(codexTool) + "}",
		}
		if s.reads {
			args = append(args, "--sandbox", "read-only", "--ask-for-approval", "never")
		}
		own, _ := os.ReadFile(filepath.Join(codexConfig(), "config.toml"))
		if name := filepath.Base(s.rules); s.rules != "" && !bytes.Contains(own, []byte("project_doc_fallback_filenames")) && filepath.Base(filepath.Dir(s.rules)) != ".claude" {
			args = append(args, "-c", "project_doc_fallback_filenames="+encode([]string{name}))
			s.rules = ""
		}
		if said := s.said(); said != "" && !bytes.Contains(own, []byte("developer_instructions")) {
			args = append(args, "-c", "developer_instructions="+encode(said))
		}
		return args
	},
	Open:   func(prompt string) []string { return maybe(nil, prompt) },
	Resume: func(id, prompt string) []string { return maybe([]string{"resume", id}, prompt) },
	File: func(_, id string) string {
		found, _ := filepath.Glob(filepath.Join(codexConfig(), "sessions", "*", "*", "*", "rollout-*-"+id+".jsonl"))
		return strings.Join(found[:min(1, len(found))], "")
	},
	Mark: "CODEX_THREAD_ID", Key: "CODEX_API_KEY",
	Alone: func(o *order, model []string) []string {
		args := append([]string{"exec", "--json", "--skip-git-repo-check", "--sandbox", pick(o.Reads, "read-only", "workspace-write")}, model...)
		return append(args, pick(o.Talk == "", nil, []string{"resume", o.Talk})...)
	},
	Heard:  hearCodex,
	Latest: codexLatest,
}

// codexLatest looks through the newest sessions for those of the terminal
// version in a folder.
func codexLatest(cwd string) (out []SessionRef) {
	files, _ := filepath.Glob(filepath.Join(codexConfig(), "sessions", "*", "*", "*", "rollout-*.jsonl"))
	slices.SortFunc(files, func(a, b string) int { return strings.Compare(b, a) }) // names start with the date
	for _, f := range files[:min(len(files), 200)] {
		var first struct {
			Payload struct {
				ID, Cwd string
				Source  any
			}
		}
		if json.Unmarshal(firstLine(f), &first) == nil && first.Payload.Cwd == cwd && first.Payload.Source == "cli" {
			if out = append(out, SessionRef{first.Payload.ID, f}); len(out) == fewSessions {
				break
			}
		}
	}
	return out
}

func firstLine(path string) (line []byte) {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	eachLine(io.LimitReader(f, 1<<20), func(b []byte) {
		if line == nil {
			line = slices.Clone(b)
		}
	})
	return line
}
