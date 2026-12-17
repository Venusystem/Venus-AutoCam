import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Pencil, Plus } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { useAction } from '@/lib/session';
import { formatDuration } from '@/lib/format';
import type { Package, PackageLimits } from '@/lib/types';
import { EmptyState, Panel, QueryView } from '@/components/common';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Field, Label } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';

const NUMERIC: { key: Exclude<keyof PackageLimits, 'reports' | 'features'>; label: string; hint?: string }[] = [
  { key: 'cameras', label: 'Cameras' },
  { key: 'nvrs', label: 'NVRs' },
  { key: 'sites', label: 'Sites' },
  { key: 'users', label: 'Users' },
  { key: 'sms_monthly', label: 'SMS per month' },
  { key: 'min_interval_seconds', label: 'Min check interval (s)' },
  { key: 'retention_days', label: 'Retention (days)' },
];

const EMPTY: Package = {
  id: '',
  name: '',
  limits: { cameras: 0, nvrs: 0, sites: 0, users: 0, sms_monthly: 0, min_interval_seconds: 60, retention_days: 90, reports: true, features: [] },
};

function PackageDialog({ pkg, onClose }: { pkg: Package | null; onClose: () => void }) {
  const [p, setP] = useState<Package>(pkg ?? EMPTY);
  const [features, setFeatures] = useState((pkg?.limits.features ?? []).join(', '));
  const [error, setError] = useState<string | null>(null);
  const save = useAction((b: Package) => api.admin.savePackage(b), { invalidate: [['admin', 'packages']], success: 'Package saved', silentError: true });
  const setLimit = (k: keyof PackageLimits, v: unknown) => setP({ ...p, limits: { ...p.limits, [k]: v } });

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent wide>
        <form
          className="grid gap-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (!p.id.trim() || !p.name.trim()) return setError('ID and name are required.');
            if (NUMERIC.some((n) => !Number.isFinite(p.limits[n.key]) || p.limits[n.key] < 0)) return setError('Limits must be zero or positive numbers.');
            try {
              await save.mutateAsync({
                ...p,
                id: p.id.trim(),
                name: p.name.trim(),
                limits: { ...p.limits, features: features.split(',').map((f) => f.trim()).filter(Boolean) },
              });
              onClose();
            } catch (err) {
              setError(errorMessage(err));
            }
          }}
        >
          <DialogHeader>
            <DialogTitle>{pkg ? `Edit package ${pkg.name}` : 'New package'}</DialogTitle>
            <DialogDescription>Saving stores a new version of the package. Companies on this package receive the new limits.</DialogDescription>
          </DialogHeader>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label="Package ID" htmlFor="pkg-id">
              <Input id="pkg-id" required value={p.id} disabled={!!pkg} onChange={(e) => setP({ ...p, id: e.target.value })} />
            </Field>
            <Field label="Name" htmlFor="pkg-name">
              <Input id="pkg-name" required value={p.name} onChange={(e) => setP({ ...p, name: e.target.value })} />
            </Field>
          </div>
          <div className="grid gap-4 sm:grid-cols-3">
            {NUMERIC.map((n) => (
              <Field key={n.key} label={n.label} htmlFor={`pkg-${n.key}`}>
                <Input id={`pkg-${n.key}`} type="number" min={0} step={1} required value={p.limits[n.key]} onChange={(e) => setLimit(n.key, Number(e.target.value))} />
              </Field>
            ))}
          </div>
          <div className="flex items-center gap-2">
            <Checkbox id="pkg-reports" checked={p.limits.reports} onCheckedChange={(c) => setLimit('reports', c === true)} />
            <Label htmlFor="pkg-reports">Reports included</Label>
          </div>
          <Field label="Features" htmlFor="pkg-features" hint="Comma-separated feature flags">
            <Input id="pkg-features" value={features} onChange={(e) => setFeatures(e.target.value)} />
          </Field>
          <p className="text-xs text-muted-foreground">0 means unlimited for count limits.</p>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" disabled={save.isPending}>{save.isPending ? 'Saving…' : 'Save package'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function Packages() {
  const q = useQuery({ queryKey: ['admin', 'packages'], queryFn: api.admin.packages });
  const [editing, setEditing] = useState<Package | 'new' | null>(null);
  return (
    <Panel title="Packages" actions={<Button size="sm" onClick={() => setEditing('new')}><Plus /> New package</Button>}>
      <QueryView query={q} empty={<EmptyState title="No packages defined" />}>
        {(rows) => (
          <Table>
            <THead>
              <TR>
                <TH>Package</TH>
                <TH className="text-right">Cameras</TH>
                <TH className="text-right">NVRs</TH>
                <TH className="text-right">Sites</TH>
                <TH className="text-right">Users</TH>
                <TH className="text-right">SMS/mo</TH>
                <TH>Interval</TH>
                <TH>Retention</TH>
                <TH>Reports</TH>
                <TH><span className="sr-only">Actions</span></TH>
              </TR>
            </THead>
            <TBody>
              {rows.map((p) => (
                <TR key={p.id}>
                  <TD>
                    <span className="font-medium">{p.name}</span>
                    <span className="block font-mono text-[11px] text-muted-foreground">{p.id}</span>
                  </TD>
                  <TD className="text-right tabular-nums">{p.limits.cameras || '∞'}</TD>
                  <TD className="text-right tabular-nums">{p.limits.nvrs || '∞'}</TD>
                  <TD className="text-right tabular-nums">{p.limits.sites || '∞'}</TD>
                  <TD className="text-right tabular-nums">{p.limits.users || '∞'}</TD>
                  <TD className="text-right tabular-nums">{p.limits.sms_monthly || '∞'}</TD>
                  <TD>{formatDuration(p.limits.min_interval_seconds)}</TD>
                  <TD>{p.limits.retention_days} d</TD>
                  <TD>{p.limits.reports ? <Badge tone="good">Yes</Badge> : <Badge tone="neutral">No</Badge>}</TD>
                  <TD className="text-right">
                    <Button size="sm" variant="ghost" onClick={() => setEditing(p)} aria-label={`Edit ${p.name}`}><Pencil /></Button>
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </QueryView>
      {editing && <PackageDialog pkg={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </Panel>
  );
}
