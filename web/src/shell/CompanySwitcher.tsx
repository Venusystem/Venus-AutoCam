import { useQueryClient } from '@tanstack/react-query';
import { Building2, ChevronsUpDown } from 'lucide-react';
import { api, errorMessage } from '@/lib/api';
import { setSession } from '@/lib/session';
import { navigate } from '@/lib/router';
import type { Me } from '@/lib/types';
import { toast } from '@/components/toast';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';

export function CompanySwitcher({ me }: { me: Me }) {
  const qc = useQueryClient();
  const active = me.active_company;
  const label = active ? active.branding.display_name || active.name : 'No company selected';

  if (me.memberships.length <= 1) {
    return (
      <div className="flex min-w-0 items-center gap-2 text-sm font-medium">
        <Building2 className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span className="truncate">{label}</span>
      </div>
    );
  }

  const switchTo = async (id: string) => {
    if (id === active?.id) return;
    try {
      const next = await api.switchCompany({ company_id: id });
      setSession(qc, next);
      navigate({ portal: 'company', view: next.menu[0]?.id ?? '' });
      toast(`Switched to ${next.active_company?.name ?? 'company'}`);
    } catch (e) {
      toast(errorMessage(e), 'error');
    }
  };

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" className="max-w-full justify-start px-2" aria-label={`Active company: ${label}. Switch company`}>
          <Building2 className="text-muted-foreground" />
          <span className="truncate">{label}</span>
          <ChevronsUpDown className="opacity-60" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuLabel>Switch company</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={active?.id ?? ''} onValueChange={(v) => void switchTo(v)}>
          {me.memberships.map((m) => (
            <DropdownMenuRadioItem key={m.company_id} value={m.company_id}>
              <span className="flex flex-col">
                <span>{m.company_name}</span>
                <span className="text-xs text-muted-foreground">{m.role_name}</span>
              </span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
