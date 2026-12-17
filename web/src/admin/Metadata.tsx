import { useId, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { CheckCircle2, FileJson, Save } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { useAction } from '@/lib/session';
import { formatDateTime, humanize } from '@/lib/format';
import { METADATA_KINDS, type MetadataKind, type MetadataVersion } from '@/lib/types';
import { EmptyState, Panel, QueryView } from '@/components/common';
import { Confirm } from '@/components/confirm';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Textarea } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TBody, TD, TH, THead, TR } from '@/components/ui/table';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';

function pretty(body: unknown): string {
  if (body === undefined || body === null) return '';
  if (typeof body === 'string') {
    try {
      return JSON.stringify(JSON.parse(body), null, 2);
    } catch {
      return body;
    }
  }
  return JSON.stringify(body, null, 2);
}

export function parseJson(text: string): { ok: true; value: unknown } | { ok: false; error: string } {
  try {
    return { ok: true, value: JSON.parse(text) };
  } catch (e) {
    return { ok: false, error: e instanceof Error ? e.message : 'Invalid JSON' };
  }
}

function Editor({ kind, versions }: { kind: MetadataKind; versions: MetadataVersion[] }) {
  const editorId = useId();
  const active = versions.find((v) => v.status === 'active');
  const [selected, setSelected] = useState<number | null>(active?.version ?? versions[0]?.version ?? null);
  const base = versions.find((v) => v.version === selected);
  const [text, setText] = useState(() => pretty(base?.body));
  const [serverError, setServerError] = useState<string | null>(null);
  const choose = (version: number) => {
    setSelected(version);
    setText(pretty(versions.find((v) => v.version === version)?.body));
    setServerError(null);
  };
  const parsed = text.trim() ? parseJson(text) : ({ ok: false, error: 'Empty document' } as const);

  const save = useAction((body: unknown) => api.admin.saveMetadata(kind, body), {
    invalidate: [['admin', 'metadata', kind]],
    success: (v) => `Validated and saved as draft${v && typeof v === 'object' && 'version' in v ? ` v${String(v.version)}` : ''}`,
    onSuccess: (v) => v && typeof v.version === 'number' && setSelected(v.version),
    silentError: true,
  });
  const activate = useAction((version: number) => api.admin.activateMetadata(kind, version), {
    invalidate: [['admin', 'metadata', kind]],
    success: 'Version activated',
    silentError: true,
  });

  return (
    <div className="grid gap-4 lg:grid-cols-[minmax(0,22rem)_1fr]">
      <Panel title="Versions">
        {!versions.length ? (
          <EmptyState title="No versions" />
        ) : (
          <Table>
            <THead>
              <TR>
                <TH>Version</TH>
                <TH>Status</TH>
                <TH>Created</TH>
              </TR>
            </THead>
            <TBody>
              {[...versions].sort((a, b) => b.version - a.version).map((v) => (
                <TR key={v.version} className={v.version === selected ? 'bg-primary/5' : undefined} aria-selected={v.version === selected}>
                  <TD>
                    <button type="button" className="font-mono font-medium text-primary hover:underline cursor-pointer" onClick={() => choose(v.version)}>
                      v{v.version}
                    </button>
                  </TD>
                  <TD>
                    <Badge tone={v.status === 'active' ? 'good' : v.status === 'draft' ? 'info' : 'neutral'}>{humanize(v.status)}</Badge>
                  </TD>
                  <TD className="text-xs">
                    {formatDateTime(v.created_at)}
                    {v.created_by && <span className="block text-muted-foreground">{v.created_by}</span>}
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </Panel>
      <Panel
        title={
          <span className="flex items-center gap-2">
            <FileJson className="size-4" aria-hidden="true" /> {humanize(kind)} {base ? `· editing from v${base.version}` : ''}
          </span>
        }
        actions={
          <div className="flex flex-wrap gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={!parsed.ok || save.isPending}
              onClick={async () => {
                if (!parsed.ok) return;
                setServerError(null);
                try {
                  await save.mutateAsync(parsed.value);
                } catch (e) {
                  setServerError(errorMessage(e));
                }
              }}
            >
              <Save /> Validate &amp; save draft
            </Button>
            {base && base.status !== 'active' && (
              <Confirm
                trigger={
                  <Button size="sm" disabled={activate.isPending}>
                    <CheckCircle2 /> Activate v{base.version}
                  </Button>
                }
                title={`Activate ${kind} v${base.version}?`}
                description="The active version is used by every company and agent policy. The server re-validates before activating."
                confirmLabel="Activate"
                destructive={false}
                onConfirm={async () => {
                  setServerError(null);
                  try {
                    await activate.mutateAsync(base.version);
                  } catch (e) {
                    setServerError(errorMessage(e));
                  }
                }}
              />
            )}
          </div>
        }
      >
        <div className="grid gap-2 p-3">
          <Label htmlFor={editorId} className="sr-only">
            {kind} JSON
          </Label>
          <Textarea
            id={editorId}
            spellCheck={false}
            value={text}
            onChange={(e) => setText(e.target.value)}
            aria-invalid={!parsed.ok}
            className="min-h-[50vh] font-mono text-xs leading-relaxed"
          />
          {!parsed.ok && text.trim() && <p role="alert" className="text-xs text-destructive">JSON error: {parsed.error}</p>}
          {serverError && (
            <Alert variant="destructive">
              <AlertDescription className="whitespace-pre-wrap">{serverError}</AlertDescription>
            </Alert>
          )}
          <p className="text-xs text-muted-foreground">
            Saving sends the document to the server for validation and stores it as a new draft. Drafts have no effect until activated.
          </p>
        </div>
      </Panel>
    </div>
  );
}

export function MetadataEditor() {
  const [kind, setKind] = useState<MetadataKind>('profiles');
  const q = useQuery({ queryKey: ['admin', 'metadata', kind], queryFn: () => api.admin.metadata(kind) });
  return (
    <div className="grid gap-3">
      <Tabs value={kind} onValueChange={(v) => setKind(v as MetadataKind)}>
        <TabsList aria-label="Metadata kind">
          {METADATA_KINDS.map((k) => (
            <TabsTrigger key={k} value={k}>{humanize(k)}</TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
      <QueryView query={q} empty={<Editor key={`${kind}-empty`} kind={kind} versions={[]} />}>
        {(versions) => <Editor key={kind} kind={kind} versions={versions} />}
      </QueryView>
    </div>
  );
}
