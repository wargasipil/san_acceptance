import {
  ChakraProvider,
  createSystem,
  createToaster,
  defaultConfig,
  defineConfig,
  Portal,
  Spinner,
  Stack,
  Toast,
  Toaster,
} from '@chakra-ui/react';
import { createContext, type ReactNode, StrictMode, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { I18nProvider } from '../i18n';
import { LiveProvider } from '../lib/live';
import { type Lang, loadSettings, onSettingsChanged, saveSetting, type Settings, type Theme } from '../lib/settings';

// The shell every page of the extension renders in (the full page, the side
// panel): Chakra with the light/dark theme, the language, the server and its
// one Watch stream (LiveProvider), and the toaster.

const config = defineConfig({
  theme: {
    tokens: {
      fonts: {
        body: { value: '"Segoe UI", system-ui, -apple-system, sans-serif' },
        heading: { value: '"Segoe UI", system-ui, -apple-system, sans-serif' },
        mono: { value: '"Cascadia Mono", Consolas, ui-monospace, monospace' },
      },
    },
  },
  globalCss: {
    'html, body': { fontSize: '14px' },
  },
});

export const system = createSystem(defaultConfig, config);

export const toaster = createToaster({ placement: 'bottom-end', pauseOnPageIdle: true });

// notify shows a short message in the corner, with an optional action
// button (Open run).
export function notify(
  title: string,
  type: 'success' | 'error' | 'info' = 'info',
  description?: string,
  action?: { label: string; onClick(): void },
) {
  toaster.create({ title, description, type, action, duration: type === 'error' ? 8000 : 4000 });
}

interface Prefs extends Settings {
  setServer(server: string): void;
  setTheme(theme: Theme): void;
  setLang(lang: Lang): void;
}

const PrefsContext = createContext<Prefs | null>(null);

export function usePrefs(): Prefs {
  const v = useContext(PrefsContext);
  if (!v) throw new Error('usePrefs outside the shell');
  return v;
}

function applyTheme(theme: Theme) {
  const root = document.documentElement;
  root.classList.toggle('dark', theme === 'dark');
  root.classList.toggle('light', theme !== 'dark');
  root.style.colorScheme = theme;
}

function Shell({ initial, children }: { initial: Settings; children: ReactNode }) {
  const [s, setS] = useState<Settings>(initial);

  useEffect(() => onSettingsChanged((changed) => setS((old) => ({ ...old, ...changed }))), []);
  useEffect(() => applyTheme(s.theme), [s.theme]);
  useEffect(() => {
    document.documentElement.lang = s.lang;
  }, [s.lang]);

  const set = useCallback(<K extends keyof Settings>(key: K, value: Settings[K]) => {
    setS((old) => ({ ...old, [key]: value }));
    void saveSetting(key, value);
  }, []);
  const setLang = useCallback((lang: Lang) => set('lang', lang), [set]);
  const prefs = useMemo<Prefs>(
    () => ({
      ...s,
      setServer: (server) => set('server', server),
      setTheme: (theme) => set('theme', theme),
      setLang,
    }),
    [s, set, setLang],
  );

  return (
    <PrefsContext.Provider value={prefs}>
      <I18nProvider lang={s.lang} setLang={setLang}>
        <LiveProvider server={s.server}>{children}</LiveProvider>
      </I18nProvider>
    </PrefsContext.Provider>
  );
}

function AppToaster() {
  return (
    <Portal>
      <Toaster toaster={toaster} insetInline={{ mdDown: '4' }}>
        {(toast) => (
          <Toast.Root width={{ md: 'sm' }}>
            {toast.type === 'loading' ? <Spinner size="sm" /> : <Toast.Indicator />}
            <Stack gap="1" flex="1" maxWidth="100%">
              {toast.title && <Toast.Title>{toast.title}</Toast.Title>}
              {toast.description && <Toast.Description>{toast.description}</Toast.Description>}
            </Stack>
            {toast.action && <Toast.ActionTrigger>{toast.action.label}</Toast.ActionTrigger>}
            <Toast.CloseTrigger />
          </Toast.Root>
        )}
      </Toaster>
    </Portal>
  );
}

// mount loads the settings, then renders page in the shell.
export async function mount(page: ReactNode) {
  const settings = await loadSettings();
  applyTheme(settings.theme);
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <ChakraProvider value={system}>
        <Shell initial={settings}>
          {page}
          <AppToaster />
        </Shell>
      </ChakraProvider>
    </StrictMode>,
  );
}
