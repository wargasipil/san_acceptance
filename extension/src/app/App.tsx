import { Box, Flex } from '@chakra-ui/react';
import { useEffect } from 'react';
import { useT } from '../i18n';
import { AllProjects } from './AllProjects';
import { ProjectScreen } from './ProjectPage';
import { ProjectsProvider, useProjects } from './projects';
import { useRoute } from './route';
import { Sidebar } from './Sidebar';

// The full page (app.html): the sidebar and the screen the URL hash names.
export function App() {
  return (
    <ProjectsProvider>
      <Page />
    </ProjectsProvider>
  );
}

function Page() {
  const route = useRoute();
  const { t } = useT();
  const projects = useProjects();

  // The tab title follows the screen (San Acceptance · <project>).
  const name = route.name === 'home' ? undefined : projects.byId(route.projectId)?.project?.name;
  useEffect(() => {
    document.title = name ? `${name} · ${t('app.name')}` : t('app.name');
  }, [name, t]);

  return (
    <Flex minH="100vh" bg="bg">
      <Sidebar route={route} />
      <Box flex="1" minW="0" display="flex">
        {route.name === 'home' ? <AllProjects /> : <ProjectScreen key={String(route.projectId)} route={route} />}
      </Box>
    </Flex>
  );
}
