import {t,locale} from '../locale';
import type {components} from '../api-types';
import {useState} from 'react';
import {useNavigate,useSearch} from '@tanstack/react-router';
import {ms,pct,useRead} from '../api';
import {Button,Card,EmptyState,Notice,Section,SelectField,StatusBadge,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {Activity,ChartNoAxesCombined,Gauge,Layers3,Pause,Play,ShieldCheck,Timer} from 'lucide-react';
import {Distribution} from './distribution';
import {MetricSparkline,QueryTrend,trendColors} from './query-trend';
import {DomainRankings,Ranking} from './query-rankings';

interface Upstream{address:string;protocol?:string;status:string;requests?:number;successes?:number;timeouts?:number;p95_latency_ms?:number;p99_latency_ms?:number;current_state?:string}
const actions:Record<string,string>={cache_hit:t("缓存"),domestic:t("国内解析"),remote:t("远程解析"),ad_block:t("广告拦截"),leak_block:t("防泄漏拦截"),rule_block:t("规则拦截"),redirected:t("重定向"),default:t("默认解析"),failed:t("失败")};
const groups:Record<string,string>={domestic:t("国内"),remote:t("远程"),bootstrap:t("引导")};
const network:Record<string,string>={unknown:t("未探测"),up:t("连通"),down:t("异常"),healthy:t("连通"),unhealthy:t("异常"),timeout:t("超时"),connected:t("连通"),error:t("异常"),closed:t("正常"),open:t("熔断"), 'half-open':t("探测中"),half_open:t("探测中")};
const rangeLabels={'5m':t("最近 5 分钟"),'15m':t("最近 15 分钟"),'1h':t("最近 1 小时"),retention:t("保留周期")};
const count=(value:number|undefined)=>value?.toLocaleString(locale)??'—';
function upstreamState(value:string){
 if(['up','connected','healthy','closed'].includes(value))return 'ok';
 if(['open','down','unhealthy','error'].includes(value))return 'error';
 if(['timeout','half_open','half-open'].includes(value))return 'warn';
 return 'neutral';
}
export default function Overview(){
 const {range='5m'}=useSearch({from:'/'}); const nav=useNavigate({from:'/'});const [paused,setPaused]=useState(false);
 const archiveTrend=range==='retention';
 const overview=useRead<components['schemas']['OverviewSnapshot']>('/overview',paused?false:5000,!paused);
 const series=useRead<components['schemas']['MetricWindow']>(`/metrics?range=${archiveTrend?'5m':range}`,paused?false:5000,!paused&&!archiveTrend);
 const status=useRead<{dns_servers:Record<string,Upstream[]|null>}>('/status',false,false);
 const recorded=overview.data;
 const totals=recorded?.totals;
 const window=recorded?.window;
 const points=window?.points??[];
 const byAction=recorded?.by_action;
 const blocked=byAction?(byAction.ad_block??0)+(byAction.rule_block??0)+(byAction.leak_block??0):undefined;
 const blockMetrics=[
  {name:t("拦截次数"),value:count(blocked),label:t("拦截次数趋势"),values:points.map(p=>p?.blocks?p.blocks.ad+p.blocks.rule+p.blocks.leak:null),color:'var(--metric-blocked)'},
  {name:t("广告拦截"),value:count(byAction&&(byAction.ad_block??0)),label:t("广告拦截趋势"),values:points.map(p=>p?.blocks?.ad??null),color:'var(--query-ad-block)'},
  {name:t("规则拦截"),value:count(byAction&&(byAction.rule_block??0)),label:t("规则拦截趋势"),values:points.map(p=>p?.blocks?.rule??null),color:'var(--query-rule-block)'},
  {name:t("防泄漏拦截"),value:count(byAction&&(byAction.leak_block??0)),label:t("防泄漏拦截趋势"),values:points.map(p=>p?.blocks?.leak??null),color:'var(--query-leak-block)'},
 ];
 const categories=Object.entries(byAction??{}).filter(([,count])=>count>0).sort((a,b)=>b[1]-a[1]||a[0].localeCompare(b[0]));
 const total=categories.reduce((sum,[,count])=>sum+count,0);
 const rows=Object.entries(status.data?.dns_servers??{}).flatMap(([group,entries])=>(entries??[]).map(server=>({group,server})));
 const filters=<div className="actions phone:w-full phone:[&>*]:flex-auto"><SelectField aria-label={t("时间范围")} value={range} onChange={e=>{setPaused(false);void nav({search:{range:e.target.value as keyof typeof rangeLabels}})}}>{Object.entries(rangeLabels).map(([value,label])=><option key={value} value={value}>{label}</option>)}</SelectField><Button type="button" onClick={()=>{setPaused(!paused)}}>{paused?<Play aria-hidden="true"/>:<Pause aria-hidden="true"/>}{paused?t("恢复刷新"):t("暂停刷新")}</Button></div>;
 const queryRate=totals?.qps;
 const metrics=[
  {name:t("总查询"),value:count(totals?.queries),Icon:ChartNoAxesCombined,color:'var(--metric-queries)',label:t("分时查询量趋势"),values:points.map(p=>p?.queries??null)},
  {name:t("平均查询/秒"),value:queryRate===undefined?'—':queryRate>0&&queryRate<0.001?'<0.001':queryRate.toLocaleString(locale,{maximumFractionDigits:3}),Icon:Activity,color:trendColors.qps,label:t("每秒查询量趋势"),unit:t("次/秒"),values:points.map(p=>p?.qps??null)},
  {name:t("缓存命中率"),value:pct(totals?.cache_pct),Icon:Layers3,color:'var(--query-cache)',label:t("缓存命中率趋势"),values:points.map(p=>p?.cache_pct??null),percentage:true},
  {name:t("P95 延迟"),value:ms(totals?.p95_ms),average:ms(totals?.avg_ms),Icon:Gauge,color:trendColors.p95_ms,label:t("P95 延迟趋势"),unit:'ms',values:points.map(p=>p?.p95_ms??null)},
  {name:t("成功率"),value:pct(totals?.success_pct),Icon:ShieldCheck,color:'var(--metric-success)',label:t("成功率趋势"),values:points.map(p=>p?.success_pct??null),percentage:true},
  {name:t("超时率"),value:pct(totals?.timeout_pct),Icon:Timer,color:trendColors.timeout_pct,label:t("超时率趋势"),values:points.map(p=>p?.timeout_pct??null),percentage:true},
 ];
 return <>
   <Section name={t("运行状态")}>
     <Notice error={status.error||overview.error||(!archiveTrend&&series.error)||(recorded?.storage_problem?t("部分概览统计无法读写，请检查 LynxDNS 运行日志。"):undefined)}/>
     <div className="grid auto-rows-fr grid-cols-2 gap-3 @xl/main:grid-cols-3 @5xl/main:grid-cols-6 phone:gap-2">{metrics.map(({name,value,average,Icon,color,label,unit,values,percentage})=><Card key={name} className="grid min-w-0 grid-rows-[1fr_2rem] gap-2 p-3.5 phone:gap-1 phone:p-2.5">
       <dl className="min-w-0">
         <div><dt className="flex min-h-5 items-center gap-2 text-xs font-medium text-muted-foreground"><Icon className="size-3.5 shrink-0" aria-hidden="true"/>{name}</dt><dd className="mt-1 text-2xl leading-tight font-semibold wrap-anywhere tabular-nums phone:text-xl">{value}</dd></div>
         {average!==undefined&&<div className="mt-1 flex flex-wrap gap-x-1.5 text-xs"><dt className="text-muted-foreground">{t("平均延迟")}</dt><dd className="font-medium tabular-nums">{average}</dd></div>}
       </dl>
       <MetricSparkline label={label} window={window} values={values} color={color} unit={unit} percentage={percentage} pending={overview.isPending}/>
     </Card>)}</div>
     <dl className="grid grid-cols-2 gap-y-3 rounded-xl border bg-card px-3.5 py-3 @xl/main:grid-cols-4">
       {blockMetrics.map(({name,value,label,values,color})=><div key={name} className="min-w-0 px-1.5">
         <dt className="text-xs font-medium text-muted-foreground">{name}</dt>
         <dd className="mt-1 space-y-1">
           <span className="text-lg font-semibold wrap-anywhere tabular-nums">{value}</span>
           <MetricSparkline label={label} window={window} values={values} color={color} pending={overview.isPending}/>
         </dd>
       </div>)}
     </dl>
   </Section>
   <Section name={t("查询趋势")} actions={filters}>
     <QueryTrend window={archiveTrend?window:series.data} pending={archiveTrend?overview.isPending:series.isPending}/>
   </Section>
   <div className="grid min-w-0 gap-4 @xl/main:grid-cols-2">
     <Section name={t("查询分布")}>
       {total?<Distribution total={total} items={categories.map(([key,value])=>({key,value,name:actions[key]??key}))}/>:<EmptyState>{t("暂无查询")}</EmptyState>}
     </Section>
     <Ranking title={t("客户端排行")} subject={t("客户端")} items={recorded?.clients??[]} total={totals?.queries??0} pending={overview.isPending} error={overview.error} fillRow/>
   </div>
   <Section name={t("DNS 服务器状态")}>
     {rows.length?<div className="tableWrap" role="region" aria-label={t("DNS 服务器状态表")} tabIndex={0}>
       <Table stackOnMobile className="[--mobile-table-columns:3]">
         <TableHeader><TableRow>{[t("所属组"),t("地址"),t("协议"),t("连通"),t("请求"),t("成功率"),'P95','P99',t("超时"),t("熔断")].map(name=><TableHead key={name} scope="col">{name}</TableHead>)}</TableRow></TableHeader>
         <TableBody>{rows.map(({group,server:e})=>{
           const protocol=e.protocol??e.address.split(':')[0];
           return <TableRow key={`${group}:${e.address}`}>
             <TableCell mobileLabel={t("所属组")}>{groups[group]??group}</TableCell>
             <TableCell mobileFullWidth className="mono phone:order-first phone:font-medium">{e.address}</TableCell>
             <TableCell mobileLabel={t("协议")}>{['https','doh'].includes(protocol)?'DoH':e.protocol==='tls'?'DoT':protocol.toUpperCase()}</TableCell>
             <TableCell mobileLabel={t("连通")}><StatusBadge state={upstreamState(e.status)}>{network[e.status]??(e.status||'—')}</StatusBadge></TableCell>
             <TableCell mobileLabel={t("请求")}>{e.requests??0}</TableCell>
             <TableCell mobileLabel={t("成功率")}>{pct(e.requests?100*(e.successes??0)/e.requests:null)}</TableCell>
             <TableCell mobileLabel="P95">{ms(e.requests?e.p95_latency_ms:null)}</TableCell>
             <TableCell mobileLabel="P99">{ms(e.requests?e.p99_latency_ms:null)}</TableCell>
             <TableCell mobileLabel={t("超时")}>{e.timeouts??0}</TableCell>
             <TableCell mobileLabel={t("熔断")}>{e.current_state?<StatusBadge state={upstreamState(e.current_state)}>{network[e.current_state]??e.current_state}</StatusBadge>:'—'}</TableCell>
           </TableRow>;
         })}</TableBody>
       </Table>
     </div>:<EmptyState>{t("暂无 DNS 服务器状态")}</EmptyState>}
   </Section>
   <DomainRankings data={recorded} blockedTotal={blocked??0} error={overview.error} pending={overview.isPending}/>
 </>;
}
