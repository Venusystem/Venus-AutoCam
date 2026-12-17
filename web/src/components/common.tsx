import { useState, type ReactNode } from 'react';
import type { UseQueryResult } from '@tanstack/react-query';
import {
  AlertOctagon,
  AlertTriangle,
  CheckCircle2,
  CircleDashed,
  CircleSlash,
  Copy,
  Check as CheckIcon,
  HelpCircle,
  Inbox,
  Lock,
  Unplug,
  WifiOff,
} from 'lucide-react';
import { Badge } from './ui/badge';
import { Button } from './ui/button';
import { Skeleton } from './ui/skeleton';
import { Alert, AlertDescription, AlertTitle } from './ui/alert';
import { Card } from './ui/card';
import { errorMessage, isApiError } from '@/lib/api';
import { checkMeta, healthMeta, SEVERITY_TONE, STATE_TONE, type Tone } from '@/lib/health';
import { humanize } from '@/lib/format';
import type { IncidentState, Severity } from '@/lib/types';
import { cn } from '@/lib/utils';

export function PageHeader({ title, description, actions }: { title: string; description?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="mb-4 flex flex-wrap items-end justify-between gap-3">
      <div className="min-w-0">
        <h1 className="text-xl font-semibold tracking-tight">{title}</h1>
        {description && <p className="text-sm text-muted-foreground">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  );
}

export function EmptyState({ title, children, icon }: { title: string; children?: ReactNode; icon?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center gap-2 px-4 py-10 text-center text-muted-foreground">
      <span aria-hidden="true">{icon ?? <Inbox className="size-8 opacity-60" />}</span>
      <p className="font-medium text-foreground">{title}</p>
      {children && <div className="max-w-md text-sm">{children}</div>}
    </div>
  );
}

/** Error panel. 403 forbidden → permission message; others show server message + retry. */
export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  if (isApiError(error) && error.status === 403 && error.code !== 'suspended') {
    return (
      <Alert variant="warning">
        <Lock />
        <div>
          <AlertTitle>You don't have permission to view this</AlertTitle>
          <AlertDescription>Ask a company administrator to grant the required permission to your role.</AlertDescription>
        </div>
      </Alert>
    );
  }
  return (
    <Alert variant="destructive">
      <AlertTriangle />
      <div className="flex-1">
        <AlertTitle>Could not load data</AlertTitle>
        <AlertDescription>{errorMessage(error)}</AlertDescription>
      </div>
      {onRetry && (
        <Button size="sm" variant="outline" onClick={onRetry}>
          Retry
        </Button>
      )}
    </Alert>
  );
}

export function TableSkeleton({ rows = 5, cols = 4 }: { rows?: number; cols?: number }) {
  return (
    <div className="space-y-2 p-3" aria-busy="true" aria-label="Loading">
      {Array.from({ length: rows }, (_, r) => (
        <div key={r} className="flex gap-3">
          {Array.from({ length: cols }, (_, c) => (
            <Skeleton key={c} className="h-5 flex-1" />
          ))}
        </div>
      ))}
    </div>
  );
}

/** Renders loading / error / empty / content for a list query. */
export function QueryView<T>({
  query,
  empty,
  children,
  skeleton,
}: {
  query: Pick<UseQueryResult<T[]>, 'isPending' | 'isError' | 'error' | 'refetch'> & { data: T[] | undefined };
  empty: ReactNode;
  children: (data: T[]) => ReactNode;
  skeleton?: ReactNode;
}) {
  if (query.isPending) return <>{skeleton ?? <TableSkeleton />}</>;
  if (query.isError) return <div className="p-3"><ErrorState error={query.error} onRetry={() => void query.refetch()} /></div>;
  const data = query.data ?? [];
  if (!data.length) return <>{empty}</>;
  return <>{children(data)}</>;
}

const HEALTH_ICON: Record<string, ReactNode> = {
  healthy: <CheckCircle2 />,
  offline: <WifiOff />,
  degraded: <AlertOctagon />,
  unverified: <HelpCircle />,
  parent_unavailable: <Unplug />,
  unlicensed: <CircleSlash />,
};

