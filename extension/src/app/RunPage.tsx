import { Box, Button, Flex, Grid, Heading, Table, Text } from '@chakra-ui/react';
import { Fragment, useEffect, useMemo, useRef, useState } from 'react';
import type { GetRunResponse } from '../gen/san/acceptance/v1/run_pb';
import { type Counters, Outcome, type Result, type Run, RunKind, RunState, TestType } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { clock, dateOf, failed, seconds, triggerLabel, typeLabel } from '../lib/format';
import { useApi, useEvents, useLoad, useOutputRun } from '../lib/live';
import { Bar, Empty, ErrorBox, Loading, Mono, Muted, OutcomeMark, Pre, RunStateBadge, Section, Stat, TypeChip, WarnBadge } from '../ui/components';
import { notify } from '../ui/shell';
import { Crumb, ProjectTabs, useProject } from './ProjectPage';
import { href } from './route';
import { SelectionText } from './RunsTab';

// A run's page. While the run goes it is live: the counters, the progress
// bar and the rows follow the change feed (TestStarted / TestFinished /
// TestEnded / RunUpdated / RunFinished), and the output streams through the
// page's Watch with output_run_id. Stop kills the run's process tree.

const maxLines = 5000;

interface State {
  run: Run;
  results: Result[];
  live: Result[];
  output: string[];
  titles: Map<string, string>;
}

const sameTest = (a: { type: TestType; packageName: string; testName: string }, b: typeof a) =>
  a.type === b.type && a.packageName === b.packageName && a.testName === b.testName;

