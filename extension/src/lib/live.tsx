import type { WatchResponse } from '../gen/san/acceptance/v1/event_pb';
import { createContext, type DependencyList, type ReactNode, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { type Api, errorText, makeApi } from './api';

// One Watch stream per page. LiveProvider opens EventService.Watch and keeps
// it open: on a break it shows "Disconnected, retrying" and reconnects with
// backoff (1 s doubling to 15 s). Every Ready (the first one, and each one
// after a reconnect) and every Resync bumps `epoch`, and useLoad reloads on
// a new epoch, so a screen shows what it missed. Nothing polls: screens
// reload on the events they care about (useEvents / useReloadOn).

export type ConnState =
  | { state: 'connecting' }
  | { state: 'connected'; serverVersion: string }
  | { state: 'disconnected'; retryAt: number; error: string };

interface Live {
  api: Api;
  conn: ConnState;
  epoch: number;
  subscribe(fn: (ev: WatchResponse) => void): () => void;
  // setOutputRunId asks the stream for that run's output lines (a run's live
  // page); 0n for none. Changing it reopens the stream.
  setOutputRunId(id: bigint): void;
}

const LiveContext = createContext<Live | null>(null);

// A stream with no message (not even a heartbeat, every 15 s) for this long
// is taken as dead.
const silenceMs = 45_000;
const maxBackoffMs = 15_000;

export function LiveProvider({ server, children }: { server: string; children: ReactNode }) {
  const api = useMemo(() => makeApi(server), [server]);
  const [conn, setConn] = useState<ConnState>({ state: 'connecting' });
  const [epoch, setEpoch] = useState(0);
  const [outputRunId, setOutputRunId] = useState<bigint>(0n);
  const listeners = useRef(new Set<(ev: WatchResponse) => void>());

  useEffect(() => {
    const stop = new AbortController();
    let delay = 1000;
    void (async () => {
      while (!stop.signal.aborted) {
        const call = new AbortController();
        const onStop = () => call.abort();
        stop.signal.addEventListener('abort', onStop);
        let timer: ReturnType<typeof setTimeout> | undefined;
        const kick = () => {
          clearTimeout(timer);
          timer = setTimeout(() => call.abort(), silenceMs);
        };
        let error = 'the stream ended';
        try {
          kick();
          for await (const msg of api.events.watch({ outputRunId }, { signal: call.signal })) {
            kick();
            switch (msg.event.case) {
              case 'ready':
                delay = 1000;
                setConn({ state: 'connected', serverVersion: msg.event.value.serverVersion });
                setEpoch((e) => e + 1);
                break;
              case 'resync':
                setEpoch((e) => e + 1);
                break;
            }
            for (const fn of listeners.current) {
              try {
                fn(msg);
              } catch (e) {
                console.error('san_acceptance: event handler failed', e);
              }
            }
          }
        } catch (e) {
          error = errorText(e);
        } finally {
          clearTimeout(timer);
          stop.signal.removeEventListener('abort', onStop);
        }
        if (stop.signal.aborted) return;
        setConn({ state: 'disconnected', retryAt: Date.now() + delay, error });
        await new Promise<void>((resolve) => {
          const t = setTimeout(resolve, delay);
          stop.signal.addEventListener('abort', () => {
            clearTimeout(t);
            resolve();
          });
        });
        delay = Math.min(delay * 2, maxBackoffMs);
      }
    })();
    return () => stop.abort();
  }, [api, outputRunId]);

  // A new server: start over as connecting.
  useEffect(() => setConn({ state: 'connecting' }), [api]);

  const subscribe = useCallback((fn: (ev: WatchResponse) => void) => {
    listeners.current.add(fn);
    return () => {
      listeners.current.delete(fn);
    };
  }, []);

  const value = useMemo<Live>(
    () => ({ api, conn, epoch, subscribe, setOutputRunId }),
    [api, conn, epoch, subscribe],
  );
  return <LiveContext.Provider value={value}>{children}</LiveContext.Provider>;
}

function useLive(): Live {
  const v = useContext(LiveContext);
  if (!v) throw new Error('useLive outside LiveProvider');
  return v;
}

export function useApi(): Api {
  return useLive().api;
}

export function useConn(): ConnState {
  return useLive().conn;
}

export function useEpoch(): number {
  return useLive().epoch;
}

// useEvents calls each for every event while the component is mounted. The
// latest `each` is used, so it may close over state freely.
export function useEvents(each: (ev: WatchResponse) => void): void {
  const { subscribe } = useLive();
  const ref = useRef(each);
  ref.current = each;
  useEffect(() => subscribe((ev) => ref.current(ev)), [subscribe]);
}

// useReloadOn calls reload (at most once per `ms`, trailing) after events
// that match; a burst of test results is one reload.
export function useReloadOn(match: (ev: WatchResponse) => boolean, reload: () => void, ms = 400): void {
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const reloadRef = useRef(reload);
  reloadRef.current = reload;
  useEffect(() => () => clearTimeout(timer.current), []);
  useEvents((ev) => {
    if (!match(ev) || timer.current !== undefined) return;
    timer.current = setTimeout(() => {
      timer.current = undefined;
      reloadRef.current();
    }, ms);
  });
}

// useOutputRun streams a run's output lines while the component is mounted.
export function useOutputRun(runId: bigint, on: boolean): void {
  const { setOutputRunId } = useLive();
  useEffect(() => {
    if (!on) return;
    setOutputRunId(runId);
    return () => setOutputRunId(0n);
  }, [runId, on, setOutputRunId]);
}

// projectOf is the project an event is about (0n when it names none).
export function projectOf(ev: WatchResponse): bigint {
  switch (ev.event.case) {
    case 'projectChanged':
    case 'scenarioChanged':
    case 'testStarted':
    case 'testFinished':
    case 'testEnded':
    case 'manualResult':
      return ev.event.value.projectId;
    case 'runStarted':
    case 'runUpdated':
    case 'runFinished':
      return ev.event.value.run?.projectId ?? 0n;
    default:
      return 0n;
  }
}

export interface Loaded<T> {
  data: T | undefined;
  error: string | undefined;
  loading: boolean;
  reload(): void;
  setData(fn: (old: T | undefined) => T | undefined): void;
}

// useLoad runs load when deps change, on reload(), and on every new epoch
// (after the stream connects again or resyncs). The data stays while a
// reload runs, so the screen does not flash; answers that arrive out of
// order are dropped. New deps forget the old data, unless keep is set (the
// side panel keeps its project while the tab's address changes, so an open
// scenario and its unsaved screenshots survive the app's navigation).
export function useLoad<T>(load: (api: Api) => Promise<T>, deps: DependencyList, opts?: { keep?: boolean }): Loaded<T> {
  const { api, epoch } = useLive();
  const [data, setData] = useState<T>();
  const [error, setError] = useState<string>();
  const [loading, setLoading] = useState(true);
  const [tick, setTick] = useState(0);
  const seq = useRef(0);
  const loadRef = useRef(load);
  loadRef.current = load;

  useEffect(() => {
    const n = ++seq.current;
    setLoading(true);
    loadRef.current(api).then(
      (v) => {
        if (n !== seq.current) return;
        setData(v);
        setError(undefined);
        setLoading(false);
      },
      (e) => {
        if (n !== seq.current) return;
        setError(errorText(e));
        setLoading(false);
      },
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api, epoch, tick, ...deps]);

  // Different deps (another project): forget the old data.
  const first = useRef(true);
  const keep = !!opts?.keep;
  useEffect(() => {
    if (first.current) {
      first.current = false;
      return;
    }
    if (keep) return;
    setData(undefined);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);

  const reload = useCallback(() => setTick((t) => t + 1), []);
  return useMemo(() => ({ data, error, loading, reload, setData }), [data, error, loading, reload]);
}
