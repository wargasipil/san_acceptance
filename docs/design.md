# san_acceptance — design

**Status: beta.** Not for use outside its own development until it is marked
stable (see the README).

san_acceptance tracks the acceptance scenarios of software projects and every
automated and manual test result against them, so a developer (or an AI
agent) always knows which scenarios are done, which are broken, and which
have no test yet.

It has four parts:

- **Server** (`san_acceptance serve`): a Go program on 127.0.0.1 that reads
  each project's scenario files, runs the project's test commands, and keeps
  runs, results and screenshots in SQLite.
- **CLI** (`san_acceptance ...`): the same binary; talks to the server, and can
  run a project's tests on its own (`run --local`) for CI.
- **MCP server** (`san_acceptance mcp`): lets AI agents list and edit
  scenarios, run tests and read failures.
- **Chrome extension** (`extension/`): the user interface. A full extension
  page is the main UI; a side panel is for testing by hand next to the app
  under test; the toolbar badge shows run progress and the failing count.

```
 Chrome extension (page, side panel, worker)      Claude Code / agents
        │  Connect RPC (binary), server streams           │ stdio (MCP)
        ▼                                                 ▼
 ┌──────────────────────────── san_acceptance serve ── 127.0.0.1:7485 ──┐
 │  projects ── reads/writes <project>/san_acceptance.yaml + acceptance/ │
 │  runner   ── runs test commands, parses go test -json                 │
 │  store    ── SQLite: projects, runs, results, screenshots             │
 │  events   ── one change feed for every open page and panel            │
 └───────────────────────────────────────────────────────────────────────┘
```

## Decisions

| Topic | Decision |
|---|---|
| Where scenarios live | Text files in each project's repo, one file per scenario, committed with the code. The server keeps only runs, results, screenshots and per-PC state in SQLite. |
| Server | One server per PC, serving every registered project, on `127.0.0.1:7485`. |
| Storage | SQLite through GORM + `github.com/glebarez/sqlite` (pure Go, no cgo); schema migrations with goose. |
| API | Connect RPC defined with buf (`protos/san/acceptance/v1`); Go and TypeScript (protoc-gen-es) code generated from the same protos. |
| CLI | `urfave/cli/v3`. |
| Linking tests to scenarios | By name: a test whose name (any level, usually a subtest) starts with the scenario ID belongs to that scenario, e.g. `t.Run("SA-004 run tests", ...)` → `TestAcceptance/SA-004_run_tests`. No library import is needed. |
| Test types | unit, integration, e2e (plus manual). The type comes from the command: the project config has one command per type. |
| Test output format | `go test -json` only: every command (unit, integration, e2e) prints it; e2e tests are Go tests too, e.g. behind a build tag. JUnit XML support was dropped: the tool is for Go projects only. |
| Coverage | Shown per level (unit / integration / e2e / manual). No rule requires a level in the first version. |
| Who runs tests | The server runs the project's commands (a button, the CLI, MCP, or Watch). |
| Watch mode | Per-project toggle, off by default; re-runs the unit tests after files change (2 s quiet), cancelling a watch run still going. |
| Tags | Free labels on scenarios: filtering, counts per tag, and running the tests of one tag. |
| Status changes | Every status change appends an entry to the scenario's decision log, with an optional note. |
| Manual testing | Test sessions in the side panel; the first Pass/Fail/Skip starts a session; a session is one manual run with the commit it was tested on. |
| Frontend | React + TypeScript + Chakra UI v3 + Vite, Manifest V3, its own extension in this repo. |
| UI language | English and Indonesian, English by default. |
| Theme | Light, with a dark mode toggle. |
| Icon | A checklist: two green checks and one open box on a dark rounded square (`extension/public/icons/icon.svg`). |
| Install in a project | `go get -tool github.com/wargasipil/san_acceptance/cmd/san_acceptance`, then `go tool san_acceptance ...`. |

## A project

A project is a folder (usually a repo root) holding `san_acceptance.yaml`:

```yaml
name: San Acceptance
prefix: SA                 # scenario IDs are SA-001, SA-002, ...
scenarios: acceptance      # folder with the scenario files (default: acceptance)
urls:                      # tabs the side panel matches to this project
  - http://127.0.0.1:5173/*
tests:
  unit:                            # every command prints go test -json
    command: go test -json -count=1 ./...
  integration:
    command: go test -json -count=1 -tags integration ./...
  e2e:
    command: go test -json -count=1 -tags e2e ./e2e/...
watch:
  types: [unit]                      # what Watch re-runs (default: unit)
  ignore: [node_modules, dist, .git] # extra folders Watch ignores
tags:
  smoke: amber                       # optional tag colours
```

