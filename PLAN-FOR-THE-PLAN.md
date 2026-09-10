# neo-herd-sidecar: plan for the plan

Status: superseded by the build (2026-09-09). The sidecar, the Neovim link and
the herdr plugin manifest now exist in this repo and in neo-herdr.nvim; see
README.md. Spikes S1–S7 were answered while building: focus calls from a
second client do move herdr's UI on 0.8.0 (S1), Ghostty launches through
`open -na Ghostty.app --args -e …` and `+new-window` is unsupported on macOS
(S2), presence is the sidecar's own socket (S3), the handoff round trip works
with herdr's `prefix+q` detach (S5), `agent.prompt` fires multi-line batches
intact (S6), and workspaces carry no cwd so matching goes through pane and
worktree directories with a sticky fallback (S7). Kept for the reasoning.

Original text follows. Facts below were verified against herdr 0.8.0 on this machine on
2026-09-09 unless marked otherwise.

Decided so far (2026-09-09):

- The sidecar is a standalone TUI in its own window, not a herdr pane.
- Comments fire on send. No staging into the agent input.

## 1. What is already true (and reshapes the decision)

**herdr is a Rust terminal multiplexer with a first-class plugin system.**
Plugins are external processes in any language, declared by a
`herdr-plugin.toml` manifest. A plugin does not have to own a pane; the
manifest offers three independent things:

- **Actions**: named commands, invokable via `herdr plugin action invoke` and
  bindable to keys in the user's `config.toml` (`type = "plugin_action"`).
- **Event hooks**: run a command on `workspace.created`, `tab.created`,
  `worktree.*`, and so on, with the payload in `HERDR_PLUGIN_EVENT_JSON`.
- **Panes**: optional entrypoints herdr launches inside its own layout. We
  will not use these (section 2).

Every herdr-launched process gets `HERDR_SOCKET_PATH`, `HERDR_PANE_ID`,
`HERDR_WORKSPACE_ID`, `HERDR_TAB_ID`, `HERDR_BIN_PATH`, plus plugin config and
state dirs.

Two plugins are installed already: `persiyanov.reviewr` (Rust, diff review
pane beside the agent) and `flock.farm`. reviewr's `pane.sh` is a useful
warning: most of it exists to keep one pane alive per workspace, which is the
limitation we are avoiding.

**The socket API covers everything the sidecar needs.** NDJSON JSON-RPC over a
Unix socket, one request per connection, except `events.subscribe` which
streams. Relevant methods: `workspace.focus`, `workspace.move`,
`workspace.report_metadata`, `tab.focus`, `agent.focus`, `agent.prompt`,
`agent.send_keys`, `agent.attach` (CLI, interactive PTY client),
`pane.report_metadata`, `notification.show`, `client.window_title.set`.
Relevant events: `workspace_focused`, `tab_focused`, `pane_focused`,
`pane_agent_status_changed`, `pane_agent_detected`, `pane_created/closed`,
`workspace_created/closed/reordered`. Full list in `herdr api schema --json`.

**herdr 0.9.0 is released (0.8.0 installed).** Its notes matter here:

- "Multiple clients can now view different workspaces and tabs independently."
- "The terminal UI now runs in each client."
- Sidebar metadata tokens can be colored by value (`report_metadata`).
- New subscriptions start with live events; subscribe before snapshotting.

**neo-herdr.nvim already has most of the Neovim half.** `socket.lua`
(subscription with reconnect), `state.lua` (workspace/pane/agent model),
`herdr.lua` (CLI wrapper), `comments.lua` + `marks.lua` (batch + inline
markers), and `server.lua` (starts a dedicated `nvim` session). The bulk of
its 1.6k-line `dashboard.lua` exists to render agents inside Neovim, which is
exactly the part moving out.

**Terminal environment:** Ghostty on macOS, no tmux. Neovim 0.11.3.

## 2. The decision: what renders agents, and where the sidecar lives

Two separate questions, two answers.

**Agent output is rendered by herdr, never by us.** The reason to leave
Neovim is PTY fidelity. A Go TUI that renders agents needs an embedded VT
emulator, and any Go emulator will be less faithful than Neovim's libvterm,
which is what we are leaving. Kitty graphics, mouse, bracketed paste, and
resize would all regress a second time. herdr's multiplexing is also its whole
product and it is moving fast (0.7.5 to 0.9.0 in weeks); we would be chasing it.

