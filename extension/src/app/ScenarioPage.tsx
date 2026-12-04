import { Box, Button, Dialog, Flex, Grid, Heading, Menu, Portal, SimpleGrid, Table, Text, Textarea } from '@chakra-ui/react';
import { useState } from 'react';
import type { GetScenarioResponse } from '../gen/san/acceptance/v1/scenario_pb';
import { Outcome, RunKind, type ScenarioStatus, TestType, type TypeResult, Warning } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { ago, failed, fullTime, statuses, statusLabel, statusPalette, typeLabel, types } from '../lib/format';
import { projectOf, useApi, useLoad, useReloadOn } from '../lib/live';
import { Card, Empty, ErrorBox, Loading, Mono, Muted, OutcomeMark, Pre, Section, Tags, TypeChip, WarnBadge, WarningBadge } from '../ui/components';
import { notify } from '../ui/shell';
import { Crumb, useProject } from './ProjectPage';
import { href } from './route';

// A scenario's page: situation / action / expected result, coverage per
// type, its tests, the latest failure, history, screenshots, the decision
// log, the file and whether it has uncommitted changes; Run this and Edit.
export function ScenarioPage({ scenarioId }: { scenarioId: string }) {
  const { t } = useT();
  const { projectId, openEditor, startRun } = useProject();
  const loaded = useLoad<GetScenarioResponse>((api) => api.scenarios.getScenario({ projectId, scenarioId }), [projectId, scenarioId]);
  useReloadOn(
    (ev) =>
      projectOf(ev) === projectId &&
      ((ev.event.case === 'scenarioChanged' &&
        (ev.event.value.scenarioIds.length === 0 || ev.event.value.scenarioIds.includes(scenarioId))) ||
        (ev.event.case === 'testFinished' && ev.event.value.result?.scenarioId === scenarioId) ||
        (ev.event.case === 'manualResult' && ev.event.value.result?.scenarioId === scenarioId) ||
        ev.event.case === 'runFinished'),
    loaded.reload,
    400,
  );

  const d = loaded.data;
  const sc = d?.scenario;
  if (!sc) {
    return (
      <Box px="28px" py="20px">
        {loaded.error ? (
          /not.?found/i.test(loaded.error) ? (
            <Muted>{t('scenario.notFound', { id: scenarioId })}</Muted>
          ) : (
            <ErrorBox error={loaded.error} onRetry={loaded.reload} />
          )
        ) : (
          <Loading />
        )}
      </Box>
    );
  }

  const failingSince = d.failingSinceRunId;
  return (
    <>
      <Box px="28px" pt="18px" pb="14px" borderBottomWidth="1px" borderColor="border">
        <Crumb>
          {' / '}
          <a href={href.project(projectId)}>{t('project.scenarios')}</a>
        </Crumb>
        <Flex align="center" gap="10px" wrap="wrap">
          <Mono fontSize="20px" fontWeight="bold">
            {sc.id}
          </Mono>
          <Heading size="xl" fontWeight="bold" data-testid="scenario-title">
            {sc.title}
          </Heading>
          <Box flex="1" />
          <Menu.Root
            positioning={{ placement: 'bottom-end' }}
            onSelect={(e) => {
              const to = Number(e.value) as ScenarioStatus;
              if (to !== sc.status) openEditor({ mode: 'edit', scenario: sc, status: to });
            }}
          >
            <Menu.Trigger asChild>
              <Button
                size="sm"
                variant="subtle"
                colorPalette={statusPalette(sc.status)}
                title={t('scenario.changeStatus')}
                data-testid="status-menu"
              >
                {statusLabel(t, sc.status)} ▾
              </Button>
            </Menu.Trigger>
            <Portal>
              <Menu.Positioner>
                <Menu.Content>
                  {statuses.map((s) => (
                    <Menu.Item key={s} value={String(s)} disabled={s === sc.status}>
                      {statusLabel(t, s)}
                    </Menu.Item>
                  ))}
                </Menu.Content>
              </Menu.Positioner>
            </Portal>
          </Menu.Root>
          <Button size="sm" variant="outline" onClick={() => startRun({ selection: { scenarioIds: [sc.id] } })} data-testid="run-this">
            ▶ {t('scenario.runThis')}
          </Button>
          <Button size="sm" variant="outline" onClick={() => openEditor({ mode: 'edit', scenario: sc })} data-testid="edit-scenario">
            ✎ {t('common.edit')}
          </Button>
        </Flex>
        <Flex mt="8px" gap="6px" align="center" wrap="wrap">
          <Tags tags={sc.tags} />
          {failingSince > 0n ? (
            <a href={href.run(projectId, failingSince)}>
              <WarnBadge danger>{t('scenario.failingSince', { id: String(failingSince) })}</WarnBadge>
            </a>
          ) : (
            d.warnings
              .filter((w) => w !== Warning.FAILING)
              .map((w) => <WarningBadge key={w} warning={w} />)
          )}
          <Muted ml="auto" title={sc.filePath}>
            {t('scenario.file')} <Mono>{sc.file}</Mono> ·{' '}
            <Text as="span" color={sc.uncommitted ? 'orange.fg' : undefined} data-testid="file-state">
              {sc.uncommitted ? t('scenario.uncommitted') : t('scenario.committed')}
            </Text>
          </Muted>
        </Flex>
      </Box>

      <Grid px="28px" py="20px" templateColumns={{ base: '1fr', xl: '1fr 380px' }} gap="22px">
        <Box minW="0">
          <SimpleGrid columns={{ base: 1, md: 3 }} gap="16px" mb="16px">
            <TextCard label={t('scenario.situation')} text={sc.situation} />
            <TextCard label={t('scenario.action')} text={sc.action} />
            <TextCard label={t('scenario.expected')} text={sc.expected} />
          </SimpleGrid>

          <Section>{t('scenario.coverage')}</Section>
          <SimpleGrid columns={{ base: 2, md: 4 }} gap="10px" mb="16px" data-testid="coverage">
            {types.map((ty) => (
              <CoverageCard key={ty} type={ty} r={d.coverage.find((c) => c.type === ty)} />
            ))}
          </SimpleGrid>

          <Section>{t('scenario.tests')}</Section>
          {d.tests.length === 0 ? (
            <Muted display="block" mb="14px">
              {t('scenario.noTests', { example: `t.Run("${sc.id} ...")` })}
            </Muted>
          ) : (
            <Table.Root size="sm" mb="14px" data-testid="scenario-tests">
              <Table.Header>
                <Table.Row>
                  <Table.ColumnHeader w="30px" />
                  <Table.ColumnHeader w="110px">{t('runPage.type')}</Table.ColumnHeader>
                  <Table.ColumnHeader>{t('runPage.test')}</Table.ColumnHeader>
                  <Table.ColumnHeader w="110px">{t('scenario.lastRun')}</Table.ColumnHeader>
                </Table.Row>
              </Table.Header>
              <Table.Body>
                {d.tests.map((x, i) => (
                  <Table.Row key={i} bg={failed(x.outcome) ? { base: 'red.50', _dark: 'red.950' } : undefined}>
                    <Table.Cell>
                      <OutcomeMark outcome={x.outcome} />
                    </Table.Cell>
                    <Table.Cell>
                      <TypeChip type={x.type} />
                    </Table.Cell>
                    <Table.Cell>
                      <Mono fontSize="12px">{x.type === TestType.MANUAL ? x.note || x.testName : x.testName}</Mono>{' '}
                      <Muted>{x.packageName}</Muted>
                    </Table.Cell>
                    <Table.Cell title={fullTime(x.at)}>
                      <a href={href.run(projectId, x.runId)}>
                        <Muted>{ago(t, x.at)}</Muted>
                      </a>
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Root>
          )}

          {d.latestFailure && (
            <>
              <Section>
                {t('scenario.failure', { type: typeLabel(t, d.latestFailure.type), id: String(d.latestFailure.runId) })}
              </Section>
              <Pre data-testid="latest-failure" maxH="360px">
                {d.latestFailure.output || d.latestFailure.note || d.latestFailure.testName}
              </Pre>
            </>
          )}
        </Box>

        <Box minW="0">
          <Section>{t('scenario.screenshots')}</Section>
          <Screenshots d={d} />

          <Section>{t('scenario.history')}</Section>
          {d.history.length === 0 ? (
            <Muted display="block" mb="18px">
              {t('scenario.noHistory')}
            </Muted>
          ) : (
            <Table.Root size="sm" mb="18px" fontSize="12.5px" data-testid="history">
              <Table.Header>
                <Table.Row>
                  <Table.ColumnHeader w="24px" />
                  <Table.ColumnHeader>{t('runPage.type')}</Table.ColumnHeader>
                  <Table.ColumnHeader>{t('runs.run')}</Table.ColumnHeader>
                  <Table.ColumnHeader>{t('scenario.when')}</Table.ColumnHeader>
                  <Table.ColumnHeader>{t('runs.commit')}</Table.ColumnHeader>
                </Table.Row>
              </Table.Header>
              <Table.Body>
                {d.history.map((h, i) => (
                  <Table.Row key={i}>
                    <Table.Cell>
                      <OutcomeMark outcome={h.outcome} />
                    </Table.Cell>
                    <Table.Cell>
                      <TypeChip type={h.type} />
                    </Table.Cell>
                    <Table.Cell whiteSpace="nowrap">
                      <a href={href.run(projectId, h.runId)}>
                        {h.kind === RunKind.MANUAL ? t('runs.session', { id: String(h.runId) }) : t('runs.runN', { id: String(h.runId) })}
                      </a>
                      {h.note && (
                        <Muted display="block" whiteSpace="normal" title={h.note}>
                          {h.note}
                        </Muted>
                      )}
                    </Table.Cell>
                    <Table.Cell whiteSpace="nowrap" title={fullTime(h.at)}>
                      <Muted>{ago(t, h.at)}</Muted>
                    </Table.Cell>
                    <Table.Cell>
                      <Mono>{h.commit}</Mono>
                      {h.dirty && <Muted title={t('runPage.dirty')}> *</Muted>}
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Root>
          )}

          <Decisions d={d} onAdded={loaded.reload} />
        </Box>
      </Grid>
    </>
  );
}

function TextCard({ label, text }: { label: string; text: string }) {
  const { t } = useT();
  return (
    <Card>
      <Section>{label}</Section>
      <Text fontSize="14px" whiteSpace="pre-wrap" color={text ? undefined : 'fg.subtle'}>
        {text || t('scenario.empty')}
      </Text>
    </Card>
  );
}

function CoverageCard({ type, r }: { type: TestType; r?: TypeResult }) {
  const { t } = useT();
  const o = r?.outcome ?? Outcome.UNSPECIFIED;
  const total = r ? r.passed + r.failed + r.skipped : 0;
  let text: string;
  let color: string;
  if (failed(o)) {
    text = type === TestType.MANUAL ? `✗ ${t('outcome.fail')}` : `✗ ${r!.passed}/${total}`;
    color = 'red.fg';
  } else if (o === Outcome.PASS) {
    text = type === TestType.MANUAL ? `✓ ${t('outcome.pass')}` : `✓ ${r!.passed}/${total}`;
    color = 'green.fg';
  } else if (o === Outcome.SKIP) {
    text = `– ${t('outcome.skip')}`;
    color = 'fg.muted';
  } else {
    text = `– ${t('scenario.cov.none')}`;
    color = 'fg.subtle';
  }
  return (
    <Card px="12px" py="10px" textAlign="center" data-type={type}>
      <Muted>{typeLabel(t, type)}</Muted>
      <Text fontSize="18px" mt="2px" color={color} fontWeight={o ? 'bold' : 'normal'}>
        {text}
      </Text>
    </Card>
  );
}

function Screenshots({ d }: { d: GetScenarioResponse }) {
  const { t } = useT();
  const api = useApi();
  const [big, setBig] = useState<string>();
  if (d.screenshots.length === 0) {
    return (
      <Muted display="block" mb="18px">
        {t('scenario.noScreenshots')}
      </Muted>
    );
  }
  return (
    <>
      <Flex gap="10px" mb="18px" wrap="wrap" data-testid="screenshots">
        {d.screenshots.map((s) => (
          <Box
            key={String(s.id)}
            as="button"
            onClick={() => setBig(api.shotUrl(s.url))}
            w="120px"
            h="76px"
            borderWidth="1px"
            borderColor="border.emphasized"
            borderRadius="md"
            overflow="hidden"
            title={fullTime(s.createdAt)}
          >
            <img src={api.shotUrl(s.url)} alt="" style={{ width: '100%', height: '100%', objectFit: 'cover' }} />
          </Box>
        ))}
      </Flex>
      <Dialog.Root open={!!big} onOpenChange={(e) => !e.open && setBig(undefined)} size="xl" placement="center">
        <Portal>
          <Dialog.Backdrop />
          <Dialog.Positioner>
            <Dialog.Content>
              <Dialog.Body p="2">
                {big && <img src={big} alt="" style={{ width: '100%', borderRadius: 6 }} />}
              </Dialog.Body>
              <Dialog.Footer>
                <a href={big} target="_blank" rel="noreferrer">
                  ↗
                </a>
                <Button size="sm" variant="outline" onClick={() => setBig(undefined)}>
                  {t('common.close')}
                </Button>
              </Dialog.Footer>
            </Dialog.Content>
          </Dialog.Positioner>
        </Portal>
      </Dialog.Root>
    </>
  );
}

function Decisions({ d, onAdded }: { d: GetScenarioResponse; onAdded(): void }) {
  const { t } = useT();
  const api = useApi();
  const { projectId } = useProject();
  const [open, setOpen] = useState(false);
  const [note, setNote] = useState('');
  const [busy, setBusy] = useState(false);
  const sc = d.scenario!;

  const add = async () => {
    if (!note.trim()) return;
    setBusy(true);
    try {
      await api.scenarios.addDecision({ projectId, scenarioId: sc.id, note: note.trim() });
      notify(t('scenario.decisionAdded'), 'success');
      setNote('');
      setOpen(false);
      onAdded();
    } catch (e) {
      notify(t('common.failed', { error: errorText(e) }), 'error');
    } finally {
      setBusy(false);
    }
  };

  return (
    <Box data-testid="decisions">
      <Flex align="center" mb="8px">
        <Section m="0" flex="1">
          {t('scenario.decisions')}
        </Section>
        <Button size="xs" variant="outline" onClick={() => setOpen(true)} data-testid="add-decision">
          ＋ {t('common.add')}
        </Button>
      </Flex>
      {sc.decisions.length === 0 && <Empty>{t('scenario.noDecisions')}</Empty>}
      {sc.decisions.map((dec, i) => {
        const change = dec.from || dec.to;
        return (
          <Card key={i} px="12px" py="10px" mb="8px">
            <Muted display="block">
              {dec.date}
              {change ? ` · ${dec.from ? statusLabel(t, dec.from) : '–'} → ${statusLabel(t, dec.to)}` : ''}
            </Muted>
            <Text fontSize="13px">{dec.note || (change ? '' : dec.text.replace(/^\d{4}-\d\d-\d\d\s*/, ''))}</Text>
          </Card>
        );
      })}
      <Dialog.Root open={open} onOpenChange={(e) => setOpen(e.open)} placement="center">
        <Portal>
          <Dialog.Backdrop />
          <Dialog.Positioner>
            <Dialog.Content>
              <Dialog.Header>
                <Dialog.Title>
                  {t('scenario.addDecision')} · <Mono>{sc.id}</Mono>
                </Dialog.Title>
              </Dialog.Header>
              <Dialog.Body>
                <Textarea
                  autoFocus
                  rows={4}
                  placeholder={t('scenario.decisionPlaceholder')}
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                  data-testid="decision-note"
                />
              </Dialog.Body>
              <Dialog.Footer>
                <Button variant="outline" onClick={() => setOpen(false)}>
                  {t('common.cancel')}
                </Button>
                <Button onClick={add} loading={busy} disabled={!note.trim()} data-testid="decision-save">
                  {t('common.add')}
                </Button>
              </Dialog.Footer>
            </Dialog.Content>
          </Dialog.Positioner>
        </Portal>
      </Dialog.Root>
    </Box>
  );
}

