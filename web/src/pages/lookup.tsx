import {useState} from 'react';
import {Search} from 'lucide-react';
import {request,useAction,ms} from '../api';
import {Card,CardContent} from '../components/ui/card';
import {Field,FieldDescription,FieldLabel} from '../components/ui/field';
import {Button,Input,Notice,SelectField,StatusBadge} from '../ui';
import {queryAction} from './query-labels';

interface LookupResult{ips:string[]|null;server_used:string;action:string;latency_ms:number}

export default function LookupPage(){
 const [domain,setDomain]=useState('');
 const [type,setType]=useState('A');
 const [result,setResult]=useState<LookupResult>();
 const a=useAction();
 const reset=()=>{setResult(undefined);a.clearFeedback()};
 return <Card className="mx-auto w-full max-w-6xl">
  <CardContent className="grid min-w-0 gap-4">
   <form onSubmit={e=>{
    e.preventDefault();
    if(!domain.trim()||a.pending)return;
    setResult(undefined);
    void a.run(()=>request<LookupResult>('/dns/lookup','POST',{domain:domain.trim(),type}),[],'').then(r=>{if(r)setResult(r)});
   }}>
    <div className="grid items-end gap-3 sm:grid-cols-[minmax(0,1fr)_8rem_auto]">
     <Field><FieldLabel htmlFor="dns-lookup">测试域名</FieldLabel><Input id="dns-lookup" aria-describedby="dns-lookup-help" className="font-mono" placeholder="example.org" autoCapitalize="none" spellCheck={false} value={domain} maxLength={254} disabled={a.pending} required onChange={e=>{setDomain(e.target.value);reset()}}/></Field>
     <Field><FieldLabel htmlFor="dns-lookup-type">记录类型</FieldLabel><SelectField id="dns-lookup-type" className="w-full" value={type} disabled={a.pending} onChange={e=>{setType(e.target.value);reset()}}>{['A','AAAA','CNAME','TXT','MX','NS','SOA','SRV'].map(value=><option key={value}>{value}</option>)}</SelectField></Field>
     <Button variant="default" disabled={a.pending||!domain.trim()}><Search aria-hidden="true"/>{a.pending?'查询中…':'查询'}</Button>
    </div>
    <FieldDescription id="dns-lookup-help" className="mt-2">使用已保存的 DNS 配置和分流规则。</FieldDescription>
   </form>
   <Notice error={a.error}/>
   {result&&<dl className="grid min-w-0 gap-3 rounded-lg border p-4 text-sm sm:grid-cols-2" role="status">
    <div className="sm:col-span-2"><dt className="text-muted-foreground">解析结果</dt><dd className="mt-1 font-mono wrap-anywhere">{result.ips?.length?<ul className="grid gap-1">{result.ips.map((value,i)=><li key={`${i}:${value}`}>{value}</li>)}</ul>:'无记录'}</dd></div>
    <div><dt className="text-muted-foreground">处理结果</dt><dd className="mt-1"><StatusBadge state={queryAction(result.action).tone}>{queryAction(result.action).label}</StatusBadge></dd></div>
    <div><dt className="text-muted-foreground">耗时</dt><dd className="mt-1 tabular-nums">{ms(result.latency_ms)}</dd></div>
    {result.server_used&&<div className="sm:col-span-2"><dt className="text-muted-foreground">使用上游</dt><dd className="mt-1 font-mono wrap-anywhere">{result.server_used}</dd></div>}
   </dl>}
  </CardContent>
 </Card>;
}
