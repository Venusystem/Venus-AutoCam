import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { api, onSessionEvent } from '@/lib/api';
import { setSession, useMe } from '@/lib/session';
import { LoginScreen } from '@/auth/LoginScreen';
import { ChangePasswordScreen } from '@/auth/ChangePasswordScreen';
import { AppShell } from '@/shell/AppShell';
import { ErrorState } from '@/components/common';
import { ProductMark } from '@/components/logo';
import { Toaster } from '@/components/toast';
import { Skeleton } from '@/components/ui/skeleton';

export function App() {
  const qc = useQueryClient();
  const me = useMe();
  const [expired, setExpired] = useState(false);
  const [suspendedSignal, setSuspendedSignal] = useState(false);

  // Global API events: 401 → back to login; 403 suspended → banner.
  useEffect(
    () =>
      onSessionEvent((ev) => {
        if (ev === 'unauthorized') {
          setExpired(true);
          setSession(qc, null);
        } else if (ev === 'suspended') {
          setSuspendedSignal(true);
        }
      }),
    [qc],
  );

  const logout = async () => {
    try {
      await api.logout();
    } catch {
      /* session may already be gone */
    }
    setExpired(false);
    setSuspendedSignal(false);
    setSession(qc, null);
    window.location.hash = '';
  };

  let body: React.ReactNode;
  if (me.isPending) {
    body = (
      <div className="grid min-h-dvh place-items-center" aria-busy="true">
        <div className="grid gap-3">
          <ProductMark />
          <Skeleton className="h-2 w-40" />
        </div>
      </div>
    );
  } else if (me.isError) {
    body = (
      <div className="mx-auto mt-20 max-w-lg p-4">
        <ErrorState error={me.error} onRetry={() => void me.refetch()} />
      </div>
    );
  } else if (!me.data) {
    body = <LoginScreen expired={expired} />;
  } else if (me.data.user.must_change_password) {
    body = <ChangePasswordScreen onLogout={() => void logout()} />;
  } else {
    body = <AppShell me={me.data} onLogout={() => void logout()} suspendedSignal={suspendedSignal} />;
  }

  return (
    <>
      {body}
      <Toaster />
    </>
  );
}
