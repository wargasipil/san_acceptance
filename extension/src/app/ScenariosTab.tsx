import { Box, Flex, HStack, Input, NativeSelect, Switch, Table, Text } from '@chakra-ui/react';
import { useEffect, useState } from 'react';
import { ResultFilter, type ScenarioRow } from '../gen/san/acceptance/v1/scenario_pb';
import { Outcome, ScenarioStatus, TestType, Warning } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { failed, statuses, statusLabel, typeLabel, types } from '../lib/format';
import { projectOf, useLoad, useReloadOn } from '../lib/live';
import {
  CoveragePills,
  Empty,
  ErrorBox,
  Loading,
  Mono,
  Muted,
  Pill,
  Section,
  Stat,
  StatusBadge,
  TagChip,
  Tags,
  TypeChip,
  WarnBadge,
  WarningBadge,
} from '../ui/components';
import { useProject } from './ProjectPage';
import { go, href } from './route';

// The mockup's order: the furthest along first.
const statOrder = [
  ScenarioStatus.APPROVED,
  ScenarioStatus.BUILT,
  ScenarioStatus.AGREED,
  ScenarioStatus.PROPOSED,
  ScenarioStatus.REJECTED,
];

interface Filters {
  search: string;
  status: ScenarioStatus | 0;
  result: ResultFilter;
  type: TestType;
  tag: string;
  warningsOnly: boolean;
}

const noFilters: Filters = {
  search: '',
  status: 0,
  result: ResultFilter.UNSPECIFIED,
  type: TestType.UNSPECIFIED,
  tag: '',
  warningsOnly: false,
};

