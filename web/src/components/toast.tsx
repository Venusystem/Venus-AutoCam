import { useSyncExternalStore } from 'react';
import { CheckCircle2, AlertTriangle, X } from 'lucide-react';
import { cn } from '@/lib/utils';

type Toast = { id: number; kind: 'success' | 'error'; text: string };
let toasts: Toast[] = [];
let seq = 0;
const subs = new Set<() => void>();
const notify = () => subs.forEach((f) => f());

function dismiss(id: number) {
  toasts = toasts.filter((t) => t.id !== id);
  notify();
}

export function toast(text: string, kind: Toast['kind'] = 'success') {
  const id = ++seq;
  toasts = [...toasts, { id, kind, text }].slice(-4);
  notify();
  window.setTimeout(() => dismiss(id), kind === 'error' ? 8000 : 4000);
}

export function Toaster() {
  const list = useSyncExternalStore(
    (cb) => {
      subs.add(cb);
      return () => subs.delete(cb);
    },
    () => toasts,
  );
  return (
    <div aria-live="polite" role="status" className="pointer-events-none fixed bottom-4 right-4 z-[60] flex w-80 max-w-[calc(100vw-2rem)] flex-col gap-2">
      {list.map((t) => (
        <div
          key={t.id}
          className={cn(
            'pointer-events-auto flex items-start gap-2 rounded-lg border bg-popover p-3 text-sm shadow-lg anim-in',
            t.kind === 'error' ? 'border-bad/40' : 'border-good/40',
          )}
        >
          {t.kind === 'error' ? <AlertTriangle className="mt-0.5 size-4 shrink-0 text-bad" /> : <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-good" />}
          <span className="flex-1">{t.text}</span>
          <button type="button" onClick={() => dismiss(t.id)} className="rounded p-0.5 opacity-60 hover:opacity-100 cursor-pointer" aria-label="Dismiss">
            <X className="size-3.5" />
          </button>
        </div>
      ))}
    </div>
  );
}
