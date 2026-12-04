import { Box, Button, Flex, Table, Text } from '@chakra-ui/react';
import { type ReactNode, useState } from 'react';
import type { ListRunsResponse } from '../gen/san/acceptance/v1/run_pb';
import { type Counters, type Run, RunKind, RunState } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { ago, clock, dateOf, fullTime, triggerLabel, typeLabel } from '../lib/format';
import { projectOf, useApi, useEvents, useLoad, useReloadOn } from '../lib/live';
import { Empty, ErrorBox, Loading, Mono, Muted, RunStateBadge, TagChip } from '../ui/components';
import { notify } from '../ui/shell';
import { useProject } from './ProjectPage';
import { go, href } from './route';

const pageSize = 50;

// The Runs tab: the project's runs (automated and manual sessions), newest
// first; a running run's counters move with the change feed.
export function RunsTab() {
  const { t } = useT();
  const api = useApi();
  const { projectId } = useProject();
  const [older, setOlder] = useState<Run[]>([]);
  const [more, setMore] = useState(true);
  const list = useLoad<ListRunsResponse>((api) => api.runs.listRuns({ projectId, limit: pageSize }), [projectId]);

  useReloadOn(
    (ev) =>
      projectOf(ev) === projectId &&
      (ev.event.case === 'runStarted' || ev.event.case === 'runFinished' || ev.event.case === 'runUpdated' || ev.event.case === 'manualResult'),
    list.reload,
    300,
  );

  // Counters of a running run, straight from the test events.
  useEvents((ev) => {
    let runId = 0n;
    let counters: Counters | undefined;
    switch (ev.event.case) {
      case 'testStarted':
      case 'testEnded':
        runId = ev.event.value.runId;
        counters = ev.event.value.counters;
        break;
      case 'testFinished':
        runId = ev.event.value.result?.runId ?? 0n;
        counters = ev.event.value.counters;
        break;
      default:
        return;
    }
    if (!counters || projectOf(ev) !== projectId) return;
    list.setData((old) =>
      old ? ({ ...old, runs: old.runs.map((r) => (r.id === runId ? ({ ...r, counters } as Run) : r)) } as ListRunsResponse) : old,
    );
  });

  const runs = [...(list.data?.runs ?? []), ...older.filter((o) => !list.data?.runs.some((r) => r.id === o.id))];

  const loadOlder = async () => {
    const last = runs[runs.length - 1];
    if (!last) return;
    try {
      const res = await api.runs.listRuns({ projectId, limit: pageSize, beforeId: last.id });
      setOlder((o) => [...o, ...res.runs]);
      if (res.runs.length < pageSize) setMore(false);
    } catch (e) {
      notify(t('common.failed', { error: errorText(e) }), 'error');
    }
  };

  if (list.error) return <ErrorBox error={list.error} onRetry={list.reload} />;
  if (!list.data) return <Loading />;
  if (runs.length === 0) return <Empty>{t('runs.empty')}</Empty>;

  return (
    <Box>
      <Table.Root size="sm" interactive data-testid="runs-table">
        <Table.Header>
          <Table.Row>
            <Table.ColumnHeader w="120px">{t('runs.run')}</Table.ColumnHeader>
            <Table.ColumnHeader w="110px">{t('runs.state')}</Table.ColumnHeader>
            <Table.ColumnHeader>{t('runs.types')}</Table.ColumnHeader>
            <Table.ColumnHeader>{t('runs.selection')}</Table.ColumnHeader>
            <Table.ColumnHeader>{t('runs.trigger')}</Table.ColumnHeader>
            <Table.ColumnHeader>{t('runs.commit')}</Table.ColumnHeader>
            <Table.ColumnHeader>{t('runs.started')}</Table.ColumnHeader>
            <Table.ColumnHeader>{t('runs.duration')}</Table.ColumnHeader>
            <Table.ColumnHeader>{t('runs.results')}</Table.ColumnHeader>
          </Table.Row>
        </Table.Header>
        <Table.Body>
          {runs.map((r) => (
            <Table.Row
              key={String(r.id)}
              cursor="pointer"
              onClick={() => go(href.run(projectId, r.id))}
              data-testid={`run-row-${r.id}`}
            >
              <Table.Cell>
                <a href={href.run(projectId, r.id)} onClick={(e) => e.stopPropagation()}>
                  <Text as="span" fontWeight="semibold">
                    {r.kind === RunKind.MANUAL ? t('runs.session', { id: String(r.id) }) : t('runs.runN', { id: String(r.id) })}
                  </Text>
                </a>
              </Table.Cell>
              <Table.Cell>
                <RunStateBadge run={r} />
              </Table.Cell>
              <Table.Cell>
                {r.kind === RunKind.MANUAL ? t('runs.manual') : r.types.map((ty) => typeLabel(t, ty)).join(' + ')}
              </Table.Cell>
              <Table.Cell>
                <SelectionText run={r} />
              </Table.Cell>
              <Table.Cell>{triggerLabel(t, r.trigger)}</Table.Cell>
              <Table.Cell>
                {r.commit ? <Mono>{r.commit}</Mono> : <Muted>{t('runPage.noGit')}</Muted>}
                {r.dirty && (
                  <Muted title={t('runPage.dirty')}> *</Muted>
                )}
              </Table.Cell>
              <Table.Cell title={fullTime(r.startedAt)} whiteSpace="nowrap">
                {ago(t, r.startedAt)}
              </Table.Cell>
              <Table.Cell whiteSpace="nowrap">{duration(r)}</Table.Cell>
              <Table.Cell whiteSpace="nowrap">
                <CountersText c={r.counters} />
              </Table.Cell>
            </Table.Row>
          ))}
        </Table.Body>
      </Table.Root>
      {more && list.data.runs.length >= pageSize && (
        <Flex justify="center" mt="3">
          <Button size="sm" variant="outline" onClick={loadOlder}>
            {t('common.loadOlder')}
          </Button>
        </Flex>
      )}
    </Box>
  );
}

