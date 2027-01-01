# agentglide

Claude Code, Codex and Antigravity in one terminal tab, with one key to switch
between them. Use each model for what it does best, get a second opinion from another
one, and continue the same work in the next tool when you hit your Claude Code usage
limit. Free and open source (MIT), for macOS and Linux.

<img src="docs/new-in-0.4.gif" width="540" alt="The menu with all three tools and what is left of each limit, a rough prompt made clear by another tool, tests given to a model that uses less, its question answered without switching, a tool kept for yourself, and the summary">

## What it is good for

- **The right model for each job.** Let Claude write the code, a Gemini model
  make the pictures and GPT read it all once more. You choose the tool, its model
  and its effort in one menu.
- **A second opinion.** Another model checks your changes while you stay where you
  are. Its answer comes back with you, and your first tool fixes what is right.
- **No waiting at a limit.** When Claude Code reaches its usage limit, a menu opens
  by itself. Codex or Antigravity carries on from there, and Claude Code gets the
  work back when its limit ends. It works between any two of the three.
- **A clear prompt before any work begins.** Write your request as it comes to mind.
  Another tool looks at your project, asks what only you can say, and makes a clear
  prompt of it, so that your main model does not start in the wrong direction.
- **Small work for small models.** In auto mode your tool keeps the decisions and gives
  clear parts of the work to a model that uses less, in any of the three.
- **You see what it costs.** A summary shows what each request took and used, across
  all tools.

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
| `ctrl + space + space` | jumps to your other tool: keep holding ctrl and press space twice. With three open, the one that has news for you comes first. If it has a question, that opens right where you are |
| `m` in the menu | the model and the effort of a tool |
| `p` in the menu | read what a tool will get, before it gets it |

The menu suggests what makes sense right now: to answer a tool that asks something, to
go on in another one before your limit ends, to have your changes checked, or to improve
what you have typed. No model runs for that.

Choose another tool in the menu, and say what it should do:

- **Continue my work**: it takes over. It knows what you asked for, what is done,
  what failed and what comes next. The tool you come from is paused: it stops what
  it was doing, and its session stays open. Go back to it in the menu, and it goes on
  from there.
- **Check my changes**: it looks for mistakes in all that has changed, and you stay
  where you are. It is told not to change any file.
- **Do another task**: you tell it what to do, and the tool you come from goes on.
  It knows what the rest of your work is about.

On your way back you can bring its answer with you. The line at the bottom shows what
the other tools are doing and for how long, and says when one is done or needs you.
Click on it, or press `ctrl + space + space`, and you can answer a question without
leaving the tool you are in. The mouse works in the menus too.

Another model for a tool that is already open? It opens again with that model, and
your conversation stays. agentglide remembers your choice until you change the
model in the tool itself.

### Improve a prompt

Type your request in the tool you work in, but do not send it. Press `ctrl + space` and
choose **Improve what you typed**. Or choose **Improve a prompt** in the menu, also on the
first screen.

1. Another tool looks at your project. It may not change any file, and it looks on the web
   only if your request depends on something outside of the project. While it works, dots
   run along the line from you to that tool, and there is nothing to choose. `ctrl + c`
   stops it, and your words are still there.
2. If something is open that changes the result, and only you can say it, it asks you:
   up to three questions, with answers to choose from. `←` goes back to the question
   before. You can change every answer until the prompt is sent.
3. You get a prompt with the goal, the files that it is about, what has to stay as it is,
   and how to see that it is done. Send it, change it, or let a third tool check it against
   your words and the project.

Your own words are sent with it, and they count where the two differ. You can go on
working meanwhile.

**You choose who does what.** Under your text you see who makes it clear, who checks it
and who does the work. Press `↓` to change that.

- **Who makes it clear, and who checks it:** choose the tool, its model and its effort.
  Your choice stays until you change it. Before you choose, nobody checks it, and
  agentglide decides who makes it clear: a tool that is not doing the work, with a model
  that is good enough, uses little and has enough of its limit left. The list says why.
- **Who does the work:** the tool that is open. You can choose another one for this
  prompt. On the first screen nothing is assumed: you choose before, or when the prompt
  is ready.

### Auto mode

Turn it on in the menu. It is off until you do.

- **Clear parts go to a model that uses less.** The tool you work in keeps whatever has to
  be decided. It gives away parts that have nothing left to decide, whatever kind of work
  they are, and says how hard each one is. They can go to a model from another company.
  The answer comes back by itself.
- **Decisions come back.** If a helper meets something that has to be decided, it asks the
  tool you work in, which knows your whole conversation. That one decides, or asks you.
- **At a limit, another tool goes on.** You have ten seconds to stop that with any key.
- **The work comes back.** When the other tool is done, or your limit has ended, the
  tool you came from goes on. Press `esc` to stay.
