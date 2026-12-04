import type { Lang } from '../lib/settings';
import { type Dict, en, type Key } from './en';
import { id } from './id';

// The dictionaries and translate without React, so the service worker can
// use them too (index.tsx adds the React provider and hook).

export const dicts: Record<Lang, Dict> = { en, id };

// translate is the text of key in lang with {name} placeholders filled.
export function translate(lang: Lang, key: Key, vars?: Record<string, string | number | bigint>): string {
  const text: string = dicts[lang][key] ?? en[key] ?? key;
  if (!vars) return text;
  return text.replace(/\{(\w+)\}/g, (m, name: string) => (name in vars ? String(vars[name]) : m));
}
