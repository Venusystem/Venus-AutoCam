import { useQuery } from '@tanstack/react-query';
import { CheckCircle2, Clock, ShieldAlert, XCircle } from 'lucide-react';
import { api } from '@/lib/api';
import { formatDateTime, formatDuration, formatNumber, formatRelative, humanize, usagePercent } from '@/lib/format';
import { ErrorState, Kpi, PageHeader, Panel, TableSkeleton } from '@/components/common';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Progress } from '@/components/ui/progress';
import { cn } from '@/lib/utils';

function UsageRow({ label, used, limit }: { label: string; used: number; limit: number }) {
  const pct = usagePercent(used, limit);
  const tone = pct === null ? '' : pct >= 100 ? 'bg-bad' : pct >= 85 ? 'bg-warn' : '';
  const id = `usage-${label.replace(/\s+/g, '-').toLowerCase()}`;
  return (
    <div className="grid gap-1.5">
      <div className="flex items-baseline justify-between text-sm">
        <span id={id} className="font-medium">{label}</span>
        <span className="tabular-nums text-muted-foreground">
          {formatNumber(used)} / {limit > 0 ? formatNumber(limit) : 'Unlimited'}
        </span>
      </div>
      <Progress value={pct ?? 0} aria-labelledby={id} indicatorClassName={cn(tone)} />
      {pct !== null && pct >= 100 && <p className="text-xs text-bad">Limit reached — new items will be rejected or left unlicensed.</p>}
    </div>
  );
}

export default function SubscriptionView() {
  const q = useQuery({ queryKey: ['subscription'], queryFn: api.subscription });
  if (q.isPending) return <><PageHeader title="Subscription" /><TableSkeleton rows={6} cols={2} /></>;
  if (q.isError) return <><PageHeader title="Subscription" /><ErrorState error={q.error} onRetry={() => void q.refetch()} /></>;
  const { package: pkg, usage, status, grace_until } = q.data;
  const l = pkg.limits;
  return (
    <div className="grid gap-4">
      <PageHeader title="Subscription" description={`Package: ${pkg.name}`} actions={<Badge tone={status === 'active' ? 'good' : status === 'grace' ? 'warn' : 'bad'}>{humanize(status)}</Badge>} />
      {status === 'grace' && (
        <Alert variant="warning">
          <Clock />
          <div>
            <AlertTitle>Grace period</AlertTitle>
            <AlertDescription>
              Your subscription needs renewal{grace_until ? ` by ${formatDateTime(grace_until)} (${formatRelative(grace_until)})` : ''}. Monitoring continues
              until then; afterwards the service is suspended.
            </AlertDescription>
          </div>
        </Alert>
      )}
      {status === 'suspended' && (
        <Alert variant="destructive">
          <ShieldAlert />
          <div>
            <AlertTitle>Suspended</AlertTitle>
            <AlertDescription>The subscription is suspended. Contact ATOVA Technologies to restore service.</AlertDescription>
          </div>
        </Alert>
      )}
      <Panel title="Usage vs package limits">
        <div className="grid gap-5 p-4 md:grid-cols-2">
          <UsageRow label="Cameras" used={usage.cameras} limit={l.cameras} />
          <UsageRow label="NVRs" used={usage.nvrs} limit={l.nvrs} />
          <UsageRow label="Sites" used={usage.sites} limit={l.sites} />
          <UsageRow label="Users" used={usage.users} limit={l.users} />
          <UsageRow label="SMS this month" used={usage.sms_this_month} limit={l.sms_monthly} />
        </div>
      </Panel>
      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <Kpi label="Fastest check interval" value={formatDuration(l.min_interval_seconds)} />
        <Kpi label="Data retention" value={`${l.retention_days} days`} />
        <Kpi
          label="Reports"
          value={l.reports ? 'Included' : 'Not included'}
          tone={l.reports ? 'good' : 'neutral'}
          icon={l.reports ? <CheckCircle2 /> : <XCircle />}
        />
        <Kpi label="Package ID" value={<span className="font-mono text-base">{pkg.id}</span>} />
      </div>
      {l.features.length > 0 && (
        <Panel title="Features">
          <ul className="flex flex-wrap gap-2 p-4">
            {l.features.map((f) => (
              <li key={f}><Badge tone="info">{humanize(f)}</Badge></li>
            ))}
          </ul>
        </Panel>
      )}
    </div>
  );
}
