import {t} from '../locale';
import {useRef,useState} from 'react';
import {Plus} from 'lucide-react';
import {DrawerBody,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetTitle,SheetTrigger} from '../components/ui/sheet';
import {Button,SelectField,StatusBadge} from '../ui';

export const dnsGroups={domestic:t("国内 DNS"),remote:t("远程 DNS"),bootstrap:t("引导 DNS（UDP）")} as const;
export type DNSGroup=keyof typeof dnsGroups;
type Protocol='DoH'|'DoT'|'UDP';
interface Provider{name:string;policy?:string;endpoints:readonly (readonly [Protocol,string])[]}
const domestic:readonly Provider[]=[
 {name:t("阿里公共 DNS"),endpoints:[['DoH','https://dns.alidns.com/dns-query'],['DoT','tls://dns.alidns.com:853'],['UDP','udp://223.5.5.5:53'],['UDP','udp://223.6.6.6:53'],['UDP','udp://[2400:3200::1]:53']]},
 {name:t("腾讯 DNSPod"),endpoints:[['DoH','https://doh.pub/dns-query'],['DoT','tls://dot.pub:853'],['UDP','udp://119.29.29.29:53'],['UDP','udp://[2402:4e00::]:53']]},
 {name:'114DNS',endpoints:[['UDP','udp://114.114.114.114:53'],['UDP','udp://114.114.115.115:53']]},
];
const remote:readonly Provider[]=[
 {name:'Cloudflare',endpoints:[['DoH','https://cloudflare-dns.com/dns-query'],['DoT','tls://one.one.one.one:853'],['UDP','udp://1.1.1.1:53'],['UDP','udp://1.0.0.1:53']]},
 {name:'Google',endpoints:[['DoH','https://dns.google/dns-query'],['DoT','tls://dns.google:853'],['UDP','udp://8.8.8.8:53'],['UDP','udp://8.8.4.4:53']]},
 {name:'Quad9',policy:t("拦截已知恶意域名"),endpoints:[['DoT','tls://dns.quad9.net:853'],['UDP','udp://9.9.9.9:53'],['UDP','udp://149.112.112.112:53']]},
];
const protocolLabels={DoH:t("DoH · HTTPS 加密"),DoT:t("DoT · TLS 加密"),UDP:t("UDP · 未加密")};

export function DnsTemplates({group,items,add,pending}:{group:DNSGroup;items:string[];add:(address:string)=>void;pending:boolean}){
 const [open,setOpen]=useState(false);
 const [protocol,setProtocol]=useState('');
 const list=useRef<HTMLDivElement>(null);
 const name=dnsGroups[group];
 const providers=group==='remote'?remote:domestic;
 return <Sheet open={open} onOpenChange={value=>{setOpen(value);if(value)setProtocol('')}}>
  <SheetTrigger asChild><Button type="button" aria-label={t("添加{0} 模板", name)} disabled={pending}>{t("添加模板")}</Button></SheetTrigger>
  <DrawerPanel aria-describedby={undefined}>
   <DrawerHeader>
    <SheetTitle>{name} {t("模板")}</SheetTitle>
    {group!=='bootstrap'&&<SelectField aria-label={t("模板协议")} value={protocol} onChange={e=>{setProtocol(e.target.value);list.current?.scrollTo(0,0)}}><option value="">{t("全部协议")}</option>{Object.entries(protocolLabels).map(([key,label])=><option value={key} key={key}>{label}</option>)}</SelectField>}
   </DrawerHeader>
   <DrawerBody ref={list} role="region" aria-label={t("DNS 模板列表")} tabIndex={0}>
    <div className="min-w-0 rounded-md border">
     {providers.map(provider=>{
      const endpoints=provider.endpoints.filter(([kind])=>group==='bootstrap'?kind==='UDP':!protocol||protocol===kind);
      if(!endpoints.length)return null;
      return <div key={provider.name} className="border-b last:border-b-0">
       <div className="flex flex-wrap items-center gap-x-2 gap-y-1 border-b bg-muted/50 px-3 py-2"><h3 className="text-sm font-medium">{provider.name}</h3>{provider.policy&&<span className="text-xs text-muted-foreground">{provider.policy}</span>}</div>
       {endpoints.map(([kind,address])=>{
        const added=items.some(item=>item.trim().toLowerCase()===address.toLowerCase());
        return <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 border-b px-3 py-2 last:border-b-0" key={address}>
         <div className="grid min-w-0 gap-1"><StatusBadge state={kind==='UDP'?'neutral':'accent'} title={protocolLabels[kind]}>{kind}</StatusBadge><code className="font-mono text-xs wrap-anywhere">{address}</code></div>
         <Button type="button" size="sm" variant="outline" disabled={pending||added} aria-label={`${added?t("已添加"):t("添加")} ${address}`} onClick={()=>{add(address);setOpen(false)}}>{added?t("已添加"):<><Plus aria-hidden="true"/>{t("添加")}</>}</Button>
        </div>;
       })}
      </div>;
     })}
    </div>
   </DrawerBody>
  </DrawerPanel>
 </Sheet>;
}