`san_acceptance init` writes a starter file and the scenario folder. Projects
are registered with the server by path (the page's "Add project", or
`san_acceptance add`); the server re-reads the file whenever it changes. The
Watch on/off switch is per-PC state kept in SQLite, not in the file.

## A scenario file

`acceptance/SA-004.md`:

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

- Statuses: `proposed`, `agreed`, `built`, `approved`, `rejected`.
- New IDs are the next free number with the project's prefix, three digits.
- The decision log is newest first. The UI, CLI and MCP append to it; a
  person may also edit the file by hand. The server keeps unknown sections and
  text it does not understand as they are when it rewrites a file.
- The server watches the scenario folder and pushes changes (an edit in an
  editor, a `git pull`, a branch switch) to every open page.

## Test runs

- **Selection:** a run has one or more types and an optional narrowing: one
  tag, a list of scenario IDs, or "only failing". The server adds a `-run`
  pattern built from the top-level tests that held those scenarios in
  earlier runs, plus `^<ID>(_|$)` for the subtests; when a scenario's test
  has never been seen it runs the whole command and keeps the matching
  results only.
- **Commands** run in the project folder, one type after another, with their
  `go test -json` output parsed as it arrives. On Windows, `.cmd`/`.bat`
  scripts run through `cmd /C`. Stop kills the whole process tree.
- **Commit:** `git rev-parse --short HEAD` and whether the tree has
  uncommitted changes, recorded on the run.
- **Results:** one per test (type, full name, scenario ID or none, pass /
  fail / skip, duration, output for failures). A scenario's result for a type
  is failed if any of its tests failed, passed if all passed.
- **Pending:** the tests of the selected types seen in the last complete run
  of those types and not yet reported in this one. New tests appear when they
  start.
- **Other tests:** results without a scenario ID are kept and shown apart.
  A test whose name starts with an ID that has no scenario file is a warning.
- **One automated run per project at a time.** A Watch run is cancelled by a
  newer change; a run started by hand while another runs is refused with the
  running run's ID.

### Warnings

- *failing*: a scenario's latest result of some type failed.
- *approved but failing*: as above, on an approved scenario.
- *no test*: a built or approved scenario with no automated test of any type.
- *test without a scenario*: a test named with an unknown ID.

## Manual testing

A test session is a manual run: it records the project's commit when it
starts, and each mark is a result of type `manual` (pass / fail / skip, an
optional note, any number of tab screenshots). The side panel starts a
session at the first mark; End closes it. Screenshots are PNG files under the
server's data folder, served read-only to the extension.

## Server

- Listens on `127.0.0.1:7485` by default (`--listen`); data folder
  `os.UserConfigDir()/san_acceptance` (`--data`) holding `san_acceptance.db`
  and `shots/`.
- **Security:** loopback only. Requests whose `Host` is not a loopback name
  are refused (DNS rebinding), and so are requests with an `Origin` that is
  not `chrome-extension://...` (web pages cannot call it; CORS headers are
  never sent to web origins).
