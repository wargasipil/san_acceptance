# San Acceptance extension

**Beta**, like the whole module: develop it here only (see the module's
README).

The Chrome extension (Manifest V3) is san_acceptance's user interface: a full
page (`app.html`), a side panel (`sidepanel.html`) and a service worker. It
talks to `san_acceptance serve` (default `http://127.0.0.1:7485`) over Connect
(binary) with `@connectrpc/connect-web`, from the protos in
`../protos/san/acceptance/v1` (TypeScript generated into `src/gen` by
`buf generate` at the module root).

React 19, TypeScript, Chakra UI v3, Vite; the same toolchain and versions as
San Remote's extension. `go.mod` here is an empty guard module, so Go tooling
in the parent module never walks `node_modules`.

## Build and load

```sh
npm ci
npm run build          # tsc + vite build into dist/
```

In `chrome://extensions` switch on **Developer mode**, press **Load
unpacked** and pick this folder's `dist/`.
`san_acceptance serve` must run. Clicking the toolbar icon opens the side
panel; right-click the icon for **Open San Acceptance** (the full page).
The server address is in the page's sidebar footer and behind the side
panel's connection dot (click to change it; kept in
`chrome.storage.local`). After a new build press **Reload** on the card.

**Permissions** (`public/manifest.json`): `tabs` (tab addresses, to match a
project), `sidePanel`, `storage`, `alarms` (the badge's refresh),
`contextMenus`, `activeTab`; host access to `127.0.0.1` and `localhost`
only (the server). `<all_urls>` is an `optional_host_permissions` entry,
asked for only from the side panel's **Allow screenshots** button:
`chrome.tabs.captureVisibleTab` needs `activeTab` or `<all_urls>`; a host
permission for the app's own URL patterns does not satisfy it (Chrome:
"Either the '<all_urls>' or 'activeTab' permission is required", checked in
Playwright). Opening the panel with the toolbar icon on the app's tab gives
`activeTab` for that tab, which also survives the app's same-site
navigation, so most screenshots need no prompt at all. The worker opens the
panel itself from `action.onClicked` (`chrome.sidePanel.open`) instead of
`openPanelOnActionClick`: with the latter, Chromium 151 gave no `activeTab`
while another page of the extension (the full page) was open in a tab.

