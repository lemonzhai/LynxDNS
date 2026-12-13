import {t,locale} from '../locale';
import {useEffect,useId,useLayoutEffect,useRef,useState,type ReactElement} from 'react';
import {useQuery,useQueryClient} from '@tanstack/react-query';
import {ArrowUpToLine,ChevronRight,Pause,Play,SlidersHorizontal} from 'lucide-react';
import {request,when,ms} from '../api';
import type {paths} from '../api-types';
import {DrawerBody,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetDescription,SheetTitle} from '../components/ui/sheet';
import {Tooltip,TooltipContent,TooltipTrigger} from '../components/ui/tooltip';
import {useIsMobile} from '../hooks/use-mobile';
import {cn} from '../lib/utils';
import {Button,EmptyState,Input,Notice,SelectField,StatusBadge,TableBody,TableCell,TableColumnResizeHandle,TableHead,TableHeader,TableRow} from '../ui';
import {queryAction,queryActions,queryTypes} from './query-labels';

type QueryPage=paths['/queries/history']['get']['responses'][200]['content']['application/json']['data'];
type QueryEntry=QueryPage['entries'][number];
const emptyFilters={domain:'',client:'',upstream:'',type:'',action:''};
const desktopRowHeight=40;
const mobileRowHeight=104;
const overscan=8;
const clock=new Intl.DateTimeFormat(locale,{hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'});
type ColumnKey='time'|'domain'|'type'|'answer'|'client'|'action'|'latency'|'upstream';
type ColumnWidths=Partial<Record<ColumnKey,number>>;
type QueryColumn={key:ColumnKey;label:string;width:number;minWidth:number;grow?:number;align?:string};
const columns:QueryColumn[]=[
 {key:'time',label:t("时间"),width:152,minWidth:128},
 {key:'domain',label:t("域名"),width:144,minWidth:80,grow:40},
 {key:'type',label:t("类型"),width:60,minWidth:56},
 {key:'answer',label:t("解析结果"),width:132,minWidth:96,grow:16},
 {key:'client',label:t("客户端"),width:112,minWidth:88,grow:17},
 {key:'action',label:t("动作"),width:96,minWidth:80},
 {key:'latency',label:t("耗时"),width:104,minWidth:88,align:'text-right'},
 {key:'upstream',label:t("上游"),width:264,minWidth:144,grow:27,align:'pl-3'},
];

function layoutColumns(availableWidth:number,adjusted:ColumnWidths){
 const layout=columns.map(column=>({
  ...column,
  width:adjusted[column.key]??column.width,
  grow:adjusted[column.key]===undefined?(column.grow??0):0,
 }));
 const baseWidth=layout.reduce((total,column)=>total+column.width,0);
 const growthWeight=layout.reduce((total,column)=>total+column.grow,0);
 const extraPerWeight=growthWeight?Math.max(0,availableWidth-baseWidth)/growthWeight:0;
 return layout.map(column=>({...column,width:column.width+column.grow*extraPerWeight}));
}

function OverflowTooltip({value,children}:{value:string;children:ReactElement}){
 const trigger=useRef<HTMLElement|null>(null);
 const [open,setOpen]=useState(false);
 function changeOpen(next:boolean){
  const anchor=trigger.current;
  if(!next||!anchor){setOpen(false);return;}
  const text=anchor.matches('.truncate')?anchor:anchor.querySelector<HTMLElement>('.truncate');
  if(!text)return;
  const board=anchor.closest<HTMLElement>('.scrollLogs');
  const contentLeft=board?board.getBoundingClientRect().left+board.clientLeft:0;
  const bounds=text.getBoundingClientRect();
  const outsideViewport=board&&(bounds.left<contentLeft||bounds.right>contentLeft+board.clientWidth);
  setOpen(text.scrollWidth>text.clientWidth||Boolean(outsideViewport));
 }
 return <Tooltip open={open} onOpenChange={changeOpen} delayDuration={220}>
  <TooltipTrigger asChild ref={node=>{trigger.current=node}}>{children}</TooltipTrigger>
  <TooltipContent sideOffset={5} hideWhenDetached className="max-w-[min(28rem,var(--radix-tooltip-content-available-width))] font-mono whitespace-normal wrap-anywhere text-left">{value}</TooltipContent>
 </Tooltip>;
}

function LogText({value,className}:{value?:string;className?:string}){
 if(!value)return <span>—</span>;
 return <OverflowTooltip value={value}>
  <span tabIndex={0} className={cn('block truncate rounded-sm focus-visible:outline-2 focus-visible:outline-ring',className)}>{value}</span>
 </OverflowTooltip>;
}

// DNS answers can start with a CNAME; show the resolved address first if present.
function isAddress(value:string){
 return /^(?:\d{1,3}\.){3}\d{1,3}$/.test(value) || (value.includes(':')&&/^[a-f0-9:.]+$/i.test(value));
}

function upstreamOf(row:QueryEntry){
 return row.cached||row.server_used==='cache'?'':row.server_used;
}

export default function QueryLogs(){
 const isMobile=useIsMobile();
 const [filters,setFilters]=useState(emptyFilters);
 const [filtersOpen,setFiltersOpen]=useState(false);
 const extraFiltersID=useId();
 const [columnWidths,setColumnWidths]=useState<ColumnWidths>({});
 const scroll=useRef<HTMLDivElement>(null);
 const detailsTrigger=useRef<HTMLButtonElement|null>(null);
 const [details,setDetails]=useState<QueryEntry|null>(null);
 const [detailsOpen,setDetailsOpen]=useState(false);
 const [text,setText]=useState({domain:'',client:'',upstream:''});
 useEffect(()=>{
  const timer=setTimeout(()=>setFilters(value=>({...value,...text})),220);
  return ()=>clearTimeout(timer);
 },[text]);
 const params=new URLSearchParams();
 for(const [key,value] of Object.entries(filters))if(value.trim())params.set(key,value.trim());
 const filterKey=params.toString();
 const filtering=Object.values({...filters,...text}).some(value=>value.trim());
 const extraFiltered=Boolean(text.client.trim()||text.upstream.trim()||filters.type||filters.action);
 function input(key:keyof typeof text,label:string){
  return <Input aria-label={label} placeholder={label} value={text[key]} maxLength={254} type="search" autoCapitalize="none" spellCheck={false} onChange={e=>setText({...text,[key]:e.target.value})}/>;
 }
 return <div className="logPanel gap-3">
  <div className="grid min-w-0 grid-cols-2 gap-2 @3xl/main:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_auto_auto]" role="group" aria-label={t("筛选查询记录")}>
   <div className="contents phone:col-span-full phone:flex phone:min-w-0 phone:gap-2">
    {input('domain',t("域名"))}
    {isMobile&&<Button type="button" variant={extraFiltered?'secondary':'outline'} aria-expanded={filtersOpen} aria-controls={extraFiltersID} onClick={()=>setFiltersOpen(open=>!open)}>
     <SlidersHorizontal aria-hidden="true"/>{t("筛选")}{extraFiltered&&<span aria-hidden="true" className="size-1.5 rounded-full bg-primary"/>}
    </Button>}
   </div>
   <div id={extraFiltersID} className={isMobile&&!filtersOpen?'hidden':'contents'}>
    {input('client',t("客户端 IP"))}
    {input('upstream',t("上游地址"))}
    <SelectField aria-label={t("记录类型")} wrapperClassName="w-full" value={filters.type} onChange={e=>setFilters({...filters,type:e.target.value})}><option value="">{t("全部类型")}</option>{queryTypes.map(value=><option key={value}>{value}</option>)}</SelectField>
    <SelectField aria-label={t("动作")} wrapperClassName="w-full" value={filters.action} onChange={e=>setFilters({...filters,action:e.target.value})}><option value="">{t("全部动作")}</option>{Object.entries(queryActions).map(([value,{label}])=><option key={value} value={value}>{label}</option>)}</SelectField>
   </div>
   {filtering&&<Button type="button" size="sm" variant="ghost" className="col-span-full justify-self-start" onClick={()=>{setFilters(emptyFilters);setText({domain:'',client:'',upstream:''})}}>{t("清除筛选")}</Button>}
  </div>
  <QueryList key={filterKey} filterKey={filterKey} scroll={scroll} isMobile={isMobile} columnWidths={columnWidths}
   setColumnWidth={(key,width)=>setColumnWidths(current=>({...current,[key]:width}))} showDetails={(row,button)=>{
   detailsTrigger.current=button;setDetails(row);setDetailsOpen(true);
  }}/>
  <Sheet open={detailsOpen} onOpenChange={setDetailsOpen}>
   <DrawerPanel onCloseAutoFocus={event=>{
    event.preventDefault();
    const target=detailsTrigger.current;
    (target?.isConnected?target:scroll.current)?.focus({preventScroll:true});
   }}>
    <DrawerHeader>
     <SheetTitle>{isMobile?t("查询详情"):t("解析结果")}</SheetTitle>
     <SheetDescription className="wrap-anywhere">{details?.domain} · {details?.type}</SheetDescription>
    </DrawerHeader>
    <DrawerBody className="space-y-4">
     {isMobile&&details&&<>
      <dl className="grid grid-cols-2 gap-3 rounded-md border p-3 text-sm [&_dt]:mb-1 [&_dt]:text-xs [&_dt]:text-muted-foreground [&_dd]:wrap-anywhere">
       <div className="col-span-full"><dt>{t("时间")}</dt><dd><time dateTime={details.timestamp}>{when(details.timestamp)}</time></dd></div>
       <div><dt>{t("动作")}</dt><dd>{queryAction(details.action).label}</dd></div>
       <div><dt>{t("耗时")}</dt><dd>{ms(details.latency_ms)}</dd></div>
       <div className="col-span-full"><dt>{t("客户端 IP")}</dt><dd className="font-mono">{details.client_ip||'—'}</dd></div>
       <div className="col-span-full"><dt>{t("上游地址")}</dt><dd className="font-mono">{upstreamOf(details)||'—'}</dd></div>
      </dl>
      <h3 className="text-sm font-medium">{t("解析结果")}</h3>
     </>}
     {details&&(details.matched_rule||details.response_code)&&<div className="grid gap-2 text-sm">
       {details.response_code&&<p>{t('返回码')} <code>{details.response_code}</code></p>}
       {details.matched_rule&&<p>{t('匹配依据')} <code className="wrap-anywhere">{details.matched_rule}</code></p>}
     </div>}
     {details?.ips?.length?<ul aria-label={t("返回记录")} className="divide-y rounded-md border">
      {details?.ips?.map((answer,index)=><li key={index} className="px-3 py-2"><code className="font-mono text-sm wrap-anywhere">{answer}</code></li>)}
     </ul>:<p className="text-sm text-muted-foreground">{t("无记录")}</p>}
    </DrawerBody>
   </DrawerPanel>
  </Sheet>
 </div>;
}

type QueryListProps={
 filterKey:string;
 scroll:{current:HTMLDivElement|null};
 isMobile:boolean;
 columnWidths:ColumnWidths;
 setColumnWidth:(key:ColumnKey,width?:number)=>void;
 showDetails:(row:QueryEntry,button:HTMLButtonElement)=>void;
};

function QueryList({filterKey,scroll,isMobile,columnWidths,setColumnWidth,showDetails}:QueryListProps){
 const client=useQueryClient();
 const loading=useRef<AbortController|null>(null);
 const [older,setOlder]=useState<(QueryPage&{updatedAt:number})|null>(null);
 const [offset,setOffset]=useState(0);
 const rowHeight=isMobile?mobileRowHeight:desktopRowHeight;
 const previousRowHeight=useRef(rowHeight);
 const [{width,height},setViewport]=useState({width:0,height:0});
 const [morePending,setMorePending]=useState(false);
 const [moreError,setMoreError]=useState<unknown>(null);
 const [paused,setPaused]=useState(false);
 const live=!paused&&!older;
 const queryKey=['query-history',filterKey];
 const fetchPage=(signal:AbortSignal,before?:string)=>{
  const params=new URLSearchParams(filterKey);
  if(before)params.set('before',before);
  return request<QueryPage>(`/queries/history${params.size?'?'+params:''}`,'GET',undefined,signal);
 };
 const latest=useQuery({queryKey,queryFn:({signal})=>fetchPage(signal),enabled:live,retry:false,
  refetchInterval:live?2000:false,refetchOnWindowFocus:live,refetchOnReconnect:live,refetchIntervalInBackground:false,gcTime:30000});
 const shown=older??latest.data;
 const entries=shown?.entries??[];
 const visibleStart=Math.min(entries.length,Math.max(0,Math.floor(offset/rowHeight)-overscan));
 const visibleEnd=Math.min(entries.length,visibleStart+Math.ceil(height/rowHeight)+2*overscan+1);
 const visibleEntries=entries.slice(visibleStart,visibleEnd);
 const updated=older?.updatedAt??latest.dataUpdatedAt;
 const error=(live?latest.error:null)||moreError;
 const status=error?t("读取失败"):morePending?t("正在加载…"):older?t("查看旧记录"):paused?t("已暂停"):latest.isPending?t("正在加载…"):t("实时更新");
 const layout=layoutColumns(width,columnWidths);
 const tableWidth=layout.reduce((total,column)=>total+column.width,0);

 useLayoutEffect(()=>{
  const target=scroll.current;
  if(!target)return;
  const measure=()=>setViewport({width:target.clientWidth,height:target.clientHeight});
  measure();
  const resize=new ResizeObserver(measure);
  resize.observe(target);
  return ()=>{resize.disconnect();loading.current?.abort()};
 },[]);
 useLayoutEffect(()=>{
  const previous=previousRowHeight.current;
  previousRowHeight.current=rowHeight;
  const target=scroll.current;
  if(!target||previous===rowHeight)return;
  target.scrollTop=Math.round(offset*rowHeight/previous);
  setOffset(target.scrollTop);
 },[offset,rowHeight,scroll]);

 function freeze(){
  if(older||!latest.data)return;
  setOlder({...latest.data,updatedAt:latest.dataUpdatedAt});
  void client.cancelQueries({queryKey,exact:true});
 }
 function newest(focus=false){
  loading.current?.abort();loading.current=null;
  setMorePending(false);setMoreError(null);setOlder(null);setPaused(false);setOffset(0);
  if(scroll.current){scroll.current.scrollTop=0;if(focus)scroll.current.focus({preventScroll:true})}
  if(live)void latest.refetch();
 }
 async function loadNext(){
  if(loading.current||!shown?.next_before)return;
  const ctrl=new AbortController();loading.current=ctrl;
  freeze();setMoreError(null);setMorePending(true);
  try{
   const page=await fetchPage(ctrl.signal,shown.next_before);
   if(!ctrl.signal.aborted)setOlder(current=>{
    if(!current)return current;
    return {entries:[...current.entries,...page.entries],next_before:page.next_before,updatedAt:current.updatedAt};
   });
  }catch(reason){if(!ctrl.signal.aborted)setMoreError(reason)}
  finally{if(loading.current===ctrl){loading.current=null;setMorePending(false)}}
 }
 function spacer(rows:number){return rows>0&&<tr aria-hidden="true" style={{height:rows*rowHeight}}><td colSpan={columns.length} className="border-0 p-0"/></tr>}

 return <div className="logPanel gap-3">
  <div className="flex flex-wrap items-center justify-between gap-2">
   <div className="flex flex-wrap items-center gap-2"><span role="status"><StatusBadge state={error?'error':status===t("实时更新")?'ok':'neutral'}>{status}</StatusBadge></span>{!!updated&&<time className="text-xs text-muted-foreground tabular-nums" dateTime={new Date(updated).toISOString()}>{t("更新于")} {clock.format(updated)}</time>}</div>
   <div className="actions log-controls">
    <Button type="button" size="sm" disabled={!!older} onClick={()=>{if(paused){newest();return}setPaused(true);void client.cancelQueries({queryKey,exact:true})}}>{paused?<Play aria-hidden="true"/>:<Pause aria-hidden="true"/>}{paused?t("恢复刷新"):t("暂停刷新")}</Button>
    <Button type="button" size="sm" disabled={live&&!error} onClick={()=>newest(true)}><ArrowUpToLine aria-hidden="true"/>{t("回到最新")}</Button>
   </div>
  </div>
  <Notice error={error}/>
  <div ref={scroll} className="tableWrap scrollLogs" role="region" tabIndex={0} aria-label={t("查询记录列表")} aria-busy={morePending} onScroll={e=>{
   const el=e.currentTarget;
   setOffset(el.scrollTop);
   if(el.scrollTop>8)freeze();
   else if(older&&!paused){newest();return}
   if(el.scrollTop>8&&!moreError&&el.scrollHeight-el.scrollTop-el.clientHeight<rowHeight*5)void loadNext();
  }}>
   {isMobile?<ul aria-label={t("查询记录")} role="list" className="divide-y">
    {visibleStart>0&&<li aria-hidden="true" style={{height:visibleStart*rowHeight}}/>}
    {visibleEntries.map(row=>{
     const action=queryAction(row.action);
     return <li key={row.id} style={{height:rowHeight}}>
      <button type="button" aria-haspopup="dialog" aria-label={t("查看 {0} 的查询详情",row.domain)}
       className="flex h-full w-full min-w-0 cursor-pointer items-center gap-2 px-3 text-left hover:bg-muted/50 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring"
       onClick={event=>showDetails(row,event.currentTarget)}>
       <span className="grid min-w-0 flex-1 gap-1">
        <span className="flex items-center justify-between gap-2 text-xs text-muted-foreground tabular-nums">
         <time className="min-w-0 truncate" dateTime={row.timestamp}>{when(row.timestamp)}</time><span className="shrink-0">{row.type||'—'}</span>
        </span>
        <span className="line-clamp-2 font-mono text-sm leading-tight font-medium wrap-anywhere">{row.domain}</span>
        <span className="flex min-w-0 items-center justify-between gap-2">
         <StatusBadge state={action.tone} className="min-w-0">{action.label}</StatusBadge>
         <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{ms(row.latency_ms)}</span>
        </span>
       </span>
       <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-muted-foreground"/>
      </button>
     </li>;
    })}
    {visibleEnd<entries.length&&<li aria-hidden="true" style={{height:(entries.length-visibleEnd)*rowHeight}}/>}
   </ul>:<table aria-label={t("查询记录")} aria-rowcount={entries.length+1} className="queryLogTable table-fixed text-sm" style={{width:tableWidth}}>
    <colgroup>{layout.map(column=><col key={column.key} style={{width:column.width}}/>)}</colgroup>
    <TableHeader><TableRow aria-rowindex={1}>{layout.map(column=><TableHead key={column.key} scope="col" aria-label={column.label} className={cn('pr-4',column.align)}>
     <span className="block truncate">{column.label}</span>
     <TableColumnResizeHandle label={t("调整{0}列宽",column.label)} title={t("拖动调整列宽，双击恢复默认")}
      width={column.width} minWidth={column.minWidth} maxWidth={Math.max(2048,width,Math.ceil(column.width))}
      onResize={value=>setColumnWidth(column.key,value)} onReset={()=>setColumnWidth(column.key)}/>
    </TableHead>)}</TableRow></TableHeader>
    <TableBody>
     {spacer(visibleStart)}
     {visibleEntries.map((row,index)=>{
      const action=queryAction(row.action), duration=ms(row.latency_ms), timestamp=when(row.timestamp);
      const answers=row.ips??[];
      const preview=answers.find(isAddress)??answers[0];
      const upstream=upstreamOf(row);
      return <TableRow key={row.id} aria-rowindex={visibleStart+index+2} className="h-10">
       <TableCell className="py-0 tabular-nums" title={timestamp}><time className="block truncate" dateTime={row.timestamp}>{timestamp}</time></TableCell>
       <TableCell className="py-0"><LogText value={row.domain} className="font-mono"/></TableCell>
       <TableCell className="py-0" title={row.type}><div className="truncate">{row.type||'—'}</div></TableCell>
       <TableCell className="py-0">
        {preview?<OverflowTooltip value={preview}>
         <button type="button" aria-haspopup="dialog" aria-label={t("查看 {0} 的解析结果，{1} 条", row.domain, answers.length)}
          className="flex h-8 w-full min-w-0 cursor-pointer items-center gap-1 rounded-sm text-left hover:bg-muted focus-visible:outline-2 focus-visible:outline-ring"
          onClick={e=>showDetails(row,e.currentTarget)}>
          <span className="min-w-0 truncate font-mono text-xs">{preview}</span>
          {answers.length>1&&<span aria-hidden="true" className="shrink-0 rounded-sm bg-muted px-1 text-xs text-muted-foreground">+{answers.length-1}</span>}
         </button>
        </OverflowTooltip>:row.matched_rule||row.response_code?<button type="button" aria-haspopup="dialog"
         className="h-8 w-full cursor-pointer truncate rounded px-1 text-left font-mono text-xs text-muted-foreground hover:bg-muted"
         aria-label={t("查看 {0} 的解析结果，{1} 条",row.domain,0)}
         onClick={e=>showDetails(row,e.currentTarget)}>{row.response_code||'—'}</button>:<span className="text-muted-foreground">—</span>}
       </TableCell>
       <TableCell className="py-0"><LogText value={row.client_ip} className="font-mono"/></TableCell>
       <TableCell className="py-0"><StatusBadge state={action.tone} className="max-w-full" title={action.label}>{action.label}</StatusBadge></TableCell>
       <TableCell className="py-0 pr-4 text-right tabular-nums" title={duration}><div className="truncate">{duration}</div></TableCell>
       <TableCell className="py-0 pl-3"><LogText value={upstream} className="font-mono text-xs"/></TableCell>
      </TableRow>;
     })}
     {spacer(entries.length-visibleEnd)}
    </TableBody>
   </table>}
  </div>
  {!entries.length&&!latest.isPending&&!error&&<EmptyState>{filterKey?t("没有匹配的查询记录"):t("暂无查询记录")}</EmptyState>}
  {shown?.next_before&&moreError!=null&&<Button type="button" size="sm" className="self-center" onClick={()=>{scroll.current?.focus({preventScroll:true});void loadNext()}}>{t("重试加载")}</Button>}
  {!shown?.next_before&&older&&entries.length>0&&<p role="status" className="text-center text-xs text-muted-foreground">{t("已到保留记录末尾")}</p>}
 </div>;
}
