import { useQuery } from '@tanstack/react-query';
import { Bell, CheckCheck } from 'lucide-react';
import { api } from '@/lib/api';
import { useAction } from '@/lib/session';
import { formatRelative } from '@/lib/format';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { SeverityBadge } from '@/components/common';

export function InboxBell() {
  const inbox = useQuery({ queryKey: ['inbox'], queryFn: api.inbox, refetchInterval: 30_000 });
  const markRead = useAction((id: number) => api.markRead(id), { invalidate: [['inbox']] });
  const items = inbox.data ?? [];
  const unread = items.filter((i) => !i.read_at).length;
  const label = unread ? `Notifications, ${unread} unread` : 'Notifications';

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" className="relative" aria-label={label}>
          <Bell />
          {unread > 0 && (
            <span aria-hidden="true" className="absolute right-1 top-1 grid min-w-4 place-items-center rounded-full bg-bad px-1 text-[10px] font-bold leading-4 text-white">
              {unread > 99 ? '99+' : unread}
            </span>
          )}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-80">
        <DropdownMenuLabel>Inbox</DropdownMenuLabel>
        <DropdownMenuSeparator />
        {inbox.isPending && <p className="px-2 py-3 text-sm text-muted-foreground">Loading…</p>}
        {inbox.isError && <p className="px-2 py-3 text-sm text-bad">Inbox unavailable.</p>}
        {inbox.isSuccess && !items.length && <p className="px-2 py-3 text-sm text-muted-foreground">No notifications.</p>}
        {items.slice(0, 30).map((i) => (
          <DropdownMenuItem
            key={i.id}
            className={cn('flex-col items-start gap-1', !i.read_at && 'bg-primary/5')}
            onSelect={(e) => {
              e.preventDefault();
              if (!i.read_at) markRead.mutate(i.id);
              if (i.incident_id) window.location.hash = '#/incidents';
            }}
          >
            <span className="flex w-full items-center gap-2">
              {!i.read_at && <span className="size-2 shrink-0 rounded-full bg-primary" aria-label="Unread" />}
              <span className="flex-1 truncate font-medium">{i.title || (i.incident_id ? `Incident #${i.incident_id}` : 'Notification')}</span>
              {i.severity && <SeverityBadge severity={i.severity} />}
            </span>
            {i.body && <span className="line-clamp-2 text-xs text-muted-foreground">{i.body}</span>}
            <span className="text-[11px] text-muted-foreground">{formatRelative(i.created_at)}</span>
          </DropdownMenuItem>
        ))}
        {unread > 0 && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem
              onSelect={(e) => {
                e.preventDefault();
                items.filter((i) => !i.read_at).forEach((i) => markRead.mutate(i.id));
              }}
            >
              <CheckCheck /> Mark all as read
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
