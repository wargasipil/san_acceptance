// Settings shared by the full page and the side panel: the server URL, the
// language and the theme. They live in chrome.storage.local, so every page
// of the extension sees a change at once. When chrome.storage is absent (the
// pages served by `npm run dev` / `npm run preview` on 127.0.0.1) they fall
// back to localStorage.

// The server the pages talk to until the user sets another. A test build
// points it elsewhere (VITE_DEFAULT_SERVER=http://127.0.0.1:<port> npx vite
// build ...), so a throwaway browser never talks to the real server on 7485.
export const defaultServer: string = normalizeServer(import.meta.env.VITE_DEFAULT_SERVER || '') ?? 'http://127.0.0.1:7485';

export type Lang = 'en' | 'id';
export type Theme = 'light' | 'dark';

export interface Settings {
  server: string;
  lang: Lang;
  theme: Theme;
}

const keys = ['server', 'lang', 'theme'] as const;
const prefix = 'san_acceptance.';

// normalizeServer checks a Server setting: an http URL on a loopback host
// (the server only answers there), maybe with a path. It drops trailing
// slashes, a query and a fragment; undefined when the text is not such a URL.
export function normalizeServer(text: string): string | undefined {
  let url: URL;
  try {
    url = new URL(text.trim());
  } catch {
    return undefined;
  }
  if ((url.protocol !== 'http:' && url.protocol !== 'https:') || url.username || url.password) return undefined;
  const host = url.hostname.replace(/^\[|\]$/g, '');
  if (host !== 'localhost' && host !== '::1' && !/^127\.\d+\.\d+\.\d+$/.test(host)) return undefined;
  return url.origin + url.pathname.replace(/\/+$/, '');
}

function hasChromeStorage(): boolean {
  return typeof chrome !== 'undefined' && !!chrome.storage?.local;
}

function fill(raw: Record<string, unknown>): Settings {
  const server = typeof raw.server === 'string' ? normalizeServer(raw.server) : undefined;
  return {
    server: server ?? defaultServer,
    lang: raw.lang === 'id' ? 'id' : 'en',
    theme: raw.theme === 'dark' ? 'dark' : 'light',
  };
}

export async function loadSettings(): Promise<Settings> {
  if (hasChromeStorage()) return fill(await chrome.storage.local.get([...keys]));
  const raw: Record<string, unknown> = {};
  for (const k of keys) {
    const v = localStorage.getItem(prefix + k);
    if (v !== null) raw[k] = v;
  }
  return fill(raw);
}

export async function saveSetting<K extends keyof Settings>(key: K, value: Settings[K]): Promise<void> {
  if (hasChromeStorage()) {
    await chrome.storage.local.set({ [key]: value });
    return;
  }
  localStorage.setItem(prefix + key, value);
}

// onSettingsChanged calls back when another page of the extension (the side
// panel, another tab) changes a setting. It returns the unsubscribe.
export function onSettingsChanged(each: (s: Partial<Settings>) => void): () => void {
  if (hasChromeStorage()) {
    const listener = (changes: Record<string, chrome.storage.StorageChange>, area: string) => {
      if (area !== 'local') return;
      const raw: Record<string, unknown> = {};
      for (const k of keys) if (k in changes) raw[k] = changes[k].newValue;
      if (Object.keys(raw).length === 0) return;
      const full = fill(raw);
      const out: Partial<Settings> = {};
      for (const k of keys) if (k in raw) (out as Record<string, unknown>)[k] = full[k];
      each(out);
    };
    chrome.storage.onChanged.addListener(listener);
    return () => chrome.storage.onChanged.removeListener(listener);
  }
  const listener = (e: StorageEvent) => {
    if (!e.key?.startsWith(prefix)) return;
    const k = e.key.slice(prefix.length) as keyof Settings;
    if (!keys.includes(k)) return;
    const full = fill({ [k]: e.newValue ?? undefined });
    each({ [k]: full[k] } as Partial<Settings>);
  };
  window.addEventListener('storage', listener);
  return () => window.removeEventListener('storage', listener);
}

// isExtensionPage says whether the page runs inside the extension (and so
// may use chrome.tabs, chrome.runtime messages and the side panel).
export function isExtensionPage(): boolean {
  return typeof chrome !== 'undefined' && !!chrome.runtime?.id && location.protocol === 'chrome-extension:';
}
