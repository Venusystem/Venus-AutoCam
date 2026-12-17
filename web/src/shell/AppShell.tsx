import { Suspense, lazy, useEffect, useState, type ComponentType, type LazyExoticComponent } from 'react';
import { Menu, ShieldAlert, ShieldCheck, Clock, Headset } from 'lucide-react';
import { applyBranding } from '@/lib/branding';
import { navigate, useRoute } from '@/lib/router';
import type { Me } from '@/lib/types';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { EmptyState, TableSkeleton } from '@/components/common';
import { CompanyMark, ProductMark } from '@/components/logo';
import { ThemeToggle } from '@/components/theme';
import { menuIcon } from './icons';
import { CompanySwitcher } from './CompanySwitcher';
import { InboxBell } from './InboxBell';
import { UserMenu } from './UserMenu';
import { DashboardView } from '@/features/dashboard/DashboardView';

type View = ComponentType | LazyExoticComponent<ComponentType>;

// Dashboard is in the main chunk (landing page); everything else is code-split.
const VIEWS: Record<string, View> = {
  dashboard: DashboardView,
  sites: lazy(() => import('@/features/sites/SitesView')),
  devices: lazy(() => import('@/features/devices/DevicesView')),
  incidents: lazy(() => import('@/features/incidents/IncidentsView')),
  maintenance: lazy(() => import('@/features/maintenance/MaintenanceView')),
  notifications: lazy(() => import('@/features/notifications/NotificationsView')),
  reports: lazy(() => import('@/features/reports/ReportsView')),
  users: lazy(() => import('@/features/users/UsersView')),
  settings: lazy(() => import('@/features/settings/SettingsView')),
  subscription: lazy(() => import('@/features/subscription/SubscriptionView')),
  audit: lazy(() => import('@/features/audit/AuditView')),
  support: lazy(() => import('@/features/settings/SupportView')),
};

const AdminPortal = lazy(() => import('@/admin/AdminPortal'));

function Nav({ me, current, onNavigate }: { me: Me; current: { portal: string; view: string }; onNavigate?: () => void }) {
  return (
    <nav aria-label="Main" className="flex flex-col gap-0.5 p-2">
      {me.active_company &&
        me.menu.map((m) => {
          const Icon = menuIcon(m.icon, m.id);
          const active = current.portal === 'company' && current.view === m.id;
          return (
            <a
              key={m.id}
              href={`#/${m.id}`}
              onClick={onNavigate}
              aria-current={active ? 'page' : undefined}
              className={cn(
                'flex items-center gap-3 rounded-md px-3 py-2 text-sm font-medium text-muted-foreground transition-colors hover:bg-accent hover:text-foreground',
                active && 'bg-primary/10 text-foreground [&_svg]:text-primary',
              )}
            >
              <Icon className="size-4 shrink-0" aria-hidden="true" />
              {m.label}
            </a>
          );
        })}
      {me.user.platform_admin && (
        <>
          <div className="mx-3 my-2 h-px bg-border" />
          <a
            href="#/admin/overview"
            onClick={onNavigate}
            aria-current={current.portal === 'admin' ? 'page' : undefined}
            className={cn(
              'flex items-center gap-3 rounded-md px-3 py-2 text-sm font-medium text-muted-foreground hover:bg-accent hover:text-foreground',
              current.portal === 'admin' && 'bg-primary/10 text-foreground',
            )}
          >
            <ShieldCheck className="size-4" aria-hidden="true" />
            Platform admin
          </a>
        </>
      )}
    </nav>
  );
}

function Banners({ me, suspendedSignal }: { me: Me; suspendedSignal: boolean }) {
  const c = me.active_company;
  return (
    <div className="grid gap-2 empty:hidden">
      {(c?.status === 'suspended' || suspendedSignal) && (
        <Alert variant="destructive">
          <ShieldAlert />
          <div>
            <AlertTitle>Service suspended</AlertTitle>
            <AlertDescription>
              This company's subscription is suspended. Monitoring data may be read-only or unavailable. Contact ATOVA
              Technologies to restore service.
            </AlertDescription>
          </div>
        </Alert>
      )}
      {c?.status === 'grace' && (
        <Alert variant="warning">
          <Clock />
          <div>
            <AlertTitle>Subscription in grace period</AlertTitle>
            <AlertDescription>Renew your subscription to avoid suspension. See the Subscription page for details.</AlertDescription>
          </div>
        </Alert>
      )}
      {c?.support_access && (
        <Alert variant="info">
          <Headset />
          <div>
            <AlertTitle>ATOVA support session</AlertTitle>
            <AlertDescription>
              You are viewing {c.name} under a customer-issued support grant. Access is read-only for support purposes and every action
              is audited.
            </AlertDescription>
          </div>
        </Alert>
      )}
    </div>
  );
}

