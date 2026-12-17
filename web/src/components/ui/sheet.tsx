import * as React from 'react';
import * as D from '@radix-ui/react-dialog';
import { X } from 'lucide-react';
import { cn } from '@/lib/utils';

export const Sheet = D.Root;
export const SheetTrigger = D.Trigger;
export const SheetClose = D.Close;
export { DialogTitle as SheetTitle, DialogDescription as SheetDescription } from './dialog';

/** Side drawer built on Radix Dialog (focus trap, Esc, aria-modal). */
export const SheetContent = React.forwardRef<
  React.ElementRef<typeof D.Content>,
  React.ComponentPropsWithoutRef<typeof D.Content> & { side?: 'left' | 'right'; size?: 'sm' | 'md' | 'lg' }
>(({ className, children, side = 'right', size = 'md', ...props }, ref) => (
  <D.Portal>
    <D.Overlay className="fixed inset-0 z-50 bg-black/50 anim-in" />
    <D.Content
      ref={ref}
      className={cn(
        'fixed inset-y-0 z-50 flex h-full w-full flex-col bg-background shadow-xl',
        side === 'right' ? 'right-0 border-l anim-right' : 'left-0 border-r anim-left',
        size === 'sm' ? 'max-w-xs' : size === 'md' ? 'max-w-xl' : 'max-w-3xl',
        className,
      )}
      {...props}
    >
      {children}
      <D.Close className="absolute right-3 top-3 rounded-sm p-1 opacity-70 hover:opacity-100 focus-visible:outline-2 focus-visible:outline-ring cursor-pointer">
        <X className="size-4" />
        <span className="sr-only">Close</span>
      </D.Close>
    </D.Content>
  </D.Portal>
));
SheetContent.displayName = 'SheetContent';

export function SheetHeader({ className, ...p }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('flex flex-col gap-1 border-b p-4 pr-10', className)} {...p} />;
}
export function SheetBody({ className, ...p }: React.HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('flex-1 overflow-y-auto p-4', className)} {...p} />;
}
