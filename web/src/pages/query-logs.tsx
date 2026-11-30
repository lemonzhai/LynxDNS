import {useEffect,useLayoutEffect,useRef,useState} from 'react';
import {useQuery,useQueryClient} from '@tanstack/react-query';
import {ArrowUpToLine,Pause,Play} from 'lucide-react';
import {request,when,ms} from '../api';
import type {paths} from '../api-types';
import {DrawerBody,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetDescription,SheetTitle} from '../components/ui/sheet';
import {Button,EmptyState,Input,Notice,SelectField,StatusBadge,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {queryAction,queryActions,queryTypes} from './query-labels';

type QueryPage=paths['/queries/history']['get']['responses'][200]['content']['application/json']['data'];
type QueryEntry=QueryPage['entries'][number];
const emptyFilters={domain:'',client:'',upstream:'',type:'',action:''};
const rowHeight=40;
const overscan=8;
const clock=new Intl.DateTimeFormat('zh-CN',{hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'});
const columns=[
 {label:'时间',width:'w-37'},
 {label:'域名',width:'w-[calc(6.25rem+var(--query-log-extra)*0.30)]'},
 {label:'类型',width:'w-14'},
 {label:'解析结果',width:'w-[calc(8.25rem+var(--query-log-extra)*0.22)]'},
 {label:'客户端',width:'w-[calc(6.75rem+var(--query-log-extra)*0.15)]'},
 {label:'动作',width:'w-24'},
 {label:'耗时',width:'w-28',align:'pr-4 text-right'},
 {label:'上游',width:'',align:'pl-3'},
];

// DNS answers can start with a CNAME; show the resolved address first if present.
function isAddress(value:string){
 return /^(?:\d{1,3}\.){3}\d{1,3}$/.test(value) || (value.includes(':')&&/^[a-f0-9:.]+$/i.test(value));
}

export default function QueryLogs(){
 const [filters,setFilters]=useState(emptyFilters);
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
 const inputs=(['domain','client','upstream'] as const).map((key,index)=>{
  const label=['域名','客户端 IP','上游地址'][index];
  return <Input key={key} aria-label={label} placeholder={label} value={text[key]} maxLength={254} type="search" spellCheck={false} onChange={e=>setText({...text,[key]:e.target.value})}/>;
 });
 return <div className="logPanel gap-3">
  <div className="grid min-w-0 grid-cols-2 gap-2 @3xl/main:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_minmax(0,1fr)_auto_auto]" role="group" aria-label="筛选查询记录">
   {inputs}
   <SelectField aria-label="记录类型" className="w-full" value={filters.type} onChange={e=>setFilters({...filters,type:e.target.value})}><option value="">全部类型</option>{queryTypes.map(value=><option key={value}>{value}</option>)}</SelectField>
   <SelectField aria-label="动作" className="w-full" value={filters.action} onChange={e=>setFilters({...filters,action:e.target.value})}><option value="">全部动作</option>{Object.entries(queryActions).map(([value,{label}])=><option key={value} value={value}>{label}</option>)}</SelectField>
   {filtering&&<Button type="button" size="sm" variant="ghost" className="justify-self-start @3xl/main:col-span-full" onClick={()=>{setFilters(emptyFilters);setText({domain:'',client:'',upstream:''})}}>清除筛选</Button>}
  </div>
  <QueryList key={filterKey} filterKey={filterKey} scroll={scroll} showDetails={(row,button)=>{
   detailsTrigger.current=button;setDetails(row);setDetailsOpen(true);
  }}/>
  <Sheet open={detailsOpen} onOpenChange={setDetailsOpen}>
   <DrawerPanel onCloseAutoFocus={event=>{
    event.preventDefault();
    const target=detailsTrigger.current;
    (target?.isConnected?target:scroll.current)?.focus({preventScroll:true});
   }}>
    <DrawerHeader>
     <SheetTitle>解析结果</SheetTitle>
     <SheetDescription className="wrap-anywhere">{details?.domain} · {details?.type}</SheetDescription>
    </DrawerHeader>
    <DrawerBody>
     <ul aria-label="返回记录" className="divide-y rounded-md border">
      {details?.ips?.map((answer,index)=><li key={index} className="px-3 py-2"><code className="font-mono text-sm wrap-anywhere">{answer}</code></li>)}
     </ul>
    </DrawerBody>
   </DrawerPanel>
  </Sheet>
 </div>;
}

function QueryList({filterKey,scroll,showDetails}:{filterKey:string;scroll:{current:HTMLDivElement|null};showDetails:(row:QueryEntry,button:HTMLButtonElement)=>void}){
 const client=useQueryClient();
 const loading=useRef<AbortController|null>(null);
 const [older,setOlder]=useState<(QueryPage&{updatedAt:number})|null>(null);
 const [offset,setOffset]=useState(0);
 const [height,setHeight]=useState(0);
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
 const updated=older?.updatedAt??latest.dataUpdatedAt;
 const error=(live?latest.error:null)||moreError;
 const status=error?'读取失败':morePending?'正在加载…':older?'查看旧记录':paused?'已暂停':latest.isPending?'正在加载…':'实时更新';

 useLayoutEffect(()=>{
  const target=scroll.current;
  if(!target)return;
  const measure=()=>setHeight(target.clientHeight);
  measure();
  const resize=new ResizeObserver(measure);
  resize.observe(target);
  return ()=>{resize.disconnect();loading.current?.abort()};
 },[]);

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
   <div className="flex flex-wrap items-center gap-2"><span role="status"><StatusBadge state={error?'error':status==='实时更新'?'ok':'neutral'}>{status}</StatusBadge></span>{!!updated&&<time className="text-xs text-muted-foreground tabular-nums" dateTime={new Date(updated).toISOString()}>更新于 {clock.format(updated)}</time>}</div>
   <div className="actions">
    <Button type="button" size="sm" disabled={!!older} onClick={()=>{if(paused){newest();return}setPaused(true);void client.cancelQueries({queryKey,exact:true})}}>{paused?<Play aria-hidden="true"/>:<Pause aria-hidden="true"/>}{paused?'恢复刷新':'暂停刷新'}</Button>
    <Button type="button" size="sm" disabled={live&&!error} onClick={()=>newest(true)}><ArrowUpToLine aria-hidden="true"/>回到最新</Button>
   </div>
  </div>
  <Notice error={error}/>
  <div ref={scroll} className="tableWrap scrollLogs @container" role="region" tabIndex={0} aria-label="查询记录列表" aria-busy={morePending} onScroll={e=>{
   const el=e.currentTarget;
   setOffset(el.scrollTop);
   if(el.scrollTop>8)freeze();
   else if(older&&!paused){newest();return}
   if(el.scrollTop>8&&!moreError&&el.scrollHeight-el.scrollTop-el.clientHeight<rowHeight*5)void loadNext();
  }}>
   <table aria-label="查询记录" aria-rowcount={entries.length+1} className="queryLogTable w-full table-fixed text-sm">
    <colgroup>{columns.map(({label,width})=><col key={label} className={width}/>)}</colgroup>
    <TableHeader><TableRow aria-rowindex={1}>{columns.map(({label,align})=><TableHead key={label} scope="col" className={align}>{label}</TableHead>)}</TableRow></TableHeader>
    <TableBody>
     {spacer(visibleStart)}
     {entries.slice(visibleStart,visibleEnd).map((row,index)=>{
      const action=queryAction(row.action), duration=ms(row.latency_ms), timestamp=when(row.timestamp);
      const answers=row.ips??[];
      const preview=answers.find(isAddress)??answers[0];
      const upstream=row.cached||row.server_used==='cache'?'':row.server_used;
      return <TableRow key={row.id} aria-rowindex={visibleStart+index+2} className="h-10">
       <TableCell className="py-0 tabular-nums" title={timestamp}><time className="block truncate" dateTime={row.timestamp}>{timestamp}</time></TableCell>
       <TableCell className="py-0" title={row.domain}><div className="truncate font-mono">{row.domain}</div></TableCell>
       <TableCell className="py-0" title={row.type}><div className="truncate">{row.type||'—'}</div></TableCell>
       <TableCell className="py-0">
        {preview?<button type="button" aria-haspopup="dialog" aria-label={`查看 ${row.domain} 的解析结果，${answers.length} 条`} title={preview}
         className="flex h-8 w-full min-w-0 cursor-pointer items-center gap-1 rounded-sm text-left hover:bg-muted focus-visible:outline-2 focus-visible:outline-ring"
         onClick={e=>showDetails(row,e.currentTarget)}>
         <span className="min-w-0 truncate font-mono text-xs">{preview}</span>
         {answers.length>1&&<span aria-hidden="true" className="shrink-0 rounded-sm bg-muted px-1 text-xs text-muted-foreground">+{answers.length-1}</span>}
        </button>:<span className="text-muted-foreground">—</span>}
       </TableCell>
       <TableCell className="py-0" title={row.client_ip}><div className="truncate font-mono">{row.client_ip||'—'}</div></TableCell>
       <TableCell className="py-0"><StatusBadge state={action.tone} className="max-w-full" title={action.label}>{action.label}</StatusBadge></TableCell>
       <TableCell className="py-0 pr-4 text-right tabular-nums" title={duration}><div className="truncate">{duration}</div></TableCell>
       <TableCell className="py-0 pl-3" title={upstream}><div className="truncate font-mono text-xs">{upstream||'—'}</div></TableCell>
      </TableRow>;
     })}
     {spacer(entries.length-visibleEnd)}
    </TableBody>
   </table>
  </div>
  {!entries.length&&!latest.isPending&&!error&&<EmptyState>{filterKey?'没有匹配的查询记录':'暂无查询记录'}</EmptyState>}
  {shown?.next_before&&moreError!=null&&<Button type="button" size="sm" className="self-center" onClick={()=>{scroll.current?.focus({preventScroll:true});void loadNext()}}>重试加载</Button>}
  {!shown?.next_before&&older&&entries.length>0&&<p role="status" className="text-center text-xs text-muted-foreground">已到保留记录末尾</p>}
 </div>;
}
