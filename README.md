# neo-herd-sidecar

A management console for [herdr](https://herdr.dev) that lives in **its own
terminal window** and is **linked to Neovim** through
[neo-herdr.nvim](../neo-herdr.nvim). Agents are never rendered here: press
`enter` and the window is handed to herdr's own attach client at full
fidelity, detach and you are back. Go + Bubble Tea.

```
◆ herd sidecar  │  herdr ● live  v0.9.0 · nvim  │  nvim ● linked  …/spark/main.go:120                   09:41:02
 ● 1 working   ◉ 1 needs you   ○ 5 idle   ✓ 4 done                                        needs you ▸ reviewer
╭─ shell · spark  ~/code/spark/main ─────────────────────────────╮╭─ herd · 10 ───────────────────────────╮
│ ~/code/spark/main (main) ❯ git status -sb                      ││ ▎▾ 1 spark  ◉1 ●1          nvim herdr │
│ ## main...origin/main [ahead 1]                                ││ ▎ ◉ reviewer                      4m  │
│  M src/auth.ts                                                 ││ ▎   codex · needs you · tab 2         │
│ ~/code/spark/main (main) ❯ █                                   ││   ● planner                      12m  │
│                                                                ││     claude · working · tab 1          │
│                                                                ││                                       │
│                                                                ││  ▸ 2 acta  ○1                feat/docs│
╰────────────────────────────────────────────────────────────────╯╰───────────────────────────────────────╯
╭─ git  ~/code/spark/main ───────────────────────────────────────╮╭─ inbox · 2 ───────────────────────────╮
│  main ↑1 · origin/main                                        ││  09:41 3✎ → reviewer   ● ▸ ◉          │
│ staged   nothing                                               │╰───────────────────────────────────────╯
│ unstaged 1 file   +3 −1   1 untracked                          │╭─ artifacts · 1 ───────────────────────╮
│ a1b2c3d fix login flow · 2 hours ago · james                   ││  09:30 spark › spark-login-prd  ↗ claude│
╰────────────────────────────────────────────────────────────────╯╰───────────────────────────────────────╯
╭─ activity ───────────────────────────────────────────────────────────────────────────────────────────────╮
│  09:40:58 ▸ nvim is in spark                                                                              │
│  09:41:01 ▸ spark › 3 comments from nvim → reviewer                                                       │
│  09:41:40 ◉ spark › reviewer → blocked                                                                    │
╰──────────────────────────────────────────────────────────────────────────────────────────────────────────╯
 ⏎ show in herdr  t shell  H herdr window  p prompt  y enter  a keys  r read  / filter  ? help  q quit
```

## What it does

- **Chats stay in herdr.** `enter` on an agent points the herdr window at it
  (workspace, tab, pane); the agent herdr is showing keeps a `▎` bar in the
  herd list wherever the cursor goes. The sidecar opens that herdr window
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
  through Charm's terminal emulator; `ctrl+\` returns to the herd. Meant for
  git work; agents still run in herdr.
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
- **Neovim link.** Neovim shows a small `◆ herd` pill and a statusline segment
  while a sidecar is running. Changing directory in Neovim pins that workspace
  to the top, reopens the chat that was last open there, and points herdr's UI
  at it; `<leader>hs` batches appear in the inbox.
- Prompt agents, send keys (`y` = enter, `e` = esc), rename, close, start new
  chats or workspaces, filter, and start the herdr server when it is down.

## Install

Needs Go 1.25+ and herdr 0.8.0+.

```bash
git clone https://github.com/jamescalam/neo-herd-sidecar ~/Documents/aurelio/neo-herd-sidecar
cd ~/Documents/aurelio/neo-herd-sidecar && make install   # → ~/.local/bin/herd-sidecar
```

Or as a herdr plugin (gives you `prefix+…` keys inside herdr to summon it):

```bash
herdr plugin install jamescalam/neo-herd-sidecar   # or: herdr plugin link <this dir>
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
herd-sidecar                      # the console, in the current terminal
herd-sidecar open                 # …in a new Ghostty window (macOS), or focus the open one
herd-sidecar --session nvim       # a named herdr session ($HERDR_SESSION is honoured)
herd-sidecar --cwd-sync reorder   # nvim's cwd reorders herdr's sidebar instead of focusing
herd-sidecar --herdr-window off   # don't open a herdr client window at startup
herd-sidecar --no-shell           # hide the shell + git column
```

`open` uses Ghostty by default on macOS (`open -na Ghostty.app --args -e …`);
`--terminal kitty|wezterm|alacritty` or a template like
`--terminal 'mytool --run {cmd}'` for anything else. Windows, shells and
herdr clients the sidecar spawns get a clean environment (no `HERDR_*`), so
launching from inside a herdr pane never trips herdr's nested-instance guard,
and the herdr binary is resolved to an absolute path because windows started
through `open` do not see your shell's PATH.

From Neovim (neo-herdr.nvim ≥ the sidecar branch): `<leader>ho` opens or
focuses the sidecar, `<leader>hS` shows its status, `:NeoHerdrSidecar
{open|close|toggle|focus|attach|select|status|herdr}`.

## Keys

| Key | Action |
| --- | --- |
| `j` `k` `g` `G` `ctrl+d/u` | move · `]` `[` next/prev workspace · `1-9` jump to workspace |
| `h` `l` (`←` `→`) | collapse / expand the workspace group (`enter` on a group toggles it) |
| `enter` | show the agent in the herdr window (again: bring that window forward) · on a shell pane: start an agent in it |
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

Mouse: click to select, wheel to scroll, in every panel.

## CLI

```
herd-sidecar presence [--json] [--wait S]    is a sidecar up for this session? (exit 0/1)
herd-sidecar focus-cwd DIR [--mode …]        point herdr at the workspace for DIR
herd-sidecar send --target AGENT --file F    fire a prompt (lands in the inbox when a sidecar is up)
herd-sidecar attach AGENT | select AGENT     drive the open sidecar
herd-sidecar focus [DIR] | herdr | quit | refresh
```

## Presence protocol

The sidecar listens on `$XDG_STATE_HOME/herd-sidecar/<session>.sock`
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

## Layout of the code

```
cmd/herd-sidecar        CLI: tui (default) · open · presence · focus-cwd · send · attach/select/focus/herdr/quit
internal/herdr          herdr socket client (NDJSON one-shot calls + reconnecting events.subscribe)
internal/state          in-memory model: topology, observed timings, activity log, inbox, cwd matching
internal/presence       the sidecar's own socket, protocol and state file
internal/launch         Ghostty/kitty/wezterm window launch + focus (macOS), herdr client discovery
internal/term           shells in ptys rendered through charmbracelet/x/vt, one per workspace
internal/gitinfo        git summary (branch, ahead/behind, +/− counts, last commit)
internal/artifacts      artifact/URL scanner over agent output
internal/tui            Bubble Tea model, update, view, overlays, presence summary
```

`make test` runs unit tests and, when a herdr server for session `nvim` is up
(`HERD_SIDECAR_TEST_SESSION` to change it), live integration tests against it.

Verified against herdr 0.9.0 (protocol 22; also 0.8.0) on macOS with Ghostty 1.3.1.
