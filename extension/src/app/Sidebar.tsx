import { Box, Button, CloseButton, Dialog, Field, Flex, Input, Portal, Text } from '@chakra-ui/react';
import { type ReactNode, useState } from 'react';
import { useT } from '../i18n';
import { errorText } from '../lib/api';
import { useApi } from '../lib/live';
import { PrefsFooter } from '../ui/prefs';
import { notify } from '../ui/shell';
import { useProjects } from './projects';
import { go, href, type Route } from './route';

// The left sidebar: brand, All projects, each project with its red failing
// count, Add project, and the connection / language / theme footer.
export function Sidebar({ route }: { route: Route }) {
  const { t } = useT();
  const { data: projects } = useProjects();
  const [adding, setAdding] = useState(false);
  const activeId = route.name === 'home' ? undefined : route.projectId;

  return (
    <Flex
      as="nav"
      direction="column"
      w="236px"
      flexShrink={0}
      bg="bg.subtle"
      borderRightWidth="1px"
      borderColor="border"
      h="100vh"
      position="sticky"
      top="0"
    >
      <Flex align="center" gap="10px" px="16px" pt="16px" pb="14px" fontWeight="bold" fontSize="15px">
        <img src="icons/icon.svg" width={26} height={26} alt="" />
        {t('app.name')}
      </Flex>
      <Box px="8px">
        <NavItem active={route.name === 'home'} href={href.home()} k="▦" testId="nav-all">
          {t('nav.allProjects')}
        </NavItem>
      </Box>
      <Text fontSize="11px" fontWeight="semibold" color="fg.muted" textTransform="uppercase" letterSpacing="0.05em" px="16px" pt="10px" pb="6px">
        {t('nav.projects')}
      </Text>
      <Box px="8px" flex="1" overflowY="auto">
        {projects?.map((p) => {
          const pr = p.project!;
          return (
            <NavItem
              key={String(pr.id)}
              active={activeId === pr.id}
              href={href.project(pr.id)}
              k={pr.prefix}
              mono
              testId={`nav-project-${pr.id}`}
              title={pr.path}
            >
              <Text as="span" truncate flex="1">
                {pr.name}
              </Text>
              {p.activeRun && (
                <Box as="span" color="blue.fg" fontSize="10px" title={t('nav.running')}>
                  ●
                </Box>
              )}
              {p.failing > 0 && (
                <Box
                  as="span"
                  minW="18px"
                  h="18px"
                  px="1"
                  borderRadius="full"
                  bg="red.600"
                  color="white"
                  fontSize="11px"
                  fontWeight="bold"
                  display="inline-flex"
                  alignItems="center"
                  justifyContent="center"
                  data-testid="failing-count"
                >
                  {p.failing}
                </Box>
              )}
            </NavItem>
          );
        })}
        <NavItem k="＋" onClick={() => setAdding(true)} muted testId="nav-add-project">
          {t('nav.addProject')}
        </NavItem>
      </Box>
      <Box borderTopWidth="1px" borderColor="border" px="16px" py="12px">
        <PrefsFooter />
      </Box>
      <AddProjectDialog open={adding} onClose={() => setAdding(false)} />
    </Flex>
  );
}

function NavItem({
  children,
  active,
  href: to,
  onClick,
  k,
  mono,
  muted,
  testId,
  title,
}: {
  children: ReactNode;
  active?: boolean;
  href?: string;
  onClick?: () => void;
  k: string;
  mono?: boolean;
  muted?: boolean;
  testId?: string;
  title?: string;
}) {
  return (
    <Box
      as={to ? 'a' : 'button'}
      {...(to ? { href: to } : { onClick, type: 'button' })}
      display="flex"
      alignItems="center"
      gap="8px"
      w="100%"
      px="12px"
      py="7px"
      my="1px"
      borderRadius="md"
      color={muted ? 'fg.muted' : 'fg'}
      bg={active ? 'bg.emphasized' : undefined}
      fontWeight={active ? 'semibold' : 'normal'}
      textAlign="left"
      _hover={{ bg: active ? 'bg.emphasized' : 'bg.muted' }}
      data-testid={testId}
      data-active={active ? 'true' : undefined}
      title={title}
    >
      <Box as="span" fontSize="11px" color="fg.muted" w="22px" flexShrink={0} fontFamily={mono ? 'mono' : undefined}>
        {k}
      </Box>
      {children}
    </Box>
  );
}

// AddProjectDialog registers a folder by its path (AddProject).
export function AddProjectDialog({ open, onClose }: { open: boolean; onClose(): void }) {
  const { t } = useT();
  const api = useApi();
  const { reload } = useProjects();
  const [path, setPath] = useState('');
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);

  const add = async () => {
    if (!path.trim()) return;
    setBusy(true);
    try {
      const res = await api.projects.addProject({ path: path.trim() });
      const p = res.project?.project;
      notify(t('addProject.added', { name: p?.name ?? path }), 'success');
      setPath('');
      setError(undefined);
      onClose();
      reload();
      if (p) go(href.project(p.id));
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog.Root open={open} onOpenChange={(e) => !e.open && onClose()} placement="center">
      <Portal>
        <Dialog.Backdrop />
        <Dialog.Positioner>
          <Dialog.Content>
            <Dialog.Header>
              <Dialog.Title>{t('addProject.title')}</Dialog.Title>
            </Dialog.Header>
            <Dialog.Body>
              <Field.Root invalid={!!error}>
                <Field.Label>{t('addProject.path')}</Field.Label>
                <Input
                  fontFamily="mono"
                  placeholder={t('addProject.placeholder')}
                  value={path}
                  onChange={(e) => setPath(e.target.value)}
                  onKeyDown={(e) => e.key === 'Enter' && add()}
                  autoFocus
                  data-testid="add-project-path"
                />
                {error ? (
                  <Field.ErrorText>{error}</Field.ErrorText>
                ) : (
                  <Field.HelperText>{t('addProject.help')}</Field.HelperText>
                )}
              </Field.Root>
            </Dialog.Body>
            <Dialog.Footer>
              <Button variant="outline" onClick={onClose}>
                {t('common.cancel')}
              </Button>
              <Button onClick={add} loading={busy} disabled={!path.trim()} data-testid="add-project-submit">
                {t('common.add')}
              </Button>
            </Dialog.Footer>
            <Dialog.CloseTrigger asChild>
              <CloseButton size="sm" />
            </Dialog.CloseTrigger>
          </Dialog.Content>
        </Dialog.Positioner>
      </Portal>
    </Dialog.Root>
  );
}
