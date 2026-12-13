import {t,locale} from '../locale';
import type {components} from '../api-types';
import {pct} from '../api';
import {cn} from '../lib/utils';
import {EmptyState,Notice,Progress,Section,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';

type Rankings=Pick<components['schemas']['OverviewSnapshot'],'domains'|'blocked_domains'|'rankings_limited'|'totals'>;
type Rank=Rankings['domains'][number];
const number=new Intl.NumberFormat(locale);

export function Ranking({title,subject,items,total,pending,error,fillRow=false,blocked=false}:{title:string;subject:string;items:Rank[];total:number;pending:boolean;error?:unknown;fillRow?:boolean;blocked?:boolean}){
 // The chart determines the shared row height when the cards sit side by side.
 const fill=fillRow&&items.length>0;
 const shareBarClass=cn(
  'h-1 bg-muted-foreground/20 motion-reduce:[&_[data-slot=progress-indicator]]:transition-none',
  blocked?'[&_[data-slot=progress-indicator]]:bg-destructive':'[&_[data-slot=progress-indicator]]:bg-chart-1',
 );
 return <Section name={title} className="gap-5 [&>[data-slot=card-header]]:grid-rows-1" contentClassName={fill?'@xl/main:flex @xl/main:min-h-0 @xl/main:flex-1 @xl/main:flex-col @xl/main:[contain:size]':undefined}>
   {items.length?<Table aria-label={title} className="table-fixed" containerProps={{
     role:'region', 'aria-label':title, tabIndex:0,
     className:cn('max-h-60 overflow-auto rounded-lg border focus-visible:outline-2 focus-visible:outline-ring [&::-webkit-scrollbar]:size-2 [&::-webkit-scrollbar-thumb]:rounded-full [&::-webkit-scrollbar-thumb]:bg-muted-foreground/50',fill&&'@xl/main:min-h-0 @xl/main:max-h-none'),
   }}>
     <TableHeader className="sticky top-0 z-10 bg-card [&_tr]:border-b-0 [&_th]:shadow-[inset_0_-1px_var(--border)]">
       <TableRow><TableHead scope="col">{subject}</TableHead><TableHead scope="col" className="w-32 sm:w-36">{t("次数")} / {t("占比")}</TableHead></TableRow>
     </TableHeader>
     <TableBody>{items.map(({name,count})=>{
       const share=total>0?count*100/total:null;
       return <TableRow key={name}>
         <TableCell className="truncate" title={name}>{name}</TableCell>
         <TableCell className="space-y-1">
           <div className="flex flex-wrap items-baseline justify-between gap-x-2 tabular-nums">
             <span className="min-w-0 font-medium wrap-anywhere whitespace-normal">{number.format(count)}</span>
             <span className="text-xs text-muted-foreground">{pct(share)}</span>
           </div>
           <Progress aria-hidden="true" className={shareBarClass} value={Math.min(100,Math.max(0,share??0))}/>
         </TableCell>
       </TableRow>;
     })}</TableBody>
   </Table>:error?<Notice error={error}/>:<EmptyState busy={pending}>{pending?t("正在加载…"):t("暂无记录")}</EmptyState>}
 </Section>;
}

export function DomainRankings({data,blockedTotal,error,pending}:{data?:Rankings;blockedTotal:number;error:unknown;pending:boolean}){
 if(error&&!data)return <Notice error={error}/>;
 const queries=data?.totals.queries??0;
 return <div className="min-w-0 space-y-2">
   <Notice error={error}/>
   {data?.rankings_limited&&<p className="text-sm text-muted-foreground">{t("部分名称超出排行容量，排行仅统计已保留的名称。")}</p>}
   <div className="grid min-w-0 gap-3 @xl/main:grid-cols-2">
     <Ranking title={t("请求域名排行")} subject={t("域名")} items={data?.domains??[]} total={queries} pending={pending}/>
     <Ranking title={t("被拦截域名排行")} subject={t("域名")} items={data?.blocked_domains??[]} total={blockedTotal} pending={pending} blocked/>
   </div>
 </div>;
}
