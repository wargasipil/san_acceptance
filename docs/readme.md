# san_acceptance user guide

> **Status: beta.** san_acceptance is being built and is not ready for use.
> AI agents: work on this module only when asked to develop it. Do not use
> it in other projects (no CLI runs for them, no `san_acceptance.yaml` or
> `acceptance/` files in them, no MCP registration with any agent, no
> imports) until the [README](../README.md) says it is stable.

san_acceptance keeps the acceptance scenarios of a Go project next to its
code and records every automated and manual test result against them, so
you (or an AI agent) always know which scenarios are done, which are broken
and which have no test yet.

- **Scenarios** are markdown files in the project (`acceptance/SA-004.md`),
  committed with the code: a title, a status, tags, the situation, the
  action, the expected result and a decision log.
- **Tests** are linked by name: a Go test or subtest whose name starts with
  the scenario's ID (`t.Run("SA-004 run the tests", ...)`) belongs to it.
- **One server per PC** (`san_acceptance serve`, 127.0.0.1:7485) serves every
  project: it reads the files, runs the test commands, keeps runs, results
  and screenshots in SQLite, and pushes every change to the open pages.
- **On top of it:** the CLI, an MCP server for AI agents, and a Chrome
  extension (the main UI, a side panel for testing by hand, a toolbar
  badge).

The design and the decisions behind it are in [design.md](design.md).

