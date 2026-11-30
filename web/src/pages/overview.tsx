import type {components} from '../api-types';
import {useState} from 'react';
import {useNavigate,useSearch} from '@tanstack/react-router';
import {ms,pct,useRead} from '../api';
import {Badge,Button,Card,CardHeader,EmptyState,Notice,Section,SelectField,StatusBadge,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {Activity,ChartNoAxesCombined,Gauge,Layers3,Pause,Play,ShieldCheck,Timer} from 'lucide-react';
import {Distribution} from './distribution';
import {QueryTrend} from './query-trend';

interface Upstream{address:string;protocol?:string;status:string;requests?:number;successes?:number;timeouts?:number;p95_latency_ms?:number;p99_latency_ms?:number;current_state?:string}
const actions:Record<string,string>={cache_hit:'缓存',domestic:'国内解析',remote:'远程解析',ad_block:'广告拦截',leak_block:'防泄漏拦截',rule_block:'规则拦截',redirected:'重定向',default:'默认解析',failed:'失败'};
const groups:Record<string,string>={domestic:'国内',remote:'远程',bootstrap:'引导'};
const network:Record<string,string>={unknown:'未探测',up:'连通',down:'异常',healthy:'连通',unhealthy:'异常',timeout:'超时',connected:'连通',error:'异常',closed:'正常',open:'熔断', 'half-open':'探测中',half_open:'探测中'};
function upstreamState(value:string){
 if(['up','connected','healthy','closed'].includes(value))return 'ok';
 if(['open','down','unhealthy','error'].includes(value))return 'error';
 if(['timeout','half_open','half-open'].includes(value))return 'warn';
 return 'neutral';
}
export default function Overview(){
 const {range='15m'}=useSearch({from:'/'}); const nav=useNavigate({from:'/'});const [paused,setPaused]=useState(false);
 const series=useRead<components['schemas']['MetricWindow']>(`/metrics?range=${range}`,paused?false:5000,!paused);
 const status=useRead<{dns_ready:boolean;memory_mb:number;uptime_seconds:number;dns_servers:Record<string,Upstream[]|null>}>('/status',paused?false:5000,!paused);
 const stats=useRead<{total_queries:number;cache_hit_rate:number;avg_latency_ms:number;by_action:Record<string,number>}>('/dns/stats',paused?false:5000,!paused);
 const version=useRead<{version:string}>('/version');const data=stats.data;const points=series.data?.points??[];const last=points.at(-1);
 const categories=Object.entries(data?.by_action??{}).filter(([,count])=>count>0).sort((a,b)=>b[1]-a[1]||a[0].localeCompare(b[0]));
 const total=categories.reduce((sum,[,count])=>sum+count,0);
 const rows=Object.entries(status.data?.dns_servers??{}).flatMap(([group,entries])=>(entries??[]).map(server=>({group,server})));
 const filters=<div className="actions"><SelectField aria-label="时间范围" value={range} onChange={e=>{setPaused(false);void nav({search:{range:e.target.value==='15m'?undefined:e.target.value as '5m'|'1h'}})}}><option value="5m">最近 5 分钟</option><option value="15m">最近 15 分钟</option><option value="1h">最近 1 小时</option></SelectField><Button type="button" onClick={()=>{setPaused(!paused)}}>{paused?<Play aria-hidden="true"/>:<Pause aria-hidden="true"/>}{paused?'恢复刷新':'暂停刷新'}</Button></div>;
 const metrics=[
  ['总查询',data?.total_queries.toLocaleString()??'—',ChartNoAxesCombined],['查询/秒',last?.qps.toFixed(1)??'—',Activity],
  ['缓存命中率',pct(data?.cache_hit_rate),Layers3],['P95 延迟',ms(last?.p95_ms),Gauge],
  ['成功率',pct(last?.success_pct),ShieldCheck],['超时率',pct(last?.timeout_pct),Timer],
 ] as const;
 const categoryNames=['cache_hit','domestic','remote','ad_block','leak_block','rule_block','redirected','default','failed'];
 const categoryPalette=[1,2,3,4,5,2,3,4,5];
 const colorIndex=(name:string)=>categoryPalette[categoryNames.indexOf(name)]??1;
 return <>
   <Section name="运行状态" actions={<div className="actions text-sm text-muted-foreground"><span>内核版本 <span className="font-medium text-foreground">{version.data?.version??'—'}</span></span><Badge tone={status.data?.dns_ready?'ok':status.data?'warn':undefined}><span>DNS 服务</span>{status.data?status.data.dns_ready?'运行中':'未就绪':'—'}</Badge></div>}>
     <Notice error={status.error||stats.error||series.error}/>
     <div className="grid grid-cols-2 gap-3 @xl/main:grid-cols-3 @5xl/main:grid-cols-6">{metrics.map(([name,value,Icon])=><Card key={name}><CardHeader><dl><dt className="flex items-center gap-1.5 text-sm text-muted-foreground"><Icon className="size-4 shrink-0" aria-hidden="true"/>{name}</dt><dd className="mt-1 text-2xl font-semibold tabular-nums">{value}</dd></dl></CardHeader></Card>)}</div>
   </Section>
   <div className="grid min-w-0 gap-4 @4xl/main:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
     <Section name="查询趋势" actions={filters}>
       <QueryTrend window={series.data} pending={series.isPending}/>
     </Section>
     <Section name="查询分布">
       {total?<Distribution total={total} items={categories.map(([key,value])=>({key,value,name:actions[key]??key,color:`var(--chart-${colorIndex(key)})`}))}/>:<EmptyState>暂无查询</EmptyState>}
     </Section>
   </div>
   <Section name="DNS 服务器状态">
     {rows.length?<div className="tableWrap" role="region" aria-label="DNS 服务器状态表" tabIndex={0}><Table><TableHeader><TableRow>{['所属组','地址','协议','连通','请求','成功率','P95','P99','超时','熔断'].map(name=><TableHead key={name} scope="col">{name}</TableHead>)}</TableRow></TableHeader><TableBody>{rows.map(({group,server:e})=><TableRow key={`${group}:${e.address}`}><TableCell>{groups[group]??group}</TableCell><TableCell className="mono">{e.address}</TableCell><TableCell>{(['https','doh'].includes(e.protocol??e.address.split(':')[0])?'DoH':e.protocol==='tls'?'DoT':(e.protocol??e.address.split(':')[0]).toUpperCase())}</TableCell><TableCell><StatusBadge state={upstreamState(e.status)}>{network[e.status]??(e.status||'—')}</StatusBadge></TableCell><TableCell>{e.requests??0}</TableCell><TableCell>{pct(e.requests?100*(e.successes??0)/e.requests:null)}</TableCell><TableCell>{ms(e.requests?e.p95_latency_ms:null)}</TableCell><TableCell>{ms(e.requests?e.p99_latency_ms:null)}</TableCell><TableCell>{e.timeouts??0}</TableCell><TableCell>{e.current_state?<StatusBadge state={upstreamState(e.current_state)}>{network[e.current_state]??e.current_state}</StatusBadge>:'—'}</TableCell></TableRow>)}</TableBody></Table></div>:<EmptyState>暂无 DNS 服务器状态</EmptyState>}
   </Section>
 </>;
}
