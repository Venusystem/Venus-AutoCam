import { Camera, HardDrive, Info } from 'lucide-react';
import type { Device } from '@/lib/types';
import { checkMeta, healthMeta } from '@/lib/health';
import { formatDateTime, formatRelative, humanize } from '@/lib/format';
import { CheckBadge, HealthBadge } from '@/components/common';
import { Sheet, SheetBody, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { cn } from '@/lib/utils';

export function DeviceDrawer({
  device,
  siteName,
  parentName,
  onOpenChange,
}: {
  device: Device | null;
  siteName: (id: string) => string;
  parentName?: (d: Device) => string | null;
  onOpenChange: (o: boolean) => void;
}) {
  const meta = device ? healthMeta(device.health) : null;
  return (
    <Sheet open={!!device} onOpenChange={onOpenChange}>
      <SheetContent>
        {device && meta && (
          <>
            <SheetHeader>
              <SheetTitle className="flex items-center gap-2">
                {device.kind === 'nvr' ? <HardDrive className="size-5" aria-hidden="true" /> : <Camera className="size-5" aria-hidden="true" />}
                {device.name}
              </SheetTitle>
              <SheetDescription>
                {device.kind.toUpperCase()} · {siteName(device.site_id)} · ID {device.device_id}
              </SheetDescription>
              <div className="mt-2 flex flex-wrap items-center gap-2">
                <HealthBadge health={device.health} />
                {!device.licensed && <span className="text-xs text-muted-foreground">Not licensed for monitoring</span>}
              </div>
            </SheetHeader>
            <SheetBody className="grid content-start gap-4">
              {meta.description && (
                <Alert variant={meta.fault ? 'destructive' : meta.tone === 'unknown' ? 'info' : 'default'}>
                  <Info />
                  <AlertDescription>{meta.description}</AlertDescription>
                </Alert>
              )}
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
                <dt className="text-muted-foreground">Site</dt>
                <dd>{siteName(device.site_id)}</dd>
                <dt className="text-muted-foreground">Agent</dt>
                <dd className="font-mono text-xs">{device.agent_id}</dd>
                {device.parent_id && (
                  <>
                    <dt className="text-muted-foreground">Parent</dt>
                    <dd>{parentName?.(device) ?? device.parent_id}</dd>
                  </>
                )}
              </dl>
              <section aria-labelledby="checks-h">
                <h3 id="checks-h" className="mb-2 text-sm font-semibold">
                  Checks
                </h3>
                {!device.checks.length && <p className="text-sm text-muted-foreground">No check results reported yet.</p>}
                <ul className="grid gap-2">
                  {device.checks.map((c) => {
                    const m = checkMeta(c.status);
                    return (
                      <li
                        key={c.check_id}
                        className={cn(
                          'rounded-md border p-3',
                          m.fault && 'border-bad/40 bg-bad/5',
                          m.tone === 'unknown' && 'border-dashed',
                        )}
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <span className="font-medium">{humanize(c.check_id)}</span>
                          <CheckBadge status={c.status} />
                        </div>
                        {c.detail && <p className="mt-1 break-words text-sm text-muted-foreground">{c.detail}</p>}
                        {m.tone === 'unknown' && (
                          <p className="mt-1 text-xs text-muted-foreground">
                            Not a fault — this check could not be verified on this device.
                          </p>
                        )}
                        <p className="mt-1 text-xs text-muted-foreground" title={formatDateTime(c.at)}>
                          Since {formatRelative(c.at)} · {formatDateTime(c.at)}
                        </p>
                      </li>
                    );
                  })}
                </ul>
              </section>
            </SheetBody>
          </>
        )}
      </SheetContent>
    </Sheet>
  );
}