export function duration(r: Run, now = Date.now()): string {
  const s = dateOf(r.startedAt);
  if (!s) return '';
  const f = dateOf(r.finishedAt);
  if (!f && r.state !== RunState.RUNNING) return '';
  return clock((f?.getTime() ?? now) - s.getTime());
}

export function SelectionText({ run }: { run: Run }) {
  const { t } = useT();
  const sel = run.selection;
  if (run.kind === RunKind.MANUAL) return <Muted>–</Muted>;
  const parts: ReactNode[] = [];
  if (sel?.tag) parts.push(<TagChip key="tag" tag={sel.tag} />);
  if (sel?.scenarioIds.length) parts.push(<Mono key="ids">{sel.scenarioIds.join(', ')}</Mono>);
  if (sel?.onlyFailing) parts.push(<span key="f">{t('selection.onlyFailing')}</span>);
  if (parts.length === 0) return <Muted>{t('selection.all')}</Muted>;
  return (
    <Flex gap="1" align="center" wrap="wrap">
      {parts}
    </Flex>
  );
}

export function CountersText({ c }: { c?: Counters }) {
  if (!c) return null;
  return (
    <Flex gap="2" fontSize="13px">
      <Text as="span" color="green.fg" fontWeight="semibold">
        ✓ {c.passed}
      </Text>
      <Text as="span" color={c.failed > 0 ? 'red.fg' : 'fg.subtle'} fontWeight="semibold">
        ✗ {c.failed}
      </Text>
      {c.skipped > 0 && (
        <Text as="span" color="fg.muted">
          – {c.skipped}
        </Text>
      )}
      {(c.running > 0 || c.pending > 0) && (
        <Text as="span" color="blue.fg">
          {c.done}/{c.total}
        </Text>
      )}
    </Flex>
  );
}
