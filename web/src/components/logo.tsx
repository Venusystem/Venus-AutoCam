import { ShieldCheck } from 'lucide-react';
import { safeLogoUrl } from '@/lib/branding';
import type { Branding } from '@/lib/types';
import { cn } from '@/lib/utils';

export function ProductMark({ className }: { className?: string }) {
  return (
    <div className={cn('flex items-center gap-2', className)}>
      <span className="grid size-8 place-items-center rounded-md bg-primary text-primary-foreground" aria-hidden="true">
        <ShieldCheck className="size-5" />
      </span>
      <span className="leading-tight">
        <span className="block text-sm font-bold tracking-wide">VENUS GUARD</span>
        <span className="block text-[11px] text-muted-foreground">ATOVA Technologies</span>
      </span>
    </div>
  );
}

/** Company brand (logo + display name) with fallback to product mark. */
export function CompanyMark({ branding, name, className }: { branding?: Branding; name?: string; className?: string }) {
  const logo = safeLogoUrl(branding?.logo_url);
  const title = branding?.display_name || name;
  if (!title && !logo) return <ProductMark className={className} />;
  return (
    <div className={cn('flex min-w-0 items-center gap-2', className)}>
      {logo ? (
        <img src={logo} alt="" className="size-8 shrink-0 rounded-md object-contain" referrerPolicy="no-referrer" />
      ) : (
        <span className="grid size-8 shrink-0 place-items-center rounded-md bg-primary text-primary-foreground" aria-hidden="true">
          <ShieldCheck className="size-5" />
        </span>
      )}
      <span className="min-w-0 leading-tight">
        <span className="block truncate text-sm font-semibold">{title}</span>
        <span className="block text-[11px] text-muted-foreground">Venus Guard</span>
      </span>
    </div>
  );
}
