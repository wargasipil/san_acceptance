import { Box, Button, Collapsible, Dialog, Flex, Grid, Portal, Table, Text } from '@chakra-ui/react';
import { useState } from 'react';
import { TestType } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { typeLabel } from '../lib/format';
import { useApi } from '../lib/live';
import { Card, Mono, Muted, Pre, Section, TagChip } from '../ui/components';
import { notify } from '../ui/shell';
import { useProjects } from './projects';
import { useProject, WatchSwitch } from './ProjectPage';
import { go, href } from './route';

// The Settings tab: san_acceptance.yaml as the server read it (read-only,
// with the file's path), Watch, URL patterns and tag colours.
export function SettingsTab() {
  const { t } = useT();
  const { summary, config } = useProject();
  const pr = summary.project!;
  const [showFile, setShowFile] = useState(false);

  if (!config) {
    return (
      <Box>
        <Text color="red.fg" mb="3">
          {t('settings.noConfig')} {pr.configError}
        </Text>
        <RemoveProject />
      </Box>
    );
  }
  const watchTypes = config.watchTypes.map((ty) => typeLabel(t, ty).toLowerCase()).join(', ') || typeLabel(t, TestType.UNIT).toLowerCase();

  return (
    <Grid templateColumns={{ base: '1fr', xl: '1fr 1fr' }} gap="22px" data-testid="settings">
      <Box>
        <Section>{t('settings.file')}</Section>
        <Card mb="16px">
          <Mono display="block" data-testid="config-file">
            {config.file}
          </Mono>
          <Muted display="block" mt="1">
            {t('settings.readOnly')}
          </Muted>
          <Grid templateColumns="140px 1fr" rowGap="2" mt="3" fontSize="13px">
            <Muted>{t('settings.name')}</Muted>
            <Text>{config.name}</Text>
            <Muted>{t('settings.prefix')}</Muted>
            <Mono>{config.prefix}</Mono>
            <Muted>{t('settings.folder')}</Muted>
            <Box>
              <Mono>{config.scenarios}</Mono> <Muted>({config.scenariosPath})</Muted>
            </Box>
          </Grid>
        </Card>

        <Section>{t('settings.tests')}</Section>
        <Card mb="16px" p="0" overflow="hidden">
          {config.tests.length === 0 ? (
            <Muted display="block" p="4">
              {t('settings.noTests')}
            </Muted>
          ) : (
            <Table.Root size="sm" data-testid="config-tests">
              <Table.Header>
                <Table.Row>
                  <Table.ColumnHeader w="120px">{t('settings.type')}</Table.ColumnHeader>
                  <Table.ColumnHeader>{t('settings.command')}</Table.ColumnHeader>
                </Table.Row>
              </Table.Header>
              <Table.Body>
                {config.tests.map((c) => (
                  <Table.Row key={c.type}>
                    <Table.Cell fontWeight="semibold">{typeLabel(t, c.type)}</Table.Cell>
                    <Table.Cell>
                      <Mono>{c.command}</Mono>
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Root>
          )}
        </Card>

        <Collapsible.Root open={showFile} onOpenChange={(d) => setShowFile(d.open)}>
          <Collapsible.Trigger asChild>
            <Button size="xs" variant="ghost" px="0">
              {showFile ? '▾' : '▸'} {t('settings.fileText')}
            </Button>
          </Collapsible.Trigger>
          <Collapsible.Content>
            <Pre mt="2" maxH="420px">
              {config.text}
            </Pre>
          </Collapsible.Content>
        </Collapsible.Root>
      </Box>

      <Box>
        <Section>{t('project.watch')}</Section>
        <Card mb="16px">
          <WatchSwitch />
          <Muted display="block" mt="2">
            {t('settings.watchHelp', { types: watchTypes })}
          </Muted>
          {config.watchIgnore.length > 0 && (
            <Muted display="block" mt="1">
              {t('settings.watchIgnore', { folders: config.watchIgnore.join(', ') })}
            </Muted>
          )}
        </Card>

        <Section>{t('settings.urls')}</Section>
        <Card mb="16px">
          <Muted display="block" mb="2">
            {t('settings.urlsHelp')}
          </Muted>
          {config.urls.length === 0 ? (
            <Muted>{t('settings.noUrls')}</Muted>
          ) : (
            config.urls.map((u) => (
              <Mono key={u} display="block" py="2px" data-testid="config-url">
                {u}
              </Mono>
            ))
          )}
        </Card>

        <Section>{t('settings.tagColors')}</Section>
        <Card mb="16px">
          {Object.keys(config.tagColors).length === 0 ? (
            <Muted>{t('settings.noTagColors')}</Muted>
          ) : (
            <Flex gap="3" wrap="wrap">
              {Object.entries(config.tagColors).map(([tag, color]) => (
                <Flex key={tag} gap="1" align="center">
                  <TagChip tag={tag} />
                  <Muted>{color}</Muted>
                </Flex>
              ))}
            </Flex>
          )}
        </Card>

        <RemoveProject />
      </Box>
    </Grid>
  );
}

// RemoveProject forgets the project on this server (RemoveProject); its
// files stay.
function RemoveProject() {
  const { t } = useT();
  const api = useApi();
  const { summary, projectId } = useProject();
  const projects = useProjects();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const name = summary.project?.name ?? '';

  const remove = async () => {
    setBusy(true);
    try {
      await api.projects.removeProject({ projectId });
      notify(t('settings.removed', { name }), 'success');
      setOpen(false);
      projects.reload();
      go(href.home());
    } catch (e) {
      notify(t('common.failed', { error: errorText(e) }), 'error');
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Section>{t('settings.remove')}</Section>
      <Card>
        <Muted display="block" mb="3">
          {t('settings.removeHelp')}
        </Muted>
        <Button size="sm" variant="outline" colorPalette="red" onClick={() => setOpen(true)}>
          {t('settings.remove')}
        </Button>
      </Card>
      <Dialog.Root open={open} onOpenChange={(e) => setOpen(e.open)} role="alertdialog" placement="center">
        <Portal>
          <Dialog.Backdrop />
          <Dialog.Positioner>
            <Dialog.Content>
              <Dialog.Header>
                <Dialog.Title>{t('settings.removeConfirm', { name })}</Dialog.Title>
              </Dialog.Header>
              <Dialog.Body>
                <Text fontSize="13px">{t('settings.removeHelp')}</Text>
              </Dialog.Body>
              <Dialog.Footer>
                <Button variant="outline" onClick={() => setOpen(false)}>
                  {t('common.cancel')}
                </Button>
                <Button colorPalette="red" onClick={remove} loading={busy}>
                  {t('common.remove')}
                </Button>
              </Dialog.Footer>
            </Dialog.Content>
          </Dialog.Positioner>
        </Portal>
      </Dialog.Root>
    </>
  );
}
