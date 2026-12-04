import { Badge, Box, type BoxProps, Center, Flex, type FlexProps, HStack, Spinner, type StackProps, Text } from '@chakra-ui/react';
import { type ComponentProps, createContext, type ReactNode, useContext } from 'react';
import type { Run, TypeResult } from '../gen/san/acceptance/v1/types_pb';
import { Outcome, RunState, ScenarioStatus, type TestType, Warning } from '../gen/san/acceptance/v1/types_pb';
import { useT } from '../i18n';
import type { ConnState } from '../lib/live';
import {
  outcomeLabel,
  stateLabel,
  statePalette,
  statusLabel,
  statusPalette,
  typeLabel,
  typeLetter,
  types,
  warningLabel,
} from '../lib/format';

// Small pieces shared by the full page and the side panel, styled after the
// mockups (docs/mockups) with Chakra's semantic tokens so dark mode follows.

export function StatusBadge({ status, ...rest }: { status: ScenarioStatus } & ComponentProps<typeof Badge>) {
  const { t } = useT();
  return (
    <Badge colorPalette={statusPalette(status)} variant="subtle" fontWeight="semibold" {...rest}>
      {statusLabel(t, status)}
    </Badge>
  );
}

export function RunStateBadge({ run, extra }: { run: Run; extra?: ReactNode }) {
  const { t } = useT();
  return (
    <Badge colorPalette={statePalette(run.state)} variant="subtle" fontWeight="semibold">
      {run.state === RunState.RUNNING ? '● ' : ''}
      {stateLabel(t, run.state)}
      {extra}
    </Badge>
  );
}

// ---- tags -------------------------------------------------------------------

// TagColors are the project's tag colours (san_acceptance.yaml `tags`):
// a Chakra palette name, a common colour name, or a #hex.
export const TagColors = createContext<Record<string, string>>({});

const palettes = ['blue', 'purple', 'cyan', 'pink', 'green', 'orange', 'teal', 'yellow'];
const aliases: Record<string, string> = {
  amber: 'yellow',
  gold: 'yellow',
  violet: 'purple',
  indigo: 'blue',
  sky: 'cyan',
  emerald: 'green',
  lime: 'green',
  rose: 'pink',
  fuchsia: 'pink',
  magenta: 'pink',
  slate: 'gray',
  zinc: 'gray',
  neutral: 'gray',
  stone: 'gray',
  grey: 'gray',
};
const known = new Set([...palettes, 'gray', 'red']);

function hash(s: string): number {
  let h = 0;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) | 0;
  return Math.abs(h);
}

