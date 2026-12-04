import { Box, Button, Field, Flex, Group, HStack, Input, Popover, Portal, Text } from '@chakra-ui/react';
import { useEffect, useState } from 'react';
import { useT } from '../i18n';
import { hostOf } from '../lib/api';
import { useConn } from '../lib/live';
import { normalizeServer } from '../lib/settings';
import { ConnDot } from './components';
import { usePrefs } from './shell';

// The connection status, server address, language and theme controls,
// shared by the full page's sidebar and the side panel.

// ConnectionStatus shows Connected / Connecting / Disconnected, retrying
// with the server address; clicking the address edits it (saved in
// chrome.storage.local, or localStorage outside the extension).
export function ConnectionStatus({ compact }: { compact?: boolean }) {
  const { t } = useT();
  const conn = useConn();
  const prefs = usePrefs();
  const [now, setNow] = useState(Date.now());
  const [open, setOpen] = useState(false);
  const [text, setText] = useState(prefs.server);
  const [invalid, setInvalid] = useState(false);

  // The retry countdown ticks only while disconnected (no call is made).
  useEffect(() => {
    if (conn.state !== 'disconnected') return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [conn.state]);

  const label =
    conn.state === 'connected'
      ? t('conn.connected')
      : conn.state === 'connecting'
        ? t('conn.connecting')
        : conn.retryAt > now + 500
          ? t('conn.retryIn', { s: Math.ceil((conn.retryAt - now) / 1000) })
          : t('conn.disconnected');

  const save = () => {
    const s = normalizeServer(text);
    if (!s) {
      setInvalid(true);
      return;
    }
    prefs.setServer(s);
    setOpen(false);
  };

  return (
    <Popover.Root
      open={open}
      onOpenChange={(e) => {
        setOpen(e.open);
        if (e.open) {
          setText(prefs.server);
          setInvalid(false);
        }
      }}
      positioning={{ placement: compact ? 'bottom-end' : 'top-start' }}
    >
      <Popover.Trigger asChild>
        <Box
          as="button"
          display="flex"
          alignItems="center"
          gap="6px"
          textAlign="left"
          fontSize="12px"
          color="fg.muted"
          title={conn.state === 'disconnected' ? `${t('conn.editServer')} · ${conn.error}` : t('conn.editServer')}
          data-testid="conn-status"
          data-state={conn.state}
          _hover={{ color: 'fg' }}
          minW="0"
        >
          <ConnDot conn={conn} />
          {!compact && (
            <Text as="span" truncate>
              {label} · <Text as="span" fontFamily="mono" fontSize="12px">{hostOf(prefs.server)}</Text>
            </Text>
          )}
        </Box>
      </Popover.Trigger>
      <Portal>
        <Popover.Positioner>
          <Popover.Content width="320px">
            <Popover.Arrow />
            <Popover.Body>
              {compact && (
                <Text fontSize="12px" mb="2" color="fg.muted">
                  {label}
                </Text>
              )}
              <Field.Root invalid={invalid}>
                <Field.Label>{t('conn.server')}</Field.Label>
                <Input
                  size="sm"
                  fontFamily="mono"
                  value={text}
                  onChange={(e) => {
                    setText(e.target.value);
                    setInvalid(false);
                  }}
                  onKeyDown={(e) => e.key === 'Enter' && save()}
                  data-testid="server-input"
                />
                {invalid ? <Field.ErrorText>{t('conn.serverInvalid')}</Field.ErrorText> : <Field.HelperText>{t('conn.serverHelp')}</Field.HelperText>}
              </Field.Root>
              <HStack justify="flex-end" mt="3">
                <Button size="xs" variant="outline" onClick={() => setOpen(false)}>
                  {t('common.cancel')}
                </Button>
                <Button size="xs" onClick={save} data-testid="server-save">
                  {t('common.save')}
                </Button>
              </HStack>
            </Popover.Body>
          </Popover.Content>
        </Popover.Positioner>
      </Portal>
    </Popover.Root>
  );
}

// Toggle is the mockups' two-button switch (EN | ID, Light | Dark).
function Toggle<V extends string>({
  value,
  options,
  onChange,
  testId,
}: {
  value: V;
  options: { value: V; label: string }[];
  onChange(v: V): void;
  testId: string;
}) {
  return (
    <Group attached data-testid={testId}>
      {options.map((o) => (
        <Button
          key={o.value}
          size="2xs"
          px="2"
          variant={o.value === value ? 'solid' : 'outline'}
          onClick={() => onChange(o.value)}
          aria-pressed={o.value === value}
          data-value={o.value}
        >
          {o.label}
        </Button>
      ))}
    </Group>
  );
}

export function LangSwitch() {
  const { lang, setLang } = useT();
  return (
    <Toggle
      testId="lang-switch"
      value={lang}
      onChange={setLang}
      options={[
        { value: 'en', label: 'EN' },
        { value: 'id', label: 'ID' },
      ]}
    />
  );
}

export function ThemeSwitch({ short }: { short?: boolean }) {
  const { t } = useT();
  const { theme, setTheme } = usePrefs();
  return (
    <Toggle
      testId="theme-switch"
      value={theme}
      onChange={setTheme}
      options={[
        { value: 'light', label: short ? '☀' : `☀ ${t('theme.light')}` },
        { value: 'dark', label: short ? '☾' : `☾ ${t('theme.dark')}` },
      ]}
    />
  );
}

// PrefsFooter is the sidebar's foot: connection, language, theme.
export function PrefsFooter() {
  const { t } = useT();
  return (
    <Flex direction="column" gap="2" fontSize="12px" color="fg.muted">
      <ConnectionStatus />
      <Flex justify="space-between" align="center">
        {t('pref.language')} <LangSwitch />
      </Flex>
      <Flex justify="space-between" align="center">
        {t('pref.theme')} <ThemeSwitch />
      </Flex>
    </Flex>
  );
}