- **Live updates:** a server-streaming `Watch` RPC sends a change feed:
  project changed, scenario changed, run started, test started / finished
  (with the run's counters: running, passed, failed, skipped, pending, done),
  run finished, manual result recorded. Heartbeats every 15 s; a client that
  reconnects reloads what it shows.

### SQLite tables

- `projects`: id, path (unique), name and prefix (cached from the file), watch on/off, added at.
- `runs`: id, project, kind (automated / manual), types, selection, trigger
  (page, cli, mcp, watch, side panel), commit, dirty, started, finished,
  state (running, passed, failed, stopped, error), counters. An automated
  run's output is a file, `logs/<run id>.log`, not a column.
- `results`: id, run, type, test name, scenario ID (nullable), outcome,
  duration, output, note, created at.
- `shots`: id, result, file path, created at.

## CLI

```
san_acceptance serve [--listen 127.0.0.1:7485] [--data DIR]
san_acceptance init [--name N --prefix P]          # in a project folder
san_acceptance add [PATH] | projects | remove PATH
san_acceptance status                              # the current project's summary
san_acceptance scenarios [--status S] [--tag T] [--failing]
san_acceptance scenario show ID | new --title T [--tag T ...]
san_acceptance scenario status ID STATUS [--note N] | decide ID NOTE
san_acceptance run [--type T ...] [--tag T] [--scenario ID ...] [--failing] [--local]
san_acceptance runs | run-show ID [--output]
san_acceptance watch on|off|status                 # the current project's Watch
san_acceptance mcp
```

The current project is found from `san_acceptance.yaml` in the working
folder or a parent (`--project PATH` overrides). The CLI talks to the server
(`--server`, env `SAN_ACCEPTANCE_SERVER`, default `http://127.0.0.1:7485`);
`run` prints live counts and exits non-zero when anything fails. `run --local`
needs no server: it runs the commands itself, prints the summary and stores
nothing, for CI.

## MCP tools

`list_projects`, `project_status`, `list_scenarios`, `get_scenario`,
`create_scenario`, `update_scenario`, `set_status`, `add_decision`,
`run_tests` (waits, returns counts and each failure with its output),
`set_watch`, `list_runs`, `get_run`. Newline-delimited JSON-RPC 2.0 on stdio; it is a
client of the running server.

## Extension

- **Page** (main UI, opened from the side panel or the extension menu): left
  sidebar with All projects and each project (red count of failing
  scenarios), connection status, language and theme switches.
  - *All projects:* a card per project: status bar, last run per type, test
    counts per type, warnings, Watch state.
  - *Project → Scenarios:* counts, counts per tag, filters (search, status,
    result, type, tag, warnings only), rows with tags and U / I / E / M
    coverage pills, Run tests menu (by type, by tag, only failing), Watch
    toggle, New scenario.
  - *Project → Runs:* past runs; a run's page is live while it runs
    (counters, progress bar, rows per scenario and type, other tests, live
    output) and has Stop.
  - *Project → Settings:* the values from `san_acceptance.yaml` (read-only
    view with the file path), tag colours, Watch.
  - *Scenario:* situation / action / expected result, coverage per type, its
    tests, latest failure output, history, screenshots, decision log, the
    file path and whether it has uncommitted changes, Run this, Edit.
  - *Edit:* a drawer from the right over the current view; a status change
    asks for an optional note for the decision log; Save writes the file.
- **Side panel:** project matched from the tab's URL ("Add this URL to a
  project" when none matches), live run strip, test session bar, result and
  tag filters, scenario rows with coverage pills; an open scenario shows what
  to do, Pass / Fail / Skip, a note and "Screenshot tab"
  (`chrome.tabs.captureVisibleTab`).
- **Toolbar:** clicking the icon opens the side panel. The badge shows the
  matched project's progress in blue while a run goes ("5/9"), then its
  failing count in red.
- Mockups: `docs/mockups/`.

## Layout

```
go.mod  README.md  buf.yaml  buf.gen.yaml
protos/san/acceptance/v1/     API
gen/                          generated Go
cmd/san_acceptance/           CLI (urfave/cli v3)
server/                       the server, constructable from Go
client/                       Go client used by the CLI and MCP
internal/config/              san_acceptance.yaml
internal/scenario/            scenario files: parse, write, IDs
internal/store/               SQLite (GORM, goose migrations)
internal/runner/              commands, the go test -json parser, matching, git
internal/watch/               file watching and debounce
internal/mcp/                 MCP over stdio
extension/                    Chrome extension (own guard go.mod)
docs/                         design, user guide (readme.md), mockups
san_acceptance.yaml           this module's own project file (dogfood)
acceptance/                   this module's own scenarios, SA-001 ...
```

## API (phase 1A)

Connect services in `protos/san/acceptance/v1` (Go in `gen/`). Every RPC
also answers Connect JSON: `POST http://127.0.0.1:7485/san.acceptance.v1.<Service>/<Method>`
with `Content-Type: application/json` (int64 fields are JSON strings).

```
service ProjectService {
  rpc AddProject(AddProjectRequest) returns (AddProjectResponse);
  rpc RemoveProject(RemoveProjectRequest) returns (RemoveProjectResponse);
  rpc ListProjects(ListProjectsRequest) returns (ListProjectsResponse);
  rpc GetProject(GetProjectRequest) returns (GetProjectResponse);
  rpc SetWatch(SetWatchRequest) returns (SetWatchResponse);
  rpc MatchUrl(MatchUrlRequest) returns (MatchUrlResponse);
  rpc AddUrl(AddUrlRequest) returns (AddUrlResponse);
}
service ScenarioService {
  rpc ListScenarios(ListScenariosRequest) returns (ListScenariosResponse);
  rpc GetScenario(GetScenarioRequest) returns (GetScenarioResponse);
  rpc CreateScenario(CreateScenarioRequest) returns (CreateScenarioResponse);
  rpc UpdateScenario(UpdateScenarioRequest) returns (UpdateScenarioResponse);
  rpc SetStatus(SetStatusRequest) returns (SetStatusResponse);
  rpc AddDecision(AddDecisionRequest) returns (AddDecisionResponse);
}
service RunService {
  rpc StartRun(StartRunRequest) returns (StartRunResponse);
  rpc StopRun(StopRunRequest) returns (StopRunResponse);
  rpc ListRuns(ListRunsRequest) returns (ListRunsResponse);
  rpc GetRun(GetRunRequest) returns (GetRunResponse);
}
service SessionService {
  rpc StartSession(StartSessionRequest) returns (StartSessionResponse);
  rpc RecordResult(RecordResultRequest) returns (RecordResultResponse);
  rpc AddScreenshot(AddScreenshotRequest) returns (AddScreenshotResponse);
  rpc EndSession(EndSessionRequest) returns (EndSessionResponse);
}
service EventService {
  rpc Watch(WatchRequest) returns (stream WatchResponse);
}
```

- Screenshots: `GET /shots/<id>.png`, read-only, behind the same Host and
  Origin checks.
- `Watch` sends `Ready` first, then `ProjectChanged`, `ScenarioChanged`,
  `RunStarted`, `TestStarted`, `TestFinished`, `TestEnded`, `RunUpdated`,
  `RunFinished`, `ManualResult`, a `Heartbeat` every 15 s, and `Resync` when
  the client fell behind (its buffer of 512 events filled; it reloads).
  `WatchRequest.output_run_id` adds that run's output lines (`OutputLines`,
  batched every 250 ms) for a run's live page.
