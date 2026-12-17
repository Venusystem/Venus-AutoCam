import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '@/lib/utils';

const alertVariants = cva('relative flex w-full gap-3 rounded-lg border p-3 text-sm [&>svg]:size-4 [&>svg]:mt-0.5 [&>svg]:shrink-0', {
  variants: {
    variant: {
      default: 'bg-card text-card-foreground',
      destructive: 'border-bad/40 bg-bad/5 text-bad',
      warning: 'border-warn/40 bg-warn/5 text-warn',
      info: 'border-info/30 bg-info/5 text-info',
    },
  },
  defaultVariants: { variant: 'default' },
});

export function Alert({
  className,
  variant,
  ...props
}: React.HTMLAttributes<HTMLDivElement> & VariantProps<typeof alertVariants>) {
  return <div role={variant === 'destructive' ? 'alert' : 'status'} className={cn(alertVariants({ variant }), className)} {...props} />;
}
export function AlertTitle({ className, ...p }: React.HTMLAttributes<HTMLParagraphElement>) {
  return <p className={cn('font-semibold leading-tight', className)} {...p} />;
}
export function AlertDescription({ className, ...p }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('text-foreground/80 [&_p]:leading-relaxed', className)} {...p} />;
}
