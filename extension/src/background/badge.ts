// The toolbar badge, per tab: for the project the tab's URL matches, blue
// "done/total" while an automated run of it goes, then its failing-scenario
// count in red (empty when nothing fails or nothing matches). Its tooltip
// names the project.
//
// An MV3 worker sleeps after ~30 s without extension events, which ends any
// stream it holds. So:
//   - while awake it holds ONE Watch stream: run counters come straight from
//     the events (no calls), and a run's end, a mark or a scenario change
//     re-reads only that project (GetProject, debounced);
//   - waking (a tab event, the 1-minute alarm, the side panel's messages)
//     re-matches the active tab of each window: one MatchUrl per window,
//     answers cached for a few seconds so a burst of tab events is one call;
//   - while a run goes, a cheap extension call every 20 s keeps the worker
//     awake, so the blue count follows the run to its end; then it may sleep.
// A server that is not running gets one try per wake (with a short
// backoff while awake), never a loop that keeps the worker up.

import type { WatchResponse } from '../gen/san/acceptance/v1/event_pb';
import type { ProjectSummary } from '../gen/san/acceptance/v1/project_pb';
import { type Counters, RunKind } from '../gen/san/acceptance/v1/types_pb';
import { translate } from '../i18n/text';
import { type Api, makeApi } from '../lib/api';
import { type Lang, loadSettings, onSettingsChanged } from '../lib/settings';

const blue = '#2563eb';
const red = '#dc2626';
const alarmName = 'badge-refresh';
const matchTtlMs = 3000;
const keepAliveMs = 20_000;

interface ProjectState {
  name: string;
  failing: number;
  run?: { id: bigint; done: number; total: number };
}

let api: Api | undefined;
let lang: Lang = 'en';
let stopStream: AbortController | undefined;
// tab -> the project its URL matched (0n: none)
const tabProject = new Map<number, bigint>();
const projects = new Map<bigint, ProjectState>();
const matchCache = new Map<string, { at: number; summary: ProjectSummary | undefined }>();
const timers = new Map<string, ReturnType<typeof setTimeout>>();
let keepAlive: ReturnType<typeof setInterval> | undefined;

// startBadge runs at every wake of the worker.
export function startBadge(): void {
  chrome.alarms.get(alarmName).then((a) => {
    if (!a) void chrome.alarms.create(alarmName, { periodInMinutes: 1 });
  });
  chrome.alarms.onAlarm.addListener((a) => {
    if (a.name !== alarmName) return;
    ensureStream();
    void refreshActive();
  });
  chrome.tabs.onActivated.addListener(({ tabId }) => {
    chrome.tabs.get(tabId).then((t) => refreshTab(tabId, t.url), () => {});
  });
  chrome.tabs.onUpdated.addListener((tabId, info, tab) => {
    if (info.url && tab.active) void refreshTab(tabId, info.url);
  });
  chrome.tabs.onRemoved.addListener((tabId) => tabProject.delete(tabId));
  onSettingsChanged((s) => {
    if (s.lang) {
      lang = s.lang;
      for (const tab of tabProject.keys()) render(tab);
    }
    if (s.server) {
      api = makeApi(s.server);
      matchCache.clear();
      restartStream();
      void refreshActive();
    }
  });
  void loadSettings().then((s) => {
    lang = s.lang;
    api = makeApi(s.server);
    ensureStream();
    void refreshActive();
  });
}

// refreshBadge re-matches the active tabs (the side panel asks for it after
// it changed what the badge shows, e.g. added a URL).
export function refreshBadge(): void {
  matchCache.clear();
  ensureStream();
  void refreshActive();
}

// ---- matching tabs ------------------------------------------------------------------

async function refreshActive(): Promise<void> {
  const active = await chrome.tabs.query({ active: true });
  await Promise.all(active.map((t) => (t.id === undefined ? undefined : refreshTab(t.id, t.url))));
}

async function refreshTab(tabId: number, url: string | undefined): Promise<void> {
  if (!url || !/^https?:\/\//i.test(url) || !api) {
    tabProject.set(tabId, 0n);
    render(tabId);
    return;
  }
  let summary: ProjectSummary | undefined;
  const hit = matchCache.get(url);
  if (hit && Date.now() - hit.at < matchTtlMs) {
    summary = hit.summary;
  } else {
    try {
      summary = (await api.projects.matchUrl({ url })).project;
      matchCache.set(url, { at: Date.now(), summary });
    } catch {
      // No server (or it refused): no badge rather than a stale one.
      tabProject.set(tabId, 0n);
      render(tabId);
      return;
    }
  }
  const pid = summary?.project?.id ?? 0n;
  if (summary?.project) setProject(summary);
  tabProject.set(tabId, pid);
  render(tabId);
}

function setProject(s: ProjectSummary): void {
  const pr = s.project!;
  const run = s.activeRun;
  projects.set(pr.id, {
    name: pr.name,
    failing: s.failing,
    run: run ? { id: run.id, done: run.counters?.done ?? 0, total: run.counters?.total ?? 0 } : undefined,
  });
  updateKeepAlive();
}

