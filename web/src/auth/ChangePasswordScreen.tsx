import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, KeyRound } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { ME_KEY } from '@/lib/session';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Card } from '@/components/ui/card';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { ProductMark } from '@/components/logo';

export const MIN_PASSWORD = 12;

/** Forced password change (me.user.must_change_password) or voluntary change in a dialog. */
export function ChangePasswordForm({ onDone, forced }: { onDone?: () => void; forced?: boolean }) {
  const qc = useQueryClient();
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [confirm, setConfirm] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (next.length < MIN_PASSWORD) return setError(`New password must be at least ${MIN_PASSWORD} characters.`);
    if (next !== confirm) return setError('New passwords do not match.');
    if (next === current) return setError('New password must differ from the current one.');
    setBusy(true);
    setError(null);
    try {
      await api.changePassword({ current_password: current, new_password: next });
      await qc.invalidateQueries({ queryKey: ME_KEY });
      onDone?.();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="grid gap-4" onSubmit={submit}>
      <Field label={forced ? 'Temporary password' : 'Current password'} htmlFor="pw-current">
        <Input id="pw-current" type="password" autoComplete="current-password" required value={current} onChange={(e) => setCurrent(e.target.value)} />
      </Field>
      <Field label="New password" htmlFor="pw-new" hint={`At least ${MIN_PASSWORD} characters.`}>
        <Input id="pw-new" type="password" autoComplete="new-password" required minLength={MIN_PASSWORD} value={next} onChange={(e) => setNext(e.target.value)} aria-describedby="pw-new-hint" />
      </Field>
      <Field label="Confirm new password" htmlFor="pw-confirm">
        <Input id="pw-confirm" type="password" autoComplete="new-password" required value={confirm} onChange={(e) => setConfirm(e.target.value)} />
      </Field>
      {error && (
        <Alert variant="destructive">
          <AlertTriangle />
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      <Button type="submit" disabled={busy}>
        <KeyRound />
        {busy ? 'Saving…' : 'Change password'}
      </Button>
    </form>
  );
}

export function ChangePasswordScreen({ onLogout }: { onLogout: () => void }) {
  return (
    <main className="grid min-h-dvh place-items-center bg-muted/40 p-4">
      <Card className="w-full max-w-sm p-6">
        <ProductMark className="mb-6" />
        <h1 className="text-xl font-semibold">Choose a new password</h1>
        <p className="mb-5 text-sm text-muted-foreground">
          Your account uses a temporary password. Set a personal password to continue.
        </p>
        <ChangePasswordForm forced />
        <Button variant="link" className="mt-4" onClick={onLogout}>
          Sign out instead
        </Button>
      </Card>
    </main>
  );
}
