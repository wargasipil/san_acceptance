import { Badge, Box, Button, Flex, Heading, Menu, Portal, Switch, Tabs, Text } from '@chakra-ui/react';
import { createContext, type ReactNode, useCallback, useContext, useMemo, useState } from 'react';
import type { GetProjectResponse, ProjectConfig, ProjectSummary } from '../gen/san/acceptance/v1/project_pb';
import type { Scenario } from '../gen/san/acceptance/v1/scenario_pb';
import { TestType, Trigger } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { busyRunId, errorText } from '../lib/api';
import { typeLabel } from '../lib/format';
import { projectOf, useApi, useLoad, useReloadOn } from '../lib/live';
import { ErrorBox, Loading, Muted, TagChip, TagColors } from '../ui/components';
import { notify } from '../ui/shell';
import { EditDrawer, type Editor } from './EditDrawer';
import { useProjects } from './projects';
import { go, href, type Route, type Tab } from './route';
import { RunPage } from './RunPage';
import { RunsTab } from './RunsTab';
import { ScenarioPage } from './ScenarioPage';
import { ScenariosTab } from './ScenariosTab';
import { SettingsTab } from './SettingsTab';

// A project's screens (its tabs, a run's page, a scenario's page) share one
// GetProject (summary + config), the Edit drawer, and the run starter.

interface ProjectCtx {
  projectId: bigint;
  summary: ProjectSummary;
  config: ProjectConfig | undefined;
  reload(): void;
  openEditor(e: Editor): void;
  // startRun starts a run and opens its page; a refused start (another run
  // going) offers to open that run.
  startRun(req: RunRequest): Promise<void>;
}

// RunRequest is what to run: types (empty: every configured type) and a
// narrowing.
export interface RunRequest {
  types?: TestType[];
  selection?: { tag?: string; scenarioIds?: string[]; onlyFailing?: boolean };
}

const Ctx = createContext<ProjectCtx | null>(null);

export function useProject(): ProjectCtx {
  const v = useContext(Ctx);
  if (!v) throw new Error('useProject outside a project screen');
  return v;
}

export function ProjectScreen({ route }: { route: Exclude<Route, { name: 'home' }> }) {
  const { t } = useT();
  const api = useApi();
  const projects = useProjects();
  const projectId = route.projectId;
  const loaded = useLoad<GetProjectResponse>((api) => api.projects.getProject({ projectId }), [projectId]);
  const [editor, setEditor] = useState<Editor | null>(null);

  useReloadOn(
    (ev) =>
      projectOf(ev) === projectId &&
      (ev.event.case === 'projectChanged' ||
        ev.event.case === 'scenarioChanged' ||
        ev.event.case === 'runStarted' ||
        ev.event.case === 'runFinished' ||
        ev.event.case === 'runUpdated' ||
        ev.event.case === 'manualResult' ||
        ev.event.case === 'testFinished'),
    loaded.reload,
    500,
  );

  const startRun = useCallback(
    async (req: RunRequest) => {
      try {
        const res = await api.runs.startRun({ projectId, trigger: Trigger.PAGE, types: req.types, selection: req.selection });
        const run = res.run!;
        notify(t('run.started', { id: String(run.id) }), 'success');
        loaded.reload();
        go(href.run(projectId, run.id));
      } catch (e) {
        const busy = busyRunId(e);
        if (busy !== undefined) {
          notify(t('run.busy', { id: String(busy) }), 'info', undefined, {
            label: t('project.openRun'),
            onClick: () => go(href.run(projectId, busy)),
          });
        } else {
          notify(t('common.failed', { error: errorText(e) }), 'error');
        }
      }
    },
    [api, projectId, t, loaded],
  );

  const summary = loaded.data?.project;
  const config = loaded.data?.config;
  const ctx = useMemo<ProjectCtx | null>(
    () =>
      summary
        ? { projectId, summary, config, reload: loaded.reload, openEditor: setEditor, startRun }
        : null,
    [projectId, summary, config, loaded.reload, startRun],
  );
  const tagColors = useMemo(() => {
    const m: Record<string, string> = { ...(config?.tagColors ?? {}) };
    for (const tc of summary?.tags ?? []) if (tc.color) m[tc.tag] = tc.color;
    return m;
  }, [config, summary]);

  if (!ctx) {
    return (
      <Box flex="1" px="28px" py="20px">
        {loaded.error ? (
          <ErrorBox error={loaded.error} onRetry={loaded.reload} />
        ) : projects.data && !projects.byId(projectId) && !loaded.loading ? (
          <Muted>{t('project.notFound', { id: String(projectId) })}</Muted>
        ) : (
          <Loading />
        )}
      </Box>
    );
  }

  return (
    <Ctx.Provider value={ctx}>
      <TagColors.Provider value={tagColors}>
        <Flex direction="column" flex="1" minW="0">
          {route.name === 'project' && (
            <>
              <ProjectHeader tab={route.tab} />
              <Box px="28px" py="20px">
                {route.tab === 'scenarios' && <ScenariosTab />}
                {route.tab === 'runs' && <RunsTab />}
                {route.tab === 'settings' && <SettingsTab />}
              </Box>
            </>
          )}
          {route.name === 'run' && <RunPage runId={route.runId} />}
          {route.name === 'scenario' && <ScenarioPage scenarioId={route.scenarioId} />}
        </Flex>
        <EditDrawer
          editor={editor}
          onClose={() => setEditor(null)}
          onSaved={(sc: Scenario, created: boolean) => {
            setEditor(null);
            if (created) go(href.scenario(projectId, sc.id));
          }}
        />
      </TagColors.Provider>
    </Ctx.Provider>
  );
}

