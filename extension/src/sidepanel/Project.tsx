import { Badge, Box, Button, Flex, Text } from '@chakra-ui/react';
import { type ReactNode, useEffect, useState } from 'react';
import type { ProjectSummary } from '../gen/san/acceptance/v1/project_pb';
import type { GetRunResponse } from '../gen/san/acceptance/v1/run_pb';
import { type ListScenariosResponse, ResultFilter } from '../gen/san/acceptance/v1/scenario_pb';
import { type Counters, Outcome, type Run, RunKind } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { dateOf, stateLabel, typeLabel } from '../lib/format';
import { projectOf, useApi, useEvents, useLoad, useReloadOn } from '../lib/live';
import type { Tab } from '../lib/tabs';
import { CoveragePills, ErrorBox, Loading, Mono, Muted, OutcomeMark, TagChip, TagColors } from '../ui/components';
import { notify } from '../ui/shell';
import { MarkCard } from './MarkCard';
import { openPage } from './open';

type Filter = 'all' | 'notTested' | 'failing';

// ProjectPanel is the side panel for the project matched to the tab: the
// live run strip, the project line, the test session bar, the filters and
// the scenario rows, one of them open for marking.
export function ProjectPanel({
  summary,
  pattern,
  tab,
  reload,
}: {
  summary: ProjectSummary;
  pattern: string;
  tab: Tab | undefined;
  reload(): void;
}) {
  const { t, tx } = useT();
  const api = useApi();
  const pr = summary.project!;
  const projectId = pr.id;
  const session = summary.activeSession;
  const sessionId = session?.id ?? 0n;
  const [filter, setFilter] = useState<Filter>('all');
  const [tag, setTag] = useState('');
  const [openId, setOpenId] = useState<string>();
  const [ending, setEnding] = useState(false);

  const list = useLoad<ListScenariosResponse>(
    (api) =>
      api.scenarios.listScenarios({
        projectId,
        sessionId,
        tag,
        // Without a session nothing is marked yet: every scenario is "not
        // tested in this session".
        result:
          filter === 'failing'
            ? ResultFilter.FAILING
            : filter === 'notTested' && sessionId
              ? ResultFilter.NOT_TESTED
              : ResultFilter.UNSPECIFIED,
      }),
    [projectId, sessionId, filter, tag],
  );
  const marks = useLoad<GetRunResponse | undefined>(
    async (api) => (sessionId ? await api.runs.getRun({ runId: sessionId }) : undefined),
    [sessionId],
  );
  useReloadOn(
    (ev) =>
      projectOf(ev) === projectId &&
      (ev.event.case === 'scenarioChanged' ||
        ev.event.case === 'manualResult' ||
        ev.event.case === 'projectChanged' ||
        (ev.event.case === 'runFinished' && ev.event.value.run?.kind === RunKind.AUTOMATED)),
    list.reload,
    500,
  );
  useReloadOn(
    (ev) => ev.event.case === 'manualResult' && ev.event.value.result?.runId === sessionId,
    marks.reload,
    300,
  );

  const counts = list.data?.counts;
  const total = counts?.total ?? summary.scenarios;
  const marked = sessionId ? (counts?.marked ?? session?.counters?.done ?? 0) : 0;
  const tagColors = Object.fromEntries((counts?.tags ?? summary.tags).filter((x) => x.color).map((x) => [x.tag, x.color]));

  const end = async () => {
    setEnding(true);
    try {
      const r = await api.sessions.endSession({ sessionId });
      notify(t('panel.ended', { id: String(sessionId), state: stateLabel(t, r.session!.state) }), 'success');
      reload();
    } catch (e) {
      notify(t('common.failed', { error: errorText(e) }), 'error');
    } finally {
      setEnding(false);
    }
  };
  const rows = list.data?.scenarios ?? [];
  const markOf = (id: string) => marks.data?.results.find((r) => r.scenarioId === id);

  return (
    <TagColors.Provider value={tagColors}>
      <RunStrip projectId={projectId} run={summary.activeRun} />
      <Box px="12px" pt="10px" pb="8px" borderBottomWidth="1px" borderColor="border">
        <Flex align="center" gap="6px" data-testid="panel-project">
          <Badge variant="subtle" fontFamily="mono">
            {pr.prefix}
          </Badge>
          <Text fontWeight="bold" truncate>
            {pr.name}
          </Text>
          <Muted ml="auto" truncate>
            {tx('panel.matched', { pattern: <Mono>{pattern.replace(/^https?:\/\//, '')}</Mono> })}
          </Muted>
        </Flex>

        <Flex mt="10px" bg="bg.muted" borderRadius="lg" px="12px" py="8px" align="center" gap="8px" data-testid="session-bar">
          {session ? (
            <>
              <Box flex="1" minW="0">
                <Text fontWeight="bold" data-testid="session-title">
                  {t('panel.session', { id: String(session.id) })}
                </Text>
                <Muted display="block">
                  {t('panel.sessionStarted', {
                    time: dateOf(session.startedAt)?.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) ?? '',
                  })}
                  {session.commit && (
                    <>
                      {' · '}
                      <Mono>{session.commit + (session.dirty ? '+' : '')}</Mono>
                    </>
                  )}
                  {' · '}
                  <span data-testid="session-marked">{t('panel.marked', { n: marked, total })}</span>
                </Muted>
              </Box>
              <Button size="sm" variant="outline" onClick={() => void end()} loading={ending} data-testid="session-end">
                {t('panel.end')}
              </Button>
            </>
          ) : (
            <Box data-testid="session-none">
              <Text fontWeight="semibold">{t('panel.noSession')}</Text>
              <Muted display="block">{t('panel.noSessionHelp')}</Muted>
            </Box>
          )}
        </Flex>

        <Flex mt="8px" gap="6px" wrap="wrap" data-testid="panel-filters">
          <FilterChip on={filter === 'all'} onClick={() => setFilter('all')} testId="filter-all">
            {t('panel.filterAll', { n: total })}
          </FilterChip>
          <FilterChip
            on={filter === 'notTested'}
            onClick={() => setFilter('notTested')}
            testId="filter-not-tested"
            title={t('panel.filterNotTestedTitle')}
          >
            {t('panel.filterNotTested', { n: Math.max(0, total - marked) })}
          </FilterChip>
          <FilterChip on={filter === 'failing'} onClick={() => setFilter('failing')} testId="filter-failing">
            {t('panel.filterFailing', { n: counts?.failing ?? summary.failing })}
          </FilterChip>
        </Flex>
        {(counts?.tags.length ?? 0) > 0 && (
          <Flex mt="8px" gap="6px" wrap="wrap" align="center" data-testid="panel-tags">
            <Muted>{t('tags.label')}</Muted>
            {counts!.tags.map((x) => (
              <TagChip
                key={x.tag}
                tag={x.tag}
                as="button"
                cursor="pointer"
                outline={tag === x.tag ? '2px solid' : undefined}
                outlineColor="fg"
                outlineOffset="1px"
                onClick={() => setTag(tag === x.tag ? '' : x.tag)}
                data-testid={`panel-tag-${x.tag}`}
                aria-pressed={tag === x.tag}
              />
            ))}
          </Flex>
        )}
      </Box>

      <Box data-testid="panel-rows">
        {list.error && (
          <Box p="12px">
            <ErrorBox error={list.error} onRetry={list.reload} />
          </Box>
        )}
        {!list.data && !list.error && <Loading />}
        {list.data && rows.length === 0 && (
          <Muted display="block" p="16px" textAlign="center">
            {total === 0 ? t('panel.emptyProject') : t('panel.noScenarios')}
          </Muted>
        )}
        {rows.map((row) =>
          row.id === openId ? (
            <MarkCard
              key={row.id + ':' + sessionId}
              row={row}
              mark={markOf(row.id)}
              projectId={projectId}
              sessionId={sessionId}
              tab={tab}
              onClose={() => setOpenId(undefined)}
              onSaved={(s: Run | undefined) => {
                setOpenId(undefined);
                if (s && s.id !== sessionId) reload();
                list.reload();
                marks.reload();
              }}
            />
          ) : (
            <Flex
              key={row.id}
              as="button"
              w="100%"
              textAlign="left"
              align="center"
              gap="10px"
              px="12px"
              py="8px"
              borderBottomWidth="1px"
              borderColor="border"
              _hover={{ bg: 'bg.subtle' }}
              onClick={() => setOpenId(row.id)}
              data-testid={`panel-row-${row.id}`}
              data-marked={row.sessionOutcome === Outcome.UNSPECIFIED ? '' : Outcome[row.sessionOutcome].toLowerCase()}
            >
              <Text fontFamily="mono" fontWeight="bold" fontSize="13px" whiteSpace="nowrap">
                {row.id}
              </Text>
              <Box w="12px" textAlign="center" flexShrink={0}>
                {row.sessionOutcome !== Outcome.UNSPECIFIED && <OutcomeMark outcome={row.sessionOutcome} />}
              </Box>
              <Text flex="1" minW="0" fontSize="13px">
                {row.title}
              </Text>
              <CoveragePills coverage={row.coverage} />
            </Flex>
          ),
        )}
      </Box>
    </TagColors.Provider>
  );
}

function FilterChip({
  on,
  onClick,
  testId,
  title,
  children,
}: {
  on: boolean;
  onClick(): void;
  testId: string;
  title?: string;
  children: ReactNode;
}) {
  return (
    <Button
      size="2xs"
      px="8px"
      variant={on ? 'solid' : 'subtle'}
      onClick={onClick}
      aria-pressed={on}
      title={title}
      data-testid={testId}
      fontWeight="semibold"
    >
      {children}
    </Button>
  );
}

// RunStrip shows the project's automated run while it goes, kept live from
// the change feed's counters.
function RunStrip({ projectId, run }: { projectId: bigint; run: Run | undefined }) {
  const { t } = useT();
  const [counters, setCounters] = useState<Counters | undefined>(run?.counters);
  useEffect(() => setCounters(run?.counters), [run]);
  useEvents((ev) => {
    if (!run || projectOf(ev) !== projectId) return;
    switch (ev.event.case) {
      case 'testStarted':
      case 'testEnded':
        if (ev.event.value.runId === run.id && ev.event.value.counters) setCounters(ev.event.value.counters);
        return;
      case 'testFinished':
        if (ev.event.value.result?.runId === run.id && ev.event.value.counters) setCounters(ev.event.value.counters);
        return;
      case 'runUpdated':
        if (ev.event.value.run?.id === run.id) setCounters(ev.event.value.run.counters);
        return;
    }
  });
  if (!run) return null;
  const c = counters;
  return (
    <Flex
      px="12px"
      py="8px"
      bg="blue.subtle"
      borderBottomWidth="1px"
      borderColor="blue.muted"
      align="center"
      gap="6px"
      fontSize="13px"
      data-testid="run-strip"
    >
      <Text as="span" color="blue.fg">
        ●
      </Text>
      <Text fontWeight="bold" whiteSpace="nowrap">
        {t('panel.running', {
          types: run.types.map((ty) => typeLabel(t, ty)).join(' + '),
          done: c?.done ?? 0,
          total: c?.total ?? 0,
        })}
      </Text>
      {(c?.failed ?? 0) > 0 && (
        <Text as="span" color="red.fg" fontWeight="semibold" whiteSpace="nowrap">
          · {t('panel.runFails', { n: c!.failed })}
        </Text>
      )}
      {(c?.pending ?? 0) > 0 && <Muted whiteSpace="nowrap">· {t('panel.runPending', { n: c!.pending })}</Muted>}
      <Box flex="1" />
      <Box as="button" color="blue.fg" whiteSpace="nowrap" onClick={() => openPage(`#/p/${projectId}/runs/${run.id}`)} data-testid="run-strip-open">
        {t('project.openRun')} ↗
      </Box>
    </Flex>
  );
}
