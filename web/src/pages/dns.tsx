import {useLayoutEffect,useRef} from 'react';
import {Plus,Trash2} from 'lucide-react';
import {Card,CardContent,CardDescription,CardFooter,CardHeader,CardTitle} from '../components/ui/card';
import {NativeSelectOption} from '../components/ui/native-select';
import {Button,Input,SelectField} from '../ui';
import {ConfigEditor} from './config-form';
import {DnsTemplates,dnsGroups,type DNSGroup} from './dns-templates';

interface DNS{domestic:string[];remote:string[];bootstrap:string[];default:string}
function Servers({group,items,change,pending}:{group:DNSGroup;items:string[];change:(items:string[])=>void;pending:boolean}){
 const name=dnsGroups[group];
 const addressFields=useRef<Array<HTMLInputElement|null>>([]);
 const customButton=useRef<HTMLButtonElement>(null);
 const focusAfterEdit=useRef<number|null>(null);
 useLayoutEffect(()=>{
  const target=focusAfterEdit.current;
  if(target===null)return;
  focusAfterEdit.current=null;
  (addressFields.current[target]??customButton.current)?.focus();
 },[items]);

 const addresses=items.length?<div className="grid gap-2">{items.map((value,index)=>{
  const label=`${name} ${index+1}`;
  return <div className="flex min-w-0 items-center gap-2" key={index}>
   <Input ref={el=>{addressFields.current[index]=el}} className="min-w-0 font-mono" aria-label={label} placeholder={group==='bootstrap'?'udp://1.1.1.1:53':'https://dns.example.org/dns-query'} value={value} disabled={pending} onChange={e=>change(items.map((item,i)=>i===index?e.target.value:item))}/>
   <Button type="button" variant="ghost" size="icon" className="shrink-0" aria-label={`删除 ${label}`} title={`删除 ${label}`} disabled={pending} onClick={()=>{
    focusAfterEdit.current=Math.max(0,Math.min(index,items.length-2));
    change(items.filter((_,i)=>i!==index));
   }}><Trash2 aria-hidden="true"/></Button>
  </div>;
 })}</div>:<p className="text-sm text-muted-foreground">未配置服务器</p>;

 const tools=<div className="flex w-full flex-wrap gap-2">
  <DnsTemplates group={group} items={items} add={value=>change([...items,value])} pending={pending}/>
  <Button ref={customButton} type="button" aria-label={`自定义 ${name} 服务器`} disabled={pending} onClick={()=>{
   focusAfterEdit.current=items.length;
   change([...items,'']);
  }}><Plus aria-hidden="true"/>自定义</Button>
 </div>;

 if(group==='bootstrap')return <Card className="min-w-0 @3xl/main:grid @3xl/main:grid-cols-[minmax(0,1fr)_minmax(0,1.25fr)] @3xl/main:items-start">
  <CardHeader>
   <CardTitle><h2 id="dns-bootstrap">{name}</h2></CardTitle>
   <CardDescription>解析 DoH、DoT 服务器的域名，避免上游还未就绪时依赖自身解析。</CardDescription>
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
 return <div className="mx-auto grid w-full max-w-6xl min-w-0 gap-4">
  <ConfigEditor<DNS> group="dns">
   {(draft,edit,pending,{feedback,actions})=><>
    <Card className="min-w-0 @sm/main:flex-row @sm/main:items-center @sm/main:justify-between">
     <CardHeader className="min-w-0 flex-1">
      <CardTitle><h2 id="dns-default-label">默认解析</h2></CardTitle>
      <CardDescription id="dns-default-help">未命中分流规则时使用的上游组。</CardDescription>
     </CardHeader>
     <CardContent><SelectField className="min-w-32" aria-labelledby="dns-default-label" aria-describedby="dns-default-help" value={draft.default} disabled={pending} onChange={e=>edit({default:e.target.value})}>
      <NativeSelectOption value="domestic">国内 DNS</NativeSelectOption><NativeSelectOption value="remote">远程 DNS</NativeSelectOption>
     </SelectField></CardContent>
    </Card>
    <section aria-labelledby="dns-upstreams" className="grid min-w-0 gap-3">
     <h2 id="dns-upstreams" className="px-1 text-base font-semibold">上游配置</h2>
     <div className="grid min-w-0 gap-4 @3xl/main:grid-cols-2">
      <Servers group="domestic" items={draft.domestic??[]} change={domestic=>edit({domestic})} pending={pending}/>
      <Servers group="remote" items={draft.remote??[]} change={remote=>edit({remote})} pending={pending}/>
     </div>
    </section>
    <Servers group="bootstrap" items={draft.bootstrap??[]} change={bootstrap=>edit({bootstrap})} pending={pending}/>
    {feedback}
    <Card className="min-w-0 gap-0 py-4"><CardFooter className="justify-end">{actions}</CardFooter></Card>
   </>}
  </ConfigEditor>
 </div>;
}
