import { useState } from 'react';
import { KeyRound, LogOut, ShieldCheck, LayoutDashboard } from 'lucide-react';
import type { Me } from '@/lib/types';
import { navigate, useRoute } from '@/lib/router';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { ChangePasswordForm } from '@/auth/ChangePasswordScreen';
import { toast } from '@/components/toast';

function initials(name: string, email: string) {
  const src = name.trim() || email;
  const parts = src.split(/[\s@.]+/).filter(Boolean);
  return ((parts[0]?.[0] ?? '?') + (parts[1]?.[0] ?? '')).toUpperCase();
}

export function UserMenu({ me, onLogout }: { me: Me; onLogout: () => void }) {
  const [pwOpen, setPwOpen] = useState(false);
  const route = useRoute();
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" className="rounded-full" aria-label={`Account menu for ${me.user.name || me.user.email}`}>
            <span className="grid size-8 place-items-center rounded-full bg-primary text-xs font-semibold text-primary-foreground">
              {initials(me.user.name, me.user.email)}
            </span>
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuLabel className="font-normal">
            <span className="block text-sm font-medium text-foreground">{me.user.name || me.user.email}</span>
            <span className="block text-xs">{me.user.email}</span>
          </DropdownMenuLabel>
          <DropdownMenuSeparator />
          {me.user.platform_admin &&
            (route.portal === 'admin' ? (
              me.active_company && (
                <DropdownMenuItem onSelect={() => navigate({ portal: 'company', view: me.menu[0]?.id ?? '' })}>
                  <LayoutDashboard /> Company portal
                </DropdownMenuItem>
              )
            ) : (
              <DropdownMenuItem onSelect={() => navigate({ portal: 'admin', view: 'overview' })}>
                <ShieldCheck /> Platform admin portal
              </DropdownMenuItem>
            ))}
          <DropdownMenuItem onSelect={() => setPwOpen(true)}>
            <KeyRound /> Change password
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={onLogout}>
            <LogOut /> Sign out
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <Dialog open={pwOpen} onOpenChange={setPwOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Change password</DialogTitle>
            <DialogDescription>Choose a strong password you don't use elsewhere.</DialogDescription>
          </DialogHeader>
          <ChangePasswordForm
            onDone={() => {
              setPwOpen(false);
              toast('Password changed');
            }}
          />
        </DialogContent>
      </Dialog>
    </>
  );
}
