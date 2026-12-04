// The extension's service worker. Clicking the toolbar icon opens the side
// panel; the icon's right-click menu has "Open San Acceptance", which opens
// the full page in a tab (or focuses the one already open). The toolbar
// badge (run progress in blue, then the failing count in red) is badge.ts.

import { translate } from '../i18n/text';
import { loadSettings, onSettingsChanged } from '../lib/settings';
import { refreshBadge, startBadge } from './badge';

const openPageMenu = 'open-page';

// The icon opens the side panel from action.onClicked, not with
// openPanelOnActionClick: a click handled this way always gives the
// extension activeTab on that tab, which the panel's Screenshot tab needs
// (chrome.tabs.captureVisibleTab). With openPanelOnActionClick, Chromium 151
// gave no activeTab while another page of the extension (the full page) was
// open in a tab (seen with Playwright's Extensions.triggerAction).
chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: false }).catch((e) => {
  console.warn('san_acceptance: setPanelBehavior failed', e);
});

chrome.action.onClicked.addListener((tab) => {
  // Straight away: sidePanel.open needs the click's user gesture.
  if (tab.windowId === undefined) return;
  chrome.sidePanel.open({ windowId: tab.windowId }).catch((e) => {
    console.warn('san_acceptance: opening the side panel failed', e);
  });
});

// The menu entry in the page's language (the Language switch).
chrome.runtime.onInstalled.addListener(async () => {
  const { lang } = await loadSettings();
  chrome.contextMenus.removeAll(() => {
    chrome.contextMenus.create({ id: openPageMenu, title: translate(lang, 'menu.openPage'), contexts: ['action'] });
  });
});

onSettingsChanged((s) => {
  if (s.lang) chrome.contextMenus.update(openPageMenu, { title: translate(s.lang, 'menu.openPage') }).catch(() => {});
});

chrome.contextMenus.onClicked.addListener((info) => {
  if (info.menuItemId === openPageMenu) void openPage();
});

// Listeners are registered at the top level, so the events wake the worker.
startBadge();

// openPage focuses the full page if a tab shows it, else opens one.
async function openPage(hash = ''): Promise<void> {
  const base = chrome.runtime.getURL('app.html');
  // Match patterns cannot name chrome-extension:// URLs: filter by hand
  // (the tabs permission gives every tab's URL).
  const tab = (await chrome.tabs.query({})).find((t) => t.url?.startsWith(base));
  if (tab?.id !== undefined) {
    await chrome.tabs.update(tab.id, { active: true, ...(hash ? { url: base + hash } : {}) });
    if (tab.windowId !== undefined) await chrome.windows.update(tab.windowId, { focused: true });
    return;
  }
  await chrome.tabs.create({ url: base + hash });
}

// The side panel asks the worker to open the page, so one tab is reused.
chrome.runtime.onMessage.addListener((msg: unknown, _sender, reply) => {
  if (typeof msg === 'object' && msg !== null && (msg as { type?: string }).type === 'open-page') {
    openPage((msg as { hash?: string }).hash ?? '').then(
      () => reply({ ok: true }),
      (e) => reply({ ok: false, error: String(e) }),
    );
    return true;
  }
  if (typeof msg === 'object' && msg !== null && (msg as { type?: string }).type === 'badge-refresh') {
    refreshBadge();
    reply({ ok: true });
    return false;
  }
  return false;
});