**The sidecar is a standalone Go/Bubble Tea TUI in its own Ghostty window.**
Not a herdr pane. A pane belongs to one workspace and vanishes on switch,
competes with agents for columns, sits behind herdr's key prefix, and cannot
outlive or launch herdr. The sidecar needs the opposite of all four: it spans
every workspace, owns its window and keys, owns presence, and is the thing
Neovim launches.

**How the two fit together: handoff, not embedding.** The sidecar hands the
terminal to herdr when you want to look at an agent, using Bubble Tea's
`tea.ExecProcess`:

- Enter on an agent row runs `herdr agent attach <pane> --takeover`
  full-screen in the sidecar's window. herdr renders, Ghostty draws. herdr's
  detach chord returns you to the sidecar.
- A second key hands off to the full `herdr` client the same way, for the
  sidebar-plus-agent view herdr already does well.

Cost: inside the sidecar window you cannot see the agent list and a live
agent at the same instant. The full-herdr handoff covers that mode one key
away. A Ghostty split (sidecar left, herdr right) is the other route and
depends on spike S2.

The sidecar still ships as a herdr plugin in the manifest sense: actions
bound to herdr keys, event hooks, install and update through `herdr plugin`.
It just declares no pane.

Honest note on the plugin-pane alternative: it was only ever the optional
Bubble Tea piece, and it is dropped. Nothing else in the design depended on it.

## 3. Proposed shape (one repo, one binary, one Neovim mode)

```
neo-herd-sidecar/                Go module + herdr plugin manifest (no pane)
  herdr-plugin.toml              actions (open sidecar, focus cwd), event hooks
  cmd/herd-sidecar/              one binary:
    (default)  the Bubble Tea sidecar TUI
    open       launch the TUI in a Ghostty window (used by nvim and herdr action)
    presence   print / wait on presence state (used by nvim)
    focus-cwd  map a directory to a workspace; focus or reorder it
    send       fire a comment batch at an agent (used by nvim)
  internal/herdr/                Go socket client (NDJSON one-shot + subscribe)
  internal/presence/             unix socket + pidfile under $XDG_STATE_HOME/herd-sidecar
  internal/tui/                  Bubble Tea: agent list (all workspaces), inbox,
                                 nvim status, handoff via tea.ExecProcess

neo-herdr.nvim/                  (existing repo) gains a `sidecar` mode:
  - shares the herdr session instead of owning a private `nvim` session
  - presence indicator (statusline segment + subtle sign/highlight)
  - status float: what the sidecar/herdr is viewing, agent states, batch size
  - DirChanged / tab cwd → focus-cwd
  - <leader>hs fires the batch (agent.prompt) and mirrors it to the inbox
  - :NeoHerdrSidecar open/close/toggle/focus
  - keeps in-Neovim attach as an opt-in fallback

neo-reviewr.nvim/                unchanged; it only uses neo-herdr's comment API
```

The sidecar TUI is the natural presence owner and long-lived process, so no
separate daemon is needed. Neovim calls the CLI subcommands or the socket
directly; the TUI subscribes to herdr events and to its own presence socket
for messages from Neovim (inbox mirror, "nvim is viewing X").

## 4. Requirements mapped to mechanisms

| You asked for | Mechanism | Confidence |
| --- | --- | --- |
| Agent panel outside Neovim | Sidecar TUI in a Ghostty window; herdr renders agents via `tea.ExecProcess` handoff to `herdr agent attach` or full `herdr` | High, see S5 |
| Neovim cwd change switches or reorders the TUI | `DirChanged` → `workspace.list` match → `workspace.focus` and/or `workspace.move`. Sidecar list re-sorts on the same signal | Medium, see S1, S7 |
| Review comments from Neovim appear and execute | Existing batch → `agent.prompt` fires immediately (decided). Sidecar inbox shows what was sent, to whom, and the agent's state change | High |
| TUI uses native Neovim bindings | Sidecar is ours: hjkl, `/`, `:`, counts, visual-style selection, all in Bubble Tea. Inside a handoff, herdr's keys apply; ship a vim-ish `[keys]` preset | High for sidecar, Medium for herdr, see S4 |
| Initialize the TUI from Neovim | `herd-sidecar open` spawns Ghostty running the sidecar | Medium, see S2 |
| Status window in Neovim: what is in view, current status | Events `workspace_focused`, `tab_focused`, `pane_focused`, `pane_agent_status_changed`, plus sidecar state over the presence socket. Render in a float or statusline, reusing `state.lua` | High, see S1 |
| Detect the TUI is open, indicate subtly | Presence socket owned by the sidecar TUI. Neovim watches it with `vim.uv`, flips a statusline segment and sign colour. Fallback `pgrep` for a hand-launched `herdr` | High, see S3 |

