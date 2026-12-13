import type {ComponentProps} from 'react';
import {cn} from '@/lib/utils';
import {SheetContent,SheetFooter,SheetHeader} from '@/components/ui/sheet';

export const drawerPanelWidth='w-full sm:max-w-lg';

export function DrawerPanel({className,...props}:Omit<ComponentProps<typeof SheetContent>,'side'>){
 return <SheetContent {...props} side="right" className={cn(drawerPanelWidth,'min-w-0 gap-0',className)}/>;
}

export function DrawerHeader({className,...props}:ComponentProps<typeof SheetHeader>){
 return <SheetHeader {...props} className={cn('shrink-0 gap-3 border-b p-4 wrap-anywhere sm:px-6 [&>[data-slot=sheet-title]]:pr-10 [&>[data-slot=sheet-title]]:text-lg',className)}/>;
}

export function DrawerBody({className,...props}:ComponentProps<'div'>){
 return <div {...props} className={cn('min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain p-4 sm:px-6',className)}/>;
}

export function DrawerFooter({className,...props}:ComponentProps<typeof SheetFooter>){
 return <SheetFooter {...props} className={cn('shrink-0 flex-row flex-wrap justify-end border-t p-4 sm:px-6 phone:[&>button]:flex-1',className)}/>;
}