- **You can keep a tool for yourself.** Turn it off under Tools. agentglide then gives it
  nothing by itself, so its limit is there for what you need it for. You can still choose
  it whenever you like.

agentglide chooses the model without asking one. It looks at what each model is good
at, what it costs, how long the work is, what is left of each limit and when that starts
again, and how such work went before. The card in the menu shows the kinds of work in this
project and who would do each of them now. You can choose the tool for each kind yourself.

You see every helper in the menu and at the bottom, and you can go there and stop it.
Each tool asks for permission as you have set it there. Codex and Antigravity start to
give work away when you open them after you turned it on; Claude Code does so at once.

### Let one tool tell another

Say it in the tool you work in: “let Codex check the login code”. It hands the task over,
waits, and goes on with the answer. This works between any two of the three, with auto mode
on or off. A tool does it only when you name the other one.

- **Inside agentglide** the other tool opens in the same tab. You see what it does, you can
  go there, and you can answer its questions.
- **In a window without agentglide** it works out of sight, and its answer comes back. It can
  change files in this folder. What it would have to ask you for, it leaves out, and says so.
  For this agentglide has to be installed (`npm install -g agentglide`), because `npx` does
  not keep the command. Then run `agentglide connect` once, so that the tools know about it.
  Without that, name it: “use agentglide to let Codex check the login code”.

You can do the same yourself, in any terminal:

    agentglide tell codex "check the login code"
    agentglide reply 3 "yes, both of them"

The number to go on with is at the end of each answer. With `--read-only` the tool looks and
changes nothing. `--model astra` and `--effort high` count for this task only; otherwise the
tool takes the model that you have chosen for it. If its limit is used up, nothing is
started, and you hear who has room.

### Summary

The menu also has a summary: what each tool did now, today or in the last 7 days, how long
it took, and how much of your limit it used. If two were running on the same limit, it
shows tokens. It comes from the tools' own files, so making it uses nothing.

### Commands

| Command | What it does |
| --- | --- |
| `agentglide summary` | what was done today in this folder and what it used; `agentglide summary all` for the last 7 days everywhere |
| `agentglide claude` (or `codex`, `agy`) | open a tool directly; options after `--` go to it |
| `agentglide tell codex "…"` | let a tool do something in this folder, and get its answer; `agentglide reply 3 "…"` goes on with it |
| `agentglide connect` | the tools know about `tell` in their own windows too; `agentglide disconnect` ends that |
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
- In auto mode, the company behind a helper gets the part of the work that your tool
  writes down for it, and what the helper reads in your folder.
- When a tool improves a prompt, the company behind it gets your words, the record of the
  work before it, and what it reads in your folder.
- When one tool tells another what to do, the company behind the other one gets the task and
  what it reads in your folder. The number, the folder and the tool's own id of the
  conversation are kept in `~/.agentglide/told` for 30 days.
- Without a window, Claude Code and Codex would take an API key from `ANTHROPIC_API_KEY` or
  `CODEX_API_KEY`, and that is billed by use. If you are signed in without the key,
  agentglide does not pass it on.
- For the summary it keeps your requests in short, times, tokens and the end of each
  answer in `~/.agentglide/work`, only on your computer, for about three months.
- It does not change the settings of any tool. What it needs is passed along for
  one run. It has no server. Only `agentglide connect` writes something into the folders of
  the tools: a short text for them in `~/.claude/skills/agentglide` and
  `~/.agents/skills/agentglide`. `agentglide disconnect` takes it away again.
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
- For Antigravity a task that it did out of sight is its last conversation in that folder, so
  `agy -c` opens that one. agentglide still finds the one before.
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
- `work.go`: moves work between the tools. `auto.go`: takes it back when a tool is done.
  `brief.go`: writes the records.
- `share.go`: gives parts of the work away in auto mode. `scope.go`: what kinds of work
  there are in a project. `route.go`: chooses who gets a part, and holds what is known of
  each model. `stats.go`: what was done and used.
- `tell.go`: one tool tells another what to do, in the same tab or without a window.
- `wish.go`: makes a prompt clear. `advice.go`: what the menu suggests. `peek.go`: answers
  a tool's question from another one.
- `menu.go`, `screens.go`, `settings.go`: the menus. `pictures.go`: the lines, bars and
  switches in them. `field.go`: where you write.
- `status.go`, `codex.go`: what the tools report. `state.go`: what is kept.

`go build -o bin/agentglide .` builds it, with Go 1.26. `go test -race .` plays
all three tools itself, so it needs no accounts. `release/build.sh` makes
everything that is published.

A personal project by Saurabh Kumar, part of [Komic Labs](https://komiclabs.dev).

MIT license. An independent project, not made or endorsed by Anthropic, Google or
OpenAI.
