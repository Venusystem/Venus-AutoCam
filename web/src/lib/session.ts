import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { api, errorMessage } from './api';
import { toast } from '@/components/toast';
import type { Me } from './types';

export const ME_KEY = ['me'] as const;

export function useMe() {
  return useQuery({ queryKey: ME_KEY, queryFn: api.me, staleTime: 60_000, refetchOnWindowFocus: true });
}

/** The signed-in session; only call below the auth gate. */
export function useSession(): Me {
  const { data } = useMe();
  if (!data) throw new Error('useSession used without an authenticated session');
  return data;
}

/** Replace the session and drop every tenant-scoped cache (company switch, login, support access). */
export function setSession(qc: QueryClient, me: Me | null) {
  qc.removeQueries({ predicate: (q) => q.queryKey[0] !== 'me' });
  qc.setQueryData(ME_KEY, me);
}

/**
 * Mutation helper: runs fn, toasts success/error, invalidates the given query-key prefixes.
 * Errors are re-thrown to callers using mutateAsync so dialogs can show inline errors.
 */
export function useAction<V, R>(
  fn: (v: V) => Promise<R>,
  opts: { invalidate?: string[][]; success?: string | ((r: R) => string | null); onSuccess?: (r: R, v: V) => void; silentError?: boolean } = {},
) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: async (r, v) => {
      await Promise.all((opts.invalidate ?? []).map((k) => qc.invalidateQueries({ queryKey: k })));
      const msg = typeof opts.success === 'function' ? opts.success(r) : opts.success;
      if (msg) toast(msg);
      opts.onSuccess?.(r, v);
    },
    onError: (e) => {
      if (!opts.silentError) toast(errorMessage(e), 'error');
    },
  });
}
