import {useEffect,useRef,useState} from 'react';
import {Download} from 'lucide-react';
import {t} from '../locale';
import type {components} from '../api-types';
import {request,useAction,useRead,when} from '../api';
import {Button,Checkbox,Confirm,Input,Notice,SelectField,Textarea} from '../ui';
import {ConfigEditor,lines} from './config-form';
import {ServiceEditor} from './policy-controls';

type Schema=components['schemas'];
type Advanced=Schema['AdvancedSettings'];
type Status=Schema['ProtectionStatus'];
type Response=Schema['ProtectionConfig'];
type Access=Schema['AccessConfig'];
type Request=Schema['AppleProfileInput'];
type Discovery=Schema['DiscoveryConfig'];
const statusURL='/protection/status';
const muted='text-sm leading-6 text-muted-foreground';

function Lines({label,values,onChange,hint}:{label:string;values?:string[]|null;onChange:(v:string[])=>void;hint:string}){
 const ref=useRef<HTMLTextAreaElement>(null);
 useEffect(()=>{
  if(ref.current&&JSON.stringify(lines(ref.current.value))!==JSON.stringify(values??[]))ref.current.value=(values??[]).join('\n');
 },[values]);
 return <label>{label}<Textarea ref={ref} className="min-h-24 font-mono text-sm" spellCheck={false} autoCapitalize="none"
  defaultValue={(values??[]).join('\n')} placeholder={hint} onChange={e=>onChange(lines(e.target.value))}/></label>;
}

type PolicyProps={
 draft:Advanced;
 edit:(change:Partial<Advanced>)=>void;
 pending:boolean;
};

export function GlobalServices(props:PolicyProps){
 const [open,setOpen]=useState(false);
 const count=props.draft.client_defaults?.blocked_services?.ids?.length??0;
 return <details className="rounded-lg border p-3" open={open} onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary className="cursor-pointer text-sm font-medium">{t('全局服务拦截')} · {t('已选 {0} 项',count)}</summary>
  {open&&<div className="mt-3 grid min-w-0 gap-3"><ServiceOptions {...props}/></div>}
 </details>;
}

function ServiceOptions({draft,edit,pending}:PolicyProps){
 const query=useRead<Status>(statusURL);
 const status=query.data??{};
 const sync=useAction();
 async function refresh(){
  await sync.run(()=>request('/protection/services/sync','POST',{confirm:true}),['/protection/services',statusURL],t('服务域名库已更新'));
 }
 return <>
  <Notice error={query.error}/>
  <p className={muted}>{t('选择要拦截的服务。默认对所有设备生效，客户端和策略组可以单独覆盖。')}</p>
  <details className="min-w-0 rounded-lg border p-3 text-sm" open={status.extended_services===false&&!!draft.discovery?.extended_services&&!status.registry||undefined}>
   <summary className="cursor-pointer font-medium">{t('服务域名来源')} · {status.extended_services?t('扩展库'):t('离线内置库')}</summary>
   <div className="mt-3 grid min-w-0 gap-3">
    <p className={muted}>{t('可选用 AdGuard Hostlists Registry 的公开规则，覆盖更多地区和 CDN。扩展库取代内置域名表，Apple 专用代理仍仅匹配三个指定名称。')}</p>
    {status.registry&&<p className={muted}>{t('已缓存 {0} 条规则，更新于 {1}',status.registry.count,status.registry.updated_at?when(status.registry.updated_at):'—')}</p>}
    {!!draft.discovery?.extended_services&&!status.registry&&<Notice status={t('扩展库不可用，已回退到离线内置库。')}/>}
    <div className="actions">
     <Confirm label={status.registry?t('更新扩展库'):t('下载扩展库')} disabled={pending||sync.pending}
      description={t('从 adguardteam.github.io 下载服务域名数据，不发送查询记录。已启用扩展库时，成功更新后立即对所选服务生效。')}
      action={()=>void refresh()}/>
     <label className="check"><Checkbox checked={!!draft.discovery?.extended_services}
       disabled={pending||sync.pending||!status.registry&&!draft.discovery?.extended_services}
       onChange={extended_services=>edit({discovery:{extended_services}})}/>{t('使用扩展库')}</label>
    </div>
    <Notice error={sync.error}/>
    {!!draft.discovery?.extended_services!==!!status.extended_services&&status.registry&&<p className={muted}>{t('保存后切换来源，当前列表显示正在使用的域名。')}</p>}
   </div>
  </details>
  <ServiceEditor value={draft.client_defaults?.blocked_services??{ids:[]}} disabled={pending} edit={blocked_services=>edit({client_defaults:{...draft.client_defaults,blocked_services}})}/>
 </>;
}

