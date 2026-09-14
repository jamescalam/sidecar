# sidecar

A configurable TUI hub for the terminal: one window that lays out and runs
the interfaces you use all day — shells, `btop`, `lazygit`, anything from your
config — with a git summary and an activity log, and **extensions** that link
it to other tools. The `herdr` extension adds your agent herd; `neoherdr`
links it to Neovim. Go + Bubble Tea, one binary.

```
◆ sidecar  │  herdr ● live  v0.9.0 · nvim  │  nvim ● linked  …/spark/main.go:120              09:41:02
 ● 1 working   ◉ 1 needs you   ○ 5 idle   ✓ 4 done                                needs you ▸ reviewer
╭─ shell · spark  ~/code/spark/main ─────────────────────────────╮╭─ herd · 10 ───────────────────────╮
│ ~/code/spark/main (main) ❯ git status -sb                      ││ ▎▾ 1 spark  ◉1 ●1      nvim herdr │
│ ## main...origin/main [ahead 1]                                ││ ▎ ◉ reviewer                  4m  │
│ ~/code/spark/main (main) ❯ █                                   ││ ▎   codex · needs you · tab 2     │
╰────────────────────────────────────────────────────────────────╯│   ● planner                  12m  │
╭─ system ───────────────────────────────────────────────────────╮╰───────────────────────────────────╯
│ (btop, a program panel from your config)                       │╭─ inbox · 2 ───────────────────────╮
╰────────────────────────────────────────────────────────────────╯│  09:41 3✎ → reviewer   ● ▸ ◉      │
╭─ git  ~/code/spark/main ───────────────────────────────────────╮╰───────────────────────────────────╯
│  main ↑1 · origin/main                                        │╭─ artifacts · 1 ───────────────────╮
│ unstaged 1 file   +3 −1   1 untracked                          ││  09:30 spark › login-prd ↗ claude │
╰────────────────────────────────────────────────────────────────╯╰───────────────────────────────────╯
╭─ activity ───────────────────────────────────────────────────────────────────────────────────────╮
│  09:41:40 ◉ spark › reviewer → blocked                                                           │
╰──────────────────────────────────────────────────────────────────────────────────────────────────╯
 ⏎ open chat  t shell  H herdr window  p prompt  y enter  a keys  r read  / filter  ? help  q quit
```

## Core and extensions

Out of the box the sidecar is a layout of **shell**, **git** and **activity**
panels plus any **program panels** you define. Extensions add more:

| extension  | adds                                                                 | needs   |
| ---------- | -------------------------------------------------------------------- | ------- |
| `herdr`    | `herdr.list` (the herd), `herdr.artifacts`, prompts, keys, steering the herdr window | `herdr` on PATH |
| `neoherdr` | `neoherdr.inbox` (review comments from Neovim), following Neovim's project, auto workspaces | `herdr` |

```bash
sidecar extensions          # what exists and what is installed
sidecar install neoherdr    # switches it on in ~/.config/sidecar/config.toml (pulls herdr in)
sidecar uninstall herdr     # off again (takes neoherdr with it)
```

Installing edits only the `[extensions.<id>]` table of your config and tells a
running sidecar to reload. Panels of extensions that are not installed simply
disappear from the layout, so one layout file works in every setup.

## What it does (with `herdr` and `neoherdr` installed)

- **Chats stay in herdr.** `enter` (or a click) on an agent opens it: the
  herdr window is pointed at it (workspace, tab, pane) and brought to the
  front. The agent herdr is showing keeps a `▎` bar in the herd list wherever
  the cursor goes. The sidecar opens that herdr window
  itself on startup when none is running (`--herdr-window auto`), and `H`
  brings it to the front.
- **The herd** (right): every workspace as a collapsible group (`enter`,
  `h`/`l`) with per-status counts, every agent with herdr's glyphs
  (● working · ◉ needs you · ○ idle · ✓ done), task title, program, tab,
  worktree branch, and time in state. The workspace Neovim is in wears a
  `nvim` pill and is pinned to the top.