// refreshProject re-reads one project's summary (debounced per project).
function refreshProject(pid: bigint, ms: number): void {
  later('p' + pid, ms, async () => {
    if (!api) return;
    try {
      const res = await api.projects.getProject({ projectId: pid });
      if (res.project) setProject(res.project);
    } catch {
      projects.delete(pid);
    }
    renderProject(pid);
  });
}

// ---- drawing ------------------------------------------------------------------------

function render(tabId: number): void {
  const pid = tabProject.get(tabId) ?? 0n;
  const p = pid ? projects.get(pid) : undefined;
  let text = '';
  let color = red;
  let title = translate(lang, 'app.name');
  if (p?.run) {
    text = `${p.run.done}/${p.run.total}`;
    color = blue;
    title = translate(lang, 'badge.running', { name: p.name, done: p.run.done, total: p.run.total });
  } else if (p) {
    text = p.failing > 0 ? String(p.failing) : '';
    title =
      p.failing > 0
        ? translate(lang, p.failing === 1 ? 'badge.failing_one' : 'badge.failing', { name: p.name, n: p.failing })
        : translate(lang, 'badge.allGood', { name: p.name });
  }
  const ignore = () => {};
  chrome.action.setBadgeText({ tabId, text }).catch(ignore);
  if (text) {
    chrome.action.setBadgeBackgroundColor({ tabId, color }).catch(ignore);
    chrome.action.setBadgeTextColor?.({ tabId, color: '#ffffff' }).catch(ignore);
  }
  chrome.action.setTitle({ tabId, title }).catch(ignore);
}

function renderProject(pid: bigint): void {
  for (const [tab, p] of tabProject) if (p === pid) render(tab);
}

// ---- the change feed ------------------------------------------------------------------

function ensureStream(): void {
  if (!stopStream && api) void follow();
}

function restartStream(): void {
  stopStream?.abort();
  stopStream = undefined;
  ensureStream();
}

async function follow(): Promise<void> {
  const stop = new AbortController();
  stopStream = stop;
  let delay = 1000;
  let first = true;
  while (!stop.signal.aborted && api) {
    try {
      for await (const ev of api.events.watch({}, { signal: stop.signal })) {
        delay = 1000;
        if (ev.event.case === 'ready') {
          // After a break: what was missed shows by matching again.
          if (!first) refreshBadge();
          first = false;
          continue;
        }
        onEvent(ev);
      }
    } catch {
      // The server went away or the stream broke: try again below.
    }
    if (stop.signal.aborted) return;
    await new Promise((r) => setTimeout(r, delay));
    delay = Math.min(delay * 2, 15_000);
    first = false;
  }
}

function onEvent(ev: WatchResponse): void {
  switch (ev.event.case) {
    case 'testStarted':
    case 'testEnded':
      return counters(ev.event.value.projectId, ev.event.value.runId, ev.event.value.counters);
    case 'testFinished':
      return counters(ev.event.value.projectId, ev.event.value.result?.runId ?? 0n, ev.event.value.counters);
    case 'runStarted':
    case 'runUpdated': {
      const run = ev.event.value.run;
      if (run?.kind === RunKind.AUTOMATED) counters(run.projectId, run.id, run.counters);
      return;
    }
    case 'runFinished': {
      const run = ev.event.value.run;
      if (!run) return;
      const p = projects.get(run.projectId);
      if (p && run.kind === RunKind.AUTOMATED) {
        p.run = undefined;
        updateKeepAlive();
      }
      if (p) refreshProject(run.projectId, 200);
      return;
    }
    case 'manualResult':
    case 'scenarioChanged':
      if (projects.has(ev.event.value.projectId)) refreshProject(ev.event.value.projectId, 1000);
      return;
    case 'projectChanged':
      // Its URL patterns may have changed (Add this URL): match again.
      later('match', 500, () => refreshBadge());
      return;
  }
}

// counters moves a tracked project's run on (no call to the server).
function counters(pid: bigint, runId: bigint, c: Counters | undefined): void {
  const p = projects.get(pid);
  if (!p || !c || !runId) return;
  if (!p.run || p.run.id !== runId) p.run = { id: runId, done: 0, total: 0 };
  p.run.done = c.done;
  p.run.total = c.total;
  updateKeepAlive();
  later('r' + pid, 250, () => renderProject(pid));
}

// ---- helpers --------------------------------------------------------------------------

// later runs fn once, ms after the first call for key (calls meanwhile join).
function later(key: string, ms: number, fn: () => void | Promise<void>): void {
  if (timers.has(key)) return;
  timers.set(
    key,
    setTimeout(() => {
      timers.delete(key);
      void fn();
    }, ms),
  );
}

function updateKeepAlive(): void {
  const running = [...projects.values()].some((p) => p.run);
  if (running && !keepAlive) {
    keepAlive = setInterval(() => void chrome.runtime.getPlatformInfo(), keepAliveMs);
  } else if (!running && keepAlive) {
    clearInterval(keepAlive);
    keepAlive = undefined;
  }
}
