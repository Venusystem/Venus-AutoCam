import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '@/lib/utils';

export const badgeVariants = cva(
  'inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs font-medium whitespace-nowrap [&_svg]:size-3.5 [&_svg]:shrink-0',
  {
    variants: {
      tone: {
        good: 'border-good/30 bg-good/10 text-good',
        bad: 'border-bad/40 bg-bad/10 text-bad',
        warn: 'border-warn/40 bg-warn/10 text-warn',
        info: 'border-info/30 bg-info/10 text-info',
        // Unknown / not verifiable: dashed outline + hatch — deliberately unlike a fault.
        unknown: 'border-dashed border-unknown/60 bg-transparent text-unknown hatch',
        neutral: 'border-border bg-muted text-muted-foreground',
      },
    },
    defaultVariants: { tone: 'neutral' },
  },
);

export interface BadgeProps extends React.HTMLAttributes<HTMLSpanElement>, VariantProps<typeof badgeVariants> {}

export function Badge({ className, tone, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ tone }), className)} {...props} />;
}
