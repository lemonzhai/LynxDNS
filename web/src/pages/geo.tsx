import {t} from '../locale';
import {useEffect,useRef,useState} from 'react';
import {request,useAction,useRead,when} from '../api';
import {Badge,Button,Card,CardContent,CardFooter,CardHeader,CardTitle,EmptyState,Checkbox,Notice,Progress,Section,SelectField,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {NativeSelectOption} from '../components/ui/native-select';
import {ConfigSection} from './config-form';
import {SourceList} from './geo-download-sources';

const scheduleDays=[['*',t("每天")],['1-5',t("周一至周五")],['0,6',t("周六和周日")],['1',t("周一")],['2',t("周二")],['3',t("周三")],['4',t("周四")],['5',t("周五")],['6',t("周六")],['0',t("周日")]] as const;
const scheduleHours=Array.from({length:24},(_,hour)=>hour);

function UpdateSchedule({cron,change,pending}:{cron:string;change:(cron:string)=>void;pending:boolean}){
 const expression=cron||'0 3 * * *';
 const match=expression.trim().match(/^0\s+(\d{1,2})\s+\*\s+\*\s+(\S+)$/);
 const schedule=match&&Number(match[1])<24&&scheduleDays.some(([day])=>day===match[2])?{hour:String(Number(match[1])),day:match[2]}:undefined;
 return <>
  <label>{t("更新日期")}<SelectField wrapperClassName="w-full" value={schedule?.day??'custom'} disabled={pending} onChange={e=>change(`0 ${schedule?.hour??'3'} * * ${e.target.value}`)}>
   {!schedule&&<NativeSelectOption value="custom" disabled>{t("自定义计划")}</NativeSelectOption>}
   {scheduleDays.map(([day,label])=><NativeSelectOption key={day} value={day}>{label}</NativeSelectOption>)}
  </SelectField></label>
  <label>{t("更新时间")}<SelectField wrapperClassName="w-full" value={schedule?.hour??''} disabled={pending||!schedule} onChange={e=>{if(schedule)change(`0 ${e.target.value} * * ${schedule.day}`)}}>
   {!schedule&&<NativeSelectOption value="">—</NativeSelectOption>}
   {scheduleHours.map(hour=><NativeSelectOption key={hour} value={hour}>{String(hour).padStart(2,'0')}:00</NativeSelectOption>)}
  </SelectField></label>
  {!schedule&&<code aria-label={t("当前计划表达式")} className="col-span-full min-w-0 wrap-anywhere text-sm">{expression}</code>}
  {schedule&&<p className="col-span-full text-sm text-muted-foreground">{t("计划按设备时区执行。")}</p>}
 </>;
}

const cards=[['geosite',t("GeoSite 域名库"),'GeoSite'],['geoip',t("GeoIP 地址库"),'GeoIP']] as const;
type Target=typeof cards[number][0];
type Job=Target|'geo';
type ProgressSnapshot=Partial<Record<Target,UpdateProgress>>;
const labels:Record<string,string>={...Object.fromEntries(cards.map(([target,name])=>[target,name])),ad_filter:t("广告过滤规则")};
interface Geo extends Record<`${Target}_url`,string>{geosite_backup_url?:string[];geoip_backup_url?:string[];auto_update:boolean;update_cron:string}
interface State{loaded:boolean;last_update:string;size_bytes:number;version:string}
interface UpdateProgress{status:string;percent:number;total_bytes:number;source_index:number;source_total:number;message?:string}
interface History{history:{target:string;trigger?:string;status:string;timestamp:string;message?:string}[]}
const triggerLabels:Record<string,string>={manual:t("手动更新"),scheduled:t("定时更新")};
const text:Record<string,string>={downloading:t("下载中"),loading:t("加载中"),verifying:t("校验中"),success:t("成功"),failed:t("失败"),error:t("失败"),idle:t("准备中"),skipped:t("已跳过"),complete:t("完成"),completed:t("更新完成"),validating:t("校验中"),extracting:t("解压中"),updating:t("更新中"),pending:t("等待更新")};
const activePhases=new Set(['downloading','loading','verifying','validating','extracting','updating','pending']);
const isActive=(p:UpdateProgress|undefined)=>p!==undefined&&activePhases.has(p.status);
const sizeLabel=(bytes:number)=>bytes<1024?`${bytes} B`:bytes<1048576?`${(bytes/1024).toFixed(1)} KB`:`${(bytes/1048576).toFixed(1)} MB`;

function DatabaseCard({name,shortName,info,progress,starting,busy,update}:{name:string;shortName:string;info:State|undefined;progress:UpdateProgress|undefined;starting:boolean;busy:boolean;update:()=>void}){
 const phase=progress&&isActive(progress)?progress.status:starting?'pending':progress?.status;
 const downloading=phase==='downloading';
 const completed=phase==='completed';
 const failed=phase==='failed'||phase==='error';
 const value=completed||phase==='loading'?100:downloading&&progress&&progress.total_bytes>0?Math.max(0,Math.min(100,progress.percent)):undefined;
 const showProgress=completed||Boolean(phase&&activePhases.has(phase));
 const source=downloading&&progress&&progress.source_index>1?t(" · 源 {0}/{1}", progress.source_index, progress.source_total):'';
 const status=phase&&phase!=='idle'?(text[phase]??phase)+source+(failed&&progress?.message?`：${progress.message}`:''):'';
 const version=info?.loaded?t("版本 {0} · {1}", info.version||'—', sizeLabel(info.size_bytes)):'';
 return <article className="flex min-w-0">
  <Card className="min-w-0 flex-1">
   <CardHeader className="flex flex-wrap items-center justify-between gap-x-2"><CardTitle><h3>{name}</h3></CardTitle><Badge tone={info?.loaded?'ok':'warn'}>{info?.loaded?t("已加载"):t("未加载")}</Badge></CardHeader>
   <CardContent className="grid min-w-0 flex-1 content-start gap-2">
    <div className="grid min-h-11 min-w-0 content-start gap-0.5">
     {info&&version&&<>
      <div className="truncate" title={version}>{version}</div>
      <small><time dateTime={info.last_update}>{t("文件更新时间 {0}",when(info.last_update))}</time></small>
     </>}
    </div>
    <div className="grid min-w-0 gap-1.5">
     <div className="flex min-h-5 min-w-0 items-start justify-between gap-2 text-sm">
      <span role="status" className={failed?'break-words text-destructive':'min-w-0 text-muted-foreground'}>{status}</span>
      {downloading&&value!==undefined&&<span aria-hidden="true" className="shrink-0 tabular-nums text-muted-foreground">{value}%</span>}
     </div>
     <div className="h-1.5">{showProgress&&<Progress key={value===undefined?'indeterminate':`source-${progress?.source_index}`} className="geo-download-progress h-1.5" aria-label={t("{0}更新进度", name)} value={value}/>}</div>
    </div>
   </CardContent>
   <CardFooter><Button disabled={busy} aria-label={t("更新 {0}", shortName)} onClick={update}>{t("更新")}</Button></CardFooter>
  </Card>
 </article>;
}

export default function GeoPage(){
 const [starting,setStarting]=useState<Job|null>(null);
 const geo=useRead<Record<Target,State>>('/geo/status',2500);
 const progress=useRead<ProgressSnapshot>('/geo/progress',query=>(starting!==null||cards.some(([key])=>isActive(query.state.data?.[key])))?450:3000);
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
 const busy=starting!==null||progress.isPending||cards.some(([key])=>isActive(latest?.[key]));
 function update(target:Job){
  setStarting(target);
  void a.run(()=>request('/geo/update','POST',{target}),['/geo/progress'],'').finally(()=>setStarting(null));
 }
 return <>
  <Section name={t("数据库状态")} actions={<Button variant="default" disabled={busy} onClick={()=>update('geo')}>{t("更新 Geo 库")}</Button>}>
   <Notice error={geo.error||progress.error||a.error}/>
   <div className="grid gap-3 sm:grid-cols-2">{cards.map(([key,name,shortName])=><DatabaseCard key={key} name={name} shortName={shortName} info={geo.data?.[key]} progress={latest?.[key]} starting={starting===key||starting==='geo'} busy={busy} update={()=>update(key)}/>)}</div>
  </Section>
  <ConfigSection<Geo> name={t("Geo 库更新计划与下载源")} group="geo">{(d,edit,pending)=><>
   <label className="check"><Checkbox checked={d.auto_update} disabled={pending} onChange={checked=>edit({auto_update:checked})}/>{t("自动更新")}</label>
   {d.auto_update&&<div className="fields"><UpdateSchedule cron={d.update_cron} change={update_cron=>edit({update_cron})} pending={pending}/></div>}
   <div className="stack">{cards.map(([target,name])=>{
    const mainKey=`${target}_url` as const;
    const backupKey=`${target}_backup_url` as const;
    const sources=[d[mainKey],...(d[backupKey]??[])].filter(Boolean);
    return <SourceList key={target} target={target} name={name} sources={sources} hasPrimary={Boolean(d[mainKey])} pending={pending} change={(next,hasPrimary)=>edit({[mainKey]:hasPrimary?(next[0]??''):'',[backupKey]:hasPrimary?next.slice(1):next})}/>;
   })}</div>
  </>}</ConfigSection>
  <Section name={t("更新记录")}>
   <Notice error={history.error}/>
   {history.data?.history.length?<div className="tableWrap"><Table stackOnMobile>
    <TableHeader><TableRow>{[t("时间"),t("数据"),t("触发方式"),t("结果"),t("详情")].map(n=><TableHead key={n} scope="col">{n}</TableHead>)}</TableRow></TableHeader>
    <TableBody>{history.data.history.map((entry,index)=><TableRow key={`${entry.timestamp}-${index}`}>
     <TableCell mobileLabel={t("时间")}>{when(entry.timestamp)}</TableCell>
     <TableCell mobileLabel={t("数据")}>{labels[entry.target]??entry.target}</TableCell>
     <TableCell mobileLabel={t("触发方式")}>{triggerLabels[entry.trigger??'']??'—'}</TableCell>
     <TableCell mobileLabel={t("结果")}>{text[entry.status]??entry.status}</TableCell>
     <TableCell mobileFullWidth mobileLabel={t("详情")}>{entry.message||'—'}</TableCell>
    </TableRow>)}</TableBody>
   </Table></div>:<EmptyState>{t("暂无更新记录")}</EmptyState>}
  </Section>
 </>;
}
