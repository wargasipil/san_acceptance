import { Box, Button, Field, Flex, Input, NativeSelect, Text } from '@chakra-ui/react';
import { useEffect, useState } from 'react';
import type { ListProjectsResponse, MatchUrlResponse } from '../gen/san/acceptance/v1/project_pb';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { projectOf, useApi, useLoad, useReloadOn } from '../lib/live';
import { isExtensionPage } from '../lib/settings';
import { defaultPattern, isWebUrl, useActiveTab } from '../lib/tabs';
import { Card, ErrorBox, Loading, Muted } from '../ui/components';
import { ConnectionStatus, LangSwitch, ThemeSwitch } from '../ui/prefs';
import { notify } from '../ui/shell';
import { openPage } from './open';
import { ProjectPanel } from './Project';

// The side panel: testing by hand next to the app under test. The project
// is matched from the active tab's URL (MatchUrl, following tab switches
// and URL changes); "Add this URL to a project" when nothing matches. The
// project's part (run strip, test session, filters, scenario rows, marking)
// is ProjectPanel.

export function SidePanel() {
  const { t } = useT();
  const tab = useActiveTab();
  const url = tab?.url;
  const web = isWebUrl(url);
  // keep: the app's own navigation (same project) must not reset the panel.
  const match = useLoad<MatchUrlResponse | undefined>(async (api) => (web ? await api.projects.matchUrl({ url: url! }) : undefined), [url], {
    keep: true,
  });
  const pid = match.data?.project?.project?.id ?? 0n;
  useReloadOn(
    (ev) =>
      ev.event.case === 'projectChanged' ||
      (projectOf(ev) === pid &&
        (ev.event.case === 'runStarted' ||
          ev.event.case === 'runFinished' ||
          ev.event.case === 'manualResult' ||
          ev.event.case === 'scenarioChanged')),
    match.reload,
    400,
  );
  const summary = match.data?.project;

  return (
    <Flex direction="column" h="100vh" bg="bg" fontSize="13px">
      <Flex align="center" gap="8px" px="12px" py="10px" borderBottomWidth="1px" borderColor="border">
        <img src="icons/icon.svg" width={20} height={20} alt="" />
        <Text fontWeight="bold" flex="1">
          {t('app.name')}
        </Text>
        <ConnectionStatus compact />
        <LangSwitch />
        <ThemeSwitch short />
      </Flex>

      <Box flex="1" overflowY="auto" data-testid="panel-body">
        {!isExtensionPage() && !url && (
          <Muted display="block" p="12px">
            {t('panel.notExtension')}
          </Muted>
        )}
        {url && !web && (
          <Muted display="block" p="12px" data-testid="panel-not-web">
            {t('panel.notWeb')}
          </Muted>
        )}
        {match.error && (
          <Box p="12px">
            <ErrorBox error={match.error} onRetry={match.reload} />
          </Box>
        )}
        {web && !match.data && !match.error && <Loading />}
        {web && match.data && !summary && <NoMatch url={url!} onAdded={match.reload} />}
        {web && summary?.project && (
          <ProjectPanel key={String(pid)} summary={summary} pattern={match.data?.pattern ?? ''} tab={tab} reload={match.reload} />
        )}
      </Box>

      <Flex px="12px" py="10px" borderTopWidth="1px" borderColor="border" align="center" gap="8px">
        <Box as="button" color="blue.fg" whiteSpace="nowrap" onClick={() => openPage()} data-testid="panel-open-page">
          {t('panel.openPage')} ↗
        </Box>
        <Box flex="1" />
        {url && (
          <Muted truncate maxW="55%" title={url} data-testid="panel-url">
            {url.replace(/^https?:\/\//, '')}
          </Muted>
        )}
      </Flex>
    </Flex>
  );
}

// NoMatch offers to add the tab's address to a project (AddUrl writes the
// pattern into its san_acceptance.yaml).
function NoMatch({ url, onAdded }: { url: string; onAdded(): void }) {
  const { t } = useT();
  const api = useApi();
  const projects = useLoad<ListProjectsResponse>((api) => api.projects.listProjects({}), []);
  useReloadOn((ev) => ev.event.case === 'projectChanged', projects.reload, 400);
  const list = (projects.data?.projects ?? []).filter((p) => p.project && !p.project.configError);
  const [projectId, setProjectId] = useState('');
  const [pattern, setPattern] = useState(defaultPattern(url));
  const [saving, setSaving] = useState(false);
  useEffect(() => setPattern(defaultPattern(url)), [url]);
  useEffect(() => {
    if (!projectId && list.length > 0) setProjectId(String(list[0].project!.id));
  }, [list, projectId]);

  const add = async () => {
    const p = list.find((x) => String(x.project!.id) === projectId);
    if (!p || !pattern.trim()) return;
    setSaving(true);
    try {
      await api.projects.addUrl({ projectId: p.project!.id, pattern: pattern.trim() });
      notify(t('panel.addUrlDone', { pattern: pattern.trim(), name: p.project!.name }), 'success');
      onAdded();
    } catch (e) {
      notify(t('common.failed', { error: errorText(e) }), 'error');
    } finally {
      setSaving(false);
    }
  };

  return (
    <Box p="12px">
      <Card data-testid="panel-no-match" p="14px">
        <Text fontWeight="semibold">{t('panel.noMatch')}</Text>
        <Muted display="block" mt="1">
          {t('panel.noMatchHelp')}
        </Muted>
        {projects.error && <ErrorBox error={projects.error} onRetry={projects.reload} />}
        {projects.data && list.length === 0 && (
          <Muted display="block" mt="3">
            {t('panel.noProjects')}
          </Muted>
        )}
        {list.length > 0 && (
          <Box mt="3" data-testid="add-url">
            <Text fontWeight="semibold" mb="2">
              {t('panel.addUrl')}
            </Text>
            <Field.Root mb="2">
              <Field.Label fontSize="12px">{t('panel.addUrlProject')}</Field.Label>
              <NativeSelect.Root size="sm">
                <NativeSelect.Field value={projectId} onChange={(e) => setProjectId(e.target.value)} data-testid="add-url-project">
                  {list.map((p) => (
                    <option key={String(p.project!.id)} value={String(p.project!.id)}>
                      {p.project!.prefix} · {p.project!.name}
                    </option>
                  ))}
                </NativeSelect.Field>
                <NativeSelect.Indicator />
              </NativeSelect.Root>
            </Field.Root>
            <Field.Root>
              <Field.Label fontSize="12px">{t('panel.addUrlPattern')}</Field.Label>
              <Input
                size="sm"
                fontFamily="mono"
                value={pattern}
                onChange={(e) => setPattern(e.target.value)}
                onKeyDown={(e) => e.key === 'Enter' && void add()}
                data-testid="add-url-pattern"
              />
              <Field.HelperText>{t('panel.addUrlHelp')}</Field.HelperText>
            </Field.Root>
            <Button size="sm" mt="3" w="100%" onClick={() => void add()} loading={saving} data-testid="add-url-save">
              {t('common.add')}
            </Button>
          </Box>
        )}
      </Card>
    </Box>
  );
}
