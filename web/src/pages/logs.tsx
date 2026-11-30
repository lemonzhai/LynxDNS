import {useRef,useState} from 'react';
import {useQuery,useQueryClient} from '@tanstack/react-query';
import {ArrowUpToLine,Pause,Play} from 'lucide-react';
import {Tabs,TabsContent,TabsList,TabsTrigger} from '../components/ui/tabs';
import {request,useAction,when} from '../api';
import {Card,CardContent} from '../components/ui/card';
import QueryLogs from './query-logs';
import {Badge,Button,Confirm,EmptyState,Input,Notice,SelectField,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';

interface Log{timestamp:string;message:string;level:string}
interface RuntimeLogs{entries:Log[];more:boolean;file_enabled:boolean}
const levels:Record<string,'error'|'warn'|'ok'|'accent'>={ERROR:'error',WARN:'warn',INFO:'ok',DEBUG:'accent'};
const PAGE_SIZE=300;
const clock=new Intl.DateTimeFormat('zh-CN',{hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'});
const levelStyles:Record<string,string>={
 WARN:'border-amber-600/50 text-amber-800 dark:text-amber-300',
 INFO:'text-blue-800 dark:text-blue-300',
 DEBUG:'border-violet-500/50 bg-transparent text-violet-800 dark:text-violet-300',
};

function newestFirst<T>(data:T[],key:(row:T)=>string){
 const seen=new Map<string,number>();
 return data.slice().reverse().map(row=>{
  const id=key(row), count=seen.get(id)??0;
  seen.set(id,count+1);
  return {row,key:`${id}:${count}`};
 });
}

function RuntimeLogsPanel(){
 const [level,setLevel]=useState('');
 const [term,setTerm]=useState('');
 const [paused,setPaused]=useState(false);
 const [away,setAway]=useState(false);
 const [offset,setOffset]=useState(0);
 const client=useQueryClient();
 const clear=useAction();
 const scroll=useRef<HTMLDivElement>(null);
 const live=!paused&&!away&&!offset&&!clear.pending;
 const canRead=!clear.pending&&(live||offset>0);
 const queryKey=['console-logs','runtime',level,offset] as const;
 const logs=useQuery({
  queryKey,
  queryFn:({signal})=>request<RuntimeLogs>(`/logs?level=${level}&offset=${offset}`,'GET',undefined,signal),
  enabled:canRead,
  retry:false,
  staleTime:0,
  refetchOnWindowFocus:live,
  refetchOnReconnect:live,
  refetchInterval:live?2000:false,
  refetchIntervalInBackground:false,
 });
 const system=logs.data;
 const disabledLog=system?.file_enabled===false;
 const needle=term.trim().toLowerCase();
 const match=(value:string)=>value.toLowerCase().includes(needle);
 const systemRows=newestFirst(system?.entries??[],v=>JSON.stringify([v.timestamp,v.level,v.message])).filter(({row})=>match(row.message));
 const empty=!systemRows.length;
 const error=logs.error;
 const readingHistory=away||offset>0;
 const status=clear.pending?'正在清空显示':disabledLog?'日志文件未启用':paused?'已暂停':readingHistory?'查看旧日志':error?'刷新失败':logs.isPending?'正在加载…':'实时更新';

 function scrollToStart(){if(scroll.current)scroll.current.scrollTop=0;setAway(false);}
 function newest(focus=false){
  scrollToStart();setOffset(0);setPaused(false);
  if(focus)scroll.current?.focus({preventScroll:true});
  if(live&&error)void logs.refetch();
 }
 function cancelCurrent(){void client.cancelQueries({queryKey,exact:true});}
 function switchPage(next:number){
  cancelCurrent();scrollToStart();setOffset(next);
 }

 return <div className="logPanel gap-4">
    <div className="flex min-w-0 flex-wrap items-center gap-2">
     <span role="status"><Badge variant={error&&live?'destructive':status==='实时更新'?'secondary':'outline'}>
      {status==='实时更新'&&<span aria-hidden="true" className="size-2 rounded-full bg-emerald-600 dark:bg-emerald-400"/>}{status}
     </Badge></span>
     {!!logs.dataUpdatedAt&&<span className="text-xs text-muted-foreground tabular-nums">更新于 <time dateTime={new Date(logs.dataUpdatedAt).toISOString()}>{clock.format(logs.dataUpdatedAt)}</time></span>}
    </div>
     <div className="flex flex-wrap items-center justify-between gap-2">
      <div className="actions logFilters flex-1 max-sm:basis-full">
       <Input type="search" aria-label="筛选日志" placeholder="筛选日志" value={term} onChange={e=>{setTerm(e.target.value);scrollToStart()}}/>
       <SelectField aria-label="日志级别" value={level} onChange={e=>{setLevel(e.target.value);newest()}}>
        <option value="">全部级别</option>{Object.keys(levels).map(v=><option key={v}>{v}</option>)}
       </SelectField>
      </div>
      <div className="actions">
       <Button type="button" size="sm" disabled={clear.pending||!!disabledLog} onClick={()=>{
        if(paused){newest();return;}
        setPaused(true);
        if(!offset)cancelCurrent();
       }}>{paused?<Play aria-hidden="true"/>:<Pause aria-hidden="true"/>}{paused?'恢复刷新':'暂停刷新'}</Button>
       <Button type="button" size="sm" disabled={clear.pending||(!paused&&!readingHistory&&!error)} onClick={()=>newest(true)}><ArrowUpToLine aria-hidden="true"/>回到最新</Button>
      </div>
     </div>
     <Notice error={clear.error||error} status={clear.status}/>
     <div ref={scroll} className="tableWrap scrollLogs" role="region" tabIndex={0} aria-label="日志记录" onScroll={e=>{
      const scrolled=e.currentTarget.scrollTop>8;
      if(scrolled===away)return;
      setAway(scrolled);
      if(scrolled&&live)cancelCurrent();
     }}>
      <Table className="min-w-0 table-fixed">
       <TableHeader><TableRow>{['时间','级别','内容'].map((name,i)=><TableHead key={name} scope="col" className={i===0?'w-21 sm:w-40':i===1?'w-17 sm:w-22':undefined}>{name}</TableHead>)}</TableRow></TableHeader>
       <TableBody>{systemRows.map(({row,key})=><TableRow key={key}>
        <TableCell className="logTime"><time dateTime={row.timestamp} title={when(row.timestamp)}><span className="sm:hidden">{clock.format(new Date(row.timestamp))}</span><span className="hidden sm:inline">{when(row.timestamp)}</span></time></TableCell>
        <TableCell><Badge tone={levels[row.level]} className={levelStyles[row.level]}>{row.level}</Badge></TableCell>
        <TableCell className="mono whitespace-pre-wrap wrap-anywhere">{row.message}</TableCell>
       </TableRow>)}</TableBody>
      </Table>
     </div>
     {empty&&!logs.isPending&&!disabledLog&&!error&&<EmptyState>{needle?'没有匹配的日志':'暂无记录'}</EmptyState>}
     <div className="flex flex-wrap items-center justify-between gap-2">
      <div className="actions">
       <Button type="button" size="sm" disabled={clear.pending||!system?.more} onClick={()=>switchPage(offset+PAGE_SIZE)}>较早记录</Button>
       <Button type="button" size="sm" disabled={clear.pending||!offset} onClick={()=>offset>PAGE_SIZE?switchPage(offset-PAGE_SIZE):newest()}>较新记录</Button>
      </div>
      <Confirm label="清空显示" description="隐藏此前运行日志。应用的原始轮转文件仍按保留规则管理。" action={()=>{
       cancelCurrent();void clear.run(async()=>{await request('/logs','DELETE');return true},['console-logs'],'已清空显示').then(ok=>{if(ok)newest()});
      }} danger disabled={clear.pending||!system?.file_enabled}/>
     </div>
 </div>;
}

export default function Logs(){
 return <Card className="min-h-0 min-w-0">
  <CardContent className="flex min-h-0 min-w-0 flex-col">
   <Tabs defaultValue="query" className="min-h-0 gap-3">
    <TabsList className="shrink-0" aria-label="日志类型"><TabsTrigger value="query">查询记录</TabsTrigger><TabsTrigger value="runtime">运行日志</TabsTrigger></TabsList>
    <TabsContent value="query" className="min-h-0 min-w-0 flex-auto flex-col data-[state=active]:flex"><QueryLogs/></TabsContent>
    <TabsContent value="runtime" className="min-h-0 min-w-0 flex-auto flex-col data-[state=active]:flex"><RuntimeLogsPanel/></TabsContent>
   </Tabs>
  </CardContent>
 </Card>;
}