// The Scenarios tab: counts, counts per tag, filters, and the rows with
// their tags, U / I / E / M coverage pills and warnings.
export function ScenariosTab() {
  const { t, n } = useT();
  const { projectId } = useProject();
  const [filters, setFilters] = useState<Filters>(noFilters);
  const [search, setSearch] = useState('');
  const [showUnknown, setShowUnknown] = useState(false);

  // The search box asks the server after a short pause in typing.
  useEffect(() => {
    const id = setTimeout(() => setFilters((f) => (f.search === search ? f : { ...f, search })), 250);
    return () => clearTimeout(id);
  }, [search]);

  const list = useLoad(
    (api) =>
      api.scenarios.listScenarios({
        projectId,
        search: filters.search,
        statuses: filters.status ? [filters.status] : [],
        result: filters.result,
        type: filters.type,
        tag: filters.tag,
        warningsOnly: filters.warningsOnly,
      }),
    [projectId, filters],
  );
  useReloadOn(
    (ev) =>
      projectOf(ev) === projectId &&
      (ev.event.case === 'scenarioChanged' ||
        ev.event.case === 'testFinished' ||
        ev.event.case === 'runFinished' ||
        ev.event.case === 'manualResult' ||
        ev.event.case === 'projectChanged'),
    list.reload,
    500,
  );

  const set = <K extends keyof Filters>(k: K, v: Filters[K]) => setFilters((f) => ({ ...f, [k]: v }));
  const data = list.data;
  const counts = data?.counts;
  const statusCount = (s: ScenarioStatus) => counts?.statuses.find((c) => c.status === s)?.count ?? 0;

  return (
    <Box>
      {list.error && <ErrorBox error={list.error} onRetry={list.reload} />}
      {counts && (
        <>
          <Flex gap="12px" mb="16px" wrap="wrap" data-testid="scenario-stats">
            <Stat value={counts.total} label={t('stats.scenarios')} />
            {statOrder
              .filter((s) => statusCount(s) > 0 || s !== ScenarioStatus.REJECTED)
              .map((s) => (
                <Stat key={s} value={statusCount(s)} label={statusLabel(t, s)} />
              ))}
            <Stat value={counts.failing} label={t('stats.failing')} color={counts.failing > 0 ? 'red.fg' : undefined} />
            <Stat value={counts.noTest} label={t('stats.noTest')} />
          </Flex>
          {counts.tags.length > 0 && (
            <Flex mb="14px" fontSize="13px" align="center" wrap="wrap" rowGap="1" data-testid="tag-strip">
              <Muted mr="8px">{t('tags.label')}</Muted>
              {counts.tags.map((tc) => (
                <HStack key={tc.tag} gap="1" mr="10px" as="button" onClick={() => set('tag', filters.tag === tc.tag ? '' : tc.tag)}>
                  <TagChip tag={tc.tag} outline={filters.tag === tc.tag ? '2px solid' : undefined} />
                  <Muted>
                    {tc.count}
                    {tc.failing > 0 && (
                      <Text as="span" color="red.fg">
                        {' '}
                        · {t('tags.failing', { n: tc.failing })}
                      </Text>
                    )}
                  </Muted>
                </HStack>
              ))}
            </Flex>
          )}
        </>
      )}

      <Flex gap="10px" align="center" mb="12px" wrap="wrap" data-testid="filters">
        <Input
          size="sm"
          w="230px"
          placeholder={`🔍 ${t('filter.search')}`}
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          data-testid="filter-search"
        />
        <Select
          label={t('filter.status')}
          value={String(filters.status)}
          onChange={(v) => set('status', Number(v) as ScenarioStatus)}
          options={statuses.map((s) => ({ value: String(s), label: statusLabel(t, s) }))}
          testId="filter-status"
        />
        <Select
          label={t('filter.result')}
          value={String(filters.result)}
          onChange={(v) => set('result', Number(v) as ResultFilter)}
          options={[
            { value: String(ResultFilter.PASSING), label: t('result.passing') },
            { value: String(ResultFilter.FAILING), label: t('result.failing') },
            { value: String(ResultFilter.NOT_TESTED), label: t('result.notTested') },
          ]}
          testId="filter-result"
        />
        <Select
          label={t('filter.type')}
          value={String(filters.type)}
          onChange={(v) => set('type', Number(v) as TestType)}
          options={types.map((ty) => ({ value: String(ty), label: typeLabel(t, ty) }))}
          testId="filter-type"
        />
        <Select
          label={t('filter.tag')}
          value={filters.tag || '0'}
          onChange={(v) => set('tag', v === '0' ? '' : v)}
          options={(counts?.tags ?? []).map((tc) => ({ value: tc.tag, label: tc.tag }))}
          testId="filter-tag"
        />
        <Switch.Root
          size="sm"
          checked={filters.warningsOnly}
          onCheckedChange={(d) => set('warningsOnly', d.checked)}
          data-testid="filter-warnings"
        >
          <Switch.HiddenInput />
          <Switch.Control />
          <Switch.Label fontWeight="normal">{t('filter.warningsOnly')}</Switch.Label>
        </Switch.Root>
        <Box flex="1" />
        {data && data.unknownTests.length > 0 && (
          <Box as="button" onClick={() => setShowUnknown((v) => !v)} data-testid="unknown-tests">
            <WarnBadge>{n('warning.unknownTests', data.unknownTests.length)}</WarnBadge>
          </Box>
        )}
      </Flex>

      {showUnknown && data && data.unknownTests.length > 0 && (
        <Box borderWidth="1px" borderColor="orange.muted" bg="orange.subtle" borderRadius="lg" p="3" mb="12px" fontSize="13px">
          <Section>{t('unknown.title')}</Section>
          <Muted display="block" mb="2">
            {t('unknown.help')}
          </Muted>
          {data.unknownTests.map((u) => (
            <Flex key={`${u.type}/${u.packageName}/${u.testName}`} gap="2" align="center" py="1">
              <TypeChip type={u.type} />
              <Mono fontWeight="bold">{u.scenarioId}</Mono>
              <Mono>{u.testName}</Mono>
              <Muted>{u.packageName}</Muted>
            </Flex>
          ))}
        </Box>
      )}

      {data && data.problems.length > 0 && (
        <Box borderWidth="1px" borderColor="red.muted" bg="red.subtle" borderRadius="lg" p="3" mb="12px" fontSize="13px">
          <Section>{t('problems.title')}</Section>
          {data.problems.map((p) => (
            <Mono key={p} display="block">
              {p}
            </Mono>
          ))}
        </Box>
      )}

      {!data && !list.error && <Loading />}
      {data && <ScenarioTable rows={data.scenarios} empty={counts?.total === 0 ? t('scenarios.empty') : t('scenarios.noMatch')} />}

      <Flex mt="8px" gap="2" align="center" wrap="wrap">
        <Pill type={TestType.UNIT} outcome={Outcome.PASS} /> <Muted>{t('legend.passed')} ·</Muted>
        <Pill type={TestType.INTEGRATION} outcome={Outcome.FAIL} /> <Muted>{t('legend.failed')} ·</Muted>
        <Pill type={TestType.E2E} /> <Muted>{t('legend.noTest')}</Muted>
      </Flex>
    </Box>
  );
}

