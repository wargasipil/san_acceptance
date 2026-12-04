import { createContext, Fragment, type ReactNode, useCallback, useContext, useMemo } from 'react';
import type { Lang } from '../lib/settings';
import type { Key } from './en';
import { dicts, translate } from './text';

export type { Key } from './en';

type Vars = Record<string, string | number | bigint>;

export interface I18n {
  lang: Lang;
  setLang(lang: Lang): void;
  // t is the text of key with {name} placeholders filled.
  t(key: Key, vars?: Vars): string;
  // n picks key_one for 1 when the dictionary has it, and fills {n}.
  n(key: Key, n: number | bigint, vars?: Vars): string;
  // tx fills placeholders with React nodes (a <Code> inside a sentence).
  tx(key: Key, nodes: Record<string, ReactNode>): ReactNode;
}

const I18nContext = createContext<I18n | null>(null);

export function I18nProvider({ lang, setLang, children }: { lang: Lang; setLang(lang: Lang): void; children: ReactNode }) {
  const t = useCallback((key: Key, vars?: Vars) => translate(lang, key, vars), [lang]);
  const value = useMemo<I18n>(
    () => ({
      lang,
      setLang,
      t,
      n(key, n, vars) {
        const one = `${key}_one` as Key;
        const k = Number(n) === 1 && one in dicts[lang] ? one : key;
        return translate(lang, k, { ...vars, n });
      },
      tx(key, nodes) {
        const text: string = dicts[lang][key] ?? key;
        const parts = text.split(/(\{\w+\})/g);
        return parts.map((p, i) => {
          const m = /^\{(\w+)\}$/.exec(p);
          return <Fragment key={i}>{m && m[1] in nodes ? nodes[m[1]] : p}</Fragment>;
        });
      },
    }),
    [lang, setLang, t],
  );
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useT(): I18n {
  const v = useContext(I18nContext);
  if (!v) throw new Error('useT outside I18nProvider');
  return v;
}
