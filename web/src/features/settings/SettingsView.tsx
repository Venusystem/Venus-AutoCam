import { useEffect, useId, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { api, errorMessage } from '@/lib/api';
import { applyBranding, foregroundFor, parseHex, safeLogoUrl } from '@/lib/branding';
import { can } from '@/lib/permissions';
import { ME_KEY, useSession } from '@/lib/session';
import { toast } from '@/components/toast';
import { CompanyMark } from '@/components/logo';
import { EmptyState, PageHeader, Panel } from '@/components/common';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { SupportGrants } from './SupportGrants';

function BrandingForm() {
  const me = useSession();
  const qc = useQueryClient();
  const company = me.active_company!;
  const ids = { name: useId(), color: useId(), colorText: useId(), logo: useId() };
  const [display, setDisplay] = useState(company.branding.display_name ?? '');
  const [color, setColor] = useState(company.branding.primary_color ?? '');
  const [logo, setLogo] = useState(company.branding.logo_url ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Live preview of the brand colour; restore the saved one on unmount.
  useEffect(() => {
    applyBranding(parseHex(color) ? color : company.branding.primary_color);
  }, [color, company.branding.primary_color]);
  useEffect(() => () => applyBranding(qc.getQueryData<typeof me>(ME_KEY)?.active_company?.branding.primary_color), [qc]);

  const colorValid = !color || !!parseHex(color);
  const logoValid = !logo || !!safeLogoUrl(logo);

  return (
    <Panel title="Branding">
      <form
        className="grid gap-4 p-4 md:grid-cols-2"
        onSubmit={async (e) => {
          e.preventDefault();
          if (!colorValid) return setError('Colour must be a hex value like #1d4ed8.');
          if (!logoValid) return setError('Logo must be an https:// URL.');
          setBusy(true);
          setError(null);
          try {
            await api.updateBranding({ display_name: display.trim() || undefined, primary_color: color.trim() || undefined, logo_url: logo.trim() || undefined });
            await qc.invalidateQueries({ queryKey: ME_KEY });
            toast('Branding saved');
          } catch (err) {
            setError(errorMessage(err));
          } finally {
            setBusy(false);
          }
        }}
      >
        <div className="grid content-start gap-4">
          <Field label="Display name" htmlFor={ids.name} hint={`Shown instead of "${company.name}" in the app.`}>
            <Input id={ids.name} value={display} onChange={(e) => setDisplay(e.target.value)} maxLength={80} />
          </Field>
          <Field label="Primary colour" htmlFor={ids.colorText} error={colorValid ? null : 'Use #rgb or #rrggbb.'}>
            <div className="flex gap-2">
              <input
                id={ids.color}
                type="color"
                aria-label="Pick primary colour"
                className="h-9 w-12 cursor-pointer rounded-md border border-input bg-background p-1"
                value={parseHex(color) ? (color.length === 4 ? `#${[...color.slice(1)].map((c) => c + c).join('')}` : color) : '#1d4ed8'}
                onChange={(e) => setColor(e.target.value)}
              />
              <Input id={ids.colorText} value={color} onChange={(e) => setColor(e.target.value)} placeholder="#1d4ed8" aria-invalid={!colorValid} />
            </div>
          </Field>
          <Field label="Logo URL" htmlFor={ids.logo} hint="HTTPS image, square, at least 64×64." error={logoValid ? null : 'Must be an https:// URL.'}>
            <Input id={ids.logo} type="url" value={logo} onChange={(e) => setLogo(e.target.value)} placeholder="https://…" aria-invalid={!logoValid} />
          </Field>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
          <div>
            <Button type="submit" disabled={busy}>{busy ? 'Saving…' : 'Save branding'}</Button>
          </div>
        </div>
        <div className="grid content-start gap-3 rounded-lg border bg-muted/40 p-4">
          <p className="text-xs font-semibold uppercase tracking-wide text-muted-foreground">Preview</p>
          <CompanyMark branding={{ display_name: display, primary_color: color, logo_url: logo }} name={company.name} />
          <div className="flex gap-2">
            <Button size="sm">Primary button</Button>
            <Button size="sm" variant="outline">Secondary</Button>
          </div>
          {color && parseHex(color) && (
            <p className="text-xs text-muted-foreground">Text on this colour will be {foregroundFor(color) === '#ffffff' ? 'white' : 'black'} for readability.</p>
          )}
        </div>
      </form>
    </Panel>
  );
}

export default function SettingsView() {
  const me = useSession();
  if (!can(me, 'company.manage')) {
    return (
      <div>
        <PageHeader title="Settings" />
        <EmptyState title="Administrator access required">Only company administrators can change settings.</EmptyState>
      </div>
    );
  }
  return (
    <div>
      <PageHeader title="Settings" description={`Company settings for ${me.active_company?.name ?? ''}.`} />
      <Tabs defaultValue="branding">
        <TabsList>
          <TabsTrigger value="branding">Branding</TabsTrigger>
          <TabsTrigger value="support">Support access</TabsTrigger>
        </TabsList>
        <TabsContent value="branding"><BrandingForm /></TabsContent>
        <TabsContent value="support"><SupportGrants /></TabsContent>
      </Tabs>
    </div>
  );
}