- **A shell per workspace** (left, `t`): an interactive shell that follows the
  workspace herdr is showing — each workspace gets its own shell in its
  directory, so switching never types `cd` into a running command. Rendered
  through Charm's terminal emulator with 10k lines of history: the wheel (or
  `shift+↑/↓`, `shift+pgup/pgdn`) scrolls back, typing snaps to the live
  screen, and a mouse drag selects text that is copied to the clipboard on
  release — trailing spaces dropped, rows the terminal soft-wrapped joined
  back into one line, surrounding whitespace trimmed. `ctrl+\` returns to
  the herd. Meant for git work; agents still run in herdr.
- **Git summary** for the active directory: branch, ahead/behind, staged and
  unstaged files with +/− line counts, untracked, stashes, last commit.
- **Artifacts**: links agents publish (Claude Code artifacts, "published …"
  URLs) collected from their recent output, newest first, with the workspace;
  `enter` or a click opens them in the browser.
- **Inbox** lists every review batch fired from Neovim, with the agent's status
  transitions after delivery (`● working ▸ ○ idle`).
- **Activity** is a timeline of transitions, sends, handoffs and Neovim moves.
- **Single-window fallback.** `A` runs `herdr agent attach` inside this window
  for those who prefer one window; detach (herdr's `prefix+q`, default
  `ctrl+b q`) returns to the sidecar.
- **Neovim link.** Neovim shows the link in its statusline while a sidecar is
  running. Changing directory in Neovim pins that workspace to the top and
  points the herdr window at it; `<leader>hs` batches appear in the inbox.
  A git project with no herdr workspace gets one, with your default agent
  started in it, the moment Neovim opens it (`--auto-workspace=false` to opt
  out, `--agent codex` to change the kind; Neovim can pass its own).
- Prompt agents, send keys (`y` = enter, `e` = esc), rename, close, start new
  chats or workspaces, filter, and start the herdr server when it is down.

## Install

Needs Go 1.25+ and herdr 0.8.0+.

```bash
git clone https://github.com/jamescalam/sidecar ~/Documents/aurelio/sidecar
cd ~/Documents/aurelio/sidecar && make install   # → ~/.local/bin/sidecar
```

Or as a herdr plugin (gives you `prefix+…` keys inside herdr to summon it):

```bash
herdr plugin install jamescalam/sidecar   # or: herdr plugin link <this dir>
```

```toml
# ~/.config/herdr/config.toml
[[keys.command]]
key = "prefix+o"
type = "plugin_action"
command = "jamescalam.sidecar.open"
```

## Run

```bash
sidecar                      # the console, in the current terminal
sidecar open                 # …in a new Ghostty window (macOS), or focus the open one
sidecar --session nvim       # a named herdr session ($HERDR_SESSION is honoured)
sidecar --cwd-sync reorder   # nvim's cwd reorders herdr's sidebar instead of focusing
sidecar --herdr-window off   # don't open a herdr client window at startup
sidecar --no-shell           # hide the shell + git column
sidecar --config my.toml     # a layout other than ~/.config/sidecar/config.toml
sidecar config --print       # the built-in layout, as a file to start from
sidecar --auto-workspace=false --agent codex   # new-project behaviour
```

`open` uses Ghostty by default on macOS (`open -na Ghostty.app --args -e …`,
one instance per window; stale instances are reaped first and any default
shell window Ghostty restores beside ours is closed again). One sidecar per
session: concurrent `open` calls are serialized by a lock, a second sidecar
started by hand focuses the first and exits, and the sidecar never opens a
second herdr window within 20 s of launching one;
`--terminal kitty|wezterm|alacritty` or a template like
`--terminal 'mytool --run {cmd}'` for anything else. Windows, shells and
herdr clients the sidecar spawns get a clean environment (no `HERDR_*`, and
none of the `VIM`/`VIMRUNTIME`/`MYVIMRC` variables Neovim exports, which would
otherwise make a Vim started in the shell panel load Neovim's runtime), so
launching from inside a herdr pane never trips herdr's nested-instance guard,
and the herdr binary is resolved to an absolute path because windows started
through `open` do not see your shell's PATH.

From Neovim (neo-herdr.nvim ≥ the sidecar branch): `<leader>ho` opens or
focuses the sidecar, `<leader>hS` shows its status, `:NeoHerdrSidecar
{open|close|toggle|focus|attach|select|status|herdr}`.

## Program panels

Any `[panels.<id>]` in `~/.config/sidecar/config.toml` that carries a
`command` and/or a `script` becomes a terminal panel hosting that program.
Place its id in a split like any built-in panel:

```toml
[layout.root]
direction = "row"
children = ["system", "right"]