- A refused `StartRun` is `FAILED_PRECONDITION` with a `RunBusy{run_id}`
  error detail.
- Which RPCs each extension screen calls:
  - Sidebar and All projects: `ListProjects` (counts, failing, last run per
    type, tests per type, tags, Watch, the run going), then `Watch`.
  - Scenarios tab: `ListScenarios` (rows with U/I/E/M coverage, warnings,
    counts per status and tag, tests without a scenario), `StartRun` (by
    type, tag, only failing), `SetWatch`, `CreateScenario`.
  - Runs tab and a run's page: `ListRuns`, `GetRun` (results, live running
    and pending tests, latest output, scenario titles), `Watch` with
    `output_run_id`, `StopRun`.
  - Settings tab: `GetProject` (`config`: the file's values, path and text).
  - Scenario page: `GetScenario` (coverage per type, tests, history, latest
    failure, screenshots, decision log, file and uncommitted flag),
    `StartRun` with its ID, `AddDecision`.
  - Edit drawer: `UpdateScenario` (fields that are set; a status change goes
    into the decision log with the note).
  - Side panel: `MatchUrl`, `AddUrl`, `ListProjects` (Add this URL),
    `ListScenarios` with `session_id`, `StartSession` (at the first mark),
    `RecordResult`, `AddScreenshot`, `GetRun` of the session (saved notes
    and screenshots), `EndSession`, and `Watch`.
  - Badge (worker): `MatchUrl` per window's active tab, `GetProject` after
    a run, a mark or a scenario change, and `Watch`.

## Implementation notes (phase 1A)

Concrete details the decisions above left open:

- **Tables:** `results` has a `package` column (the Go package) so tests of
  the same name in two packages stay apart; `runs`
  has a `message` column (why a run ended in error or was stopped) and keeps
  the commit in `git_commit` (`COMMIT` is an SQL keyword).
- **Error results:** a failure outside any test (a package that did not
  build, a package that failed with no failing test, a command that could
  not run or exited non-zero without a failed test) is a result with outcome
  `error`, counted as failed.
- **Parent tests:** a Go test with subtests is the sum of its subtests and
  gets no result of its own, unless it failed by itself (no subtest failed,
  or it printed output of its own, such as a subtest's panic).
- **-run pattern:** the second level is `^(?:SA-001|SA-004)(?:[^0-9A-Za-z]|$)`
  rather than `(_|$)`, to match the name rule exactly (the ID followed by
  anything but a letter or digit); when the ID sits deeper than the second
  level, that test's second-level name is used.
- **Pending:** the tests of the last complete run of the type that was not
  narrowed (a narrowed run would leave tests out); a test with expected
  subtests is a parent and never counts as running.
- **Selection:** a tag, scenario IDs and only failing narrow together (their
  intersection).
- **Commands:** split into words and run directly in the project folder; a
  command with shell syntax (`&&`, `|`, `;`, redirection, environment
  variables) runs through the system shell (`cmd /C` on Windows, `/bin/sh`
  elsewhere). Stop kills the process tree (`taskkill /T /F` on Windows, the
  process group elsewhere).
- **IDs:** the next ID is one more than the highest number in use, so a
  deleted scenario's number is never given out again (old results would
  attach to the new scenario). A markdown file without a frontmatter (a
  README) in the scenario folder is not a scenario.
- **Rewrites:** only the frontmatter lines of keys that changed are
  replaced; a section whose value did not change keeps its text byte for
  byte; line endings are kept.
- **Manual marks:** marking a scenario again in the same session replaces
  its mark; `SetStatus` to the status it already has is refused.
- **CORS:** a request with an `Origin` of `chrome-extension://...` gets CORS
  headers for that origin (and its preflight is answered); no other origin
  ever does.
- **run --local** narrows by `--scenario` and `--tag` but refuses
  `--failing` (it has no history).
- **Packages besides the layout:** `internal/events` (the change-feed hub),
  `internal/fixture` and `internal/proctest` (helpers for the tests).

## Implementation notes (phase 1B)

- **Go only:** every test command prints `go test -json`; the JUnit keys
  (`format`, `report`, `filter`) were removed and a file that still has one
  is refused with an error naming the key, as is a `go test` command
  without `-json`. `TestCommand` fields 3 to 5 are reserved.
- **Watching on Windows:** one recursive `ReadDirectoryChangesW` on each
  project folder (`internal/watch/tree_windows.go`) instead of fsnotify's
  watch per folder: an open handle on a folder makes Windows refuse to
  rename any folder that holds it ("Access is denied"), so with Watch on an
  editor could not rename a package folder. Elsewhere fsnotify watches each
  kept folder and adds folders as they appear. A lost-events overflow
  re-reads the project (scenarios, config) and, with Watch on, counts as a
  change.
- **What counts as a change** for Watch: any file created, written, removed
  or renamed outside `.git`, `node_modules`, `dist`, the scenario folder,
  `san_acceptance.yaml`, `watch.ignore` and editors' temporary files (vim
  swap files and its `4913` probe, emacs `.#` locks, JetBrains safe-write
  files, `~` backups, `.tmp`). A `watch.ignore` entry without a slash is a
  name ignored at any depth; with a slash it is a path from the project
  folder. The server's data folder is ignored too.