export function HealthBadge({ health, className }: { health: string; className?: string }) {
  const m = healthMeta(health);
  return (
    <Badge tone={m.tone} className={className} title={m.description}>
      {HEALTH_ICON[health] ?? <CircleDashed />}
      {m.label}
      {m.fault && <span className="sr-only"> (fault)</span>}
      {!m.fault && m.tone === 'unknown' && <span className="sr-only"> (not a fault)</span>}
    </Badge>
  );
}

const CHECK_ICON: Record<string, ReactNode> = {
  PASS: <CheckCircle2 />,
  FAIL: <AlertOctagon />,
  UNKNOWN: <HelpCircle />,
  NOT_SUPPORTED: <CircleSlash />,
};

export function CheckBadge({ status }: { status: string }) {
  const m = checkMeta(status);
  return (
    <Badge tone={m.tone}>
      {CHECK_ICON[status] ?? <CircleDashed />}
      {m.label}
    </Badge>
  );
}

export function StateBadge({ state }: { state: IncidentState | string }) {
  return <Badge tone={STATE_TONE[state as IncidentState] ?? 'neutral'}>{humanize(state)}</Badge>;
}

export function SeverityBadge({ severity }: { severity: Severity | string }) {
  const tone: Tone = SEVERITY_TONE[severity as Severity] ?? 'neutral';
  return (
    <Badge tone={tone} className="uppercase tracking-wide">
      {severity}
    </Badge>
  );
}

export function ToneDot({ tone }: { tone: Tone }) {
  const map: Record<Tone, string> = {
    good: 'bg-good',
    bad: 'bg-bad',
    warn: 'bg-warn',
    info: 'bg-info',
    unknown: 'border border-dashed border-unknown bg-transparent',
    neutral: 'bg-muted-foreground/40',
  };
  return <span aria-hidden="true" className={cn('inline-block size-2.5 shrink-0 rounded-full', map[tone])} />;
}

/** One-time secret display (enrollment codes, temporary passwords) with copy button. */
export function SecretOnce({ label, value, note }: { label: string; value: string; note?: ReactNode }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  };
  return (
    <div className="grid gap-2">
      <Alert variant="warning">
        <AlertTriangle />
        <AlertDescription>This {label.toLowerCase()} is shown only once. Copy it now — it cannot be retrieved later.</AlertDescription>
      </Alert>
      <div className="flex items-center gap-2">
        <code
          aria-label={label}
          className="flex-1 select-all break-all rounded-md border bg-muted px-3 py-2 font-mono text-base tracking-wider"
        >
          {value}
        </code>
        <Button variant="outline" size="icon" onClick={() => void copy()} aria-label={`Copy ${label}`}>
          {copied ? <CheckIcon className="text-good" /> : <Copy />}
        </Button>
      </div>
      <span aria-live="polite" className="sr-only">
        {copied ? 'Copied to clipboard' : ''}
      </span>
      {note && <p className="text-xs text-muted-foreground">{note}</p>}
    </div>
  );
}

export function Kpi({
  label,
  value,
  tone,
  hint,
  icon,
  loading,
}: {
  label: string;
  value: ReactNode;
  tone?: Tone;
  hint?: ReactNode;
  icon?: ReactNode;
  loading?: boolean;
}) {
  const color: Record<Tone, string> = {
    good: 'text-good',
    bad: 'text-bad',
    warn: 'text-warn',
    info: 'text-info',
    unknown: 'text-unknown',
    neutral: 'text-foreground',
  };
  return (
    <Card className="p-4">
      <div className="flex items-center justify-between gap-2 text-sm text-muted-foreground">
        <span>{label}</span>
        {icon && <span aria-hidden="true" className={cn('[&_svg]:size-4', tone ? color[tone] : undefined)}>{icon}</span>}
      </div>
      {loading ? (
        <Skeleton className="mt-2 h-8 w-16" />
      ) : (
        <div className="mt-1 text-2xl font-semibold tabular-nums">{value}</div>
      )}
      {hint && !loading && <div className="mt-0.5 text-xs text-muted-foreground">{hint}</div>}
    </Card>
  );
}

export function Panel({ title, actions, children, className }: { title: ReactNode; actions?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <Card className={cn('overflow-hidden', className)}>
      <div className="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3">
        <h2 className="text-sm font-semibold">{title}</h2>
        {actions}
      </div>
      {children}
    </Card>
  );
}