export function RunPage({ runId }: { runId: bigint }) {
  const { t, tx } = useT();
  const api = useApi();
  const { projectId } = useProject();
  const loaded = useLoad<GetRunResponse>((api) => api.runs.getRun({ runId }), [runId]);
  const [st, setSt] = useState<State>();
  const [now, setNow] = useState(Date.now());
  const [stopping, setStopping] = useState(false);
  const reloadTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // IDs whose title we already reloaded for (a test named with an ID that
  // has no scenario file never gets one).
  const askedTitles = useRef(new Set<string>());
  // The first output batch after a GetRun answer may repeat that answer's
  // last lines.
  const freshOutput = useRef(false);

  // Take every GetRun answer as the truth; keep the streamed output when the
  // answer has none (GetRun only carries output while the run goes).
  useEffect(() => {
    const d = loaded.data;
    if (!d?.run) return;
    freshOutput.current = d.output.length > 0;
    setSt((old) => ({
      run: d.run!,
      results: d.results,
      live: d.live,
      output: d.output.length > 0 || !old || old.run.id !== d.run!.id ? d.output : old.output,
      titles: new Map(d.scenarios.map((s) => [s.id, s.title])),
    }));
  }, [loaded.data]);

  const running = st?.run.state === RunState.RUNNING;
  useOutputRun(runId, running && st?.run.kind === RunKind.AUTOMATED);

  // The elapsed clock ticks locally while the run goes (no call is made).
  useEffect(() => {
    if (!running) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [running]);
  useEffect(() => () => clearTimeout(reloadTimer.current), []);

  const reloadSoon = () => {
    if (reloadTimer.current !== undefined) return;
    reloadTimer.current = setTimeout(() => {
      reloadTimer.current = undefined;
      loaded.reload();
    }, 300);
  };

  const askTitle = (s: State, id: string) => {
    if (!id || s.titles.has(id) || askedTitles.current.has(id)) return;
    askedTitles.current.add(id);
    reloadSoon();
  };

  useEvents((ev) => {
    const withCounters = (s: State, c: Counters | undefined): State => (c ? { ...s, run: { ...s.run, counters: c } as Run } : s);
    switch (ev.event.case) {
      case 'testStarted': {
        const e = ev.event.value;
        if (e.runId !== runId) return;
        setSt((s) => {
          if (!s) return s;
          // A test known to have subtests (from the last complete run) is a
          // parent from its start: no row of its own, so rows stay put.
          if (e.parent) return withCounters({ ...s, live: s.live.filter((l) => !sameTest(l, e)) }, e.counters);
          // A test whose subtest starts is a parent: it never counts as
          // running (the server leaves it out of live and counters too).
          const live = s.live.filter(
            (l) =>
              !(l.type === e.type && l.packageName === e.packageName && e.testName.startsWith(l.testName + '/')),
          );
          const i = live.findIndex((l) => sameTest(l, e));
          if (i >= 0) live[i] = { ...live[i], outcome: Outcome.RUNNING } as Result;
          else
            live.push({
              $typeName: 'san.acceptance.v1.Result',
              id: 0n,
              runId,
              type: e.type,
              packageName: e.packageName,
              testName: e.testName,
              scenarioId: e.scenarioId,
              outcome: Outcome.RUNNING,
              durationMs: 0n,
              output: '',
              note: '',
              screenshots: [],
            });
          askTitle(s, e.scenarioId);
          return withCounters({ ...s, live }, e.counters);
        });
        return;
      }
      case 'testFinished': {
        const e = ev.event.value;
        const r = e.result;
        if (!r || r.runId !== runId) return;
        setSt((s) => {
          if (!s) return s;
          const live = s.live.filter((l) => !sameTest(l, r));
          const results = s.results.some((x) => x.id === r.id) ? s.results.map((x) => (x.id === r.id ? r : x)) : [...s.results, r];
          askTitle(s, r.scenarioId);
          return withCounters({ ...s, live, results }, e.counters);
        });
        return;
      }
      case 'testEnded': {
        const e = ev.event.value;
        if (e.runId !== runId) return;
        setSt((s) => (s ? withCounters({ ...s, live: s.live.filter((l) => !sameTest(l, e)) }, e.counters) : s));
        return;
      }
      case 'manualResult': {
        const r = ev.event.value.result;
        if (r?.runId === runId) reloadSoon();
        return;
      }
      case 'runUpdated': {
        const run = ev.event.value.run;
        if (run?.id !== runId) return;
        setSt((s) => (s ? { ...s, run } : s));
        reloadSoon();
        return;
      }
      case 'runFinished': {
        const run = ev.event.value.run;
        if (run?.id !== runId) return;
        setSt((s) => (s ? { ...s, run, live: [] } : s));
        reloadSoon();
        return;
      }
      case 'output': {
        const e = ev.event.value;
        if (e.runId !== runId) return;
        const dedupe = freshOutput.current;
        freshOutput.current = false;
        setSt((s) => {
          if (!s) return s;
          const output = [...s.output, ...(dedupe ? e.lines.slice(overlap(s.output, e.lines)) : e.lines)];
          return { ...s, output: output.length > maxLines ? output.slice(output.length - maxLines) : output };
        });
        return;
      }
    }
  });

  if (!st) {
    return (
      <Box px="28px" py="20px">
        {loaded.error ? <ErrorBox error={loaded.error} onRetry={loaded.reload} /> : <Loading />}
      </Box>
    );
  }
  if (st.run.projectId !== projectId) {
    return (
      <Box px="28px" py="20px">
        <Muted>{t('runPage.notFound', { id: String(runId) })}</Muted>
      </Box>
    );
  }

  const { run } = st;
  const manual = run.kind === RunKind.MANUAL;
  const c = run.counters;
  const started = dateOf(run.startedAt);
  const finished = dateOf(run.finishedAt);
  const elapsed = started ? clock((finished?.getTime() ?? now) - started.getTime()) : '';

  const stop = async () => {
    setStopping(true);
    try {
      await api.runs.stopRun({ runId });
      notify(t('runPage.stopped', { id: String(runId) }), 'info');
    } catch (e) {
      notify(t('common.failed', { error: errorText(e) }), 'error');
    } finally {
      setStopping(false);
    }
  };

  return (
    <>
      <Box px="28px" pt="18px" borderBottomWidth="1px" borderColor="border">
        <Crumb>
          {' / '}
          <a href={href.project(projectId, 'runs')}>{t('project.runs')}</a>
        </Crumb>
        <Flex align="center" gap="10px">
          <Heading size="xl" fontWeight="bold" data-testid="run-title">
            {manual ? t('runs.session', { id: String(run.id) }) : t('runs.runN', { id: String(run.id) })}
          </Heading>
          <span data-testid="run-state" data-state={RunState[run.state]}>
            <RunStateBadge run={run} extra={elapsed ? ` ${elapsed}` : ''} />
          </span>
          <Box flex="1" />
          {running && (
            <Button size="sm" colorPalette="red" onClick={stop} loading={stopping} data-testid="stop-run">
              ■ {manual ? t('runPage.endSession') : t('runPage.stop')}
            </Button>
          )}
        </Flex>
        <Flex mt="6px" gap="1" align="center" wrap="wrap" fontSize="12px" color="fg.muted">
          {manual ? t('runs.manual') : run.types.map((ty) => typeLabel(t, ty)).join(' + ')}
          {' · '}
          <SelectionText run={run} />
          {' · '}
          {run.commit ? (
            <>
              {tx('runPage.commit', { sha: <Mono>{run.commit}</Mono> })}
              {run.dirty && ` ${t('runPage.dirty')}`}
            </>
          ) : (
            t('runPage.noGit')
          )}
          {' · '}
          {t('runPage.startedBy', { who: triggerLabel(t, run.trigger) })}
        </Flex>
        {run.message && (
          <Text mt="6px" fontSize="13px" color={run.state === RunState.ERROR ? 'red.fg' : 'fg.muted'}>
            {run.message}
          </Text>
        )}
        <ProjectTabs tab="runs" />
      </Box>
      <Box px="28px" py="20px">
        {c && (
          <>
            <Flex gap="12px" mb="16px" wrap="wrap" data-testid="run-counters">
              <Stat minW="120px" value={c.running} label={`● ${t('runPage.counter.running')}`} color="blue.fg" data-counter="running" />
              <Stat minW="120px" value={c.passed} label={`✓ ${t('runPage.counter.passed')}`} color="green.fg" data-counter="passed" />
              <Stat minW="120px" value={c.failed} label={`✗ ${t('runPage.counter.failed')}`} color="red.fg" data-counter="failed" />
              {c.skipped > 0 && <Stat minW="120px" value={c.skipped} label={`– ${t('runPage.counter.skipped')}`} color="fg.muted" />}
              <Stat minW="120px" value={c.pending} label={t('runPage.counter.pending')} color="fg.muted" data-counter="pending" />
              <Stat minW="120px" value={`${c.done}/${c.total}`} label={t('runPage.counter.done')} data-counter="done" />
            </Flex>
            <Box mb="18px" data-testid="run-progress">
              <Bar
                h="10px"
                parts={[
                  { key: 'passed', value: c.passed, color: '#22c55e' },
                  { key: 'failed', value: c.failed, color: '#ef4444' },
                  { key: 'skipped', value: c.skipped, color: '#a1a1aa' },
                  { key: 'running', value: c.running, color: '#93c5fd' },
                  { key: 'pending', value: c.pending, color: 'transparent' },
                ]}
              />
            </Box>
          </>
        )}
        <Grid templateColumns={{ base: '1fr', xl: '1.6fr 1fr' }} gap="22px">
          <Box minW="0">
            <ScenarioRows st={st} manual={manual} />
            <OtherTests st={st} />
          </Box>
          <Box minW="0">
            <OutputPanel st={st} running={running} manual={manual} />
          </Box>
        </Grid>
      </Box>
    </>
  );
}

// overlap is how many first lines of next repeat the last lines of have.
function overlap(have: string[], next: string[]): number {
  for (let k = Math.min(have.length, next.length); k > 0; k--) {
    let same = true;
    for (let i = 0; i < k && same; i++) same = have[have.length - k + i] === next[i];
    if (same) return k;
  }
  return 0;
}

// ---- rows per scenario and type ------------------------------------------------------

interface Row {
  key: string;
  scenarioId: string;
  type: TestType;
  outcome: Outcome;
  ms: number;
  tests: Result[];
}

function rank(o: Outcome): number {
  return o === Outcome.RUNNING ? 1 : o === Outcome.PENDING ? 2 : 0;
}

function groupRows(st: State): Row[] {
  const rows = new Map<string, Row>();
  for (const r of [...st.results, ...st.live]) {
    if (!r.scenarioId) continue;
    const key = `${r.scenarioId}/${r.type}`;
    let row = rows.get(key);
    if (!row) {
      row = { key, scenarioId: r.scenarioId, type: r.type, outcome: Outcome.UNSPECIFIED, ms: 0, tests: [] };
      rows.set(key, row);
    }
    row.tests.push(r);
    row.ms += Number(r.durationMs);
  }
  for (const row of rows.values()) {
    const os = row.tests.map((x) => x.outcome);
    const done = os.filter((o) => o !== Outcome.RUNNING && o !== Outcome.PENDING);
    if (os.some(failed)) row.outcome = Outcome.FAIL;
    else if (os.includes(Outcome.RUNNING) || (done.length > 0 && os.includes(Outcome.PENDING))) row.outcome = Outcome.RUNNING;
    else if (os.includes(Outcome.PENDING)) row.outcome = Outcome.PENDING;
    else if (os.includes(Outcome.PASS)) row.outcome = Outcome.PASS;
    else row.outcome = Outcome.SKIP;
  }
  return [...rows.values()].sort((a, b) => rank(a.outcome) - rank(b.outcome));
}

function ScenarioRows({ st, manual }: { st: State; manual: boolean }) {
  const { t } = useT();
  const api = useApi();
  const { projectId } = useProject();
  const rows = useMemo(() => groupRows(st), [st]);
  const [open, setOpen] = useState<Set<string>>(new Set());
  const toggle = (k: string) =>
    setOpen((s) => {
      const n = new Set(s);
      if (n.has(k)) n.delete(k);
      else n.add(k);
      return n;
    });

  return (
    <Box>
      <Section>{t('runPage.scenarios')}</Section>
      {rows.length === 0 ? (
        <Empty>{t('runPage.noResults')}</Empty>
      ) : (
        <Table.Root size="sm" interactive data-testid="run-rows">
          <Table.Header>
            <Table.Row>
              <Table.ColumnHeader w="76px">{t('table.id')}</Table.ColumnHeader>
              <Table.ColumnHeader>{t('table.scenario')}</Table.ColumnHeader>
              <Table.ColumnHeader w="100px">{t('runPage.type')}</Table.ColumnHeader>
              <Table.ColumnHeader w="100px">{t('runPage.result')}</Table.ColumnHeader>
              <Table.ColumnHeader w="56px">{t('runPage.time')}</Table.ColumnHeader>
            </Table.Row>
          </Table.Header>
          <Table.Body>
            {rows.map((row) => {
              const bad = row.outcome === Outcome.FAIL;
              const expanded = open.has(row.key);
              return (
                <Fragment key={row.key}>
                  <Table.Row
                    cursor="pointer"
                    bg={bad ? { base: 'red.50', _dark: 'red.950' } : undefined}
                    onClick={() => toggle(row.key)}
                    data-testid={`run-row-${row.scenarioId}-${row.type}`}
                    data-outcome={Outcome[row.outcome]}
                  >
                    <Table.Cell>
                      <a href={href.scenario(projectId, row.scenarioId)} onClick={(e) => e.stopPropagation()}>
                        <Mono fontWeight="bold">{row.scenarioId}</Mono>
                      </a>
                    </Table.Cell>
                    <Table.Cell>
                      {st.titles.get(row.scenarioId) ?? (
                        <WarnBadge>{t('runPage.noScenarioFile')}</WarnBadge>
                      )}
                    </Table.Cell>
                    <Table.Cell>
                      <TypeChip type={row.type} />
                    </Table.Cell>
                    <Table.Cell>
                      <OutcomeMark outcome={row.outcome} withLabel />
                    </Table.Cell>
                    <Table.Cell color="fg.muted" fontSize="12px">
                      {seconds(row.ms)}
                    </Table.Cell>
                  </Table.Row>
                  {expanded && (
                    <Table.Row>
                      <Table.Cell colSpan={5} bg="bg.subtle">
                        {row.tests.map((x, i) => (
                          <Box key={i} py="1">
                            <Flex gap="2" align="center">
                              <OutcomeMark outcome={x.outcome} />
                              <Mono>{manual ? x.note || x.testName : x.testName}</Mono>
                              <Muted>{x.packageName}</Muted>
                              <Muted ml="auto">{seconds(x.durationMs)}</Muted>
                            </Flex>
                            {x.output && (
                              <Pre mt="1" maxH="240px">
                                {x.output}
                              </Pre>
                            )}
                            {x.screenshots.length > 0 && (
                              <Flex gap="2" mt="1">
                                {x.screenshots.map((s) => (
                                  <a key={String(s.id)} href={api.shotUrl(s.url)} target="_blank" rel="noreferrer">
                                    <img src={api.shotUrl(s.url)} alt="" style={{ width: 120, height: 76, objectFit: 'cover', borderRadius: 6 }} />
                                  </a>
                                ))}
                              </Flex>
                            )}
                          </Box>
                        ))}
                      </Table.Cell>
                    </Table.Row>
                  )}
                </Fragment>
              );
            })}
          </Table.Body>
        </Table.Root>
      )}
    </Box>
  );
}

function OtherTests({ st }: { st: State }) {
  const { t } = useT();
  const other = [...st.results, ...st.live.filter((l) => l.outcome === Outcome.RUNNING)].filter((r) => !r.scenarioId);
  if (other.length === 0) return null;
  const nFailed = other.filter((r) => failed(r.outcome)).length;
  return (
    <Box mt="16px">
      <Section>
        {t('runPage.otherTests')}
        {nFailed > 0 && ` · ${t('runPage.otherFailed', { n: nFailed })}`}
      </Section>
      <Table.Root size="sm" data-testid="other-tests">
        <Table.Header>
          <Table.Row>
            <Table.ColumnHeader w="30px" />
            <Table.ColumnHeader>{t('runPage.test')}</Table.ColumnHeader>
            <Table.ColumnHeader w="100px">{t('runPage.type')}</Table.ColumnHeader>
            <Table.ColumnHeader w="56px">{t('runPage.time')}</Table.ColumnHeader>
          </Table.Row>
        </Table.Header>
        <Table.Body>
          {other.map((r, i) => (
            <Table.Row key={r.id ? String(r.id) : `l${i}`} bg={failed(r.outcome) ? { base: 'red.50', _dark: 'red.950' } : undefined}>
              <Table.Cell>
                <OutcomeMark outcome={r.outcome} />
              </Table.Cell>
              <Table.Cell>
                <Mono fontSize="12px">{r.testName}</Mono> <Muted>{r.packageName}</Muted>
              </Table.Cell>
              <Table.Cell>
                <TypeChip type={r.type} />
              </Table.Cell>
              <Table.Cell color="fg.muted" fontSize="12px">
                {seconds(r.durationMs)}
              </Table.Cell>
            </Table.Row>
          ))}
        </Table.Body>
      </Table.Root>
    </Box>
  );
}

// ---- output -------------------------------------------------------------------

function OutputPanel({ st, running, manual }: { st: State; running: boolean; manual: boolean }) {
  const { t } = useT();
  const ref = useRef<HTMLPreElement>(null);
  const stick = useRef(true);

  useEffect(() => {
    const el = ref.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [st.output.length]);

  if (manual) return null;
  const failures = st.results.filter((r) => failed(r.outcome) && r.output);
  return (
    <Box>
      {(running || st.output.length > 0) && (
        <>
          <Section>{running ? t('runPage.outputLive') : t('runPage.output')}</Section>
          <Box
            as="pre"
            ref={ref}
            m="0"
            bg="#18181b"
            color="#e4e4e7"
            borderRadius="lg"
            px="14px"
            py="12px"
            fontFamily="mono"
            fontSize="11px"
            lineHeight="1.5"
            overflow="auto"
            whiteSpace="pre-wrap"
            wordBreak="break-word"
            h="560px"
            data-testid="run-output"
            onScroll={(e) => {
              const el = e.currentTarget;
              stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
            }}
          >
            {st.output.length === 0 ? t('runPage.noOutput') : st.output.join('\n')}
            {running && (
              <Text as="span" color="#60a5fa">
                {'\n'}▍
              </Text>
            )}
          </Box>
        </>
      )}
      {!running && (
        <Box mt={st.output.length > 0 ? '16px' : 0}>
          <Section>{t('runPage.failures')}</Section>
          {failures.length === 0 ? (
            <Muted>{t('runPage.noFailures')}</Muted>
          ) : (
            failures.map((r) => (
              <Box key={String(r.id)} mb="3">
                <Flex gap="2" align="center" mb="1">
                  <TypeChip type={r.type} />
                  <Mono fontSize="12px">{r.testName}</Mono>
                </Flex>
                <Pre maxH="300px">{r.output}</Pre>
              </Box>
            ))
          )}
        </Box>
      )}
    </Box>
  );
}
