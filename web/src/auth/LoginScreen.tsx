import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, LogIn } from 'lucide-react';
import { api, errorMessage, isApiError } from '@/lib/api';
import { setSession } from '@/lib/session';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Card } from '@/components/ui/card';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { ProductMark } from '@/components/logo';
import { ThemeToggle } from '@/components/theme';

export function LoginScreen({ expired }: { expired?: boolean }) {
  const qc = useQueryClient();
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const me = await api.login({ email: email.trim(), password });
      setPassword('');
      setSession(qc, me);
    } catch (err) {
      setError(isApiError(err) && err.status === 401 ? 'Incorrect email or password.' : errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="grid min-h-dvh place-items-center bg-muted/40 p-4">
      <div className="absolute right-4 top-4">
        <ThemeToggle />
      </div>
      <Card className="w-full max-w-sm p-6">
        <ProductMark className="mb-6" />
        <h1 className="text-xl font-semibold">Sign in</h1>
        <p className="mb-5 text-sm text-muted-foreground">CCTV &amp; infrastructure health monitoring</p>
        {expired && !error && (
          <Alert variant="info" className="mb-4">
            <AlertDescription>Your session has ended. Please sign in again.</AlertDescription>
          </Alert>
        )}
        <form className="grid gap-4" onSubmit={submit} noValidate={false}>
          <Field label="Email" htmlFor="login-email">
            <Input
              id="login-email"
              type="email"
              autoComplete="username"
              required
              autoFocus
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </Field>
          <Field label="Password" htmlFor="login-password">
            <Input
              id="login-password"
              type="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          {error && (
            <Alert variant="destructive">
              <AlertTriangle />
              <AlertDescription>{error}</AlertDescription>
            </Alert>
          )}
          <Button type="submit" disabled={busy} className="w-full">
            <LogIn />
            {busy ? 'Signing in…' : 'Sign in'}
          </Button>
        </form>
        <p className="mt-6 text-xs text-muted-foreground">
          Access is restricted to authorised users. Sign-in activity is audited.
        </p>
      </Card>
    </main>
  );
}