After a change to the protos: `buf generate` in the module root (it needs this
folder's `node_modules` for `protoc-gen-es`).

## Test builds and dev servers

Never point a test browser at the real server on 7485. Start a throwaway one
and build the pages against it:

```sh
san_acceptance serve --listen 127.0.0.1:17488 --data <scratch>/data \
    --dev-origin http://127.0.0.1:17490
VITE_DEFAULT_SERVER=http://127.0.0.1:17488 npx vite build --outDir <scratch>/testdist
npx vite preview --outDir <scratch>/testdist --host 127.0.0.1 --port 17490 --strictPort
```

The pages then also run from `http://127.0.0.1:17490/app.html` (outside the
extension the settings live in `localStorage`, `sidepanel.html?url=<a tab
URL>` stands in for the active tab, and Screenshot tab makes a placeholder
image, since a web page cannot capture a tab). The server refuses web
origins unless they were given with `--dev-origin`. The `dist/` San loads
must be built WITHOUT `VITE_DEFAULT_SERVER` (default `127.0.0.1:7485`).

`e2e/pages.mjs` drives every screen with Playwright's Chromium
(`playwright-core`, no browser download) against a seeded demo:

```sh
node e2e/pages.mjs [--server http://127.0.0.1:17488] http://127.0.0.1:17490 <screenshot dir>
node e2e/pages.mjs [--server http://127.0.0.1:17488] --extension <scratch>/testdist <screenshot dir>
```

The demo (as the checks expect it): project 1 "Demo Shop" (prefix DM,
DM-001..007, `urls: [http://127.0.0.1:17489/*]`, unit tests with one
failure, integration tests behind a build tag) with run 1 (unit), run 2
(integration) and session 3 (DM-001 pass, DM-006 fail, a screenshot each,
ended); project 2 "Demo Blog" (BG, no `urls`). The script serves a
stand-in app under test on `127.0.0.1:17489`, calls the server directly
(`--server`) to start a run, and checks the side panel: the match, the
auto session at the first mark, Pass / Fail / Skip, notes, screenshots
(one removed before Save) and that they show on the scenario page, the
filters and tag chips, the live run strip, End, ID / dark, and Add this
URL. As an extension it also checks the badge (`chrome.action.getBadgeText`
/ colour / title: red failing count, blue `done/total` during the run) and
the screenshot permission path: refused first, then the toolbar click
(`Extensions.triggerAction` over the browser CDP session, which needs
`--enable-unsafe-extension-debugging`) grants `activeTab`, which survives a
same-site navigation. There the panel page runs in a window of its own as
`sidepanel.html?window=<id>`, following that window's active tab like the
real panel follows its own window. The checks change the demo: reset it
before each run.

`scripts/render-icons.mjs` renders `public/icons/icon.svg` to the PNG sizes
the manifest names.

## Layout

```
public/manifest.json      MV3 manifest; icons/ (icon.svg + 16/32/48/128 PNGs)
app.html, sidepanel.html  page entries
src/background/index.ts   service worker: side panel on icon click, the
                          action's "Open San Acceptance" menu, open-page message
src/background/badge.ts   the toolbar badge (per tab; see below)
src/lib/settings.ts       server URL, language, theme (chrome.storage.local,
                          localStorage outside the extension), VITE_DEFAULT_SERVER
src/lib/api.ts            Connect clients for a server (makeApi), RunBusy, errors
src/lib/live.tsx          LiveProvider: ONE Watch stream per page, reconnect
                          with backoff, epoch bump on Ready/Resync, useEvents,
                          useReloadOn, useOutputRun, useLoad
src/lib/format.ts         enum labels, colours, times
src/lib/tabs.ts           the side panel's tab: useActiveTab, captureTab,
                          requestShots (optional <all_urls>)
src/i18n/                 en.ts (default), id.ts (typed Dict: tsc fails on a
                          missing or extra key), text.ts, index.tsx (useT)
src/ui/shell.tsx          mount(): Chakra system, light/dark, language, server,
                          LiveProvider, toaster (notify)
src/ui/components.tsx     badges, tag chips, U/I/E/M pills, stats, bars, Pre
src/ui/prefs.tsx          connection status + server editor, EN/ID and
                          Light/Dark switches
src/app/                  the full page: route.ts (hash routes), Sidebar,
                          AllProjects, ProjectPage (header, Run tests menu,
                          Watch, tabs), ScenariosTab, RunsTab, RunPage (live),
                          SettingsTab, ScenarioPage, EditDrawer
src/sidepanel/            the side panel: SidePanel (header, match, Add this
                          URL, footer), Project (run strip, session bar,
                          filters, tag chips, rows), MarkCard (the open
                          scenario: Pass / Fail / Skip, note, screenshots,
                          Save), open.ts (open the full page)
e2e/pages.mjs             Playwright checks of every screen
```

Routes (`app.html#...`): `/` All projects; `/p/<id>` Scenarios; `/p/<id>/runs`;
`/p/<id>/runs/<run>` a run (live while it runs); `/p/<id>/settings`;
`/p/<id>/s/<scenario>` a scenario.

## Live updates

Each page opens one `EventService.Watch` stream. Screens load with `useLoad`
and reload on the events that concern them (`useReloadOn`, debounced so a
burst of test results is one call). After a reconnect or a `Resync` every
screen reloads (the `epoch`). Nothing polls; while the stream is down the
sidebar shows "Disconnected, retrying in N s". A run's page applies
`TestStarted` / `TestFinished` / `TestEnded` / `RunUpdated` / `RunFinished`
directly and reopens the stream with `output_run_id` for its output lines.

## The side panel

`sidepanel.html` follows the active tab of its window (`tabs.onActivated`,
`tabs.onUpdated` with a new URL) and matches it with `MatchUrl`. The
project stays on screen while the app navigates (`useLoad(..., {keep:
true})`), so an open scenario with unsaved screenshots survives the app's
own navigation; another project remounts the panel. Marks: the first Save
calls `StartSession` (trigger side panel), then `RecordResult` with that
session and `AddScreenshot` per thumbnail; End calls `EndSession`. The
session's results (`GetRun`) give the saved note and screenshots of a
re-opened mark. The run strip takes its counters straight from the change
feed. Everything reloads on the events of its project, never on a timer.

## The toolbar badge

`src/background/badge.ts`, per tab, for the project the tab matches: blue
`done/total` while an automated run goes, then the red failing-scenario
count, nothing at 0 or without a match; the tooltip names the project.
An MV3 worker sleeps after ~30 s without extension events, which also ends
its streams, so:

- while awake it holds one `Watch` stream: run counters come from the
  events (no calls); a run's end, a mark or a scenario change re-reads only
  that project (`GetProject`, debounced); `ProjectChanged` re-matches;
- every wake (a tab event, the 1-minute `chrome.alarms` alarm, a message)
  re-matches the active tab of each window: one `MatchUrl` per window,
  cached 3 s, so a burst of tab events is one call;
- while a run goes, `chrome.runtime.getPlatformInfo()` every 20 s keeps the
  worker awake so the blue count follows the run to its end;
- no server: the badge is cleared and the next wake tries again (backoff
  while awake), so a stopped server never keeps the worker busy.