// Write only the three resolver options. Pausing and restoring a legacy response
// must stay independent even while this form contains unsaved edits.
export function ResolverOptions({value,edit,pending}:{value?:Response;edit:(p:Response)=>void;pending:boolean}){
 const [open,setOpen]=useState(false);
 const query=useRead<Status>(statusURL,false,open);
 const status=query.data??{};
 const cfg=value??{};
 const set=(p:Response)=>edit({aaaa_disabled:cfg.aaaa_disabled,hostsfile_enabled:cfg.hostsfile_enabled,bogus_nxdomain:cfg.bogus_nxdomain,...p});
 return <details className="rounded-lg border p-3" open={open} onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary className="cursor-pointer text-sm font-medium">{t('IPv6、Hosts 与异常地址')}</summary>
  <fieldset className="stack mt-3" disabled={pending}>
   <Notice error={query.error}/>
   <label className="check"><Checkbox checked={!!cfg.aaaa_disabled} onChange={aaaa_disabled=>set({aaaa_disabled})}/>{t('禁用 AAAA 并移除 HTTPS / SVCB 中的 IPv6 提示')}</label>
   <label className="check"><Checkbox checked={!!cfg.hostsfile_enabled} onChange={hostsfile_enabled=>set({hostsfile_enabled})}/>{t('读取系统 Hosts 文件')}</label>
   {cfg.hostsfile_enabled&&<p className={muted}>{t('每 30 秒检查变化，当前已加载 {0} 个名称。',status.hosts_count??0)}</p>}
   {status.hosts_error&&<Notice error={t('系统 Hosts 文件读取失败，请检查文件大小和权限。')}/>}
   <Lines label={t('返回 NXDOMAIN 的异常地址或网段')} values={cfg.bogus_nxdomain} onChange={bogus_nxdomain=>set({bogus_nxdomain})} hint={'192.0.2.10\n2001:db8::/48'}/>
   <p className={muted}>{t('每行填写一个 IP 或 CIDR。只检查应答链上的地址和提示，不影响其他记录。')}</p>
  </fieldset>
 </details>;
}

export function AccessSettings(){
 const [open,setOpen]=useState(false);
 const status=useRead<Status>(statusURL,5000,open);
 return <details className="min-w-0 rounded-xl border bg-card p-4 text-card-foreground shadow-xs md:p-6" open={open} onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary className="cursor-pointer font-semibold">{t('客户端访问控制')}</summary>
  <Notice error={status.error}/>
  <div className="mt-4"><Admission status={status.data??{}}/></div>
 </details>;
}

function Admission({status}:{status:Status}){
 return <ConfigEditor<Advanced> group="advanced">{(draft,edit,pending,footer)=>{
  const cfg=draft.access??{};
  const set=(p:Access)=>edit({access:{...cfg,...p}});
  const prefix=(key:'ratelimit_subnet_len_ipv4'|'ratelimit_subnet_len_ipv6',label:string,max:number)=><label>{label}
    <Input type="number" min={0} max={max} placeholder={String(max)} value={cfg[key]??''} onChange={e=>set({[key]:e.target.value===''?null:Number(e.target.value)})}/></label>;
  return <fieldset className="stack" disabled={pending}>
   <p className={muted}>{t('每行填写一个 IP、CIDR 或已验证的证书客户端 ID。允许列表非空时仅接受列表中的客户端，忽略拒绝列表。')}</p>
   <div className="fields">
    <Lines label={t('允许的客户端')} values={cfg.allowed_clients} onChange={allowed_clients=>set({allowed_clients})} hint="192.0.2.0/24"/>
    <Lines label={t('拒绝的客户端')} values={cfg.disallowed_clients} onChange={disallowed_clients=>set({disallowed_clients})} hint="2001:db8::/64"/>
   </div>
   {!!cfg.allowed_clients?.length&&<Notice status={t('请确认本机和需要使用 DNS 的设备均可访问，否则可能导致解析中断。')}/>}
   <Lines label={t('入口拒绝域名')} values={cfg.blocked_hosts} onChange={blocked_hosts=>set({blocked_hosts})} hint="||blocked.example^"/>
   <p className={muted}>{t('入口拒绝返回 REFUSED，不写查询历史。系统启动以来拒绝 {0} 次，限流 {1} 次。',status.denied??0,status.limited??0)}</p>
   <label className="check"><Checkbox checked={!!cfg.refuse_any} onChange={refuse_any=>set({refuse_any})}/>{t('拒绝 ANY 请求')}</label>
   <div className="fields">
    <label>{t('每个来源每秒查询上限（0 关闭）')}<Input type="number" min={0} max={1000000} required value={cfg.ratelimit??0} onChange={e=>set({ratelimit:Number(e.target.value)})}/></label>
    {prefix('ratelimit_subnet_len_ipv4',t('IPv4 限流前缀长度'),32)}
    {prefix('ratelimit_subnet_len_ipv6',t('IPv6 限流前缀长度'),128)}
   </div>
   <Lines label={t('免限流地址或网段')} values={cfg.ratelimit_whitelist} onChange={ratelimit_whitelist=>set({ratelimit_whitelist})} hint="192.0.2.10"/>
   {footer.feedback}{footer.actions}
  </fieldset>;
 }}</ConfigEditor>;
}

