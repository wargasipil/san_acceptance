import { useEffect, useState } from 'react';
import { isExtensionPage } from './settings';

// The tab the side panel tests (the active tab of the panel's window), and
// its screenshots.
//
// Screenshots use chrome.tabs.captureVisibleTab, which Chrome allows with
// either activeTab or the <all_urls> host permission; a host permission for
// the project's own URLs is not enough for it. So the manifest asks for
// neither at install time: it has activeTab (granted for a tab when its
// toolbar icon is clicked there, which is how the side panel is opened) and
// <all_urls> only as an optional host permission, requested from the
// "Allow screenshots" button when a capture is refused.

export interface Tab {
  id?: number;
  windowId?: number;
  url?: string;
}

// useActiveTab follows the active tab of the side panel's window: tab
// switches and URL changes. Outside the extension (the pages on a dev
// server) ?url=... stands in for it.
export function useActiveTab(): Tab | undefined {
  const [tab, setTab] = useState<Tab | undefined>(() => {
    if (isExtensionPage()) return undefined;
    const url = new URLSearchParams(location.search).get('url');
    return url ? { url } : undefined;
  });
  useEffect(() => {
    if (!isExtensionPage()) return;
    let alive = true;
    // ?window=<id> follows that window instead of the panel's own: the
    // tests open sidepanel.html as a page in a window of its own.
    let windowId: number | undefined = Number(new URLSearchParams(location.search).get('window')) || undefined;
    const read = async () => {
      if (windowId === undefined) windowId = (await chrome.windows.getCurrent()).id;
      const [t] = await chrome.tabs.query({ active: true, windowId });
      if (!alive) return;
      const next: Tab = { id: t?.id, windowId, url: t?.url || t?.pendingUrl };
      // Only a new tab or a new address counts (onUpdated fires for titles,
      // favicons and loading states too).
      setTab((old) => (old && old.id === next.id && old.url === next.url ? old : next));
    };
    void read();
    const onActivated = (info: { windowId: number }) => {
      if (windowId === undefined || info.windowId === windowId) void read();
    };
    const onUpdated = (_id: number, info: { url?: string; status?: string }, t: chrome.tabs.Tab) => {
      if (t.active && (windowId === undefined || t.windowId === windowId) && (info.url || info.status === 'complete')) void read();
    };
    chrome.tabs.onActivated.addListener(onActivated);
    chrome.tabs.onUpdated.addListener(onUpdated);
    return () => {
      alive = false;
      chrome.tabs.onActivated.removeListener(onActivated);
      chrome.tabs.onUpdated.removeListener(onUpdated);
    };
  }, []);
  return tab;
}

// isWebUrl says whether a tab shows a web page (one a project can match).
export function isWebUrl(url: string | undefined): boolean {
  return !!url && /^https?:\/\//i.test(url);
}

// defaultPattern is the pattern "Add this URL" offers: the tab's origin
// with any path (http://127.0.0.1:5173/*).
export function defaultPattern(url: string): string {
  try {
    return new URL(url).origin + '/*';
  } catch {
    return url;
  }
}

// ShotRefused is the error of a capture Chrome refused for lack of
// permission (no activeTab grant on that tab, no <all_urls>).
export class ShotRefused extends Error {}

// captureTab returns a PNG of the visible part of the tab. Outside the
// extension it draws a placeholder naming the URL, so the flow can be
// tried from a dev server (a web page cannot capture a tab).
export async function captureTab(tab: Tab): Promise<Uint8Array> {
  if (!isExtensionPage()) return placeholder(tab.url ?? '');
  let dataUrl: string;
  try {
    dataUrl = await chrome.tabs.captureVisibleTab(tab.windowId ?? chrome.windows.WINDOW_ID_CURRENT, { format: 'png' });
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e);
    if (/<all_urls>|activeTab|permission/i.test(msg)) throw new ShotRefused(msg);
    throw e;
  }
  const b64 = dataUrl.slice(dataUrl.indexOf(',') + 1);
  return Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
}

const allUrls = { origins: ['<all_urls>'] };

// requestShots asks for the optional <all_urls> host permission. It must
// run straight from a click (Chrome wants a user gesture).
export function requestShots(): Promise<boolean> {
  return chrome.permissions.request(allUrls);
}

async function placeholder(url: string): Promise<Uint8Array> {
  const c = document.createElement('canvas');
  c.width = 640;
  c.height = 360;
  const g = c.getContext('2d')!;
  g.fillStyle = '#f4f4f5';
  g.fillRect(0, 0, c.width, c.height);
  g.fillStyle = '#e4e4e7';
  g.fillRect(0, 0, c.width, 40);
  g.fillStyle = '#3f3f46';
  g.font = '16px sans-serif';
  g.fillText(url.slice(0, 70), 16, 26);
  g.fillStyle = '#71717a';
  g.font = '14px sans-serif';
  g.fillText('San Acceptance placeholder screenshot · ' + new Date().toLocaleString(), 16, 200);
  const blob = await new Promise<Blob | null>((resolve) => c.toBlob(resolve, 'image/png'));
  if (!blob) throw new Error('the placeholder image could not be drawn');
  return new Uint8Array(await blob.arrayBuffer());
}