herdr has no "list attached clients" API, so presence must be ours.

## 5. Spikes to run before writing the real plan

Each is a half-day or less. Results go into `docs/spikes.md`.

- **S0. Upgrade to herdr 0.9.0** and re-verify what neo-herdr relies on:
  one-request-per-connection, subscription ack shape, `agent attach
  --takeover`. Decide whether the dedicated `nvim` session is dropped.
- **S1. Focus semantics with independent client views (0.9.0).** From a
  second client call `workspace.focus` and `tab.focus`. Does another client's
  view change, or only the caller's? Do `workspace_focused` / `tab_focused`
  events identify the client? This decides whether cwd sync is focus or
  reorder, and whether Neovim's status can say what herdr's window is viewing.
- **S2. Launching Ghostty from Neovim.** Test `open -na Ghostty --args -e
  herd-sidecar`, `--command`, reuse of an existing window, and whether
  Ghostty splits can be created from outside. Confirm child exit is
  observable.
- **S3. Presence.** Sidecar TUI holds a Unix socket; Neovim detects
  connect/disconnect within a second via `vim.uv`, no CLI polling. Define
  the tiny message set both directions (nvim viewing, batch sent, sidecar
  viewing).
- **S4. Vim key preset for herdr.** Enumerate bindable actions from
  `herdr --default-config`; write a `[keys]` preset for use during handoff.
  List what cannot be expressed.
- **S5. Handoff round-trip.** Bubble Tea `tea.ExecProcess` into `herdr agent
  attach --takeover` and into full `herdr`, then detach back. Confirm alt
  screen restore, mouse re-enable, resize, and that the sidecar's event
  subscription survives. This is the go/no-go for the whole shape.
- **S6. Fire path and feedback.** `agent.prompt` with a multi-line batch into
  live Claude and Codex panes, then watch `pane_agent_status_changed` to show
  "received / working" in the sidecar inbox and the Neovim status float.
  Confirm `agent_prompt_stalled` handling when the agent is mid-turn.
- **S7. cwd → workspace matching.** With worktrees in play, confirm what
  `workspace.list` exposes (`cwd`, `worktree.checkout_path`, `repo_root`);
  define the match rule including a Neovim cwd below a workspace root.
- **S8 (optional, two hours).** Look at Charm's `x/vt` package. Only to
  confirm the "no Go rendering" decision with evidence, not to build on it.

## 6. Decisions you need to make (or confirm)

1. ~~Sidecar in a herdr pane?~~ Decided: no. Standalone window with handoff.
2. ~~Stage or fire comments?~~ Decided: fire.
3. **Session model.** Share herdr's default session between the sidecar,
   herdr's own TUI, and Neovim, or keep neo-herdr's `nvim` session and point
   everything at it. Proposal: one shared session; the private session only
   existed to avoid fighting a TUI that is now part of the design.
4. **cwd behaviour.** Focus the matching workspace, reorder it to the top, or
   both. Auto-create when none matches, or only on an explicit key.
   Proposal: focus if S1 allows, else reorder; never auto-create.
5. **Keep in-Neovim attach?** Proposal: opt-in fallback; `dashboard.lua`
   shrinks to a status float over time.
6. **Sidecar scope at v0.** Proposal: agent list across workspaces, inbox,
   presence, handoff, cwd sync. No diff review inside the sidecar; reviewr
   and neo-reviewr already cover that surface.
7. **Naming and packaging.** Go module name, plugin id (for example
   `jamescalam.sidecar`), `herdr plugin install` with a release-binary build
   step like reviewr's, or `plugin link` while private.

## 7. What the real plan will contain

- **Phase 1, Neovim first.** Sidecar mode in neo-herdr: shared session,
  presence watcher, status float fed by events, cwd → focus/reorder, fire
  send with inbox mirror. Presence can be stubbed with a file. Most of the
  daily value lands here.
- **Phase 2, sidecar TUI core.** Go socket client, presence socket, Bubble Tea
  agent list with vim keys, handoff to attach and to full herdr, `open` via
  Ghostty, `:NeoHerdrSidecar`.
- **Phase 3, inbox and status.** Sent-batch inbox with agent state feedback,
  "nvim is viewing" panel, `notification.show` on state changes,
  `report_metadata` tokens showing Neovim's current file per workspace.
- **Phase 4, packaging.** Plugin manifest with actions and hooks, release
  binaries, install docs, vim key preset for herdr.

Each phase gets acceptance checks against real herdr and real agents, in the
"verified against herdr X.Y" style neo-herdr and reviewr both use.