export function DiscoverySettings(){
 return <details className="rounded-lg border p-3">
 <summary className="cursor-pointer text-sm font-medium">{t('加密 DNS 发现')}</summary>
 <ConfigEditor<Advanced> group="advanced">{(draft,edit,pending,footer)=>{
  const {handle_ddr,hostname,firefox_canary}=draft.discovery??{};
  const cfg={handle_ddr,hostname,firefox_canary};
  const set=(p:Discovery)=>edit({discovery:{...cfg,...p}});
  return <fieldset className="stack mt-3" disabled={pending}>
   <label className="check"><Checkbox checked={!!cfg.firefox_canary} onChange={firefox_canary=>set({firefox_canary})}/>{t('向 Firefox 发送停用自动 DoH 的信号')}</label>
   <p className={muted}>{t('影响使用默认自动探测的客户端，可能降低 DNS 隐私保护。不会接管手动指定的加密 DNS。')}</p>
   <label className="check"><Checkbox checked={!!cfg.handle_ddr} onChange={handle_ddr=>set({handle_ddr})}/>{t('公布本机加密 DNS 入口（DDR）')}</label>
   <label>{t('加密 DNS 主机名')}<Input value={cfg.hostname??''} placeholder="dns.example.net" required={cfg.handle_ddr} onChange={e=>set({hostname:e.target.value.trim().toLowerCase()})}/></label>
   <p className={muted}>{t('只在已配置加密监听且证书覆盖该主机名时开启 DDR。请确认客户端能到达公布的端口。')}</p>
   {footer.feedback}{footer.actions}
  </fieldset>;
 }}</ConfigEditor>
 </details>;
}

export function AppleSettings({config}:{config:Schema['ConfigView']}){
 const enc=config.encrypted_dns;
 const [proto,setProto]=useState<Request['protocol']>(enc?.doh?'doh':'dot');
 const [name,setName]=useState(config.advanced.discovery?.hostname||enc?.client_id_host||'');
 const [addresses,setAddresses]=useState('');const [label,setLabel]=useState('');
 const [all,setAll]=useState(false);const [ssid,setSSID]=useState('');
 const save=useAction();
 const enabled=!!enc?.[proto];
 async function generate(){
   const input:Request={protocol:proto,hostname:name,addresses:addresses.split(/[\s,]+/).filter(Boolean),ssid:all?'':ssid,all_networks:all,dns_label:label};
   const out=await save.run(()=>request<Schema['AppleProfile']>('/protection/apple-profile','POST',input),[],'');
   if(!out)return;
   const a=document.createElement('a');
   a.download=out.filename;
   a.href=URL.createObjectURL(new Blob([out.content],{type:'application/x-apple-aspen-config'}));
   a.click();setTimeout(()=>URL.revokeObjectURL(a.href),30000);
 }
 if(!enc?.dot&&!enc?.doh)return null;
 return <details className="rounded-lg border p-3">
  <summary className="cursor-pointer text-sm font-medium">{t('Apple 设备的加密 DNS')}</summary>
  <div className="mt-3 grid min-w-0 gap-3">
  <p className={muted}>{t('生成可移除的未签名描述文件。安装前请确认服务器可信且设备信任其 TLS 证书。文件不包含密钥或管理密码。')}</p>
  <form className="stack" onSubmit={e=>{e.preventDefault();void generate()}}>
   <div className="fields">
    <label>{t('加密协议')}<SelectField wrapperClassName="w-full" value={proto} onChange={e=>setProto(e.target.value as Request['protocol'])}><option value="doh">DoH</option><option value="dot">DoT</option></SelectField></label>
    <label>{t('证书主机名')}<Input required value={name} placeholder="dns.example.net" onChange={e=>setName(e.target.value)}/></label>
   </div>
   {!enabled&&<Notice status={t('请先在 server.encrypted 中配置相应监听地址和证书并重启服务。DoT 使用 853 端口。')}/>}
   <label>{t('引导 IP（可选，用逗号分隔）')}<Input placeholder="192.168.1.1" value={addresses} onChange={e=>setAddresses(e.target.value)}/></label>
   {enc?.client_id_host&&<label>{t('DNS 客户端标签')}<SelectField wrapperClassName="w-full" value={label} onChange={e=>setLabel(e.target.value)}>
    <option value="">{t('不附加标签')}</option>{config.advanced.filter_clients?.filter(c=>c.dns_label).map(c=><option key={c.dns_label} value={c.dns_label}>{c.name}</option>)}
   </SelectField></label>}
   <label className="check"><Checkbox checked={all} onChange={setAll}/>{t('在所有网络上使用')}</label>
   {all?<Notice status={t('外出时也会使用该服务器。只有家庭网络能访问时请指定 Wi-Fi 名称。')}/>:<label>{t('仅在此 Wi-Fi 生效')}<Input required value={ssid} maxLength={32} placeholder="SSID" onChange={e=>setSSID(e.target.value)}/></label>}
   <Notice error={save.error}/>
   <div className="actions"><Button variant="default" disabled={!enabled||save.pending}><Download aria-hidden className="size-4"/>{t('下载描述文件')}</Button></div>
  </form>
  </div>
 </details>;
}