[panels.system]
title = "system"                 # panel title (default: the id)
command = "btop"                 # run through your login shell (your PATH applies)
script = """                     # optional bash, run on creation; exports carry into command
export BTOP_THEME=nord
"""
cwd = "~"                        # a path, or "workspace" for one instance per herdr workspace
restart = false                  # true: start it again when it exits
size = "50%"
min = 20
```

- `command` alone runs `exec <command>` in your login shell; `script` alone
  runs the bash script; both together run the script and then exec the
  command at its end, so `export`s in the script reach it. Scripts are written
  to `~/.local/state/sidecar/programs/<id>.sh`.
- `cwd = "workspace"` gives the program one instance per herdr workspace,
  started in that workspace's directory and swapped as the active workspace
  changes — handy for `lazygit`.
- Program panels take the keyboard once focused (`tab`, or a click); `ctrl+\`
  hands it back. The wheel scrolls their history and a drag copies text, like
  the shell panel. When a program exits the title says so; `enter` restarts
  it (or set `restart = true`).
- `ctrl+r` reloads the config; panels removed from it are stopped.

## Keys

| Key | Action |
| --- | --- |
| `j` `k` `g` `G` `ctrl+d/u` | move · `]` `[` next/prev workspace · `1-9` jump to workspace |
| `h` `l` (`←` `→`) | collapse / expand the workspace group (`enter` on a group toggles it) |
| `enter` | open the chat: show it in the herdr window and go there · on a shell pane: start an agent in it |
| `H` `A` | open / focus the herdr window · attach inside this window instead |
| `t` `ctrl+\` | into the shell panel · back to the herd |
| `b` | artifacts panel (`enter` opens, `o` jumps to the agent) |
| `f` | focus the agent / workspace in herdr's own window |
| `p` | prompt the agent (`enter` sends, `ctrl+j` newline) |
| `y` `e` `a` | send enter · send esc · send any keys |
| `r` | read recent output (full-screen, scrollable) |
| `c` `x` | rename · close the pane |
| `n` `w` | new chat in this workspace · new workspace at a directory |
| `/` | filter (`esc` clears) · `s` show shells · `z` dense rows |
| `tab` `i` `L` | cycle panels · inbox · activity (`o` in the inbox jumps to the agent) |
| `N` | jump to the workspace Neovim is in |
| `R` `S` | refresh · start the herdr server |
| `?` `q` | help · quit |

Mouse: wheel scrolls every panel; a click on an agent shows it in the herdr
window and brings that window to the front; a click on a workspace arrow
folds it; a click on an artifact opens it.

## CLI

```
sidecar presence [--json] [--wait S]    is a sidecar up for this session? (exit 0/1)
sidecar focus-cwd DIR [--mode …]        point herdr at the workspace for DIR
sidecar send --target AGENT --file F    fire a prompt (lands in the inbox when a sidecar is up)
sidecar attach AGENT | select AGENT     drive the open sidecar
sidecar focus [DIR] | herdr | quit | refresh
```

## Presence protocol

The sidecar listens on `$XDG_STATE_HOME/sidecar/<session>.sock`
(`~/.local/state/...`, `default` for herdr's default session) and writes
`<session>.json` (`pid`, `socket`, `started_unix`, `version`). NDJSON both
ways, one object per line, `type` always set:

| client → sidecar | fields |
| --- | --- |
| `hello` | `client` (`nvim`), `pid`, `cwd`, `root`, `id` → answered with `welcome` + `state` |
| `view` | `cwd`, `root`, `file`, `line`, `project` — what the client is looking at |
| `sent` | a batch already fired at an agent: `target`, `count`, `comments[{file,s,e,note}]`, `ok`, `error`, `preview` |
| `send` | fire a prompt through the sidecar: `target`, `text` (+ optional `comments`) → `sent_result {ok,error}` |
| `attach` `select` | `target` (agent name or pane id) → `ack` |
| `focus` | `cwd`/`root` (or `target` workspace id) → `ack {target}` |
| `herdr` `quit` `refresh` `state?` `ping` | → `ack` / `state` / `pong` |

`state` carries the summary the Neovim side renders: herdr connection, counts
by status, the sidecar's selection, herdr's focus, every agent (`pane_id`,
`workspace`, `name`, `program`, `status`, `since_unix`), blocked names, the
workspace matched to the client's cwd, and the last batch with its status
timeline. Pushes are debounced to ~150 ms.

## Layout config

Which panels show, where, and how big is a TOML file at
`~/.config/sidecar/config.toml` (`$SIDECAR_CONFIG` or `--config`
override it). No file means the built-in layout above;
`sidecar config --print > ~/.config/sidecar/config.toml` writes
that layout out to edit, `sidecar config` validates what would load,
and `ctrl+r` reloads a running sidecar (a broken file keeps the old layout
and says why in the activity log).

The body between the header and footer bars is a tree of splits. Every
`[layout.<name>]` is a split — `direction = "row"` (left → right) or
`"column"` (top → bottom) — whose `children` are other splits or panels, in
order. `root` is the top. The panels are herdr's `herdr.list`,
`neoherdr.inbox`, `herdr.artifacts` and `activity`, plus the sidecar's own
`shell` and `git`; leave one out to hide it, and the order in the tree is the
order `tab` cycles focus. Dotted names are quoted in table headers
(`[panels."herdr.list"]`).

```toml
[bars]
header = true
footer = true

[layout.root]
direction = "column"
children = ["main", "activity"]

[layout.main]
direction = "row"
children = ["left", "right"]

[layout.left]
direction = "column"
children = ["shell", "git"]

[layout.right]
direction = "column"
size = "36%"
min = 36
max = 64
children = ["herdr.list", "neoherdr.inbox", "herdr.artifacts"]

[panels."herdr.list"]
size = "fill"
min = 8

[panels."neoherdr.inbox"]
size = "20%"
min = 5
collapse = 2          # hidden second when the window is short

[panels."herdr.artifacts"]
size = "20%"
min = 5
collapse = 1          # hidden first

[panels.git]
size = 6

[panels."activity"]
size = 7

[[when]]              # an alternative root for small windows
max_width = 99
root = "narrow"

[layout.narrow]
direction = "column"
children = ["herdr.list", "neoherdr.inbox", "herdr.artifacts", "activity"]
```

Sizes are `"fill"` (share what fixed siblings leave), a percentage of the
parent (`"36%"`), or a number of rows / columns; `min` and `max` clamp them.
When a split cannot fit its children, those with `collapse` are hidden first
(1 before 2), then fills shrink to their `min`, then children are squeezed
down to a single line, last first, and only then does the last child go. A
split with one child left gives it everything. `[[when]]` entries are tried
in order and the first whose `min_width` / `max_width` / `min_height` /
`max_height` all hold swaps in its `root`.

A user file is laid over the default: its `[layout.*]` tables (and `[[when]]`)
replace the tree wholesale, while `[panels.*]` entries merge field by field —
so a file holding only `[panels."activity"]` `size = 12` is a valid, complete
config.

## Layout of the code

```
cmd/sidecar        CLI: tui (default) · open · presence · focus-cwd · send · attach/select/focus/herdr/quit
internal/herdr          herdr socket client (NDJSON one-shot calls + reconnecting events.subscribe)
internal/state          in-memory model: topology, observed timings, activity log, inbox, cwd matching
internal/presence       the sidecar's own socket, protocol and state file
internal/launch         Ghostty/kitty/wezterm window launch + focus (macOS), herdr client discovery
internal/term           shells in ptys rendered through charmbracelet/x/vt, one per workspace
internal/gitinfo        git summary (branch, ahead/behind, +/− counts, last commit)
internal/artifacts      artifact/URL scanner over agent output
internal/tui            Bubble Tea model, update, view, overlays, presence summary
internal/layout         split-tree resolver: sizes, min/max, collapse, variants → rects
internal/config         TOML config over the embedded default layout
```

`make test` runs unit tests and, when a herdr server for session `nvim` is up
(`SIDECAR_TEST_SESSION` to change it), live integration tests against it.

Verified against herdr 0.9.0 (protocol 22; also 0.8.0) on macOS with Ghostty 1.3.1.
