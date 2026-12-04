import { type Timestamp, timestampDate } from '@bufbuild/protobuf/wkt';
import {
  Outcome,
  RunState,
  ScenarioStatus,
  TestType,
  Trigger,
  Warning,
} from '../gen/san/acceptance/v1/types_pb';
import type { I18n, Key } from '../i18n';

// Labels and small helpers for the API's enums, shared by the page and the
// side panel.

export const statuses = [
  ScenarioStatus.PROPOSED,
  ScenarioStatus.AGREED,
  ScenarioStatus.BUILT,
  ScenarioStatus.APPROVED,
  ScenarioStatus.REJECTED,
] as const;

export const types = [TestType.UNIT, TestType.INTEGRATION, TestType.E2E, TestType.MANUAL] as const;
export const automatedTypes = [TestType.UNIT, TestType.INTEGRATION, TestType.E2E] as const;

const statusKeys: Record<number, Key> = {
  [ScenarioStatus.PROPOSED]: 'status.proposed',
  [ScenarioStatus.AGREED]: 'status.agreed',
  [ScenarioStatus.BUILT]: 'status.built',
  [ScenarioStatus.APPROVED]: 'status.approved',
  [ScenarioStatus.REJECTED]: 'status.rejected',
};

export function statusLabel(t: I18n['t'], s: ScenarioStatus): string {
  return statusKeys[s] ? t(statusKeys[s]) : '?';
}

// statusPalette is the badge colour of a status (the mockups': grey, blue,
// purple, green, red).
export function statusPalette(s: ScenarioStatus): string {
  switch (s) {
    case ScenarioStatus.AGREED:
      return 'blue';
    case ScenarioStatus.BUILT:
      return 'purple';
    case ScenarioStatus.APPROVED:
      return 'green';
    case ScenarioStatus.REJECTED:
      return 'red';
    default:
      return 'gray';
  }
}

const typeKeys: Record<number, Key> = {
  [TestType.UNIT]: 'type.unit',
  [TestType.INTEGRATION]: 'type.integration',
  [TestType.E2E]: 'type.e2e',
  [TestType.MANUAL]: 'type.manual',
};

export function typeLabel(t: I18n['t'], type: TestType): string {
  return typeKeys[type] ? t(typeKeys[type]) : '?';
}

export function typeLetter(type: TestType): string {
  return { [TestType.UNIT]: 'U', [TestType.INTEGRATION]: 'I', [TestType.E2E]: 'E', [TestType.MANUAL]: 'M' }[type as number] ?? '?';
}

const outcomeKeys: Record<number, Key> = {
  [Outcome.PASS]: 'outcome.pass',
  [Outcome.FAIL]: 'outcome.fail',
  [Outcome.SKIP]: 'outcome.skip',
  [Outcome.ERROR]: 'outcome.error',
  [Outcome.RUNNING]: 'outcome.running',
  [Outcome.PENDING]: 'outcome.pending',
};

export function outcomeLabel(t: I18n['t'], o: Outcome): string {
  return outcomeKeys[o] ? t(outcomeKeys[o]) : '–';
}

export function failed(o: Outcome): boolean {
  return o === Outcome.FAIL || o === Outcome.ERROR;
}

const stateKeys: Record<number, Key> = {
  [RunState.RUNNING]: 'state.running',
  [RunState.PASSED]: 'state.passed',
  [RunState.FAILED]: 'state.failed',
  [RunState.STOPPED]: 'state.stopped',
  [RunState.ERROR]: 'state.error',
};

export function stateLabel(t: I18n['t'], s: RunState): string {
  return stateKeys[s] ? t(stateKeys[s]) : '?';
}

export function statePalette(s: RunState): string {
  switch (s) {
    case RunState.RUNNING:
      return 'blue';
    case RunState.PASSED:
      return 'green';
    case RunState.FAILED:
    case RunState.ERROR:
      return 'red';
    default:
      return 'gray';
  }
}

const triggerKeys: Record<number, Key> = {
  [Trigger.PAGE]: 'trigger.page',
  [Trigger.CLI]: 'trigger.cli',
  [Trigger.MCP]: 'trigger.mcp',
  [Trigger.WATCH]: 'trigger.watch',
  [Trigger.SIDE_PANEL]: 'trigger.sidePanel',
};

export function triggerLabel(t: I18n['t'], tr: Trigger): string {
  return triggerKeys[tr] ? t(triggerKeys[tr]) : '?';
}

const warningKeys: Record<number, Key> = {
  [Warning.FAILING]: 'warning.failing',
  [Warning.APPROVED_BUT_FAILING]: 'warning.approvedButFailing',
  [Warning.NO_TEST]: 'warning.noTest',
};

export function warningLabel(t: I18n['t'], w: Warning): string {
  return warningKeys[w] ? t(warningKeys[w]) : '?';
}

export function dateOf(ts: Timestamp | undefined): Date | undefined {
  if (!ts) return undefined;
  const d = timestampDate(ts);
  return d.getTime() > 0 ? d : undefined;
}

// ago is a short relative time ("12 min ago", "yesterday").
export function ago(t: I18n['t'], ts: Timestamp | undefined, now = Date.now()): string {
  const d = dateOf(ts);
  if (!d) return '';
  const s = Math.max(0, (now - d.getTime()) / 1000);
  if (s < 60) return t('time.justNow');
  if (s < 3600) return t('time.minutes', { n: Math.floor(s / 60) });
  if (s < 86400) return t('time.hours', { n: Math.floor(s / 3600) });
  if (s < 2 * 86400) return t('time.yesterday');
  return t('time.days', { n: Math.floor(s / 86400) });
}

// clock is a run's length as 0:34 or 1:02:03.
export function clock(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

// seconds shows a test's duration (0.4s, 12s).
export function seconds(ms: bigint | number): string {
  const n = Number(ms);
  if (!n) return '';
  return n < 10_000 ? `${(n / 1000).toFixed(1)}s` : `${Math.round(n / 1000)}s`;
}

export function fullTime(ts: Timestamp | undefined): string {
  const d = dateOf(ts);
  return d ? d.toLocaleString() : '';
}