// Crumb is the "Projects / San Acceptance / Runs" line.
export function Crumb({ children }: { children?: ReactNode }) {
  const { t } = useT();
  const { summary, projectId } = useProject();
  return (
    <Text fontSize="12px" color="fg.muted" mb="4px">
      <a href={href.home()}>{t('nav.projects')}</a> / <a href={href.project(projectId)}>{summary.project?.name}</a>
      {children}
    </Text>
  );
}

export function ProjectTabs({ tab }: { tab: Tab }) {
  const { t } = useT();
  const { projectId } = useProject();
  return (
    <Tabs.Root value={tab} onValueChange={(d) => go(href.project(projectId, d.value as Tab))} variant="line" mt="14px">
      <Tabs.List borderBottomWidth="0">
        {(['scenarios', 'runs', 'settings'] as const).map((v) => (
          // onClick too: a run's page sits under Runs, and clicking the
          // selected tab fires no value change.
          <Tabs.Trigger key={v} value={v} data-testid={`tab-${v}`} onClick={() => go(href.project(projectId, v))}>
            {t(`project.${v}`)}
          </Tabs.Trigger>
        ))}
      </Tabs.List>
    </Tabs.Root>
  );
}

function ProjectHeader({ tab }: { tab: Tab }) {
  const { t } = useT();
  const { summary, openEditor } = useProject();
  const pr = summary.project!;
  return (
    <Box px="28px" pt="18px" borderBottomWidth="1px" borderColor="border">
      <Text fontSize="12px" color="fg.muted" mb="4px">
        <a href={href.home()}>{t('nav.projects')}</a> / {pr.name}
      </Text>
      <Flex align="center" gap="10px" wrap="wrap">
        <Badge variant="subtle" fontFamily="mono" fontSize="13px">
          {pr.prefix}
        </Badge>
        <Heading size="xl" fontWeight="bold" data-testid="project-title">
          {pr.name}
        </Heading>
        <Box flex="1" />
        <WatchSwitch />
        <RunMenu />
        <Button size="sm" onClick={() => openEditor({ mode: 'new' })} data-testid="new-scenario">
          ＋ {t('project.newScenario')}
        </Button>
      </Flex>
      {pr.configError && (
        <Text color="red.fg" fontSize="12px" mt="2">
          {t('projects.configError', { error: pr.configError })}
        </Text>
      )}
      <ActiveRunStrip />
      <ProjectTabs tab={tab} />
    </Box>
  );
}

// ActiveRunStrip shows the run going now with a link to its page.
export function ActiveRunStrip() {
  const { t } = useT();
  const { summary, projectId } = useProject();
  const run = summary.activeRun;
  if (!run) return null;
  return (
    <Flex
      mt="10px"
      px="10px"
      py="6px"
      gap="2"
      align="center"
      fontSize="13px"
      bg="blue.subtle"
      color="blue.fg"
      borderRadius="md"
      data-testid="active-run"
    >
      ●{' '}
      <Text as="span" fontWeight="semibold">
        {t('project.activeRun', { id: String(run.id), done: run.counters?.done ?? 0, total: run.counters?.total ?? 0 })}
      </Text>
      <Box flex="1" />
      <a href={href.run(projectId, run.id)}>{t('project.openRun')} ↗</a>
    </Flex>
  );
}

