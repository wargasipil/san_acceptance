import { createContext, type ReactNode, useContext, useMemo } from 'react';
import type { ProjectSummary } from '../gen/san/acceptance/v1/project_pb';
import { type Loaded, useLoad, useReloadOn } from '../lib/live';

// The project list (ListProjects) shared by the sidebar and All projects: one
// call, reloaded when the change feed says a project, its scenarios or its
// runs changed (a burst of test results is one reload).

interface Projects extends Loaded<ProjectSummary[]> {
  byId(id: bigint): ProjectSummary | undefined;
}

const ProjectsContext = createContext<Projects | null>(null);

export function ProjectsProvider({ children }: { children: ReactNode }) {
  const loaded = useLoad(async (api) => (await api.projects.listProjects({})).projects, []);
  useReloadOn(
    (ev) =>
      ev.event.case === 'projectChanged' ||
      ev.event.case === 'scenarioChanged' ||
      ev.event.case === 'runStarted' ||
      ev.event.case === 'runFinished' ||
      ev.event.case === 'runUpdated' ||
      ev.event.case === 'testFinished' ||
      ev.event.case === 'manualResult',
    loaded.reload,
    600,
  );
  const value = useMemo<Projects>(
    () => ({ ...loaded, byId: (id) => loaded.data?.find((p) => p.project?.id === id) }),
    [loaded],
  );
  return <ProjectsContext.Provider value={value}>{children}</ProjectsContext.Provider>;
}

export function useProjects(): Projects {
  const v = useContext(ProjectsContext);
  if (!v) throw new Error('useProjects outside ProjectsProvider');
  return v;
}
