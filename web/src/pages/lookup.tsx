import {t} from '../locale';
import {useState} from 'react';
import {ArrowLeft,Search} from 'lucide-react';
import {Link} from '@tanstack/react-router';
import type {components} from '../api-types';
import {request,useAction,ms} from '../api';
import {Card,CardContent} from '../components/ui/card';
import {Field,FieldDescription,FieldLabel} from '../components/ui/field';
import {Button,Checkbox,Input,Notice,SelectField,StatusBadge,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {queryAction} from './query-labels';

type LookupResult=components['schemas']['LookupResult'];
type DNSRecord=components['schemas']['LookupDNSRecord'];
const matchSources:Record<string,string>={
 hosts:t('系统 Hosts'),access:t('访问控制'),system:t('系统策略'),service:t('服务拦截'),adult:t('成人内容过滤'),threat:t('恶意网站过滤'),bogus:t('异常 IP 应答'),
 routing_rule:t("自定义规则"), custom:t("批量过滤规则"), subscription:t("订阅清单"),
 builtin:t("旧版订阅"), geosite:'GeoSite', leak_protection:t("防泄漏检查"),family:t("家庭过滤"),
};

const upstreamReasons:Record<string,string>={
 routing_rule:t('显式分流规则'),rewrite_rule:t('重写目标分流'),geosite:'GeoSite',
 leak_protection:t('防泄漏检查'),client_policy:t('客户端策略'),default:t('默认分流'),
};
const attemptStatuses:Record<string,string>={
 ok:t('成功'),rcode:t('上游响应码'),timeout:t('超时'),canceled:t('已取消'),
 circuit_open:t('熔断中'),failed:t('失败'),upstream_failed:t('上游查询失败'),
};
const filterActions:Record<string,string>={
 rule_block:t('规则拦截'),redirected:t('重定向'),paused:t('已暂停'),
 none:t('未命中过滤规则'),disabled:t('过滤已关闭'),routing_allow:t('分流规则已放行'),
 allow:t('放行'),block:t('拦截'),rewrite:t('重写'),
};

function RuleEvidence({match}:{match:components['schemas']['LookupRuleMatch']}){
 return <div className="grid gap-1 wrap-anywhere">
  <span>{matchSources[match.source]??match.source}{match.source_name&&<> · {match.source_name}</>}{!!match.line&&<> · {t('第 {0} 行',match.line)}</>}</span>
  {match.rule&&<code>{match.rule}</code>}
  {match.record_type&&<span>{t('命中记录')} <code>{match.record_type} {match.record_value}</code></span>}
 </div>;
}

function QueryTrace({trace}:{trace:NonNullable<LookupResult['trace']>}){
 const {client}=trace;
 return <section className="grid gap-3 border-t pt-3 text-sm">
  <h3 className="font-semibold">{t('诊断追踪')}</h3>
  <dl className="grid min-w-0 gap-3 wrap-anywhere">
   <div><dt className="text-muted-foreground">{t('客户端策略')}</dt><dd>
    {[client.name||t('全局默认'),client.group,client.ip,client.client_id,client.dns_label,...(client.tags??[])].filter(Boolean).join(' · ')}
    <div>{t('DNS 过滤')} {client.filtering?t('启用'):t('关闭')} · {t('家庭过滤')} {client.family?t('启用'):t('关闭')}{client.service_filtering?' · '+t('服务拦截'):''}{client.safe_browsing?' · '+t('恶意网站过滤'):''}{client.parental?' · '+t('成人内容过滤'):''}</div>
   </dd></div>
   {trace.routing&&<div><dt className="text-muted-foreground">{t('分流匹配')}</dt><dd><RuleEvidence match={trace.routing}/></dd></div>}
   {(trace.filter||trace.filter_action)&&<div><dt className="text-muted-foreground">{t('请求过滤')}</dt><dd>
    {trace.filter_action&&<span>{filterActions[trace.filter_action]??trace.filter_action}</span>}
    {trace.filter&&<RuleEvidence match={trace.filter}/>}
   </dd></div>}
   {trace.upstream_group&&<div><dt className="text-muted-foreground">{t('上游选择')}</dt><dd>
    {trace.upstream_group==='domestic'?t('国内 DNS'):trace.upstream_group==='remote'?t('远程 DNS'):trace.upstream_group}
    {trace.upstream_reason&&<> · {upstreamReasons[trace.upstream_reason]??trace.upstream_reason}</>}
    {trace.upstream_name&&<div><code>{trace.upstream_name}</code></div>}
   </dd></div>}
   {!!trace.attempts?.length&&<div><dt className="text-muted-foreground">{t('上游尝试顺序')}</dt><dd><ol className="list-decimal space-y-1 ps-5">
    {trace.attempts.map((attempt,i)=><li key={i}><code>{attempt.server}</code> · {attemptStatuses[attempt.status]??attempt.status}
     {attempt.rcode&&<> · {attempt.rcode}</>} · {ms(attempt.latency_ms)}</li>)}
   </ol></dd></div>}
   {trace.response_filter&&<div><dt className="text-muted-foreground">{t('应答过滤')}</dt><dd><RuleEvidence match={trace.response_filter}/></dd></div>}
   {trace.error&&<div><dt className="text-muted-foreground">{t('诊断错误')}</dt><dd>{attemptStatuses[trace.error]??trace.error}</dd></div>}
   <div><dt className="text-muted-foreground">{t('总耗时')}</dt><dd>{ms(trace.duration_ms)}</dd></div>
  </dl>
 </section>;
}

function RecordTable({label,records}:{label:string;records:DNSRecord[]}){
 return <div className="min-w-0 space-y-2">
  <h3 className="text-sm font-medium">{label}</h3>
  {records.length?<div className="overflow-hidden rounded-lg border">
   <Table stackOnMobile aria-label={label} className="table-fixed">
    <TableHeader><TableRow>
     <TableHead scope="col" className="w-[32%]">{t("记录名称")}</TableHead>
     <TableHead scope="col" className="w-16">{t("类型")}</TableHead>
     <TableHead scope="col">{t("记录值")}</TableHead>
     <TableHead scope="col" className="w-20 text-right">{t("TTL（秒）")}</TableHead>
    </TableRow></TableHeader>
    <TableBody>{records.map((record,index)=><TableRow key={index}>
     <TableCell mobileFullWidth mobileLabel={t("记录名称")} className="whitespace-normal wrap-anywhere font-mono">{record.name}</TableCell>
     <TableCell mobileLabel={t("类型")} className="font-mono">{record.type}</TableCell>
     <TableCell mobileFullWidth mobileLabel={t("记录值")} className="whitespace-normal wrap-anywhere font-mono phone:order-last">{record.data||'—'}</TableCell>
     <TableCell mobileLabel={t("TTL（秒）")} className="text-right tabular-nums">{record.ttl}</TableCell>
    </TableRow>)}</TableBody>
   </Table>
  </div>:<p className="rounded-lg border px-3 py-2 text-sm text-muted-foreground">{t("无记录")}</p>}
 </div>;
}

export default function LookupPage(){
 const [domain,setDomain]=useState('');
 const [type,setType]=useState('A');
 const [trace,setTrace]=useState(false);
 const [peer,setPeer]=useState('');
 const [clientID,setClientID]=useState('');
 const [dnsLabel,setDNSLabel]=useState('');
 const [result,setResult]=useState<LookupResult>();
 const a=useAction();
 const reset=()=>{setResult(undefined);a.clearFeedback()};
 return <Card className="mx-auto w-full max-w-6xl">
  <CardContent className="grid min-w-0 gap-4">
   <Link to="/logs" className="inline-flex w-fit items-center gap-1 text-sm text-muted-foreground hover:text-foreground"><ArrowLeft className="size-4" aria-hidden/>{t('返回运行日志')}</Link>
   <form onSubmit={e=>{
    e.preventDefault();
    if(!domain.trim()||a.pending)return;
    setResult(undefined);
    const payload={domain:domain.trim(),type,...(trace?{trace:true,client_ip:peer.trim()||undefined,client_id:clientID.trim()||undefined,dns_label:dnsLabel.trim()||undefined}:{})};
    void a.run(()=>request<LookupResult>('/dns/lookup','POST',payload),[],'').then(r=>{if(r)setResult(r)});
   }}>
    <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-3 sm:grid-cols-[minmax(0,1fr)_8rem_auto]">
     <Field className="max-sm:col-span-full"><FieldLabel htmlFor="dns-lookup">{t("测试域名")}</FieldLabel><Input id="dns-lookup" aria-describedby="dns-lookup-help" className="font-mono" placeholder="example.org" autoCapitalize="none" spellCheck={false} value={domain} maxLength={254} disabled={a.pending} required onChange={e=>{setDomain(e.target.value);reset()}}/></Field>
     <Field><FieldLabel htmlFor="dns-lookup-type">{t("记录类型")}</FieldLabel><SelectField id="dns-lookup-type" wrapperClassName="w-full" value={type} disabled={a.pending} onChange={e=>{setType(e.target.value);reset()}}>{['A','AAAA','CNAME','HTTPS','SVCB','TXT','MX','NS','SOA','SRV'].map(value=><option key={value}>{value}</option>)}</SelectField></Field>
     <Button variant="default" disabled={a.pending||!domain.trim()}><Search aria-hidden="true"/>{a.pending?t("查询中…"):t("查询")}</Button>
    </div>
    <FieldDescription id="dns-lookup-help" className="mt-2">{t("按当前规则处理。需要转发时，向上游发起新查询。")}</FieldDescription>
    <label className="check mt-3"><Checkbox checked={trace} disabled={a.pending} onChange={value=>{setTrace(value);reset()}}/>{t('显示本次诊断追踪')}</label>
    {trace&&<div className="mt-3 grid gap-3 sm:grid-cols-2"><Field><FieldLabel htmlFor="dns-lookup-peer">{t('模拟客户端 IP（可选）')}</FieldLabel>
     <Input id="dns-lookup-peer" value={peer} maxLength={64} autoCapitalize="none" spellCheck={false} disabled={a.pending}
      placeholder="192.0.2.10" onChange={event=>{setPeer(event.target.value);reset()}}/></Field>
     <Field><FieldLabel htmlFor="dns-lookup-client-id">{t('模拟证书客户端 ID（可选）')}</FieldLabel>
      <Input id="dns-lookup-client-id" value={clientID} maxLength={63} autoCapitalize="none" spellCheck={false} disabled={a.pending}
       placeholder="family-phone" onChange={event=>{setClientID(event.target.value);reset()}}/></Field>
     <Field><FieldLabel htmlFor="dns-lookup-label">{t('模拟 DNS 标签（可选）')}</FieldLabel>
      <Input id="dns-lookup-label" value={dnsLabel} maxLength={63} disabled={a.pending} onChange={e=>{setDNSLabel(e.target.value);reset()}}/></Field></div>}
   </form>
   <Notice error={a.error}/>
   {result&&<div role="status" className="grid min-w-0 gap-4 rounded-lg border p-4">
    <h2 className="text-sm font-semibold">{t("解析结果")}</h2>
    <dl className="grid min-w-0 grid-cols-2 gap-3 text-sm sm:grid-cols-3">
     <div><dt className="text-muted-foreground">{t("处理结果")}</dt><dd className="mt-1"><StatusBadge state={queryAction(result.action).tone}>{queryAction(result.action).label}</StatusBadge></dd></div>
     <div><dt className="text-muted-foreground">{t("响应码")}</dt><dd className="mt-1 font-mono">{result.rcode}</dd></div>
     <div><dt className="text-muted-foreground">{t("耗时")}</dt><dd className="mt-1 tabular-nums">{ms(result.latency_ms)}</dd></div>
     {result.server_used&&<div className="col-span-full"><dt className="text-muted-foreground">{t("使用上游")}</dt><dd className="mt-1 font-mono wrap-anywhere">{result.server_used}</dd></div>}
     <div className="col-span-full">
      <dt className="text-muted-foreground">{t("命中规则")}</dt>
      <dd className="mt-1">{result.match?<RuleEvidence match={result.match}/>:'—'}</dd>
     </div>
    </dl>
    {result.trace&&<QueryTrace trace={result.trace}/>}
    <RecordTable label={t("应答记录")} records={result.answers}/>
    {result.authority.length>0&&<RecordTable label={t("权威记录")} records={result.authority}/>}
    {result.additional.length>0&&<RecordTable label={t("附加记录")} records={result.additional}/>}
   </div>}
  </CardContent>
 </Card>;
}