export function WatchSwitch() {
  const { t } = useT();
  const api = useApi();
  const { summary, config, reload, projectId } = useProject();
  const [busy, setBusy] = useState(false);
  const watchTypes = (config?.watchTypes.length ? config.watchTypes : [TestType.UNIT]).map((ty) => typeLabel(t, ty).toLowerCase());
  const on = !!summary.project?.watch;
  return (
    <Switch.Root
      checked={on}
      disabled={busy}
      colorPalette="green"
      size="sm"
      onCheckedChange={async (d) => {
        setBusy(true);
        try {
          await api.projects.setWatch({ projectId, on: d.checked });
          reload();
        } catch (e) {
          notify(t('common.failed', { error: errorText(e) }), 'error');
        } finally {
          setBusy(false);
        }
      }}
      title={on ? t('project.watchOn', { types: watchTypes.join(', ') }) : t('project.watchOff')}
      data-testid="watch-switch"
      mr="2"
    >
      <Switch.HiddenInput />
      <Switch.Control />
      <Switch.Label fontWeight="semibold">
        {t('project.watch')}{' '}
        <Text as="span" color="fg.muted" fontWeight="normal">
          ({watchTypes.join(', ')})
        </Text>
      </Switch.Label>
    </Switch.Root>
  );
}

// RunMenu is "Run tests ▾": by type, by tag, only failing.
export function RunMenu() {
  const { t, n } = useT();
  const { summary, config, startRun } = useProject();
  const commands = config?.tests ?? [];
  const tags = summary.tags;
  const failing = summary.failing;
  return (
    <Menu.Root
      positioning={{ placement: 'bottom-end' }}
      onSelect={(d) => {
        const v = d.value;
        if (v === 'all') void startRun({});
        else if (v.startsWith('type:')) void startRun({ types: [Number(v.slice(5)) as TestType] });
        else if (v.startsWith('tag:')) void startRun({ selection: { tag: v.slice(4) } });
        else if (v === 'failing') void startRun({ selection: { onlyFailing: true } });
      }}
    >
      <Menu.Trigger asChild>
        <Button size="sm" variant="outline" data-testid="run-tests">
          ▶ {t('project.runTests')} ▾
        </Button>
      </Menu.Trigger>
      <Portal>
        <Menu.Positioner>
          <Menu.Content minW="280px" data-testid="run-menu">
            <Menu.ItemGroup>
              <Menu.ItemGroupLabel>{t('run.byType')}</Menu.ItemGroupLabel>
              {commands.length === 0 && (
                <Menu.Item value="none" disabled>
                  {t('run.noCommands')}
                </Menu.Item>
              )}
              {commands.length > 0 && (
                <Menu.Item value="all" data-testid="run-all-types">
                  <Text as="span" fontWeight="bold">
                    {t('run.allTypes')}
                  </Text>
                  <Muted>· {n('run.commands', commands.length)}</Muted>
                </Menu.Item>
              )}
              {commands.map((c) => (
                <Menu.Item key={c.type} value={`type:${c.type}`} data-testid={`run-type-${c.type}`}>
                  {typeLabel(t, c.type)}
                  <Muted truncate maxW="200px" fontFamily="mono">
                    · {c.command}
                  </Muted>
                </Menu.Item>
              ))}
            </Menu.ItemGroup>
            {tags.length > 0 && (
              <>
                <Menu.Separator />
                <Menu.ItemGroup>
                  <Menu.ItemGroupLabel>{t('run.byTag')}</Menu.ItemGroupLabel>
                  {tags.map((tc) => (
                    <Menu.Item key={tc.tag} value={`tag:${tc.tag}`} disabled={commands.length === 0}>
                      <TagChip tag={tc.tag} />
                      <Muted>{n('run.tagScenarios', tc.count)}</Muted>
                    </Menu.Item>
                  ))}
                </Menu.ItemGroup>
              </>
            )}
            <Menu.Separator />
            <Menu.Item value="failing" disabled={failing === 0 || commands.length === 0} data-testid="run-failing">
              {t('run.onlyFailing', { n: failing })}
            </Menu.Item>
          </Menu.Content>
        </Menu.Positioner>
      </Portal>
    </Menu.Root>
  );
}
