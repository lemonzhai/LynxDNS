import {t} from '../locale';
import {useEffect,useLayoutEffect,useRef,useState} from 'react';
import {Activity,Plus,Trash2} from 'lucide-react';
import {ms,request,useRead} from '../api';
import type {components} from '../api-types';
import {Card,CardContent,CardDescription,CardFooter,CardHeader,CardTitle} from '../components/ui/card';
import {NativeSelectOption} from '../components/ui/native-select';
import {Button,Input,SelectField} from '../ui';
import {ConfigEditor} from './config-form';
import {DnsTemplates,dnsGroups,type DNSGroup} from './dns-templates';

interface DNS{domestic:string[];remote:string[];bootstrap:string[];default:string}
type ProbeResult=components['schemas']['UpstreamTestResult'];
const probeLabels={ok:t("已连通"),timeout:t("测试超时"),failed:t("连接失败"),dns_error:t("DNS 响应异常")};
function Servers({group,items,change,pending,canTest=false}:{group:DNSGroup;items:string[];change:(items:string[])=>void;pending:boolean;canTest?:boolean}){
 const name=dnsGroups[group];
 const addressFields=useRef<Array<HTMLInputElement|null>>([]);
 const customButton=useRef<HTMLButtonElement>(null);
 const focusAfterEdit=useRef<number|null>(null);
 const probe=useRef<AbortController>(null);
 const [testing,setTesting]=useState(false);
 const [results,setResults]=useState<{
  snapshot:string;
  addresses:Map<string,ProbeResult|{error:string}>;
 }>();
 const snapshot=JSON.stringify(items);
 useEffect(()=>()=>probe.current?.abort(),[]);
 useLayoutEffect(()=>{
  const target=focusAfterEdit.current;
  if(target===null)return;
  focusAfterEdit.current=null;
  (addressFields.current[target]??customButton.current)?.focus();
 },[items]);

 async function testServers(){
  const addresses=[...new Set(items.map(item=>item.trim()).filter(Boolean))];
  if(probe.current||!addresses.length)return;
  const controller=new AbortController();
  probe.current=controller;
  setTesting(true);
  setResults(undefined);
  const responses=new Map<string,ProbeResult|{error:string}>();
  try{
   for(let index=0;index<addresses.length&&!controller.signal.aborted;index+=4){
    await Promise.all(addresses.slice(index,index+4).map(async address=>{
     try{
      responses.set(address,await request<ProbeResult>('/dns/test-upstream','POST',{address},controller.signal));
     }catch(error){
      responses.set(address,{error:error instanceof Error?error.message:t("测试失败")});
     }
    }));
   }
   if(!controller.signal.aborted)setResults({snapshot,addresses:responses});
  }finally{
   probe.current=null;
   if(!controller.signal.aborted)setTesting(false);
  }
 }

 const addresses=items.length?<div className="grid gap-2">{items.map((value,index)=>{
  const label=`${name} ${index+1}`;
  const result=results?.snapshot===snapshot?results.addresses.get(value.trim()):undefined;
  return <div className="grid min-w-0 gap-1" key={index}>
   <div className="flex min-w-0 items-center gap-2">
    <Input ref={el=>{addressFields.current[index]=el}} className="min-w-0 font-mono" aria-label={label} placeholder={group==='bootstrap'?'udp://1.1.1.1:53':'https://dns.example.org/dns-query'} autoCapitalize="none" spellCheck={false} value={value} disabled={pending||testing} onChange={e=>change(items.map((item,i)=>i===index?e.target.value:item))}/>
    <Button type="button" variant="ghost" size="icon" className="shrink-0" aria-label={t("删除 {0}", label)} title={t("删除 {0}", label)} disabled={pending||testing} onClick={()=>{
     focusAfterEdit.current=Math.max(0,Math.min(index,items.length-2));
     change(items.filter((_,i)=>i!==index));
    }}><Trash2 aria-hidden="true"/></Button>
   </div>
   {result&&<p role="status" aria-label={t("{0} 测试结果",label)} className={'px-1 text-xs '+('status' in result&&result.status==='ok'?'text-emerald-700 dark:text-emerald-400':'text-destructive')}>
    {'error' in result?result.error:<>{probeLabels[result.status]}{result.status==='dns_error'&&result.rcode?` · ${result.rcode}`:''}{result.latency_ms!==undefined?` · ${ms(result.latency_ms)}`:''}</>}
   </p>}
  </div>;
 })}</div>:<p className="text-sm text-muted-foreground">{t("未配置服务器")}</p>;

 const tools=<div className="flex w-full flex-wrap gap-2 phone:[&>button]:flex-auto">
  <DnsTemplates group={group} items={items} add={value=>change([...items,value])} pending={pending||testing}/>
  <Button ref={customButton} type="button" aria-label={t("自定义 {0} 服务器", name)} disabled={pending||testing} onClick={()=>{
   focusAfterEdit.current=items.length;
   change([...items,'']);
  }}><Plus aria-hidden="true"/>{t("自定义")}</Button>
  {canTest&&<Button type="button" aria-label={t("测试 {0}",name)} aria-busy={testing} disabled={pending||testing||!items.some(item=>item.trim())} onClick={()=>void testServers()}>
   <Activity aria-hidden="true"/>{testing?t("测试中…"):t("测试")}
  </Button>}
 </div>;

 if(group==='bootstrap')return <Card className="min-w-0 @3xl/main:grid @3xl/main:grid-cols-[minmax(0,1fr)_minmax(0,1.25fr)] @3xl/main:items-start">
  <CardHeader>
   <CardTitle><h2 id="dns-bootstrap">{name}</h2></CardTitle>
   <CardDescription>{t("解析 DoH、DoT 服务器的域名，避免上游还未就绪时依赖自身解析。")}</CardDescription>
  </CardHeader>
  <CardContent className="min-w-0 space-y-4" role="group" aria-labelledby="dns-bootstrap">{addresses}{tools}</CardContent>
 </Card>;

 return <Card className="min-w-0" role="group" aria-labelledby={`dns-${group}`}>
  <CardHeader><CardTitle><h3 id={`dns-${group}`}>{name}</h3></CardTitle></CardHeader>
  <CardContent className="min-w-0 flex-1">{addresses}</CardContent>
  <CardFooter>{tools}</CardFooter>
 </Card>;
}

