import {useEffect,useId,useRef,useState} from 'react';
import {ArrowUp,Plus,X} from 'lucide-react';
import {request,useAction,useRead,when} from '../api';
import {Badge,Button,Card,CardContent,CardFooter,CardHeader,CardTitle,EmptyState,Checkbox,Input,Notice,Progress,Section,SelectField,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {NativeSelectOption} from '../components/ui/native-select';
import {ConfigSection} from './config-form';

const scheduleDays=[['*','每天'],['1-5','周一至周五'],['0,6','周六和周日'],['1','周一'],['2','周二'],['3','周三'],['4','周四'],['5','周五'],['6','周六'],['0','周日']] as const;
const scheduleHours=Array.from({length:24},(_,hour)=>hour);

function UpdateSchedule({cron,change,pending}:{cron:string;change:(cron:string)=>void;pending:boolean}){
 const expression=cron||'0 3 * * *';
 const match=expression.trim().match(/^0\s+(\d{1,2})\s+\*\s+\*\s+(\S+)$/);
 const schedule=match&&Number(match[1])<24&&scheduleDays.some(([day])=>day===match[2])?{hour:String(Number(match[1])),day:match[2]}:undefined;
 return <>
  <label>更新日期<SelectField wrapperClassName="w-full" value={schedule?.day??'custom'} disabled={pending} onChange={e=>change(`0 ${schedule?.hour??'3'} * * ${e.target.value}`)}>
   {!schedule&&<NativeSelectOption value="custom" disabled>自定义计划</NativeSelectOption>}
   {scheduleDays.map(([day,label])=><NativeSelectOption key={day} value={day}>{label}</NativeSelectOption>)}
  </SelectField></label>
  <label>更新时间<SelectField wrapperClassName="w-full" value={schedule?.hour??''} disabled={pending||!schedule} onChange={e=>{if(schedule)change(`0 ${e.target.value} * * ${schedule.day}`)}}>
   {!schedule&&<NativeSelectOption value="">—</NativeSelectOption>}
   {scheduleHours.map(hour=><NativeSelectOption key={hour} value={hour}>{String(hour).padStart(2,'0')}:00</NativeSelectOption>)}
  </SelectField></label>
  {!schedule&&<code aria-label="当前计划表达式" className="col-span-full min-w-0 wrap-anywhere text-sm">{expression}</code>}
 </>;
}

const cards=[['geosite','GeoSite 域名库','GeoSite'],['geoip','GeoIP 地址库','GeoIP'],['ad_filter','广告过滤规则','广告过滤']] as const;
type Target=typeof cards[number][0];
const sourcePresets:Record<Target,readonly (readonly [label:string,url:string])[]>={
 geosite:[
  ['Loyalsoldier (GitHub)','https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat'],
  ['Loyalsoldier (jsdelivr)','https://cdn.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geosite.dat'],
  ['v2fly (GitHub)','https://github.com/v2fly/domain-list-community/releases/latest/download/dlc.dat'],
  ['Loyalsoldier (fastly)','https://fastly.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geosite.dat'],
 ],
 geoip:[
  ['Loyalsoldier (GitHub)','https://github.com/Loyalsoldier/geoip/releases/latest/download/geoip.dat'],
  ['Loyalsoldier (jsdelivr)','https://cdn.jsdelivr.net/gh/Loyalsoldier/geoip@release/geoip.dat'],
  ['v2fly (GitHub)','https://github.com/v2fly/geoip/releases/latest/download/geoip.dat'],
  ['Loyalsoldier (fastly)','https://fastly.jsdelivr.net/gh/Loyalsoldier/geoip@release/geoip.dat'],
 ],
 ad_filter:[
  ['AdGuard SDNS Filter','https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt'],
  ['AdGuard SDNS (jsdelivr)','https://cdn.jsdelivr.net/gh/AdguardTeam/AdguardSDNSFilter@master/Filters/filter.txt'],
  ['EasyList（仅域名规则）','https://easylist-downloads.adblockplus.org/easylist.txt'],
  ['Anti-AD','https://anti-ad.net/easylist.txt'],
 ],
};
type Job=Target|'all';
type ProgressSnapshot=Partial<Record<Target,UpdateProgress>>;
const labels:Record<string,string>=Object.fromEntries(cards.map(([target,name])=>[target,name]));
interface Geo extends Record<`${Target}_url`,string>{geosite_backup_url?:string[];geoip_backup_url?:string[];ad_filter_backup_url?:string[];auto_update:boolean;update_cron:string}
interface State{loaded:boolean;last_update:string;size_bytes:number;version:string}
interface UpdateProgress{status:string;percent:number;total_bytes:number;source_index:number;source_total:number;message?:string}
interface History{history:{target:string;status:string;timestamp:string;message?:string}[]}
const text:Record<string,string>={downloading:'下载中',loading:'加载中',verifying:'校验中',success:'成功',failed:'失败',error:'失败',idle:'准备中',skipped:'已跳过',complete:'完成',completed:'更新完成',validating:'校验中',extracting:'解压中',updating:'更新中',pending:'等待更新'};
const activePhases=new Set(['downloading','loading','verifying','validating','extracting','updating','pending']);
const isActive=(p:UpdateProgress|undefined)=>p!==undefined&&activePhases.has(p.status);
const sizeLabel=(bytes:number)=>bytes<1024?`${bytes} B`:bytes<1048576?`${(bytes/1024).toFixed(1)} KB`:`${(bytes/1048576).toFixed(1)} MB`;

const customSource='custom';
const sourcePosition=(index:number)=>index===0?'主下载源':`备用源 ${index}`;

function SourceList({target,name,sources,hasPrimary,pending,change}:{target:Target;name:string;sources:string[];hasPrimary:boolean;pending:boolean;change:(sources:string[],hasPrimary:boolean)=>void}){
 const [choice,setChoice]=useState('');
 const [custom,setCustom]=useState('');
 const [error,setError]=useState('');
 const id=useId();
 const picker=useRef<HTMLSelectElement>(null);
 const presets=sourcePresets[target];
 const isCustom=choice===customSource;
 const candidate=(isCustom?custom:choice).trim();
 function add(){
  if(!candidate||pending)return;
  try{
   if(!/^https?:\/\/[^/?#]+/i.test(candidate)||/[\s\\]/.test(candidate))throw new Error();
   const url=new URL(candidate);
   if(!url.hostname||url.username||url.password)throw new Error();
  }catch{setError('请输入有效的 HTTP 或 HTTPS 地址，不含账号密码。');return}
  if(sources.includes(candidate)){setError('该下载源已添加。');return}
  change(hasPrimary?[...sources,candidate]:[candidate,...sources],true);
  setChoice('');setCustom('');setError('');
  picker.current?.focus({preventScroll:true});
 }
 return <Card role="group" aria-label={name} className="min-w-0 gap-3 py-4">
  <CardHeader><CardTitle><h3>{name}</h3></CardTitle></CardHeader>
  <CardContent className="grid min-w-0 gap-3">
   {sources.length>0?<ol aria-label={`${name}下载顺序`} className="divide-y overflow-hidden rounded-md border">
    {sources.map((url,index)=>{
     const label=presets.find(([,value])=>value===url)?.[0];
     const primary=index===0&&hasPrimary;
     const position=sourcePosition(index+(hasPrimary?0:1));
     return <li key={`${url}-${index}`} className="flex min-w-0 items-center gap-2 px-3 py-2.5">
      <div className="grid min-w-0 flex-1 gap-1">
       <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
        <Badge variant={primary?'secondary':'outline'}>{position}</Badge>
        {label&&<span className="font-medium">{label}</span>}
       </div>
       <span className="wrap-anywhere text-xs text-muted-foreground">{url}</span>
      </div>
      <div className="flex shrink-0 items-center">
       {!primary&&<Button type="button" variant="ghost" size="icon-sm" disabled={pending} title="设为主下载源" aria-label={`将${position}设为主下载源`} onClick={()=>{
        change([url,...sources.filter((_,i)=>i!==index)],true);picker.current?.focus({preventScroll:true});
       }}><ArrowUp aria-hidden="true"/></Button>}
       <Button type="button" variant="ghost" size="icon-sm" disabled={pending} className="text-muted-foreground hover:text-destructive" title={`删除${position}`} aria-label={`删除${position}`} onClick={()=>{
        change(sources.filter((_,i)=>i!==index),hasPrimary);picker.current?.focus({preventScroll:true});
       }}><X aria-hidden="true"/></Button>
      </div>
     </li>;
    })}
   </ol>:<p className="rounded-md border border-dashed p-3 text-sm text-muted-foreground">未配置下载源，保存后将无法更新此数据。</p>}
   {sources.length>0&&!hasPrimary&&<p className="text-sm text-muted-foreground">未配置主下载源，更新前请添加或指定主下载源。</p>}
   <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-2">
    <SelectField ref={picker} aria-label={`${name}选择下载源`} wrapperClassName={isCustom?"col-span-full w-full":"w-full"} value={choice} disabled={pending} onChange={e=>{setChoice(e.target.value);setCustom('');setError('')}}>
     <NativeSelectOption value="" disabled>选择下载源</NativeSelectOption>
     {presets.map(([label,url])=><NativeSelectOption key={url} value={url} disabled={sources.includes(url)}>{label}{sources.includes(url)?'（已添加）':''}</NativeSelectOption>)}
     <NativeSelectOption value={customSource}>自定义地址</NativeSelectOption>
    </SelectField>
    {isCustom&&<Input type="text" inputMode="url" autoComplete="off" spellCheck={false} aria-label={`${name}自定义地址`} aria-invalid={error?true:undefined} aria-describedby={error?id:undefined} placeholder="https://" disabled={pending} value={custom} onChange={e=>{setCustom(e.target.value);setError('')}} onKeyDown={e=>{if(e.key==='Enter'){e.preventDefault();add()}}}/>}
    <Button type="button" variant="outline" disabled={pending||!candidate} onClick={add}><Plus aria-hidden="true"/>添加</Button>
    {choice&&!isCustom&&<span className="col-span-full wrap-anywhere text-xs text-muted-foreground">{candidate}</span>}
    {error&&<p id={id} role="alert" className="col-span-full text-sm text-destructive">{error}</p>}
   </div>
  </CardContent>
 </Card>;
}

function DatabaseCard({name,shortName,info,progress,starting,busy,update}:{name:string;shortName:string;info:State|undefined;progress:UpdateProgress|undefined;starting:boolean;busy:boolean;update:()=>void}){
 const phase=progress&&isActive(progress)?progress.status:starting?'pending':progress?.status;
 const downloading=phase==='downloading';
 const completed=phase==='completed';
 const failed=phase==='failed'||phase==='error';
 const value=completed||phase==='loading'?100:downloading&&progress&&progress.total_bytes>0?Math.max(0,Math.min(100,progress.percent)):undefined;
 const showProgress=completed||Boolean(phase&&activePhases.has(phase));
 const source=downloading&&progress&&progress.source_index>1?` · 源 ${progress.source_index}/${progress.source_total}`:'';
 const status=phase&&phase!=='idle'?(text[phase]??phase)+source+(failed&&progress?.message?`：${progress.message}`:''):'';
 const version=info?.loaded?`版本 ${info.version||'—'} · ${sizeLabel(info.size_bytes)}`:'';
 return <article className="flex min-w-0">
  <Card className="min-w-0 flex-1">
   <CardHeader className="flex flex-wrap items-center justify-between gap-x-2"><CardTitle><h3>{name}</h3></CardTitle><Badge tone={info?.loaded?'ok':'warn'}>{info?.loaded?'已加载':'未加载'}</Badge></CardHeader>
   <CardContent className="grid min-w-0 flex-1 content-start gap-2">
    <div className="grid min-h-11 min-w-0 content-start gap-0.5">
     {version&&<><div className="truncate" title={version}>{version}</div><small>{when(info!.last_update)}</small></>}
    </div>
    <div className="grid min-w-0 gap-1.5">
     <div className="flex min-h-5 min-w-0 items-start justify-between gap-2 text-sm">
      <span role="status" className={failed?'break-words text-destructive':'min-w-0 text-muted-foreground'}>{status}</span>
      {downloading&&value!==undefined&&<span aria-hidden="true" className="shrink-0 tabular-nums text-muted-foreground">{value}%</span>}
     </div>
     <div className="h-1.5">{showProgress&&<Progress key={value===undefined?'indeterminate':`source-${progress?.source_index}`} className="geo-download-progress h-1.5" aria-label={`${name}更新进度`} value={value}/>}</div>
    </div>
   </CardContent>
   <CardFooter><Button disabled={busy} aria-label={`更新 ${shortName}`} onClick={update}>更新</Button></CardFooter>
  </Card>
 </article>;
}

export default function GeoPage(){
 const [starting,setStarting]=useState<Job|null>(null);
 const geo=useRead<Record<Target,State>>('/geo/status',2500);
 const progress=useRead<ProgressSnapshot>('/geo/progress',query=>(starting!==null||Object.values(query.state.data??{}).some(isActive))?450:3000);
 const history=useRead<History>('/geo/history',3500);
 const a=useAction();
 const previous=useRef<ProgressSnapshot>(undefined);
 const latest=progress.data;
 const reloadGeo=geo.refetch,reloadHistory=history.refetch;
 useEffect(()=>{
  const before=previous.current;
  previous.current=latest;
  if(before&&latest&&cards.some(([key])=>latest[key]&&latest[key]!==before[key]&&!isActive(latest[key]))){
   void reloadGeo();void reloadHistory();
  }
 },[latest,reloadGeo,reloadHistory]);
 const busy=starting!==null||progress.isPending||Object.values(latest??{}).some(isActive);
 function update(target:Job){
  setStarting(target);
  void a.run(()=>request('/geo/update','POST',{target}),['/geo/progress'],'').finally(()=>setStarting(null));
 }
 return <>
  <Section name="数据库状态" actions={<Button variant="default" disabled={busy} onClick={()=>update('all')}>全部更新</Button>}>
   <Notice error={geo.error||progress.error||a.error}/>
   <div className="cards databaseCards">{cards.map(([key,name,shortName])=><DatabaseCard key={key} name={name} shortName={shortName} info={geo.data?.[key]} progress={latest?.[key]} starting={starting===key||starting==='all'} busy={busy} update={()=>update(key)}/>)}</div>
  </Section>
  <ConfigSection<Geo> name="更新计划与下载源" group="geo">{(d,edit,pending)=><>
   <label className="check"><Checkbox checked={d.auto_update} disabled={pending} onChange={checked=>edit({auto_update:checked})}/>自动更新</label>
   {d.auto_update&&<div className="fields"><UpdateSchedule cron={d.update_cron} change={update_cron=>edit({update_cron})} pending={pending}/></div>}
   <div className="stack">{cards.map(([target,name])=>{
    const mainKey=`${target}_url` as const;
    const backupKey=`${target}_backup_url` as const;
    const sources=[d[mainKey],...(d[backupKey]??[])].filter(Boolean);
    return <SourceList key={target} target={target} name={name} sources={sources} hasPrimary={Boolean(d[mainKey])} pending={pending} change={(next,hasPrimary)=>edit({[mainKey]:hasPrimary?(next[0]??''):'',[backupKey]:hasPrimary?next.slice(1):next})}/>;
   })}</div>
  </>}</ConfigSection>
  <Section name="更新记录">
   <Notice error={history.error}/>
   {history.data?.history.length?<div className="tableWrap"><Table>
    <TableHeader><TableRow>{['时间','数据','结果','详情'].map(n=><TableHead key={n}>{n}</TableHead>)}</TableRow></TableHeader>
    <TableBody>{history.data.history.map((h,i)=><TableRow key={`${h.timestamp}-${i}`}><TableCell>{when(h.timestamp)}</TableCell><TableCell>{labels[h.target]??h.target}</TableCell><TableCell>{text[h.status]??h.status}</TableCell><TableCell>{h.message||'—'}</TableCell></TableRow>)}</TableBody>
   </Table></div>:<EmptyState>暂无更新记录</EmptyState>}
  </Section>
 </>;
}
