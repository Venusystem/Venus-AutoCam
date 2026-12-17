import * as React from 'react';
import * as AD from '@radix-ui/react-alert-dialog';
import { cn } from '@/lib/utils';
import { buttonVariants } from './button';

export const AlertDialog = AD.Root;
export const AlertDialogTrigger = AD.Trigger;
export const AlertDialogAction = React.forwardRef<
  React.ElementRef<typeof AD.Action>,
  React.ComponentPropsWithoutRef<typeof AD.Action> & { destructive?: boolean }
>(({ className, destructive, ...p }, ref) => (
  <AD.Action ref={ref} className={cn(buttonVariants({ variant: destructive ? 'destructive' : 'default' }), className)} {...p} />
));
AlertDialogAction.displayName = 'AlertDialogAction';
export const AlertDialogCancel = React.forwardRef<
  React.ElementRef<typeof AD.Cancel>,
  React.ComponentPropsWithoutRef<typeof AD.Cancel>
>(({ className, ...p }, ref) => <AD.Cancel ref={ref} className={cn(buttonVariants({ variant: 'outline' }), className)} {...p} />);
AlertDialogCancel.displayName = 'AlertDialogCancel';

export function AlertDialogContent({ className, children, ...p }: React.ComponentPropsWithoutRef<typeof AD.Content>) {
  return (
    <AD.Portal>
      <AD.Overlay className="fixed inset-0 z-50 grid place-items-center overflow-y-auto bg-black/50 p-4 anim-in">
        <AD.Content className={cn('grid w-full max-w-md gap-4 rounded-lg border bg-background p-5 shadow-lg anim-zoom', className)} {...p}>
          {children}
        </AD.Content>
      </AD.Overlay>
    </AD.Portal>
  );
}
export const AlertDialogTitle = ({ className, ...p }: React.ComponentPropsWithoutRef<typeof AD.Title>) => (
  <AD.Title className={cn('text-lg font-semibold', className)} {...p} />
);
export const AlertDialogDescription = ({ className, ...p }: React.ComponentPropsWithoutRef<typeof AD.Description>) => (
  <AD.Description className={cn('text-sm text-muted-foreground', className)} {...p} />
);