export function tagStyle(tag: string, colors: Record<string, string>): BoxProps {
  const c = (colors[tag] ?? '').trim().toLowerCase();
  if (/^#[0-9a-f]{3,8}$/.test(c)) return { bg: `color-mix(in srgb, ${c} 18%, transparent)`, color: c };
  const p = aliases[c] ?? (known.has(c) ? c : palettes[hash(tag) % palettes.length]);
  return { bg: `${p}.subtle`, color: `${p}.fg` };
}

export function TagChip({ tag, children, ...rest }: { tag: string; children?: ReactNode } & BoxProps) {
  const colors = useContext(TagColors);
  return (
    <Box
      as="span"
      display="inline-flex"
      alignItems="center"
      gap="1"
      px="7px"
      borderRadius="full"
      fontSize="11px"
      fontWeight="semibold"
      lineHeight="18px"
      whiteSpace="nowrap"
      {...tagStyle(tag, colors)}
      {...rest}
    >
      {tag}
      {children}
    </Box>
  );
}

export function Tags({ tags, ...rest }: { tags: string[] } & FlexProps) {
  if (tags.length === 0) return null;
  return (
    <Flex gap="1" wrap="wrap" {...rest}>
      {tags.map((t) => (
        <TagChip key={t} tag={t} />
      ))}
    </Flex>
  );
}

// ---- coverage pills ------------------------------------------------------------

// Pill is one level of coverage: U ✓ (passed), I ✗ (failed), E (no test).
export function Pill({ type, outcome }: { type: TestType; outcome?: Outcome }) {
  const { t } = useT();
  const bad = outcome === Outcome.FAIL || outcome === Outcome.ERROR;
  const ok = outcome === Outcome.PASS;
  const skip = outcome === Outcome.SKIP;
  const none = !bad && !ok && !skip;
  return (
    <Box
      as="span"
      title={`${typeLabel(t, type)}: ${none ? t('legend.noTest') : outcomeLabel(t, outcome!)}`}
      display="inline-flex"
      alignItems="center"
      justifyContent="center"
      w="30px"
      h="20px"
      borderRadius="sm"
      fontSize="11px"
      fontWeight="bold"
      bg={bad ? 'red.subtle' : ok ? 'green.subtle' : 'transparent'}
      color={bad ? 'red.fg' : ok ? 'green.fg' : 'fg.subtle'}
      borderWidth={none || skip ? '1px' : '0'}
      borderStyle={none ? 'dashed' : 'solid'}
      borderColor="border.emphasized"
      data-pill={typeLetter(type)}
      data-outcome={none ? 'none' : ok ? 'pass' : bad ? 'fail' : 'skip'}
    >
      {typeLetter(type)}
      {ok ? ' ✓' : bad ? ' ✗' : skip ? ' –' : ''}
    </Box>
  );
}

export function CoveragePills({ coverage, ...rest }: { coverage: TypeResult[] } & StackProps) {
  return (
    <HStack gap="3px" whiteSpace="nowrap" {...rest}>
      {types.map((type) => (
        <Pill key={type} type={type} outcome={coverage.find((c) => c.type === type)?.outcome} />
      ))}
    </HStack>
  );
}

// ---- warnings, outcomes, types ------------------------------------------------

export function WarnBadge({ children, danger }: { children: ReactNode; danger?: boolean }) {
  return (
    <Badge colorPalette={danger ? 'red' : 'orange'} variant="subtle" fontWeight="semibold" whiteSpace="nowrap">
      ⚠ {children}
    </Badge>
  );
}

export function WarningBadge({ warning }: { warning: Warning }) {
  const { t } = useT();
  return <WarnBadge danger={warning !== Warning.NO_TEST}>{warningLabel(t, warning)}</WarnBadge>;
}

// OutcomeMark is ✓ / ✗ / – / ● with colour; withLabel adds the word.
export function OutcomeMark({ outcome, withLabel }: { outcome: Outcome; withLabel?: boolean }) {
  const { t } = useT();
  const label = withLabel ? ' ' + outcomeLabel(t, outcome) : '';
  switch (outcome) {
    case Outcome.PASS:
      return (
        <Text as="span" color="green.fg" fontWeight="bold" whiteSpace="nowrap">
          ✓{label}
        </Text>
      );
    case Outcome.FAIL:
    case Outcome.ERROR:
      return (
        <Text as="span" color="red.fg" fontWeight="bold" whiteSpace="nowrap">
          ✗{label}
        </Text>
      );
    case Outcome.RUNNING:
      return (
        <Text as="span" color="blue.fg" fontWeight="bold" whiteSpace="nowrap">
          ●{label}
        </Text>
      );
    case Outcome.PENDING:
      return (
        <Text as="span" color="fg.subtle" whiteSpace="nowrap">
          {withLabel ? outcomeLabel(t, outcome) : '…'}
        </Text>
      );
    case Outcome.SKIP:
      return (
        <Text as="span" color="fg.muted" whiteSpace="nowrap">
          –{label}
        </Text>
      );
    default:
      return (
        <Text as="span" color="fg.subtle">
          –
        </Text>
      );
  }
}

export function TypeChip({ type }: { type: TestType }) {
  const { t } = useT();
  return (
    <Box
      as="span"
      display="inline-block"
      px="6px"
      borderRadius="sm"
      fontSize="11px"
      fontWeight="semibold"
      bg="bg.muted"
      color="fg.muted"
      borderWidth="1px"
      borderColor="border"
      whiteSpace="nowrap"
    >
      {typeLabel(t, type)}
    </Box>
  );
}

// ---- layout bits ---------------------------------------------------------------------

export function Stat({ value, label, color, ...rest }: { value: ReactNode; label: ReactNode; color?: string } & BoxProps) {
  return (
    <Box borderWidth="1px" borderColor="border" borderRadius="lg" px="14px" py="10px" minW="112px" {...rest}>
      <Text fontSize="20px" fontWeight="bold" color={color} lineHeight="1.3">
        {value}
      </Text>
      <Text fontSize="12px" color="fg.muted">
        {label}
      </Text>
    </Box>
  );
}

export function Section({ children, ...rest }: { children: ReactNode } & BoxProps) {
  return (
    <Box fontSize="12px" fontWeight="semibold" color="fg.muted" textTransform="uppercase" letterSpacing="0.05em" mb="6px" {...rest}>
      {children}
    </Box>
  );
}

export function Card({ children, ...rest }: { children: ReactNode } & BoxProps) {
  return (
    <Box borderWidth="1px" borderColor="border" borderRadius="xl" p="16px" bg="bg" {...rest}>
      {children}
    </Box>
  );
}

// Pre is the dark output block of the mockups (dark in both themes).
export function Pre({ children, ...rest }: { children: ReactNode } & BoxProps) {
  return (
    <Box
      as="pre"
      m="0"
      bg="#18181b"
      color="#e4e4e7"
      borderRadius="lg"
      px="14px"
      py="12px"
      fontFamily="mono"
      fontSize="12px"
      lineHeight="1.5"
      overflow="auto"
      whiteSpace="pre-wrap"
      wordBreak="break-word"
      {...rest}
    >
      {children}
    </Box>
  );
}

export function Mono({ children, ...rest }: { children: ReactNode } & BoxProps) {
  return (
    <Box as="span" fontFamily="mono" fontSize="12.5px" {...rest}>
      {children}
    </Box>
  );
}

export function Muted({ children, ...rest }: { children: ReactNode } & BoxProps) {
  return (
    <Box as="span" color="fg.muted" fontSize="12px" {...rest}>
      {children}
    </Box>
  );
}

// Bar is a thin stacked bar (status mix, run progress).
export function Bar({ parts, h = '8px' }: { parts: { value: number; color: string; key: string }[]; h?: string }) {
  const total = parts.reduce((a, p) => a + p.value, 0);
  return (
    <Flex h={h} borderRadius="full" bg="bg.muted" overflow="hidden">
      {total > 0 &&
        parts.map((p) =>
          p.value > 0 ? <Box key={p.key} h="100%" w={`${(p.value * 100) / total}%`} bg={p.color} transition="width .3s" /> : null,
        )}
    </Flex>
  );
}

export const statusColors: Record<string, string> = {
  approved: '#22c55e',
  built: '#8b5cf6',
  agreed: '#3b82f6',
  proposed: '#d4d4d8',
  rejected: '#ef4444',
};

const statusOrder = [ScenarioStatus.APPROVED, ScenarioStatus.BUILT, ScenarioStatus.AGREED, ScenarioStatus.PROPOSED, ScenarioStatus.REJECTED];
const statusName: Record<number, string> = {
  [ScenarioStatus.PROPOSED]: 'proposed',
  [ScenarioStatus.AGREED]: 'agreed',
  [ScenarioStatus.BUILT]: 'built',
  [ScenarioStatus.APPROVED]: 'approved',
  [ScenarioStatus.REJECTED]: 'rejected',
};

// StatusMix is a project's scenarios by status: the legend and the bar.
export function StatusMix({ counts, total }: { counts: { status: ScenarioStatus; count: number }[]; total: number }) {
  const { t, n } = useT();
  const of = (s: ScenarioStatus) => counts.find((c) => c.status === s)?.count ?? 0;
  const parts = statusOrder.map((s) => ({ key: statusName[s], value: of(s), color: statusColors[statusName[s]] }));
  return (
    <>
      <Flex justify="space-between" fontSize="13px" mb="6px" columnGap="2" wrap="wrap">
        <Text fontWeight="bold" whiteSpace="nowrap">
          {n('projects.scenarios', total)}
        </Text>
        <Muted textAlign="right">
          {statusOrder
            .filter((s) => of(s) > 0)
            .map((s) => `${of(s)} ${statusLabel(t, s)}`)
            .join(' · ')}
        </Muted>
      </Flex>
      <Bar parts={parts} />
    </>
  );
}

export function Loading() {
  const { t } = useT();
  return (
    <Center py="10" color="fg.muted" gap="2">
      <Spinner size="sm" /> {t('common.loading')}
    </Center>
  );
}

export function ErrorBox({ error, onRetry }: { error: string; onRetry?: () => void }) {
  const { t } = useT();
  return (
    <Box borderWidth="1px" borderColor="red.muted" bg="red.subtle" color="red.fg" borderRadius="lg" p="3" fontSize="13px">
      {t('common.couldNotLoad', { error })}
      {onRetry && (
        <Box as="button" ml="2" textDecoration="underline" onClick={onRetry}>
          {t('common.retry')}
        </Box>
      )}
    </Box>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return (
    <Box py="8" textAlign="center" color="fg.muted" fontSize="13px">
      {children}
    </Box>
  );
}

// ConnDot is the connection's coloured dot.
export function ConnDot({ conn }: { conn: ConnState }) {
  const color = conn.state === 'connected' ? 'green.500' : conn.state === 'connecting' ? 'yellow.500' : 'red.500';
  return <Box as="span" display="inline-block" w="8px" h="8px" borderRadius="full" bg={color} flexShrink={0} />;
}

