# Gexi

A macOS terminal workspace: projects, sessions, split panes, coding-plan usage
in the notch, remote Macs, and a CLI that drives the whole thing from outside
the app.

The site lives at <https://justdoswift.github.io/gexi/> and is built from
`docs/` on `main`; open `docs/index.html` to work on it locally.

Built on [mygo](https://mygo.egoist.dev) — native UI rendered by mygo,
terminals by Ghostty's `libghostty-vt`, no cgo, no Xcode.
The window and the CLI speak the same JSON-lines protocol over a Unix socket,
so an agent running in a pane can create projects, sessions, and panes, type
into them, and read their screens.

> **Status: early.** Projects and sessions, nested splits, focus, keyboard
> shortcuts, screen capture, persistence, agent session resume, a files drawer
> with changes and diffs, remote Macs and phones over the LAN or Tailscale,
> coding-plan usage in the notch or menu bar, and the control CLI work today.
> Settings has a page each for general options, appearance, notifications,
> usage, remote access, permissions, keyboard, worktrees, and storage.

## Build

Requires Go 1.27+ and macOS 13+ (Apple silicon or Intel).

```sh
go tool mygo dev        # development build with live reload
go tool mygo build      # packaged .app and .dmg in build/
scripts/build.sh        # mygo build; widens the .icns on ad-hoc builds only
```

Production builds are signed with the Developer ID in `mygo.json` and the
`.dmg` is notarized with the `justwrite-notary` keychain profile, then stapled:

```sh
go tool mygo build      # signed .app and notarized .dmg in build/
```

mygo compiles `AppIcon.icon` into an `.icns` capped at 256 px. macOS 26+ takes
the full-size icon from `Assets.car`, so this only matters on older systems.
`scripts/build.sh` widens the `.icns` from
`brand/icon-prism-grid/png/gexi-prism-grid-1024.png` for
ad-hoc development builds; it leaves a Developer ID signed bundle alone, since
replacing a resource voids its signature and notarization ticket
(`FORCE_ICNS_PATCH=1` overrides that).

Build the CLI:

```sh
go build -o gexi ./cmd/gexi
```

## Releases

Installed copies update themselves from signed releases on GitHub
(`justdoswift/gexi`), configured by `updates` in `mygo.json`. The app checks
about once a minute in the background, and **Gexi → Check for Updates…** checks
on demand.

Build a release with the update signing key, which also writes the update
archive and manifest next to the installer:

```sh
export MYGO_UPDATER_PRIVATE_KEY="$(cat ~/Library/Application\ Support/mygo/update-keys/mygo-update.key)"
go tool mygo build -upload    # draft GitHub release tagged v<version>
```

The key stays out of the repository: installed apps accept only updates
signed with it. Release notes come from the `## <version>` section of
`CHANGELOG.md`.

### Local builds and the agent runtime

`scripts/deploy-local.sh` bumps the version, builds, signs and installs
`/Applications/Gexi.app` without notarizing, building a dmg or uploading; use it
for everyday iteration. It also writes a local update feed, so the installed
copy picks the build up on its next launch rather than restarting under the user.
The bump is committed locally as `Release x.y.z` so the number advances
naturally and a later release continues from it.

The agent runtime the app runs is `bin/sweet-go`, built from the `justgo`
checkout beside this repository by `scripts/fetch-sweet-go.sh`. Both
`deploy-local.sh` and `build.sh` call that script, plus the Go toolchain and
agent CLI fetchers, before they build; it rebuilds only when the justgo revision
changed, and stamps what it built in `resources/<platform>/bin/.sweet-go-version`.
A build therefore always carries a sweet-go matching the source beside it: no
separate build step and no other branch is needed.

## Use

A project is a folder; the sessions opened in it hold the panes. The window
starts with one project and a shell in it. Split it, or drive it from a terminal:

```sh
gexi ping
gexi info
gexi list
gexi split --vertical -- "npm run dev"
gexi run -- "claude"
gexi capture -p 3f2a --scrollback
gexi send -e "ls -la"
gexi new-session --cwd ~/project
gexi session-select <session id>
gexi new-project --cwd ~/project
gexi focus -p <pane id>
gexi close -p <pane id>
```

Pane arguments accept a full id or any unique prefix, and default to
`$GEXI_PANE` (set inside a pane) or the focused pane.

Panes also move by hand: drag a pane's title onto a side of another pane to
split toward that side, or onto its middle to trade places. A pane alone in
the window has nowhere to go, so its title keeps moving the window.

`⌘⇧↩`, or the expand button in a pane's header, fills the session with that
pane; the inward arrow it turns into, or the same shortcut, brings every pane
back.

Closing a pane where an agent has run asks first. **Close** ends its program
and frees the pane; the conversation can be opened again later with the
agent's resume command. Closing a project always asks first, because its
sessions go with it; closing a session asks the same way when an agent has run
in it.

### Remote Macs and phones

**Settings → Remote → Allow this Mac to be reached** serves this Mac's
sessions on port 47823 and shows a six-digit pairing code, good for ten
minutes. Another Mac running Gexi opens **Connect to another Mac…** at the
bottom of the sidebar, picks this Mac from the Macs on its tailnet, and enters
the code. A phone on the same network opens the web app at this Mac's address
on port 47823 and enters the same code. The host then sits in the sidebar with
its sessions under it, and opening one shows that session's terminal in the
main window, beside the local projects. Paired devices are listed in Settings,
where each can be revoked.

A paired device sees the projects and sessions, reads a session's terminal,
and types into its panes, with the keys a phone cannot type (Esc, Ctrl-C, Tab,
the arrows). It can split or close a pane; a paired Mac can also start sessions
and work the pane's checkout and pull request. It cannot create, rename, or
close projects. On the local network both ends must be on the same network;
over Tailscale they need only be on the same tailnet. The Mac being reached has
to stay awake with Gexi running, and macOS asks once whether to allow incoming
connections. On the local network the connection is plain HTTP guarded by the
pairing token, so it is not meant for networks you do not trust; over
Tailscale, WireGuard carries it.

**Tailscale** reaches the same Mac from anywhere. With both Macs signed in to
the same tailnet, Settings → Remote lists the Macs on it, and adding one pairs
with the usual six-digit code; from then on the link dials the Mac's tailnet
address, which does not change with the network. No public address, port
forward, or server of ours is involved: Tailscale carries the link over
WireGuard and Gexi reads the peer list from `tailscale status`.

Another Mac's pane is drawn on its host's grid in this Mac's font: the two
windows hold the same rows and columns, and text is never scaled down to fit.
A card smaller than the screen scrolls rather than reflowing the terminal on
the other end.

### Usage at a glance

**Settings → Usage** shows the quotas of the coding plans you add — OpenCode
Go, Ollama Cloud, Vercel AI Gateway's Token Pass, OpenKodo, DeepSeek, Command
Code, or a custom endpoint that returns Gexi's usage JSON. Each account is
read straight from the provider with the key you paste; Gexi has no account
and no telemetry.

The band lives in the notch, or as a menu bar item; a Mac without a notch uses
the menu bar by default. At rest it shows one plan's remaining quota and how
far ahead of or behind its even burn it is. Hovering opens one row per plan,
with the windows the plan reports (5-hour, weekly, monthly), a bar whose mark
is where an even burn would be, and the reset countdown. The star on a row
pins that plan to the resting band; with nothing pinned, the band warns about
the plan closest to its limit. Usage is read every 30 seconds, and a failed
read keeps the last numbers on screen.

### Worktrees and pull requests

Open a pane and press **WD** in its header to give that pane its own git
worktree, branched from the latest `origin` base branch and kept under the
app's data folder. A prompt asks for the branch name — leave it empty for a
random one — and whether the project's uncommitted changes move with the pane;
when other panes share the project folder, it warns that moving the changes
takes theirs too. The pane moves into the worktree with a fresh shell. When
an agent is running in the pane, WD stops it first and opens a fresh session of
the same agent there; agents that read a prompt note are told where the
changes came from. The conversation itself is not carried over. The header
then shows **PR**, which pushes the branch and opens a pull request with `gh`;
any pending changes are committed first, with a message the pane's own agent
writes from the diff in its headless mode (`claude -p`, `codex exec`, `amp -x`).
The agent writes the pull request's description the same way, from the commits
and the pending work. Both open in one dialog first: the message before it is
committed, the description before it is published, and a description left empty
keeps whatever the commits say. When the pane runs no
agent, or it cannot answer, the same dialog asks for the message.
Once it exists, **PR #N**
opens the pull request on GitHub, and **Merge** reports the state by its
colour: green when GitHub would merge, amber while checks or reviews are still
pending, red when something blocks it. Merge merges on the press; a red button
whose blocker is a conflict asks the pane's agent to settle the files, pushes
the merge commit, and merges once GitHub sees it. Any other blocked press says
why. Merging fast-forwards your local base branch and leaves the
pane in the worktree. The button then becomes **Archive**, which asks first,
stops any agent still in the checkout, and clears it away. Uncommitted and
ignored files are called out in the prompt, and automatic archiving skips a
checkout that holds either. **Leave** in the header's menu clears the checkout
the same way; both end with the project's own checkout back on the base
branch, unless it held changes of yours, which are left exactly as they were.
The branch is kept, so **Settings → Worktrees**
lists it until you restore it (the checkout comes back and its session opens
again) or delete it (the branch goes too). Panes that never press WD work
exactly as before.
Opening and merging pull requests needs the GitHub CLI, authenticated.

**Settings → Worktrees** is the one list of every checkout Gexi knows about,
whether it is running in the background, open in a pane, sitting on disk, or
archived. Rows are grouped by project. A row brings it back: **Restore** for a
background pane, **Show** for one already open, **Open** for a checkout no
pane uses, and **Restore** or **Delete** for an archived branch; a branch kept
by Leave says **Branch kept**, and a leftover folder git could not finish
deleting says **Git data missing**. **Clean up** on the same page removes
unused checkouts that have nothing to lose; **Clear archived** and **Clear
kept branches** remove those entries after asking. Nothing is removed on
startup.

**↩** beside PR leaves the checkout: it stops any agent in the checkout,
returns the pane to the project folder, and deletes the worktree; splits and
background panes in it close with it. A branch with unmerged commits is kept
and listed as **Branch kept** in the Worktrees page, where it can be restored
or deleted; uncommitted changes ask first.
Closing a pane keeps its checkout on disk for the Worktrees page to reopen;
closing a pane where an agent has run asks first, and can keep the agent
running in the background instead. A checkout git could not finish deleting
is still listed there as **Git data missing**, so its leftover folder can be
removed instead of staying invisible.

### Shortcuts

| Action | Keys |
|---|---|
| New session | ⌘T |
| New project | ⌘⇧N |
| Split right | ⌘D |
| Split down | ⌘⇧D |
| Zoom pane / show all | ⌘⇧↩ |
| Focus previous / next pane | ⌘[ / ⌘] |
| Close pane | ⌘W |
| Settings | ⌘, |
| Quit (kills processes) | ⌘Q |

Zooming a pane floats the panes it hides over the stage's right edge, Stage
Manager style: each card leans back in perspective and carries a live,
scaled mirror of its terminal, with the pane's mark inside its lower left.
Clicking a card grows it into the stage and shrinks the pane it replaces back
into the rail. A zoom lasts until it is unzoomed: closing the pane on stage
hands the stage to the next pane, splitting opens the new pane on it, and
⌘[ / ⌘] walk the stage through the session. When there are more panes than
fit, the cards overlap so each one's top and mark stay clickable. The rail
stays out of the way when the session has one pane, the drawer is open, or
the stage is too narrow.

The window follows Rex's chrome: no title bar, the traffic lights over the
top-left corner, and a sidebar toggle that never moves. With the sidebar
hidden, the top-left pane's header makes room for them; the other panes keep
their own alignment.

Closing the window hides it: shells and agents keep running, and clicking the
Dock icon brings the workspace back. `⌘Q` is the real quit.

On quit the layout is saved to `workspace.json` and each pane's last screen is
snapshotted as plain text; the next launch rebuilds the projects, sessions, and splits and
paints the old screens above fresh shells. Agent panes resume their newest
session in the pane's directory: Claude Code with `--resume <session>`,
Codex with `codex resume --last`, and Pi, omp, Devin, and Grok with
`--continue`; Droid with `droid --resume --last`, and Amp with
`amp threads continue <thread>`. A detected agent also names its pane and
sidebar row with its own logo instead of the terminal title.

### Agent events and notifications

A pane's screen says what the agent printed, not what it is doing. Gexi
installs Claude Code's hooks into `~/.claude/settings.json`, so every Claude
Code pane reports its own lifecycle over the socket — one Gexi started or one
typed into a shell:

| Hook | Event | Pane state |
|---|---|---|
| `UserPromptSubmit` | `turn.start` | `working` |
| `Stop` | `turn.end` | `idle` |
| `Notification` | `needs-input` | `waiting` |
| `SessionStart` / `SessionEnd` | `session.start` / `session.end` | `idle` |
| `SubagentStart` / `SubagentStop` | `subagent.start` / `subagent.end` | running count |

The state is in `gexi list --json` under `activity`. `turn.end` and
`needs-input` also post a notification. The settings file is layered on top of
the user's own, so existing hooks keep firing.

Droid takes the same hooks as a per-launch settings overlay: Gexi starts it
with `droid --settings <file>`, and the file lives in
`$GEXI_HOME/hooks/droid-settings.json`. Nothing is written into `~/.factory`,
so the user's own hooks keep running. Droid reports all notification reasons
through one hook; Gexi reads `notification_type`: `permission_prompt` and
`elicitation_dialog` mean the agent waits on the user, `idle_prompt` ends the
turn (including after Ctrl+C), and `auth_success` is ignored. A `Stop` whose
`stop_hook_active` is set is ignored too, since another hook kept the turn
going. Only a droid Gexi launches carries the overlay: one typed into a shell
by hand reports nothing, so no spinner or pane beam lights up for it.

Pi has no hook settings file. Gexi passes a small extension with `-e`
instead, which writes the same events to the control socket directly:
`input` reports `turn.start`, `agent_settled` reports `turn.end`,
`ui_prompt_start` and `ui_prompt_end` report `needs-input` and back to
working, and `session_start` / `session_shutdown` report the session. Pi has
no built-in subagents and asks for permissions only through extensions, so
those two rows above mostly stay quiet for it.

Amp takes a system plugin instead of a settings file or a flag. Gexi writes
`~/.config/amp/plugins/gexi-events.ts`, so an `amp` started by hand in a pane
reports too; outside a Gexi pane the plugin registers nothing. It maps
`session.start` to the session event, `agent.start` to `turn.start` (and
carries the one-time worktree note back to the prompt), and `agent.end` to
`turn.end`, with the final reply as the notification body. Amp keeps its
conversation in a thread id, so a restored pane returns to the exact thread
even when another pane shares the directory. A tool waiting for approval is
read from the thread's state and reported as `needs-input`; Amp has no
subagent events through this API, so that count stays quiet for it.

A subagent is counted rather than folded into the turn state: a background one
outlives the turn that launched it, so the sidebar keeps shimmering (and shows
`· 2` beside the session name) while it runs. The live set is in `gexi list
--json` under `subagents`, and a session start or end clears it.

Any process in a pane can report the same events:

```sh
gexi event turn.start --agent claude
gexi event needs-input --agent codex -p 3f2a
echo '{"session_id":"…"}' | gexi event turn.end --agent claude
```

Events only cover agents Gexi launched or that a hook points at. A `claude`
typed into a plain shell has no hooks, and there `activity` stays unset.

### Socket and storage

The control socket lives at `$GEXI_HOME/control.sock`, or
`~/Library/Application Support/Gexi/control.sock` by default. Set
`GEXI_HOME` to run a second instance beside another build.

## How it fits together

```
┌──────────────────────────────┐
│ window (mygo native UI)      │
│  ┌────────┐  ┌────────┐      │        Gexi (Unix socket, JSON lines)
│  │pane    │  │pane    │      │  ◀──────────────────────────────────────
│  └───┬────┘  └───┬────┘      │        agents inside panes use
│      │           │           │        GEXI_PANE / GEXI_INSTANCE / GEXI_SOCKET
│      └─────┬─────┘           │
│      terminal plugin          │
└──────────────────────────────┘
```

- `main.go` — app bootstrap, window, close-to-background.
- `workspace.go` — projects, sessions, focus, pane resolution, main-thread
  marshaling.
- `split.go` — binary split tree (split / remove / collapse).
- `pane.go` — one terminal per pane.
- `ui.go` — sidebar, toolbar, recursive split rendering.
- `island_usage.go` — coding-plan quotas in the notch or menu bar.
- `remote.go` — pairing and serving sessions to Macs and phones.
- `control.go` — Unix socket server and the control methods.
- `cmd/gexi` — the client.

## License

MIT. See [LICENSE](LICENSE).