function Select({
  label,
  value,
  onChange,
  options,
  testId,
}: {
  label: string;
  value: string;
  onChange(v: string): void;
  options: { value: string; label: string }[];
  testId: string;
}) {
  const { t } = useT();
  return (
    <NativeSelect.Root size="sm" width="auto">
      <NativeSelect.Field value={value} onChange={(e) => onChange(e.target.value)} data-testid={testId} pr="8">
        <option value="0">
          {label}: {t('filter.all')}
        </option>
        {options.map((o) => (
          <option key={o.value} value={o.value}>
            {label}: {o.label}
          </option>
        ))}
      </NativeSelect.Field>
      <NativeSelect.Indicator />
    </NativeSelect.Root>
  );
}

export function ScenarioTable({ rows, empty }: { rows: ScenarioRow[]; empty: string }) {
  const { t } = useT();
  const { projectId } = useProject();
  if (rows.length === 0) return <Empty>{empty}</Empty>;
  return (
    <Table.Root size="sm" interactive data-testid="scenario-table">
      <Table.Header>
        <Table.Row>
          <Table.ColumnHeader w="76px">{t('table.id')}</Table.ColumnHeader>
          <Table.ColumnHeader>{t('table.scenario')}</Table.ColumnHeader>
          <Table.ColumnHeader w="110px">{t('table.status')}</Table.ColumnHeader>
          <Table.ColumnHeader w="160px">{t('table.coverage')}</Table.ColumnHeader>
          <Table.ColumnHeader w="200px">{t('table.warnings')}</Table.ColumnHeader>
        </Table.Row>
      </Table.Header>
      <Table.Body>
        {rows.map((r) => {
          const bad = r.coverage.some((c) => failed(c.outcome));
          return (
            <Table.Row
              key={r.id}
              cursor="pointer"
              bg={bad ? { base: 'red.50', _dark: 'red.950' } : undefined}
              onClick={() => go(href.scenario(projectId, r.id))}
              data-testid={`scenario-row-${r.id}`}
            >
              <Table.Cell>
                <Mono fontWeight="bold">{r.id}</Mono>
              </Table.Cell>
              <Table.Cell>
                <a href={href.scenario(projectId, r.id)} onClick={(e) => e.stopPropagation()}>
                  {r.title}
                </a>
                <Tags tags={r.tags} mt="3px" />
              </Table.Cell>
              <Table.Cell>
                <StatusBadge status={r.status} />
              </Table.Cell>
              <Table.Cell>
                <CoveragePills coverage={r.coverage} />
              </Table.Cell>
              <Table.Cell>
                <Flex gap="1" wrap="wrap">
                  {r.warnings
                    .filter((w) => !(w === Warning.FAILING && r.warnings.includes(Warning.APPROVED_BUT_FAILING)))
                    .map((w) => (
                      <WarningBadge key={w} warning={w} />
                    ))}
                </Flex>
              </Table.Cell>
            </Table.Row>
          );
        })}
      </Table.Body>
    </Table.Root>
  );
}
