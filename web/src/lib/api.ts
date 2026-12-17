import type * as T from './types';

/** Error raised for any non-2xx response. `code` is the contract error code. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

export function isApiError(e: unknown): e is ApiError {
  return e instanceof ApiError;
}

/** Human message for any thrown value, suitable for UI display. */
export function errorMessage(e: unknown): string {
  if (isApiError(e)) {
    if (e.status === 403 && e.code === 'forbidden') return e.message || 'You do not have permission to do this.';
    if (e.code === 'rate_limited') return 'Too many requests. Please wait a moment and try again.';
    return e.message || `Request failed (${e.status}).`;
  }
  if (e instanceof Error) return e.message;
  return 'Request failed.';
}

type SessionEvent = 'unauthorized' | 'suspended';
const listeners = new Set<(e: SessionEvent) => void>();
/** Subscribe to global session events (401 / 403 suspended). Returns unsubscribe. */
export function onSessionEvent(fn: (e: SessionEvent) => void): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}
function emit(e: SessionEvent) {
  for (const fn of listeners) fn(e);
}

type Method = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
type Query = Record<string, string | number | undefined | null>;

export function buildUrl(path: string, query?: Query): string {
  if (!query) return path;
  const qs = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (v !== undefined && v !== null && v !== '') qs.set(k, String(v));
  }
  const s = qs.toString();
  return s ? `${path}?${s}` : path;
}

async function request<R>(method: Method, path: string, body?: unknown, opts: { quiet401?: boolean } = {}): Promise<R> {
  const headers: Record<string, string> = { Accept: 'application/json' };
  // Contract: every non-GET browser request must carry X-Venus-CSRF: 1.
  if (method !== 'GET') headers['X-Venus-CSRF'] = '1';
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers,
      credentials: 'same-origin',
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, 'network', 'Cannot reach the Venus Guard cloud. Check your connection.');
  }
  if (!res.ok) {
    let code = res.status === 401 ? 'unauthorized' : res.status === 403 ? 'forbidden' : 'internal';
    let message = res.statusText || `HTTP ${res.status}`;
    try {
      const b = (await res.json()) as Partial<T.ErrorBody>;
      if (b.error) code = b.error;
      if (b.message) message = b.message;
    } catch {
      /* non-JSON error body */
    }
    const err = new ApiError(res.status, code, message);
    if (res.status === 401 && !opts.quiet401) emit('unauthorized');
    if (res.status === 403 && code === 'suspended') emit('suspended');
    throw err;
  }
  if (res.status === 204) return undefined as R;
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as R;
}

const get = <R>(p: string, q?: Query) => request<R>('GET', buildUrl(p, q));
const post = <R>(p: string, b?: unknown) => request<R>('POST', p, b);
const put = <R>(p: string, b?: unknown) => request<R>('PUT', p, b);
const patch = <R>(p: string, b?: unknown) => request<R>('PATCH', p, b);
const del = <R>(p: string) => request<R>('DELETE', p);
const items = async <I>(p: string, q?: Query) => (await get<T.List<I>>(p, q)).items ?? [];
const enc = encodeURIComponent;

export function reportUrl(kind: T.ReportKind, from: string, to: string, format: T.ReportFormat): string {
  return buildUrl(`/v1/reports/${enc(kind)}`, { from, to, format });
}