export function AppShell({ me, onLogout, suspendedSignal }: { me: Me; onLogout: () => void; suspendedSignal: boolean }) {
  const route = useRoute();
  const [mobileOpen, setMobileOpen] = useState(false);
  const company = me.active_company;
  const firstView = me.menu[0]?.id;

  useEffect(() => {
    applyBranding(company?.branding.primary_color);
    document.title = company ? `${company.branding.display_name || company.name} · Venus Guard` : 'Venus Guard';
  }, [company]);

  // Normalise the route: unknown/forbidden views fall back to the first permitted one.
  const isAdmin = route.portal === 'admin' && me.user.platform_admin;
  useEffect(() => {
    if (route.portal === 'admin' && !me.user.platform_admin) navigate({ portal: 'company', view: firstView ?? '' });
    else if (route.portal === 'company') {
      if (!company && me.user.platform_admin) navigate({ portal: 'admin', view: 'overview' });
      else if (firstView && !me.menu.some((m) => m.id === route.view)) navigate({ portal: 'company', view: firstView });
    }
  }, [route.portal, route.view, me, company, firstView]);

  const View = !isAdmin ? VIEWS[route.view] : undefined;
  const menuItem = me.menu.find((m) => m.id === route.view);

  let content: React.ReactNode;
  if (isAdmin) content = <AdminPortal />;
  else if (!company)
    content = (
      <EmptyState title="No company access">
        Your account is not a member of any active company. Contact your administrator.
      </EmptyState>
    );
  else if (!me.menu.length)
    content = <EmptyState title="Nothing to show">Your role does not grant access to any section yet. Ask a company administrator.</EmptyState>;
  else if (View && menuItem) content = <View />;
  else if (menuItem) content = <EmptyState title={menuItem.label}>This section is not available in this version of the web app.</EmptyState>;
  else content = <TableSkeleton />;

  const brand = company ? <CompanyMark branding={company.branding} name={company.name} /> : <ProductMark />;

  return (
    <div className="flex min-h-dvh">
      <a href="#main" className="sr-only focus:not-sr-only focus:fixed focus:left-2 focus:top-2 focus:z-50 focus:rounded focus:bg-background focus:p-2">
        Skip to content
      </a>
      <aside className="sticky top-0 hidden h-dvh w-60 shrink-0 flex-col border-r bg-card lg:flex">
        <div className="flex h-14 items-center border-b px-4">{brand}</div>
        <div className="flex-1 overflow-y-auto">
          <Nav me={me} current={route} />
        </div>
        <div className="border-t p-3 text-[11px] text-muted-foreground">© ATOVA Technologies</div>
      </aside>
      <Sheet open={mobileOpen} onOpenChange={setMobileOpen}>
        <SheetContent side="left" size="sm" aria-describedby={undefined}>
          <SheetTitle className="sr-only">Navigation</SheetTitle>
          <div className="flex h-14 items-center border-b px-4">{brand}</div>
          <div className="flex-1 overflow-y-auto">
            <Nav me={me} current={route} onNavigate={() => setMobileOpen(false)} />
          </div>
        </SheetContent>
      </Sheet>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="sticky top-0 z-30 flex h-14 items-center gap-2 border-b bg-background/95 px-3 backdrop-blur sm:px-4">
          <Button variant="ghost" size="icon" className="lg:hidden" onClick={() => setMobileOpen(true)} aria-label="Open navigation">
            <Menu />
          </Button>
          <div className="min-w-0 flex-1">
            <CompanySwitcher me={me} />
          </div>
          {company && me.permissions.includes('dashboard.view') && <InboxBell />}
          <ThemeToggle />
          <UserMenu me={me} onLogout={onLogout} />
        </header>
        <main id="main" className="mx-auto w-full max-w-[1400px] flex-1 p-3 sm:p-5">
          {!isAdmin && (
            <div className="mb-4">
              <Banners me={me} suspendedSignal={suspendedSignal} />
            </div>
          )}
          <Suspense fallback={<TableSkeleton rows={8} />}>{content}</Suspense>
          {company && !isAdmin && (
            <p className="mt-8 text-center text-[11px] text-muted-foreground">
              Signed in as {me.user.email} · {company.name}
            </p>
          )}
        </main>
      </div>
    </div>
  );
}
