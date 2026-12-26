# agentglide

Claude Code, Codex and Antigravity in one terminal tab, with one key to switch
between them. Use each model for what it does best, get a second opinion from another
one, and continue the same work in the next tool when you hit your Claude Code usage
limit. Free and open source (MIT), for macOS and Linux.

<img src="docs/demo.gif" width="540" alt="Claude Code builds a shop, a Gemini model in Antigravity makes its photos, GPT in Codex finds an expensive bug, and Claude Code fixes it">

## What it is good for

- **The right model for each job.** Let Claude write the code, a Gemini model
  make the pictures and GPT read it all once more. You choose the tool, its model
  and its effort in one menu.
- **A second opinion.** Another model checks your changes while you stay where you
  are. Its answer comes back with you, and your first tool fixes what is right.
- **No waiting at a limit.** When Claude Code reaches its usage limit, a menu opens
  by itself. Codex or Antigravity carries on from there, and Claude Code gets the
  work back when its limit ends. It works between any two of the three.

All of them stay open, and one key moves you between them. You run the real tools
with your own accounts and settings, in any terminal: Terminal, Ghostty, iTerm2,
VS Code.

You glide from one agent to the next, and your work comes along. Before version 0.3
this was called modelbaton.

## Install

Try it:

    npx agentglide

Keep it as a command:

    npm install -g agentglide

If your shell then says `command not found`, npm's folder is not on your `PATH`.
Add the `bin` folder inside the one that `npm prefix -g` prints, or stay with
`npx agentglide`. npx keeps the version it got first: `npx agentglide@latest`
gets the newest one.

With Python: `uv tool install agentglide` or `pipx install agentglide`. With
neither, this puts the program in `~/.local/bin`, here for a Mac with an Apple
chip (the others are `darwin-amd64`, `linux-arm64` and `linux-amd64`):

    mkdir -p ~/.local/bin
    curl -fsSL https://github.com/saurabh-iitrke/agentglide/releases/latest/download/agentglide-darwin-arm64.tar.gz | tar xz -C ~/.local/bin agentglide

You also need at least one of the three tools. If you have the ChatGPT app for
Mac, the `codex` command inside it is used. For a shorter command, add
`alias agl=agentglide` to your shell's settings.

## Use

Type `agentglide` in your project and choose a tool. It also offers your last
session in this folder, even if you ran it without agentglide.

<img src="docs/start.png" width="640" alt="The start screen: your last session, and each tool with its model and the usage that is left">

| Key | What it does |
| --- | --- |
| `ctrl + space` | opens the menu: your tools, what they are doing, and how much usage is left |
| `ctrl + space + space` | jumps to your other tool: keep holding ctrl and press space twice. With three open, the one that has news for you comes first |
| `m` in the menu | the model and the effort of a tool |
| `p` in the menu | read what a tool will get, before it gets it |

Choose another tool in the menu, and say what it should do:

- **Continue my work**: it takes over. It knows what you asked for, what is done,
  what failed and what comes next.
- **Check my changes**: it looks for mistakes in all that has changed, and you stay
  where you are. It is told not to change any file.
- **Do another task**: it opens, and you tell it what to do. It knows what the
  rest of your work is about.

On your way back you can bring its answer with you. If a tool in the background is
done or needs you, the line at the bottom says so.

Another model for a tool that is already open? It opens again with that model, and
your conversation stays. agentglide remembers your choice until you change the
model in the tool itself.

| Command | What it does |
| --- | --- |
| `agentglide claude` (or `codex`, `agy`) | open a tool directly; options after `--` go to it |
| `agentglide from claude` | go on with your last Claude Code session here in another tool |
| `agentglide brief` | print the record of your last session here |
| `agentglide switch` | open the menu from inside a tool: `!agentglide switch` in Claude Code |

Is `ctrl + space` taken on your computer? Choose another key in the menu under
Settings, or with `AGENTGLIDE_KEY=ctrl+g`.

## What it reads, keeps and sends

- It reads the session files that the tools keep in `~/.claude`, `~/.codex` and
  `~/.gemini/antigravity-cli`. It never reads your passwords or login tokens.
- It asks the tools themselves for your limits and their models. That uses none of
  your limits.
- When another tool gets your work, a record of it is written to
  `~/.agentglide/handoffs`: your requests, what was done, what failed and the state
  of git. No model writes it, so it works when nothing is left. The tool gets a
  short message that names this file. After 30 days the file is removed.
- That tool reads the record, and so the company behind it gets it. Text that looks
  like a key or password is taken out, but a pattern can miss one. Press `p` to
  read it first.
- It does not change the settings of any tool. What it needs is passed along for
  one run. It has no server.
- To show later what changed, it saves the state of your files as an unnamed tree
  in your repository's `.git`. Branches, staging and files stay as they are, and
  git clears it away in time. Without git, it goes by the dates of the files.

## Questions

**My Claude Code usage limit ran out, and I did not use agentglide. Can I still
continue in Codex or Antigravity?** Yes. In the same folder, run
`npx agentglide from claude` and choose the tool. It reads the session that Claude Code
has saved on your computer. [All the ways to continue after a limit][guide], compared.

**How much does the next tool get?** A record, not the whole conversation: your first
request and the latest twelve, the last messages, the task list, what failed, the edited
files and the state of git. The code is in the folder.

**Codex has `/import`. What is different?** `/import` brings chats from Claude Code into
Codex, and that is enough if you move once. agentglide goes between any two of the
three, Antigravity too, and brings the work back.

**And tmux, or a session manager?** They show many agents side by side, and each one
knows only its own work. agentglide is for one piece of work that moves between tools.

**Does it get around usage limits?** No. Every tool uses your own plan. You see what is
left of each.

[guide]: https://agentglide.komiclabs.dev/claude-code-usage-limit

## Good to know

- Two open tools work in the same folder. Let them work on the same files one after
  the other.
- An answer that you bring back is sent for you. You press enter yourself when you
  have unsent text there, or when the tool is an older version that does not report
  whether it is asking you something.
- With an API key instead of a plan, a tool has no limits to show.
- `ctrl+z` does nothing: there is no shell behind the tool to bring it back.
- The tools can change their session files with any update. Tested on macOS with
  Claude Code 2.1.358, Antigravity 1.6.4 and Codex 0.180.0-alpha.5. On Linux (Debian
  13) its tests pass, but it has not been used there with signed-in accounts. There
  is no Windows version.

## The code

- `tools.go`: all that agentglide knows about each tool. Add a new one here.
- `transcript.go`, `limits.go`, `models.go`: read a tool's sessions, its limits and
  its models.
- `host.go`: runs the tools and passes the keys on. `vt.go`: what each tool shows.
  `display.go`: what your terminal shows of it. `keys.go`: the keys.
- `work.go`: moves work between the tools. `brief.go`: writes the records.
- `menu.go`, `screens.go`, `settings.go`: the menus. `status.go`, `codex.go`: what the
  tools report. `state.go`: what is kept.

`go build -o bin/agentglide .` builds it, with Go 1.26. `go test -race .` plays
all three tools itself, so it needs no accounts. `release/build.sh` makes
everything that is published.

A personal project by Saurabh Kumar, part of [Komic Labs](https://komiclabs.dev).

MIT license. An independent project, not made or endorsed by Anthropic, Google or
OpenAI.