export default function DNSPage(){
 const session=useRead<components['schemas']['Session']>('/session');
 const canTest=session.data?.observer===false;
 return <div className="mx-auto grid w-full max-w-6xl min-w-0 gap-4">
  <ConfigEditor<DNS> group="dns">
   {(draft,edit,pending,{feedback,actions})=><>
    <Card className="min-w-0 @md/main:flex-row @md/main:items-center @md/main:justify-between">
     <CardHeader className="min-w-0 flex-1">
      <CardTitle><h2 id="dns-default-label">{t("默认解析")}</h2></CardTitle>
      <CardDescription id="dns-default-help">{t("未命中分流规则时使用的上游组。")}</CardDescription>
     </CardHeader>
     <CardContent><SelectField className="min-w-32" wrapperClassName="@max-md/main:w-full" aria-labelledby="dns-default-label" aria-describedby="dns-default-help" value={draft.default} disabled={pending} onChange={e=>edit({default:e.target.value})}>
      <NativeSelectOption value="domestic">{t("国内 DNS")}</NativeSelectOption><NativeSelectOption value="remote">{t("远程 DNS")}</NativeSelectOption>
     </SelectField></CardContent>
    </Card>
    <section aria-labelledby="dns-upstreams" className="grid min-w-0 gap-3">
     <h2 id="dns-upstreams" className="px-1 text-base font-semibold">{t("上游配置")}</h2>
     <div className="grid min-w-0 gap-4 @3xl/main:grid-cols-2">
      <Servers group="domestic" items={draft.domestic??[]} change={domestic=>edit({domestic})} pending={pending} canTest={canTest}/>
      <Servers group="remote" items={draft.remote??[]} change={remote=>edit({remote})} pending={pending} canTest={canTest}/>
     </div>
    </section>
    <Servers group="bootstrap" items={draft.bootstrap??[]} change={bootstrap=>edit({bootstrap})} pending={pending}/>
    {feedback}
    <Card className="min-w-0 gap-0 py-4"><CardFooter className="justify-end">{actions}</CardFooter></Card>
   </>}
  </ConfigEditor>
 </div>;
}