export const api = {
  // auth
  /** Returns null when no session (401) instead of throwing. */
  me: async (): Promise<T.Me | null> => {
    try {
      return await request<T.Me>('GET', '/v1/me', undefined, { quiet401: true });
    } catch (e) {
      if (isApiError(e) && e.status === 401) return null;
      throw e;
    }
  },
  login: (b: T.LoginRequest) => request<T.Me>('POST', '/v1/auth/login', b, { quiet401: true }),
  logout: () => post<T.Ok>('/v1/auth/logout'),
  switchCompany: (b: T.SwitchRequest) => post<T.Me>('/v1/auth/switch', b),
  changePassword: (b: T.PasswordChangeRequest) => post<T.Ok>('/v1/auth/password', b),

  // company
  dashboard: () => get<T.Dashboard>('/v1/dashboard'),
  sites: () => items<T.Site>('/v1/sites'),
  createSite: (b: T.SiteCreate) => post<T.Site>('/v1/sites', b),
  updateSite: (id: string, b: T.SiteUpdate) => patch<T.Site>(`/v1/sites/${enc(id)}`, b),
  agents: () => items<T.Agent>('/v1/agents'),
  enroll: (b: T.EnrollmentRequest) => post<T.EnrollmentResponse>('/v1/agents/enrollment', b),
  revokeAgent: (id: string, b: T.ReasonRequest) => post<T.Ok>(`/v1/agents/${enc(id)}/revoke`, b),
  devices: () => items<T.Device>('/v1/devices'),
  incidents: (state: 'open' | 'all', site?: string) => items<T.Incident>('/v1/incidents', { state, site }),
  incident: (id: number) => get<T.IncidentDetail>(`/v1/incidents/${id}`),
  incidentAction: (id: number, b: T.IncidentActionRequest) => post<unknown>(`/v1/incidents/${id}/actions`, b),
  maintenance: () => items<T.Maintenance>('/v1/maintenance'),
  createMaintenance: (b: T.MaintenanceCreate) => post<T.Maintenance>('/v1/maintenance', b),
  deleteMaintenance: (id: number) => del<unknown>(`/v1/maintenance/${id}`),
  recipients: () => items<T.Recipient>('/v1/recipients'),
  createRecipient: (b: T.RecipientCreate) => post<T.Recipient>('/v1/recipients', b),
  deleteRecipient: (id: number) => del<unknown>(`/v1/recipients/${id}`),
  notifications: () => items<T.Notification>('/v1/notifications'),
  inbox: () => items<T.InboxItem>('/v1/inbox'),
  markRead: (id: number) => post<unknown>(`/v1/inbox/${id}/read`),
  users: () => items<T.User>('/v1/users'),
  createUser: (b: T.UserCreate) => post<T.UserCreateResponse>('/v1/users', b),
  updateUser: (id: string, b: T.UserUpdate) => patch<unknown>(`/v1/users/${enc(id)}`, b),
  roles: () => items<T.Role>('/v1/roles'),
  createRole: (b: T.RoleWrite) => post<T.Role>('/v1/roles', b),
  updateRole: (id: string, b: T.RoleWrite) => put<T.Role>(`/v1/roles/${enc(id)}`, b),
  audit: () => items<T.AuditEntry>('/v1/audit'),
  subscription: () => get<T.Subscription>('/v1/subscription'),
  report: (kind: T.ReportKind, from: string, to: string) => get<T.Report>(reportUrl(kind, from, to, 'json')),
  supportGrants: () => items<T.SupportGrant>('/v1/support-grants'),
  createSupportGrant: (b: T.SupportGrantCreate) => post<T.SupportGrant>('/v1/support-grants', b),
  revokeSupportGrant: (id: number) => del<unknown>(`/v1/support-grants/${id}`),
  updateBranding: (b: T.Branding) => put<T.Branding>('/v1/company/branding', b),

  // platform admin
  admin: {
    overview: () => get<T.AdminOverview>('/v1/admin/overview'),
    companies: () => items<T.AdminCompany>('/v1/admin/companies'),
    createCompany: (b: T.AdminCompanyCreate) => post<T.AdminCompanyCreateResponse>('/v1/admin/companies', b),
    setStatus: (id: string, b: T.AdminStatusRequest) => post<unknown>(`/v1/admin/companies/${enc(id)}/status`, b),
    setPackage: (id: string, b: T.AdminPackageRequest) => put<unknown>(`/v1/admin/companies/${enc(id)}/package`, b),
    access: (id: string) => post<T.Me>(`/v1/admin/companies/${enc(id)}/access`),
    packages: () => items<T.Package>('/v1/admin/packages'),
    savePackage: (b: T.Package) => post<T.Package>('/v1/admin/packages', b),
    agents: () => items<T.AdminAgent>('/v1/admin/agents'),
    revokeAgent: (id: string, b: T.ReasonRequest) => post<unknown>(`/v1/admin/agents/${enc(id)}/revoke`, b),
    usage: (month: string) => items<T.AdminUsageRow>('/v1/admin/usage', { month }),
    audit: () => items<T.AuditEntry>('/v1/admin/audit'),
    tickets: () => items<T.Ticket>('/v1/admin/tickets'),
    createTicket: (b: T.TicketCreate) => post<T.Ticket>('/v1/admin/tickets', b),
    updateTicket: (id: number, b: T.TicketUpdate) => patch<T.Ticket>(`/v1/admin/tickets/${id}`, b),
    metadata: (kind: T.MetadataKind) => items<T.MetadataVersion>(`/v1/admin/metadata/${kind}`),
    saveMetadata: (kind: T.MetadataKind, body: unknown) => post<T.MetadataVersion>(`/v1/admin/metadata/${kind}`, { body }),
    activateMetadata: (kind: T.MetadataKind, version: number) =>
      post<unknown>(`/v1/admin/metadata/${kind}/${version}/activate`),
  },
};