- **Watch runs:** the Watch run still going is stopped when the next one
  starts (2 s after the last change), not at the change itself. Switching
  Watch off drops a change still waiting for its 2 s; a Watch run already
  going finishes (Stop stops it). While a run started by hand goes, the
  Watch run waits and tries again every 2 s.
- **Scenario and config changes** are passed on 200 ms after the last write
  (an editor's save is several events), with the IDs taken from the file
  names (`SA-004.md`); any other `.md` file in the scenario folder reloads
  every scenario.
- **MCP:** tool calls run side by side (a long `run_tests` does not hold up
  the others); `run_tests` waits 15 minutes by default (`wait_seconds`, at
  most an hour) and then leaves the run to `get_run`; an agent's
  `notifications/cancelled` stops the run, as Ctrl+C does in the CLI; a
  call with a `progressToken` gets `notifications/progress` (done/total).
  Unknown argument names are refused with the names the tool takes.

## Implementation notes (phase 3)

- **Side panel layout** (mockup 6): header (icon, name, connection dot,
  EN / ID, light / dark); the live run strip of the matched project
  ("Running Unit 5/9 · 1 fail · 3 pending", Open run); the project and the
  pattern that matched; the test session bar (session number, the time of
  the first mark, commit, "N of M marked", End) or "No test session yet";
  filters All / Not tested (not marked in this session) / Failing with
  counts, and tag chips; scenario rows (ID, this session's mark, title,
  U / I / E / M pills); one open row: status, tags, situation / action /
  expected, Pass / Fail / Skip, note, Screenshot tab (several, thumbnails
  removable before Save), Save, Open in the full page, a close button;
  footer: Open the full page (reusing an open `app.html` tab) and the tab's
  address.
- **Matching** follows the active tab of the panel's window (tab switches,
  URL changes). The project stays on screen while the app navigates, so
  an open scenario and its unsaved screenshots survive the app's own
  navigation. No match: "Add this URL to a project" (`AddUrl`) with a
  project picker and the tab's origin + `/*` as the pattern.