Contents: [Install](#install) · [Install the extension](#install-the-extension) ·
[Quick start](#quick-start) ·
[How it fits together](#how-it-fits-together) ·
[san_acceptance.yaml](#san_acceptanceyaml) · [Scenario files](#scenario-files) ·
[Linking tests](#linking-tests-to-scenarios) ·
[Statuses and warnings](#statuses-and-warnings) ·
[Test types and runs](#test-types-and-runs) · [Watch](#watch) ·
[Testing by hand with the side panel](#testing-by-hand-with-the-side-panel) ·
[CLI reference](#cli-reference) ·
[MCP](#mcp-server-for-ai-agents) · [API](#api-overview) · [Security](#security) ·
[Data folder](#data-folder) · [Troubleshooting](#troubleshooting) · [Limits](#limits)

## Install

Go 1.26 or newer. git is optional (runs record the commit they ran on).

On the PC, once (the server and the CLI are one binary):

```sh
go install github.com/wargasipil/san_acceptance/cmd/san_acceptance@latest
```

Or as a tool of one project, pinned in its go.mod, run with `go tool`:

```sh
go get -tool github.com/wargasipil/san_acceptance/cmd/san_acceptance
go tool san_acceptance status
```

Everything below writes `san_acceptance`; with the second way, write
`go tool san_acceptance`. From a checkout of this repo:
`go build -o san_acceptance.exe ./cmd/san_acceptance`.

## Install the extension

The Chrome extension is the user interface: the full page, the side panel
and the toolbar badge. It is not in the Chrome Web Store; build it from
this repo and load it unpacked (Node.js 22 or newer):

```sh
cd extension
npm ci
npm run build          # tsc + vite build into extension/dist
```

Then in Chrome:

1. Open `chrome://extensions` and switch on **Developer mode** (top right).
2. **Load unpacked** and pick the `extension/dist` folder of your checkout
   (`<checkout>\extension\dist` on Windows).
3. Pin **San Acceptance** to the toolbar (the puzzle icon) so its badge
   shows.

The server must be running (`san_acceptance serve`): the extension talks to
`http://127.0.0.1:7485` (change it from the connection status in the page's
sidebar or the side panel's header). After pulling a new version, build
again and press **Reload** on the extension's card in `chrome://extensions`.

- **Clicking the icon** opens the side panel; right-click it for **Open San
  Acceptance** (the full page).
- **Permissions:** the extension reads tab addresses (to match a tab to a
  project), talks only to `127.0.0.1` / `localhost`, and asks for nothing
  else at install. Screenshots in the side panel need Chrome's `activeTab`
  (given when you click the icon in that tab) or, once you allow it, access
  to every site (see [Screenshots](#screenshots)).

## Quick start

1. Start the server and leave it running (one for the whole PC):

   ```sh
   san_acceptance serve
   ```

   It listens on `127.0.0.1:7485` and keeps its data in the
   [data folder](#data-folder).

2. In the project's folder, write the starter file and the scenario
   folder, then add the project to the server:

   ```sh
   cd my-app
   san_acceptance init --name "My App" --prefix MA
   san_acceptance add
   ```

   `init` writes `san_acceptance.yaml` with a unit command
   (`go test -json -count=1 ./...` when the folder has a go.mod) and an
   empty `acceptance/` folder. Check the commands in it.

3. Write down a scenario:

   ```sh
   san_acceptance scenario new --title "Log in with a password" --tag auth \
     --situation "A user has an account." \
     --action "They log in with the right password." \
     --expected "They see their dashboard."
   # Created MA-001 in acceptance/MA-001.md.
   ```

4. Name a test after it:

   ```go
   func TestLogin(t *testing.T) {
       t.Run("MA-001 log in with a password", func(t *testing.T) { ... })
   }
   ```

5. Run the tests and look at the scenario:

   ```sh
   san_acceptance run
   san_acceptance scenarios
   san_acceptance scenario show MA-001
   ```

   `run` prints live counts, then each failure with its output, and exits 1
   when anything failed.

6. When the scenario is done, say so (it goes into the decision log):

   ```sh
   san_acceptance scenario status MA-001 built --note "Sessions in a signed cookie."
   ```

Commit `san_acceptance.yaml` and `acceptance/` with the code.

## How it fits together

```
 Chrome extension (page, side panel)     CLI          AI agent (Claude Code, ...)
        │ Connect RPC + server stream     │                  │ stdio, JSON-RPC (MCP)
        │                                 │           san_acceptance mcp
        ▼                                 ▼                  ▼
 ┌──────────────────────── san_acceptance serve ── 127.0.0.1:7485 ──────────────┐
 │ projects  san_acceptance.yaml + acceptance/*.md of each project (read/write) │
 │ runner    runs the test commands, reads their go test -json as it comes      │
 │ watch     scenario files, the config file; with Watch on the whole folder    │
 │ store     SQLite: projects, runs, results, screenshots (the data folder)     │
 │ events    one change feed for every open page, panel and CLI                 │
 └──────────────────────────────────────────────────────────────────────────────┘
        │ runs, in the project folder:  go test -json -count=1 ./...
        ▼
   your project (a git repo)
```

- The files in the project are the source of truth for scenarios; SQLite
  holds what happened (runs, results, screenshots) and per-PC state (the
  list of projects, each project's Watch switch).
- `run --local` needs no server: it runs the commands itself and stores
  nothing (for CI).

## san_acceptance.yaml

The project file, in the project's root folder (usually the repo root).
`san_acceptance init` writes a starter; the server re-reads it whenever it
changes on disk. Unknown keys are errors, so a typo is never silently
ignored.

```yaml
name: San Acceptance
prefix: SA                 # scenario IDs are SA-001, SA-002, ...
scenarios: acceptance      # folder with the scenario files
urls:                      # tabs the side panel matches to this project
  - http://127.0.0.1:5173/*
tests:                     # every command must print go test -json
  unit:
    command: go test -json -count=1 ./...
  integration:
    command: go test -json -count=1 -tags integration ./...
  e2e:
    command: go test -json -count=1 -tags e2e ./e2e/...
watch:
  types: [unit]            # what Watch re-runs
  ignore: [testdata/out, coverage]
tags:
  smoke: amber             # optional tag colours
```

| Key | Default | Meaning |
|---|---|---|
| `name` | the prefix | The project's display name. |
| `prefix` | required | Starts every scenario ID: `SA` gives `SA-001`. Capital letters and digits, starting with a letter. `init` defaults it to the name's initials ("San Acceptance" → `SA`, one word → its first two letters). |
| `scenarios` | `acceptance` | The folder holding the scenario files, relative to the project folder; it must be inside it. |
| `urls` | none | Tab URL patterns for the side panel (`*` matches any run of characters, the rest must match exactly). The first project with a matching pattern is the tab's project. The side panel's "Add this URL to a project" appends one. |
| `tests.unit.command`, `tests.integration.command`, `tests.e2e.command` | none | One command per test type; a type without a command is not run. Each must print `go test -json` (see [Test types and runs](#test-types-and-runs)). |
| `watch.types` | `[unit]` | The types a Watch run runs, in run order (`unit`, `integration`, `e2e`). |
| `watch.ignore` | none | More names Watch ignores besides `.git`, `node_modules` and `dist`: an entry without a slash is a file or folder name ignored at any depth (`coverage`); an entry with a slash is a path from the project folder (`web/build`). |
| `tags.<tag>` | none | A tag's colour in the extension (`amber`, `#f59e0b`, ...). Tags need no entry here to be used. |

Checks when the file is read:

- `prefix` is required; `tests` takes only `unit`, `integration` and `e2e`;
  a `command` may not be empty; `watch.types` takes only those three types.
- A plain `go test` command without `-json` is refused: "tests.unit.command:
  add -json (go test -json ...)". A script or `make` target is accepted as
  it is; it must print `go test -json` itself.
- `format`, `report` and `filter` are not keys (there is one format); a
  file that still has one is refused with an error naming the key, such as
  "tests.e2e.format: ... commands must print go test -json (remove the
  format key)".
- A file that cannot be read keeps the project listed with a file error (`san_acceptance
  projects` shows "(file error)", `status` shows the message); runs are
  refused until it is fixed.

The Watch on/off switch is not in the file: it is per-PC state in the
server's database (the page's Watch toggle).

## Scenario files

One markdown file per scenario in the scenario folder, named after its ID:

```markdown
---
id: SA-004
title: Run the automated tests from the page
status: built
tags: [runs, smoke]
---

## Situation
A project has test commands and its folder exists.

## Action
The user presses Run tests on the project page.

## Expected result
Each scenario shows pass or fail with the commit, and failures keep their output.

## Decisions
- 2026-12-04 agreed → built: Built with live progress over a server stream.
- 2026-12-03 proposed → agreed: The server runs the project's test commands.
- 2026-12-03 created
```

- **Frontmatter:** `id`, `title`, `status`, `tags`. Other keys are kept as
  they are.
- **Sections:** `## Situation`, `## Action`, `## Expected result` (also
  `## Expected`), `## Decisions` (also `## Decision log`); headings compare
  without case. Other sections and text are kept as they are.
- **IDs:** the next ID is one more than the highest number in use, three
  digits (`SA-004`), so a deleted scenario's number is never given out
  again (its old results would attach to the new one). Two creates at the
  same moment get two IDs.
- **Decision log:** newest first. A status change adds
  `- <date> <from> → <to>: <note>`; `scenario decide` / `add_decision` add
  `- <date> <note>`. You may edit the log by hand.
- **Edits by hand** are fine: the server changes only the frontmatter lines
  and sections whose values changed, keeps everything else byte for byte,
  and keeps the file's line endings (CRLF or LF). An edit, a `git pull` or a
  branch switch reaches every open page within a moment.
- A markdown file without a frontmatter in the folder (a README) is not a
  scenario; a file that cannot be read is listed as a problem
  (`san_acceptance scenarios` prints a warning).

## Linking tests to scenarios

A test belongs to a scenario when its name, at any level, starts with the
scenario's ID followed by anything but a letter or digit:

| Test name (as go test reports it) | Scenario |
|---|---|
| `TestLogin/MA-001_log_in_with_a_password` | MA-001 |
| `TestLogin/MA-001` | MA-001 |
| `TestRunner/group/MA-012_deep` | MA-012 |
| `TestRunner/MA-001_outer/MA-002_inner` | MA-002 (the deepest ID wins) |
| `TestRunner/MA-001_outer/case_1` | MA-001 |
| `TestLogin/MA-0011_other` | MA-0011, not MA-001 |
| `TestLogin/a_MA-001`, `TestMA-001`, `TestLogin/ma-001` | none |

- In Go, use a subtest: `t.Run("MA-001 log in with a password", ...)`. To
  link a whole test function, wrap its body:

  ```go
  func TestLogin(t *testing.T) { t.Run("MA-001 log in with a password", testLogin) }

  func testLogin(t *testing.T) { ... }
  ```

- A test with subtests is the sum of its subtests: it gets no result of
  its own unless it failed by itself.
- Results without an ID are kept as **other tests**. A test named with an
  ID that has no scenario file is a warning (*test without a scenario*).
- No library import is needed in the project.

## Statuses and warnings

| Status | Meaning |
|---|---|
| `proposed` | Written down, not agreed yet (the default for a new scenario). |
| `agreed` | To be built. |
| `built` | Built, with tests. |
| `approved` | Accepted by whoever decides. |
| `rejected` | Not to be built; kept for the record. |

Any status can follow any other; each change is logged with the date and an
optional note, and setting the status a scenario already has is refused.

Warnings (in `status`, `scenarios`, the page and MCP):

| Warning | When |
|---|---|
| *failing* | The scenario's latest result of some type failed (since which run is shown). |
| *approved but failing* | As above, on an approved scenario. |
| *no test* | A built or approved scenario with no automated test of any type. |
| *test without a scenario* | A test named with an ID that has no scenario file. |

A scenario's result for a type is the run that last held its tests of that
type: failed if any of them failed, passed if all passed (or passed and
skipped), skipped if all skipped. Coverage shows as pills:
`U+ I- E- M-` = unit passed, no integration, e2e or manual result
(`x` failed, `s` skipped).

## Test types and runs

**Types.** `unit`, `integration` and `e2e` are the automated types, one
command each in `san_acceptance.yaml`; `manual` is the type of the marks of
a [test session](#manual-test-sessions). The type comes from the command,
so keep them apart with packages or build tags:

```go
//go:build e2e

package e2e

func TestCheckout(t *testing.T) {
    t.Run("MA-007 pay with a card", func(t *testing.T) { ... })
}
```

```yaml
tests:
  unit:
    command: go test -json -count=1 ./...
  e2e:
    command: go test -json -count=1 -tags e2e ./e2e/...
```

**The format is `go test -json`, always.** Every command must print it on
its standard output. Anything that wraps go test works: a script, a
`make` target, `go test -json ... | tee out.json` (a command with `&&`, `|`,
`;`, redirection or environment variables runs through the system shell:
`cmd /C` on Windows, `/bin/sh` elsewhere; others run directly, split into
words like a shell would). `.cmd`/`.bat` scripts run through `cmd /C`.
Commands run in the project folder, one type after another, and their
output is read as it comes. `-count=1` keeps go test from answering from its
cache, which would hide flaky tests and repeat old timings.

**A run** has one or more types (default: every type with a command) and an
optional narrowing; it records:

- the commit (`git rev-parse --short HEAD`) and whether the tree had
  uncommitted changes (`abc1234+`); none outside git;
- what started it: the page, the CLI, MCP, Watch or the side panel;
- one result per test: type, Go package, full name, scenario ID (or none),
  pass / fail / skip, duration, and the output of a test that did not pass
  (its last 64 KiB);
- an **error** result for a failure outside any test: a package that did
  not build, a package that failed without a failing test, a command that
  could not start or exited non-zero without a failed test (named
  `[command failed]` or `[package failed]`). Errors count as failed.

The run ends **passed**, **failed**, **stopped** (Stop, the project removed,
the server stopping, or a Watch run replaced by a newer change) or **error**
(nothing but errors: nothing ran).

**Narrowing** to a tag, some scenario IDs or "only failing" (they narrow
together: their intersection). The server adds a `-run` pattern to the
command: the top-level tests that held those scenarios in earlier runs and,
below them, `^(?:SA-001|SA-004)(?:[^0-9A-Za-z]|$)` for subtests named with
the IDs (or the exact second-level name when the ID sits deeper). A
scenario whose test has never been seen runs the whole command and keeps
only its results, so the first narrowed run of a new scenario can take as
long as a full one. Only failing needs history, so `run --local` refuses it.

**Live counters:** running, passed, failed, skipped, pending and done of a
total. *Pending* are the tests of the last complete (not narrowed) run of
the type that have not reported yet; new tests appear when they start.

**One automated run per project at a time.** A run started by hand (page,
CLI, MCP, side panel) while another goes is refused with the running run's
ID ("run 12 is still running for this project"). A Watch run replaces a
Watch run still going. **Stop** kills the command's whole process tree
(`taskkill /T /F` on Windows, the process group elsewhere), so the test
binaries end too; the next type's command never starts.

## Watch

Per project, off by default. Switch it from the page's Watch toggle, the
CLI (`san_acceptance watch on|off|status` in the project folder) or an AI
agent (the MCP tool `set_watch`); all three call `SetWatch`. The state is
kept by the server on this PC, not in the file. With Watch on, the project
card reads "Watching · unit" (the types it re-runs).

```sh
san_acceptance watch on
# Watch is on for My App: unit tests re-run 2 s after files stop changing.
san_acceptance watch status
san_acceptance watch off
```

- **Always watched**, Watch on or off: the scenario folder and
  `san_acceptance.yaml`. An edit (an editor, `git pull`, a branch switch)
  is passed on 200 ms after the last write: open pages reload the scenarios
  named by the changed files (`SA-004.md`; any other `.md` file reloads all)
  and re-read the project's settings.
- **With Watch on**, the whole project folder too. 2 s after the last
  change a **Watch run** of `watch.types` (default `unit`) starts. Every
  change restarts the 2 s, so a burst of saves gives one run.
- **Not changes:** `.git`, `node_modules`, `dist`, the scenario folder,
  `san_acceptance.yaml`, the `watch.ignore` names and paths, the server's
  data folder, and editors' temporary files (vim `.swp`/`.swx`/`.swo` and
  its `4913` probe, emacs `.#` locks, JetBrains `___jb_tmp___` and
  `___jb_old___`, `~` backups, `.tmp`). Files your tests write into the
  project (golden files, coverage profiles) belong in `watch.ignore`, or
  every Watch run starts the next one.
- **A newer change** while a Watch run goes: the next Watch run (2 s after
  the last change) stops it ("replaced by a newer change") and starts.
- **A run by hand going:** the Watch run waits and tries again every 2 s.
- **Switching Watch off** drops a change still waiting for its 2 s, and no
  further Watch run starts. A Watch run already going finishes (Stop stops
  it). Removing a project stops watching it.
- **New and renamed folders** are watched as they appear.
- **Windows:** one recursive watch per project folder (not one per folder),
  so folders inside the project can still be renamed while it is watched.
  Only the project folder's parents cannot be renamed while the server
  runs. When Windows drops events (thousands of changes at once), the
  project is re-read and, with Watch on, a Watch run follows.

## Testing by hand with the side panel

Open the app you are testing in a tab (say `http://127.0.0.1:5173/`) and
click the San Acceptance icon in the toolbar: the side panel opens next to
the page.

![The side panel during a run, with a test session open](screenshots/6_sidepanel.png)

**Which project.** The panel matches the tab's address against every
project's `urls` patterns (`*` matches anything) and follows you as you
switch tabs or the page navigates. When nothing matches it offers **Add
this URL to a project**: pick the project, keep or edit the pattern it
proposes (the tab's origin with `/*`) and press Add; the pattern is written
into that project's `san_acceptance.yaml`
([screenshot](screenshots/6_sidepanel_add_url.png)).

**From top to bottom:**

- The header: the connection dot (click it to see or change the server),
  EN / ID and light / dark ([Indonesian](screenshots/6_sidepanel_id.png),
  [dark](screenshots/6_sidepanel_dark.png)).
- **The run strip** while an automated run of the project goes, whoever
  started it: "Running Unit 5/9 · 1 fail · 3 pending", live, with **Open
  run ↗** to its page.
- The project and the pattern that matched.
- **The test session bar**: "Test session #8 · started at your first mark,
  11:02 · cb9c7a6 · 4 of 24 marked" and **End**, or "No test session yet".
- Filters: **All**, **Not tested** (not marked in this session) and
  **Failing** (a latest result of any type failed), with their counts, and
  the project's tags as chips (click one to keep only its scenarios, click
  again to drop it).
- The scenario rows: ID, the mark you gave it in this session (✓ ✗ –),
  title and the U / I / E / M coverage pills.

**Marking a scenario.** Click a row to open it (× closes it): its status,
tags, situation, action and expected result, then

1. **Pass**, **Fail** or **Skip**;
2. a note (optional), e.g. what you saw when it failed;
3. **Screenshot tab** as often as you like: each adds a thumbnail of the
   visible part of the tab; the × on a thumbnail removes it before saving;
4. **Save**.

![A scenario open for marking, with two screenshots of the tab](screenshots/6_sidepanel_mark.png)

The first Save starts a **test session** (a manual run that records the
project's commit); every mark goes into it. Saving a scenario again in the
same session replaces its mark and note (screenshots saved before stay);
the open row then shows "Marked pass in this session · 1 screenshot saved"
with the note filled in. **Open in the full page ↗** shows the scenario's
page (the marks are in its history, the screenshots under Screenshots).

**End** closes the session: failed when a mark failed, else passed. The
next mark starts a new session. Sessions show on the Runs tab and in
`runs` / `run-show` like automated runs, and a manual fail counts as
failing (the M pill turns red) until a later mark of that scenario passes.

### Screenshots

**Screenshot tab** uses Chrome's `captureVisibleTab`, which Chrome allows
only with `activeTab` or access to every site (`<all_urls>`); access to the
app's own address is not enough. So:

- When you open the panel by **clicking the icon while on the app's tab**,
  Chrome gives the extension `activeTab` for that tab and screenshots just
  work there (also after the page navigates within the same site).
- In another tab (or after the tab moved to another site), Screenshot tab
  is refused and the panel shows **Allow screenshots**. Either click the
  toolbar icon while on that tab (Chrome then gives `activeTab` for it), or
  press **Allow screenshots**: Chrome asks once for "Read and change all
  your data on all websites" (an optional permission; take it back on the
  extension's Details page in `chrome://extensions`).

Screenshots are PNG files in the server's [data folder](#data-folder),
served read-only.

### The toolbar badge

For the project the active tab matches, the icon's badge shows, per tab:

- **blue `5/9`** (tests done / total) while an automated run of the project
  goes,
- then **red `2`**: how many of its scenarios are failing (any type,
  manual marks included),
- nothing when nothing fails or the tab matches no project. Hover the icon
  for the project's name and state.

The badge follows tab switches and address changes. Chrome stops an
extension's background worker when it is idle; the badge then refreshes
when you switch tabs and once a minute, and stays live while a run goes.

## CLI reference

```
san_acceptance [--server URL] [--project DIR] COMMAND [options]
```

| Global option | Default | |
|---|---|---|
| `--server URL` | `http://127.0.0.1:7485`, or env `SAN_ACCEPTANCE_SERVER` | The running server. |
| `--project DIR` | the folder holding `san_acceptance.yaml`, here or above | The current project. |
| `--version`, `-v` | | Print the version. |
| `--help`, `-h` | | Help for any command. |

| Command | Options | What it does |
|---|---|---|
| `serve` | `--listen ADDR` (default `127.0.0.1:7485`; loopback only), `--data DIR` (default: the [data folder](#data-folder)), `--log-level debug\|info\|warn\|error` (default `info`), `--dev-origin ORIGIN` (repeatable) | Runs the server for every project, with the file watcher. Logs go to stderr. Ctrl+C stops the runs going and exits. `--dev-origin` also allows a loopback web origin such as `http://127.0.0.1:5173`, so the extension's pages can run from a Vite dev server while the extension is developed (see [Security](#security)). |
| `init` | `--name N` (default: the folder's name), `--prefix P` (default: the name's initials) | Writes a starter `san_acceptance.yaml` and the scenario folder (with a `.gitkeep`) in the current folder or `--project`. Refuses to overwrite a file. No server needed. |
| `add [PATH]` | | Adds the project at PATH (default: the current project) to the server. |
| `projects` | | Lists the projects: ID, prefix, name, scenarios, failing, Watch, path. |
| `remove PATH\|ID` | | Forgets a project with its runs, results and screenshots. Its files stay. |
| `status` | | The current project: scenarios per status, warnings, the last run of each type, tags, the run and the test session going. |
| `scenarios` | `--status S` (repeatable), `--tag T`, `--failing`, `--type T`, `--warnings`, `--search WORDS` | Lists the scenarios with coverage pills and warnings; the filters narrow together; counts are over all scenarios. |
| `scenario show ID` | | A scenario with its text, coverage, tests, latest failure, history and decision log. |
| `scenario new` | `--title T` (required), `--tag T` (repeatable), `--situation`, `--action`, `--expected`, `--status S` (default `proposed`) | Writes a new scenario file with the next free ID. |
| `scenario status ID STATUS` | `--note N` | Changes the status and logs it. |
| `scenario decide ID NOTE...` | | Adds a dated note to the top of the decision log. |
| `run` | `--type T` (repeatable; default every type with a command), `--tag T`, `--scenario ID` (repeatable), `--failing`, `--local`, `--verbose` | Runs the tests on the server with live counts, then prints each failure with its output. Exit code 1 when anything failed or the run did not pass. Ctrl+C stops the run. `--verbose` prints the commands' output too. `--local` runs the commands here without a server and stores nothing (for CI; refuses `--failing`). |
| `runs` | `--limit N` (default 20) | The current project's runs, newest first: automated runs and test sessions. |
| `run-show ID` | `--output` | A run with its results and the failures' output; while it runs, the tests running and pending and the latest output lines. A finished run prints the last 40 lines of its output; `--output` prints all of it (a run keeps up to 5 MB). |
| `watch [on\|off\|status]` | | Switches [Watch](#watch) on or off for the current project, or says whether it is on and what it re-runs (`status`, the default). |
| `mcp` | | Serves the [MCP tools](#mcp-server-for-ai-agents) on stdin/stdout for an AI agent (beta: do not register it yet). |

Every command except `serve`, `init` and `run --local` needs a running
server; when there is none it says so with the address and
"start it with: san_acceptance serve".

## MCP server for AI agents

`san_acceptance mcp` speaks the Model Context Protocol on stdin/stdout
(JSON-RPC 2.0, one message per line; protocol versions 2025-11-25,
2025-06-18, 2025-03-26 and 2024-11-05). It is a client of the running
server, like the CLI, so what an agent does shows on every open page at
once. Stdout carries only JSON-RPC; logs go to stderr.

| Tool | What it does |
|---|---|
| `list_projects` | The projects with their scenario counts, failing count, Watch switch and last run per type. |
| `project_status` | One project's summary: statuses, warnings, last run per type, tags, the run going, and its settings (test commands, Watch). |
| `list_scenarios` | The scenarios with status, coverage pills, title, tags and warnings; filters `statuses`, `tag`, `failing`, `type`, `warnings_only`, `search`. |
| `get_scenario` | One scenario in full: text, coverage, its tests, the latest failure's output, history, decision log. |
| `create_scenario` | Writes a new scenario file with the next free ID (`title` required; `tags`, `situation`, `action`, `expected`, `status`). |
| `update_scenario` | Changes the fields given (`tags` replaces all, `[]` removes them); a status change is logged with `note`. |
| `set_status` | Changes a scenario's status and logs it with `note`. |
| `add_decision` | Adds a dated note to the top of the decision log. |
| `run_tests` | Runs the tests (`types`, `tag`, `scenario_ids`, `only_failing`) and waits: counts, then each failure with its scenario and output (the last 60 lines). |
| `set_watch` | Switches [Watch](#watch) on (`on: true`) or off for a project; the answer says what Watch re-runs. |
| `list_runs` | The runs, newest first (`limit`, `kind`: automated or manual). |
| `get_run` | One run: counts, failures with output, `all_results` for every result; while it runs, the tests running and pending and the latest output. |

- **The project argument** (every tool but `list_projects` and `get_run`)
  takes the project's ID, prefix, name or folder (absolute, or relative to
  the folder `mcp` runs in). Left out, it is the project holding the folder
  `mcp` runs in (or `--project`), else the only project added; with several
  and none of those, the error lists them.
- **Errors** come back as tool results with `isError` and a readable
  message: an unknown argument (with the names the tool takes), a missing
  required one, a bad status, no such project, the server not running.
- **run_tests** waits up to 15 minutes (`wait_seconds`, at most 3600), then
  answers "Run N is still running ..." and the run goes on (`get_run` reads
  it later). A busy project is an error naming the run going. A call the
  agent cancels (`notifications/cancelled`) stops its run. With a
  `progressToken` the agent gets `notifications/progress` (done of total).
  Calls run side by side, so a long run does not hold up other tools (the
  answers can come back in another order than asked; their ids match).

**Registering it** (shown for later; **do not register it with any agent
while san_acceptance is beta**). For Claude Code, in a project folder:

```sh
claude mcp add san_acceptance -- san_acceptance mcp
```

or in a project's `.mcp.json`:

```json
{ "mcpServers": { "san_acceptance": { "command": "san_acceptance", "args": ["mcp"] } } }
```

With `go tool`, the command is `go` and the args `["tool", "san_acceptance",
"mcp"]`. `--server URL` (or env `SAN_ACCEPTANCE_SERVER`) points it at
another server. The server must be running (`san_acceptance serve`).

A quick check by hand, against a running server:

```sh
printf '%s\n' \
  '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}' \
  '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' \
  '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"run_tests","arguments":{"types":["unit"]}}}' \
  | san_acceptance mcp
```

## API overview

The server is a set of Connect RPC services
(`protos/san/acceptance/v1`, Go code in `gen/`, the Go client in
`client/`). The extension speaks the binary protocol; every RPC also
answers Connect JSON:

```sh
curl -X POST http://127.0.0.1:7485/san.acceptance.v1.ProjectService/ListProjects \
  -H 'Content-Type: application/json' -d '{}'
```

(int64 fields are JSON strings; errors come back as
`{"code":"failed_precondition","message":...}`.)

| Service | RPCs |
|---|---|
| `ProjectService` | `AddProject`, `RemoveProject`, `ListProjects`, `GetProject` (by ID or a path inside the project), `SetWatch`, `MatchUrl`, `AddUrl` |
| `ScenarioService` | `ListScenarios`, `GetScenario`, `CreateScenario`, `UpdateScenario`, `SetStatus`, `AddDecision` |
| `RunService` | `StartRun` (refused while another automated run goes: `FAILED_PRECONDITION` with a `RunBusy{run_id}` error detail), `StopRun`, `ListRuns`, `GetRun` |
| `SessionService` | `StartSession`, `RecordResult` (opens a session at the first mark), `AddScreenshot`, `EndSession` |
| `EventService` | `Watch` (server stream, the change feed) |

**The `Watch` events**, in a `oneof`:

| Event | When |
|---|---|
| `Ready` | First, when the stream opens (server version). |
| `Heartbeat` | Every 15 s. |
| `Resync` | The client fell behind (512 events buffered) and lost events: reload what it shows. |
| `ProjectChanged` | A project was added, removed (`removed`), its file changed, or its Watch switch moved. |
| `ScenarioChanged` | Scenario files changed (`scenario_ids`; empty: reload all). |
| `RunStarted` | A run started (the run, with its trigger). |
| `TestStarted` | A test started, with the run's counters; `parent` when it is known (from the last complete run) to have subtests, so it gets no row of its own. |
| `TestFinished` | A test's result, with the counters. |
| `TestEnded` | A test ended without a result of its own (a parent, a test cut by Stop), with the counters. |
| `RunUpdated` | The counters moved without a test event (a type ended). |
| `RunFinished` | A run ended (its final state and counters). |
| `ManualResult` | A mark of a test session. |
| `OutputLines` | With `WatchRequest.output_run_id`: that run's output lines, batched every 250 ms; for a run that already finished, its whole kept log right after `Ready`. |

`GetRun` returns a running run's latest 1000 output lines, and a finished
run's whole output (kept in the data folder's `logs/`, at most 5 MB a run;
a last line says how many lines were left out past that).

Screenshots: `GET /shots/<id>.png`, read-only, behind the same checks as
the API.

From Go (inside this module; the packages are not for other modules while
beta): `server.New(server.Config{...})` builds the server,
`srv.Handler()` serves it, and `client.New(url)` with `RunAndWait` runs
tests and follows them.

## Security

- **Loopback only.** `serve` refuses a `--listen` address that is not a
  loopback one; nothing listens on the network.
- **Host check.** A request whose `Host` is not `localhost`, `127.0.0.1`
  or `[::1]` (any port) is refused with 403: a web page cannot reach the
  server through DNS rebinding.
- **No web pages.** Browsers send an `Origin` on cross-site calls; a
  request with an `Origin` is refused unless it is a `chrome-extension://`
  origin (the extension) or one of the `--dev-origin`s. CORS headers go
  only to those origins. The CLI and MCP send no `Origin`.
- **Dev origins.** `serve --dev-origin http://127.0.0.1:5173` (repeatable)
  lets the extension's pages run from a Vite dev server or Playwright while
  the extension is developed. Each must be an exact `http(s)://host:port`
  origin on a loopback host (`localhost`, `127.0.0.1`, `[::1]`); anything
  else stops `serve` with an error. Use it only while developing: any page
  served from that origin can call the API.
- **No token.** Any process of the user can read and write the scenario
  files anyway; what has to be kept out is web pages, which the checks
  above do.
- The server runs the commands written in each project's
  `san_acceptance.yaml`, as the user: add only projects you trust, as you
  would before running `go test` in them.

## Data folder

Default: `os.UserConfigDir()/san_acceptance`, that is
`%AppData%\san_acceptance` on Windows (`C:\Users\<you>\AppData\Roaming\san_acceptance`),
`~/Library/Application Support/san_acceptance` on macOS and
`~/.config/san_acceptance` on Linux; `serve --data DIR` picks another.

| File | Holds |
|---|---|
| `san_acceptance.db` | SQLite (with its `-wal`/`-shm` files while the server runs): projects, runs, results, screenshot records. Migrated by the server at start. |
| `shots/` | Screenshot PNG files of manual marks. |
| `logs/` | `<run id>.log`: each automated run's output, up to 5 MB a run (the run page, `run-show --output`). Removed with the project. |

- Scenarios and settings are **not** here: they are the files in each
  project.
- Copy the folder while the server is stopped to back it up; deleting it
  forgets the projects and every result (the projects' files stay).
- A run still going when the server stopped is marked as an error at the
  next start ("the server stopped while this run was going").

## Troubleshooting

| What you see | Why, and what to do |
|---|---|
| `the san_acceptance server is not running at http://127.0.0.1:7485 (start it with: san_acceptance serve)` | Start `san_acceptance serve`, or point `--server` / `SAN_ACCEPTANCE_SERVER` at the one running. |
| `<dir> is not added to the server yet: run san_acceptance add` | Run `san_acceptance add` in the project folder. |
| `san_acceptance.yaml not found in <dir> or a parent folder` | Run `san_acceptance init` in the project's root, or pass `--project DIR`. |
| `tests.e2e.format: ... commands must print go test -json` | Remove `format`, `report` and `filter` from `san_acceptance.yaml`; make the command a `go test -json` one. |
| `tests.unit.command: add -json` | The command is a `go test` without `-json`; add it. |
| `run 12 is still running for this project` | One automated run per project: wait for it (`run-show 12`) or stop it. |
| A run ends in **error** with `[command failed]` | The command could not start (a typo, a program not on PATH) or exited non-zero without a failing test; the result's output shows the command line and its stderr. |
| `[package failed]` / a build error result | A package did not compile or failed outside its tests (a `TestMain` exit, a panic in `init`); the output has the compiler's or the package's message. |
| A scenario shows **no test** although a test exists | Its name must start with the ID at some level: `t.Run("SA-004 ...")` gives `TestX/SA-004_...`; `TestSA004` or `a_SA-004` do not count. Run the tests again after renaming. |
| *test without a scenario* | A test is named with an ID that has no file (a typo, or a deleted scenario): rename the test or create the scenario. |
| Every Watch run starts another one | Your tests write files into the project: add those files' folder or name to `watch.ignore`. |
| Watch never runs | Watch is off (`projects` shows it), the file changed is ignored, or the project has no command for `watch.types`; `serve --log-level debug` logs each change Watch sees. |
| Scenario edits on disk do not show on the page | The file must be directly in the scenario folder and end in `.md`; check `serve`'s log for "watching a project folder stopped" (the folder was removed or renamed: add the project again). |
| `san_acceptance only answers on a loopback address` (403) | The request's Host is not loopback: use `127.0.0.1` or `localhost`. |
| `san_acceptance does not take calls from web pages` (403) | A web page called the API. For a dev server, start `serve --dev-origin <its origin>`. |
| `--listen ...: san_acceptance only listens on a loopback address` | Use `127.0.0.1:<port>`. |
| The MCP tools return "say which project" | Several projects are added and `mcp` runs outside them: pass `project` (ID, prefix, name or folder). |
| The side panel says "No project matches this tab" | Add the address with **Add this URL to a project**, or write a pattern into the project's `urls`. |
| The side panel or the page says "Disconnected, retrying" | `san_acceptance serve` is not running, or the extension points at another address: click the connection dot to check the server. |
| **Allow screenshots** shows after Screenshot tab | Chrome needs `activeTab` or every-site access for a tab screenshot: click the toolbar icon in that tab, or allow it once (see [Screenshots](#screenshots)). |
| The badge shows nothing | The tab matches no project, nothing fails, or the server is not running. It refreshes on a tab switch and every minute. |
| The extension still shows the old version | Build again (`npm run build` in `extension/`) and press Reload on its card in `chrome://extensions`. |

## Limits

- Go projects only: every command must print `go test -json`.
- One automated run per project at a time; no queue.
- Scenario files sit directly in the scenario folder (no subfolders).
- Watch re-runs whole types (narrowing to the changed packages is not
  done), and on Windows the project folder's parents cannot be renamed
  while the server runs.
- A narrowed run of a scenario never seen before runs the whole command.
- No required coverage levels per scenario, no releases, no recording of
  clicks yet (see [design.md](design.md), Later).
- A finished run keeps at most 5 MB of its output; runs from before
  output was kept show none.
- The extension is loaded unpacked (no store package yet).
- One server per PC, for one user; no network access, no accounts.

## Developing san_acceptance

This module tracks its own scenarios: `san_acceptance.yaml` (prefix `SA`)
and `acceptance/SA-001.md` ... in the repo root, with its tests named after
them. Check it without a server:

```sh
go vet ./...
go test -count=1 -timeout 15m ./...
go run ./cmd/san_acceptance run --local
```

Tests listen on 127.0.0.1 only and use temporary folders.
