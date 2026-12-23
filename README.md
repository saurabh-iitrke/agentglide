# modelbaton

Hit your Claude Code usage limit? Carry on in Codex or Antigravity, in the same
terminal tab. The next tool knows what you asked for and what is done, so you
don't explain it again. It works between any two of the three.

In a relay race, a runner hands over the baton and the next one runs on from
that spot. Here the baton is your work.

![A session moves from Claude Code to Codex at a limit, and back with a review](docs/demo.gif)

- **Your limits are always in view**, in a line at the bottom of each tool: how
  much is used, when it is back, and how the other tools stand.
- **At a limit, a menu opens by itself.** You choose where to go on. Tools never
  change without a key press.
- **The next tool gets a handoff**: your requests, what was done, what failed,
  what comes next and the state of git. No model writes it, so it works when
  nothing is left.
- **When you go back**, a tool gets its own session again, plus what happened
  while it was away. It can review those changes first.

You run the real tools with your own accounts and settings. It is a command, not
an extension, so it works in any terminal: Terminal, Ghostty, iTerm2, VS Code.

## Install

Try it:

    npx modelbaton

Keep it as a command:

    npm install -g modelbaton

If your shell then says `command not found`, npm's folder is not on your `PATH`.
Add the `bin` folder inside the one that `npm prefix -g` prints, or stay with
`npx modelbaton`. npx keeps the version it got first: `npx modelbaton@latest`
gets the newest one.

With Python: `uv tool install modelbaton` or `pipx install modelbaton`. With
neither, this puts the program in `~/.local/bin`, here for a Mac with an Apple
chip (the others are `darwin-amd64`, `linux-arm64` and `linux-amd64`):

    mkdir -p ~/.local/bin
    curl -fsSL https://github.com/saurabh-iitrke/modelbaton/releases/latest/download/modelbaton-darwin-arm64.tar.gz | tar xz -C ~/.local/bin modelbaton

You also need at least one of the three tools. If you have the ChatGPT app for
Mac, the `codex` command inside it is used. For a shorter command, add
`alias mb=modelbaton` to your shell's settings.

## Use

Type `modelbaton` in your project.

![The start screen: continue the last session, or start one in any tool](docs/start.png)

It offers your last session in this folder, even if you ran it without
modelbaton, and a new session in each tool. The cursor starts at a session that a
limit has cut off, or else at the tool you used last. "Most room" marks the tool
with the most left.

| Key or command | What it does |
| --- | --- |
| `ctrl+]` | all your limits, and where to go next |
| `p` in the menu | read the handoff before it is sent |
| `r` in the menu | have the tool you return to review the changes |
| `modelbaton claude` (or `agy`, `codex`) | open a tool directly; options after `--` go to it |
| `modelbaton from claude` | go on with your last Claude Code session here in another tool |
| `modelbaton brief` | print the handoff for your last session here |
| `modelbaton switch` | open the menu from inside a tool: `!modelbaton switch` in Claude Code |

`MODELBATON_KEY=ctrl+g` sets another key.

A tool that you have installed but never used runs its own sign-in first. If its
first-time questions get in the way of the handoff, the line at the bottom says
so, and the menu can send it again.

## What it reads, keeps and sends

- It reads the session files that the tools keep in `~/.claude`, `~/.codex` and
  `~/.gemini/antigravity-cli`. It never reads your passwords or login tokens.
- It asks the tools themselves for your limits. That uses none of them.
- It keeps the last known limits in `~/.modelbaton`. It has no server.
- It does not change the settings of any tool. What it needs is passed along for
  one run.
- To show later what changed, it saves the state of your files as an unnamed
  tree in your repository's `.git`. Branches, staging and files stay as they
  are, and git clears it away in time.
- The handoff goes to the tool you choose, and so to the company behind it. Text
  that looks like a key or password is taken out, but a pattern can miss one.
  Press `p` to read it first. It is passed on the command line, which your other
  programs can see while the tool runs.

## Good to know

- Changing tools stops what the current one is doing.
- The next tool gets a summary of the conversation, not all of it. The code is in
  the folder.
- Options after `--` count for the first start only. To keep one, put it in the
  tool's own settings.
- With an API key instead of a plan, a tool has no limits to show.
- `ctrl+z` does nothing: there is no shell behind the tool to bring it back.
- The tools can change their session files with any update. Tested on macOS with
  Claude Code 2.1.356, Antigravity 1.6.2 and Codex 0.179.0. On Linux (Debian 13)
  its tests pass and the three tools open, switch and close, but it has not been
  used there with signed-in accounts. There is no Windows version.

## The code

- `tools.go`: all that modelbaton knows about each tool. Add a new one here.
- `transcript.go`, `limits.go`: read a tool's sessions and its limits.
- `brief.go`: writes the handoff and records the files.
- `host.go`: runs the tools and takes the key. `keys.go`: the key itself.
- `status.go`, `codex.go`: the line at the bottom. `menu.go`, `screens.go`: the
  menus. `state.go`: what is kept.

`go build -o bin/modelbaton .` builds it, with Go 1.26. `go test -race .` plays
all three tools itself, so it needs no accounts. `release/build.sh` makes
everything that is published.

MIT license. An independent project, not made or endorsed by Anthropic, Google or
OpenAI.