- **Sessions:** the first Save calls `StartSession` (trigger side panel),
  then `RecordResult` into it and `AddScreenshot` per thumbnail; saving
  again in the session replaces the mark and note (screenshots saved
  before stay); End calls `EndSession`. A re-opened mark shows its note and
  saved screenshots (from `GetRun` of the session).
- **Screenshot permission:** `chrome.tabs.captureVisibleTab` needs
  `activeTab` or `<all_urls>`; a host permission for the project's URL
  patterns is refused ("Either the '<all_urls>' or 'activeTab' permission
  is required", checked in Chromium 151). So the manifest has `activeTab`
  (given when the toolbar icon is clicked on the app's tab, which is how
  the panel is opened; it survives same-site navigation) and `<all_urls>`
  only as `optional_host_permissions`, requested from an **Allow
  screenshots** button that appears when a capture is refused. Nothing
  broad is granted at install. The worker opens the panel from
  `action.onClicked` with `chrome.sidePanel.open` rather than
  `openPanelOnActionClick`: with the latter, Chromium 151 granted no
  `activeTab` while the full page was open in another tab.
- **Badge** (worker, per tab): blue `done/total` while an automated run of
  the matched project goes, then the red failing-scenario count (any type,
  manual included); empty at 0 or without a match; the tooltip names the
  project. The worker holds one `Watch` stream while awake (counters from
  the events, no calls; a run's end, a mark or a scenario change re-reads
  that project with `GetProject`, debounced), re-matches the active tab of
  each window on every wake (tab events, a 1-minute alarm), caches
  `MatchUrl` answers for 3 s, and keeps itself awake with a cheap extension
  call every 20 s only while a run goes. Without a server the badge is
  cleared and the next wake tries again.
- **Run output kept:** each automated run's output lines go to
  `<data>/logs/<run id>.log` as they come (flushed every 250 ms), at most
  5 MB a run; past that, lines are counted and the log's last line says
  how many were left out. The log is closed before the run's state leaves
  RUNNING, so `GetRun` returns the whole log as soon as `RunFinished` is
  out; `Watch` with `output_run_id` of a finished run sends it as
  `OutputLines` after `Ready`. Removing a project removes its logs. The
  run page, `run-show --output` and the MCP `get_run` (latest lines only
  while running) read it.
- **Uncommitted files on any drive:** git reports paths from the
  repository's top folder, and its top folder is the real path (a subst or
  mapped drive, a link or a junction resolves to another path). Paths from
  `git status --porcelain -z` are now taken relative to the project folder
  with the prefix from `git rev-parse --show-prefix`, never joined to
  `--show-toplevel`.
- **Watch switch:** `ProjectSummary.watch_types` (cards read "Watching ·
  unit"); CLI `watch on|off|status`; MCP `set_watch`.
- **Parent tests:** `TestStarted.parent` is set for a test known (from the
  last complete run) to have subtests, so a run's page never adds a row
  for it.
- **Test hooks:** `sidepanel.html?url=<address>` stands in for the tab
  outside the extension (Screenshot tab then draws a placeholder), and
  `sidepanel.html?window=<id>` follows another window's active tab (the
  Playwright checks open the panel page in a window of its own).

## Build order

1. Server, CLI, MCP, runner, scenario files, docs.
2. Extension page.
3. Side panel, screenshots, toolbar badge, the phase 2 API gaps (built).

## Later

- Required coverage levels per scenario.
- Releases (tag scenarios with a version and see whether it is ready).
- Recording clicks in the tab as steps and replaying them as e2e tests.
