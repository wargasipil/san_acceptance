import { Box, Button, CloseButton, Flex, Grid, Text, Textarea } from '@chakra-ui/react';
import { useEffect, useRef, useState } from 'react';
import type { ScenarioRow } from '../gen/san/acceptance/v1/scenario_pb';
import { Outcome, type Result, type Run, Trigger } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { outcomeLabel } from '../lib/format';
import { useApi } from '../lib/live';
import { isExtensionPage } from '../lib/settings';
import { captureTab, requestShots, ShotRefused, type Tab } from '../lib/tabs';
import { Muted, StatusBadge, Tags } from '../ui/components';
import { notify } from '../ui/shell';
import { openPage } from './open';

// MarkCard is the open scenario in the side panel: what to do, Pass / Fail
// / Skip, a note, screenshots of the tab, Save. The first Save of a project
// starts its test session; saving a scenario again in the same session
// replaces its mark (and keeps the screenshots saved before).

interface Shot {
  png: Uint8Array;
  url: string; // an object URL for the thumbnail
}

export function MarkCard({
  row,
  mark,
  projectId,
  sessionId,
  tab,
  onSaved,
  onClose,
}: {
  row: ScenarioRow;
  // The scenario's mark in the open session, with its note and screenshots.
  mark: Result | undefined;
  projectId: bigint;
  sessionId: bigint;
  tab: Tab | undefined;
  onSaved(session: Run | undefined): void;
  onClose(): void;
}) {
  const { t, n } = useT();
  const api = useApi();
  const [outcome, setOutcome] = useState<Outcome>(row.sessionOutcome);
  const [note, setNote] = useState(mark?.note ?? '');
  const [shots, setShots] = useState<Shot[]>([]);
  const [saving, setSaving] = useState(false);
  const [capturing, setCapturing] = useState(false);
  const [refused, setRefused] = useState(false);
  const shotsRef = useRef(shots);
  shotsRef.current = shots;

  // The mark's note arrives after the session's results load.
  const noteTouched = useRef(false);
  useEffect(() => {
    if (!noteTouched.current && mark?.note) setNote(mark.note);
  }, [mark?.note]);
  useEffect(() => () => shotsRef.current.forEach((s) => URL.revokeObjectURL(s.url)), []);

  const addShot = (png: Uint8Array) => {
    const url = URL.createObjectURL(new Blob([png as BlobPart], { type: 'image/png' }));
    setShots((old) => [...old, { png, url }]);
  };

  const capture = async () => {
    setCapturing(true);
    try {
      addShot(await captureTab(tab ?? {}));
      setRefused(false);
      if (!isExtensionPage()) notify(t('panel.shotDev'), 'info');
    } catch (e) {
      if (e instanceof ShotRefused) setRefused(true);
      else notify(t('panel.shotFailed', { error: errorText(e) }), 'error');
    } finally {
      setCapturing(false);
    }
  };

  // Straight from the click: Chrome asks only with a user gesture.
  const allow = () => {
    requestShots().then(
      (granted) => {
        if (granted) void capture();
      },
      (e) => notify(t('panel.shotFailed', { error: errorText(e) }), 'error'),
    );
  };

  const remove = (i: number) => {
    setShots((old) => {
      URL.revokeObjectURL(old[i].url);
      return old.filter((_, j) => j !== i);
    });
  };

  const save = async () => {
    if (outcome === Outcome.UNSPECIFIED) return;
    setSaving(true);
    try {
      let sid = sessionId;
      if (!sid) {
        const started = await api.sessions.startSession({ projectId, trigger: Trigger.SIDE_PANEL });
        sid = started.session!.id;
      }
      const rec = await api.sessions.recordResult({ projectId, sessionId: sid, scenarioId: row.id, outcome, note: note.trim() });
      for (const s of shots) {
        await api.sessions.addScreenshot({ resultId: rec.result!.id, png: s.png });
      }
      shots.forEach((s) => URL.revokeObjectURL(s.url));
      setShots([]);
      notify(t('panel.saved', { id: row.id, outcome: outcomeLabel(t, outcome) }), 'success');
      onSaved(rec.session);
    } catch (e) {
      notify(t('common.failed', { error: errorText(e) }), 'error');
    } finally {
      setSaving(false);
    }
  };

  const pick = (o: Outcome, palette: string, label: string, mark: string, testId: string) => {
    const on = outcome === o;
    return (
      <Button
        size="sm"
        variant={on ? 'solid' : 'outline'}
        colorPalette={palette}
        color={on ? undefined : palette === 'gray' ? 'fg' : `${palette}.fg`}
        onClick={() => setOutcome(o)}
        aria-pressed={on}
        data-testid={testId}
      >
        {mark}
        {label}
      </Button>
    );
  };

  const saved = mark?.screenshots ?? [];
  return (
    <Box
      mx="8px"
      my="6px"
      borderWidth="2px"
      borderColor="fg"
      borderRadius="xl"
      p="12px"
      bg="bg"
      data-testid={`panel-mark-${row.id}`}
    >
      <Flex align="flex-start" gap="8px">
        <Text fontFamily="mono" fontWeight="bold" fontSize="13px" whiteSpace="nowrap">
          {row.id}
        </Text>
        <Text fontWeight="bold" flex="1">
          {row.title}
        </Text>
        <StatusBadge status={row.status} />
        <CloseButton size="2xs" mt="-2px" onClick={onClose} aria-label={t('common.close')} data-testid="mark-close" />
      </Flex>
      <Tags tags={row.tags} mt="6px" />
      <Grid templateColumns="auto 1fr" columnGap="6px" rowGap="2px" mt="8px" fontSize="13px">
        <Muted>{t('scenario.situation')}</Muted>
        <Text>{row.situation || '–'}</Text>
        <Muted>{t('scenario.action')}</Muted>
        <Text>{row.action || '–'}</Text>
        <Muted>{t('panel.expected')}</Muted>
        <Text>{row.expected || '–'}</Text>
      </Grid>
      {row.sessionOutcome !== Outcome.UNSPECIFIED && (
        <Muted display="block" mt="8px" data-testid="panel-marked-as">
          {t('panel.markedAs', { outcome: outcomeLabel(t, row.sessionOutcome) })}
          {saved.length > 0 && ' · ' + n('panel.savedShots', saved.length)}
        </Muted>
      )}
      <Grid templateColumns="1fr 1fr 1fr" gap="6px" mt="10px">
        {pick(Outcome.PASS, 'green', t('panel.pass'), '✓ ', 'mark-pass')}
        {pick(Outcome.FAIL, 'red', t('panel.fail'), '✗ ', 'mark-fail')}
        {pick(Outcome.SKIP, 'gray', t('panel.skip'), '', 'mark-skip')}
      </Grid>
      <Textarea
        mt="8px"
        size="sm"
        rows={2}
        placeholder={t('panel.note')}
        value={note}
        onChange={(e) => {
          noteTouched.current = true;
          setNote(e.target.value);
        }}
        data-testid="mark-note"
      />
      {(shots.length > 0 || saved.length > 0) && (
        <Flex gap="6px" mt="8px" wrap="wrap" data-testid="mark-shots">
          {saved.map((s) => (
            <Thumb key={'s' + s.id} src={api.shotUrl(s.url)} saved />
          ))}
          {shots.map((s, i) => (
            <Thumb key={s.url} src={s.url} onRemove={() => remove(i)} removeLabel={t('panel.removeShot')} />
          ))}
        </Flex>
      )}
      {refused && (
        <Box mt="8px" p="8px" borderRadius="md" bg="orange.subtle" fontSize="12px" data-testid="shot-refused">
          <Text>{t('panel.allowShotsHelp')}</Text>
          <Button size="xs" mt="6px" colorPalette="orange" onClick={allow} data-testid="allow-shots">
            {t('panel.allowShots')}
          </Button>
        </Box>
      )}
      <Flex mt="10px" gap="6px" align="center">
        <Button size="sm" variant="outline" onClick={() => void capture()} loading={capturing} data-testid="mark-screenshot">
          {t('panel.screenshot')}
        </Button>
        <Box flex="1" />
        <Button
          size="sm"
          onClick={() => void save()}
          loading={saving}
          disabled={outcome === Outcome.UNSPECIFIED}
          data-testid="mark-save"
        >
          {t('panel.save')}
        </Button>
      </Flex>
      <Box
        as="button"
        mt="8px"
        fontSize="12px"
        color="blue.fg"
        onClick={() => openPage(`#/p/${projectId}/s/${row.id}`)}
        data-testid="mark-open-full"
      >
        {t('panel.openFull')} ↗
      </Box>
    </Box>
  );
}

function Thumb({ src, saved, onRemove, removeLabel }: { src: string; saved?: boolean; onRemove?(): void; removeLabel?: string }) {
  return (
    <Box
      position="relative"
      w="72px"
      h="46px"
      borderRadius="md"
      overflow="hidden"
      borderWidth="1px"
      borderColor={saved ? 'border' : 'blue.muted'}
      data-shot={saved ? 'saved' : 'new'}
    >
      <img src={src} alt="" style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
      {onRemove && (
        <Box
          as="button"
          position="absolute"
          top="1px"
          right="1px"
          w="16px"
          h="16px"
          lineHeight="14px"
          borderRadius="full"
          bg="blackAlpha.700"
          color="white"
          fontSize="11px"
          onClick={onRemove}
          title={removeLabel}
          aria-label={removeLabel}
          data-testid="shot-remove"
        >
          ×
        </Box>
      )}
    </Box>
  );
}
