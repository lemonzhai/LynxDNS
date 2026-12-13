import {t} from './locale';
import {type ComponentProps,type ReactNode} from 'react';
import {Alert,AlertDescription} from './components/ui/alert';
import {AlertDialog,AlertDialogAction,AlertDialogCancel,AlertDialogContent,AlertDialogDescription,AlertDialogFooter,AlertDialogHeader,AlertDialogTitle,AlertDialogTrigger} from './components/ui/alert-dialog';
import {Badge as BadgePrimitive} from './components/ui/badge';
import {Button as ButtonPrimitive} from './components/ui/button';
import {Card,CardContent,CardHeader,CardTitle} from './components/ui/card';
import {Checkbox as CheckboxPrimitive} from './components/ui/checkbox';
import {Empty,EmptyHeader,EmptyMedia,EmptyTitle} from './components/ui/empty';
import {Progress as ProgressPrimitive} from './components/ui/progress';
import {cn} from './lib/utils';
export {Table,TableBody,TableCell,TableColumnResizeHandle,TableHead,TableHeader,TableRow} from './components/ui/table';
export {Card,CardHeader,CardContent,CardTitle,CardFooter} from './components/ui/card';
export {Input} from './components/ui/input';
export {NativeSelect as SelectField} from './components/ui/native-select';
export {Textarea} from './components/ui/textarea';

export function Button({variant='outline',...props}:ComponentProps<typeof ButtonPrimitive>){return <ButtonPrimitive variant={variant} {...props}/>}
export function Checkbox({onChange,...props}:Omit<ComponentProps<typeof CheckboxPrimitive>,'onCheckedChange'|'onChange'> & {onChange:(checked:boolean)=>void}){return <CheckboxPrimitive {...props} onCheckedChange={value=>onChange(value===true)}/>}
export function Progress({value,...props}:ComponentProps<typeof ProgressPrimitive>){return <ProgressPrimitive value={value??null} {...props}/>}
export function Badge({tone,variant,...props}:ComponentProps<typeof BadgePrimitive>&{tone?:'ok'|'warn'|'error'|'accent'}){return <BadgePrimitive variant={variant??(tone==='error'?'destructive':tone==='ok'?'secondary':tone==='accent'?'default':'outline')} {...props}/>}
const statusStyles={
 neutral:'border-slate-200 bg-slate-100 text-slate-700 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-300',
 ok:'border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-800 dark:bg-emerald-950 dark:text-emerald-200',
 warn:'border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-200',
 error:'border-red-200 bg-red-50 text-red-800 dark:border-red-800 dark:bg-red-950 dark:text-red-200',
 accent:'border-blue-200 bg-blue-50 text-blue-800 dark:border-blue-800 dark:bg-blue-950 dark:text-blue-200',
} as const;
export function StatusBadge({state,className,...props}:Omit<ComponentProps<typeof BadgePrimitive>,'variant'>&{state:keyof typeof statusStyles}){
 return <BadgePrimitive {...props} data-status={state} variant="outline" className={cn(statusStyles[state],className)}/>;
}
export function Notice({error,status}:{error?:unknown;status?:string}){
 if(!error&&!status)return null;
 return <Alert className="min-w-0 wrap-anywhere" role={error?'alert':'status'} variant={error?'destructive':'default'}><AlertDescription>{error?error instanceof Error?error.message:String(error):status}</AlertDescription></Alert>;
}
export function EmptyState({children,icon,busy=false}:{children:ReactNode;icon?:ReactNode;busy?:boolean}){
 return <Empty className="border" role={busy?'status':undefined}><EmptyHeader>{icon&&<EmptyMedia variant="icon">{icon}</EmptyMedia>}<EmptyTitle>{children}</EmptyTitle></EmptyHeader></Empty>;
}
export function Section({name,actions,className,contentClassName,children}:{name:string;actions?:ReactNode;className?:string;contentClassName?:string;children:ReactNode}){
 return <section className="flex min-w-0 flex-col"><Card className={cn('min-w-0 flex-1',className)}><CardHeader className={cn(actions&&'flex flex-wrap items-center justify-between gap-x-4 gap-y-2')}><CardTitle><h2>{name}</h2></CardTitle>{actions}</CardHeader><CardContent className={cn('min-w-0 space-y-4',contentClassName)}>{children}</CardContent></Card></section>;
}
export function Confirm({label,description,action,danger=false,disabled=false}:{label:string;description:string;action:()=>void;danger?:boolean;disabled?:boolean}){
 return <AlertDialog><AlertDialogTrigger asChild><Button type="button" disabled={disabled}>{label}</Button></AlertDialogTrigger><AlertDialogContent><AlertDialogHeader><AlertDialogTitle>{label}</AlertDialogTitle><AlertDialogDescription>{description}</AlertDialogDescription></AlertDialogHeader><AlertDialogFooter><AlertDialogCancel>{t("取消")}</AlertDialogCancel><AlertDialogAction variant={danger?'destructive':'default'} onClick={action}>{t("确认")}</AlertDialogAction></AlertDialogFooter></AlertDialogContent></AlertDialog>;
}
