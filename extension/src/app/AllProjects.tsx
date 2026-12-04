import { Badge, Box, Button, Flex, Heading, SimpleGrid, Text } from '@chakra-ui/react';
import { useState } from 'react';
import type { ProjectSummary } from '../gen/san/acceptance/v1/project_pb';
import { RunState, TestType, Trigger } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { busyRunId, errorText } from '../lib/api';
import { ago, typeLabel } from '../lib/format';
import { useApi } from '../lib/live';
import { Card, Empty, ErrorBox, Loading, Mono, Muted, StatusMix, WarnBadge } from '../ui/components';
import { notify } from '../ui/shell';
import { useProjects } from './projects';
import { go, href } from './route';
import { AddProjectDialog } from './Sidebar';

export function AllProjects() {
  const { t, tx } = useT();
  const api = useApi();
  const { data: projects, error, reload } = useProjects();
  const [adding, setAdding] = useState(false);
  const [running, setRunning] = useState(false);

  const runAll = async () => {
    setRunning(true);
    let started = 0;
    let skipped = 0;
    for (const p of projects ?? []) {
      const pr = p.project!;
      const configured = p.types.some((ty) => ty.type !== TestType.MANUAL && ty.configured);
      if (!configured || p.activeRun || pr.configError) {
        skipped++;
        continue;
      }
      try {
        await api.runs.startRun({ projectId: pr.id, trigger: Trigger.PAGE });
        started++;
      } catch (e) {
        if (busyRunId(e) !== undefined) skipped++;
        else notify(`${pr.name}: ${errorText(e)}`, 'error');
      }
    }
    setRunning(false);
    notify(t('projects.runAllDone', { started, skipped }), 'info');
  };

  return (
    <Flex direction="column" flex="1" minW="0">
      <Box px="28px" pt="18px" pb="16px" borderBottomWidth="1px" borderColor="border">
        <Flex align="center" gap="10px">
          <Heading size="xl" fontWeight="bold">
            {t('projects.title')}
          </Heading>
          <Box flex="1" />
          <Button size="sm" variant="outline" onClick={runAll} loading={running} disabled={!projects?.length} data-testid="run-all">
            ▶ {t('projects.runAll')}
          </Button>
          <Button size="sm" onClick={() => setAdding(true)} data-testid="add-project">
            ＋ {t('nav.addProject')}
          </Button>
        </Flex>
        <Muted display="block" mt="6px">
          {tx('projects.hint', { file: <Mono>san_acceptance.yaml</Mono>, folder: <Mono>acceptance/</Mono> })}
        </Muted>
      </Box>
      <Box px="28px" py="20px">
        {error && <ErrorBox error={error} onRetry={reload} />}
        {!projects && !error && <Loading />}
        {projects?.length === 0 && <Empty>{t('projects.empty')}</Empty>}
        <SimpleGrid columns={{ base: 1, lg: 2 }} gap="16px">
          {projects?.map((p) => <ProjectCard key={String(p.project!.id)} p={p} />)}
        </SimpleGrid>
      </Box>
      <AddProjectDialog open={adding} onClose={() => setAdding(false)} />
    </Flex>
  );
}

function ProjectCard({ p }: { p: ProjectSummary }) {
  const { t, n } = useT();
  const pr = p.project!;
  const lastRuns = p.types.filter((ty) => ty.lastRunId > 0n && ty.type !== TestType.MANUAL);
  const newest = [...p.types]
    .filter((ty) => ty.lastRunId > 0n)
    .sort((a, b) => Number((b.lastRunAt?.seconds ?? 0n) - (a.lastRunAt?.seconds ?? 0n)))[0];
  const shown = p.types.filter((ty) => ty.configured);
  const warns: { text: string; danger: boolean }[] = [];
  if (p.failing > 0) warns.push({ text: t('projects.failing', { n: p.failing }), danger: true });
  if (p.approvedFailing > 0) warns.push({ text: t('projects.approvedFailing', { n: p.approvedFailing }), danger: true });
  if (p.noTest > 0) warns.push({ text: t('projects.noTest', { n: p.noTest }), danger: false });
  if (p.unknownTests > 0) warns.push({ text: n('warning.unknownTests', p.unknownTests), danger: false });

  return (
    <Card
      role="link"
      cursor="pointer"
      _hover={{ borderColor: 'border.emphasized', shadow: 'sm' }}
      data-testid={`project-card-${pr.id}`}
      onClick={() => go(href.project(pr.id))}
    >
      <Flex align="center" gap="8px">
        <Badge variant="subtle" fontFamily="mono">
          {pr.prefix}
        </Badge>
        <Text fontWeight="bold" fontSize="16px" truncate>
          {pr.name}
        </Text>
        <Box flex="1" />
        {p.activeRun && (
          <Badge colorPalette="blue" variant="subtle">
            ● {t('projects.running', { done: p.activeRun.counters?.done ?? 0, total: p.activeRun.counters?.total ?? 0 })}
          </Badge>
        )}
        {p.activeSession && (
          <Badge colorPalette="purple" variant="subtle">
            {t('projects.session')}
          </Badge>
        )}
        {pr.watch && (
          <Badge colorPalette="green" variant="subtle" data-testid={`watching-${pr.id}`}>
            ● {t('projects.watching')}
            {p.watchTypes.length > 0 && ' · ' + p.watchTypes.map((ty) => typeLabel(t, ty).toLowerCase()).join(', ')}
          </Badge>
        )}
      </Flex>
      <Mono display="block" color="fg.muted" mt="4px" mb="12px" truncate>
        {pr.path}
      </Mono>
      {pr.configError && (
        <Text color="red.fg" fontSize="12px" mb="2">
          {t('projects.configError', { error: pr.configError })}
        </Text>
      )}
      <StatusMix counts={p.statuses} total={p.scenarios} />
      <Box mt="12px" fontSize="13px">
        {t('projects.lastRun')}:{' '}
        {lastRuns.length === 0 ? (
          <Muted>{t('projects.noRunYet')}</Muted>
        ) : (
          <>
            {lastRuns.map((ty, i) => (
              <Text
                as="span"
                key={ty.type}
                fontWeight="bold"
                color={ty.failed > 0 || ty.lastRunState === RunState.ERROR ? 'red.fg' : 'green.fg'}
              >
                {i > 0 ? ' · ' : ''}
                {typeLabel(t, ty.type)} {ty.passed}/{ty.tests}
              </Text>
            ))}
            {newest && (
              <Muted>
                {' '}
                · {ago(t, newest.lastRunAt)}
                {newest.commit && (
                  <>
                    {' '}
                    · <Mono fontSize="12px">{newest.commit}</Mono>
                  </>
                )}
              </Muted>
            )}
          </>
        )}
      </Box>
      <Muted display="block" mt="4px">
        {t('projects.tests')}: {shown.map((ty) => `${typeLabel(t, ty.type).toLowerCase()} ${ty.tests}`).join(' · ')}
      </Muted>
      <Flex mt="10px" gap="6px" wrap="wrap">
        {warns.length === 0 ? (
          <Badge colorPalette="green" variant="subtle">
            {t('projects.allGood')}
          </Badge>
        ) : (
          warns.map((w) => (
            <WarnBadge key={w.text} danger={w.danger}>
              {w.text}
            </WarnBadge>
          ))
        )}
      </Flex>
    </Card>
  );
}

