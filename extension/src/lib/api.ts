import { type Client, ConnectError, createClient, type Transport } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { EventService } from '../gen/san/acceptance/v1/event_pb';
import { ProjectService } from '../gen/san/acceptance/v1/project_pb';
import { RunBusySchema, RunService } from '../gen/san/acceptance/v1/run_pb';
import { ScenarioService } from '../gen/san/acceptance/v1/scenario_pb';
import { SessionService } from '../gen/san/acceptance/v1/session_pb';

// Api is one set of Connect clients for a server URL. Pages and the side
// panel get it from ApiProvider (useApi); it is rebuilt when the Server
// setting changes.
export interface Api {
  server: string;
  transport: Transport;
  projects: Client<typeof ProjectService>;
  scenarios: Client<typeof ScenarioService>;
  runs: Client<typeof RunService>;
  sessions: Client<typeof SessionService>;
  events: Client<typeof EventService>;
  // shotUrl turns a Screenshot.url ("/shots/12.png") into a full URL.
  shotUrl(path: string): string;
}

export function makeApi(server: string): Api {
  // Binary Connect, as the design says; the server also answers JSON.
  const transport = createConnectTransport({ baseUrl: server, useBinaryFormat: true });
  return {
    server,
    transport,
    projects: createClient(ProjectService, transport),
    scenarios: createClient(ScenarioService, transport),
    runs: createClient(RunService, transport),
    sessions: createClient(SessionService, transport),
    events: createClient(EventService, transport),
    shotUrl: (path) => server + (path.startsWith('/') ? path : '/' + path),
  };
}

// errorText is the message to show for a failed call.
export function errorText(e: unknown): string {
  return ConnectError.from(e).rawMessage || String(e);
}

// busyRunId is the running run's ID when StartRun was refused because
// another run of the project goes (FAILED_PRECONDITION + RunBusy).
export function busyRunId(e: unknown): bigint | undefined {
  const err = ConnectError.from(e);
  const [busy] = err.findDetails(RunBusySchema);
  return busy?.runId;
}

// hostOf shows a server URL without its scheme (127.0.0.1:7485).
export function hostOf(server: string): string {
  return server.replace(/^https?:\/\//, '');
}
