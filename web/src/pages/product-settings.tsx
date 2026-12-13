import {useEffect,useRef,useState} from 'react';
import type {components} from '../api-types';
import {request,useAction,useRead} from '../api';
import {t} from '../locale';
import {Button,Checkbox,Input,Notice,Section,SelectField,Textarea,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {ConfigSection,lines} from './config-form';
import {AppleSettings,DiscoverySettings,GlobalServices} from './advanced-dns';
import {ClientExtras,EnginePicker,Schedule} from './policy-controls';

export type ClientPolicy=components['schemas']['ClientPolicy'];
type PolicySettings=components['schemas']['AdvancedSettings'];
type ImportPreview=components['schemas']['AdGuardImport'];
type Upstream=NonNullable<ClientPolicy['upstream']>;

function FamilyDomains({domains,edit,disabled}:{domains?:string[]|null;edit:(domains:string[])=>void;disabled:boolean}){
 const input=useRef<HTMLTextAreaElement>(null);
 useEffect(()=>{
  if(!input.current)return;
  const values=domains??[];
  if(JSON.stringify(lines(input.current.value))!==JSON.stringify(values))input.current.value=values.join('\n');
 },[domains]);
 return <label>{t('家庭拦截域名')}
  <Textarea ref={input} disabled={disabled} defaultValue={(domains??[]).join('\n')} onChange={event=>edit(lines(event.target.value))}/>
 </label>;
}

export function PolicyFields({value,edit,disabled,global=false}:{global?:boolean;value:ClientPolicy;edit:(p:ClientPolicy)=>void;disabled:boolean}){
 function toggle(key:'filtering'|'family',label:string){
  const preference=value[key];
  return <label>{label}
   <SelectField value={preference==null?'':String(preference)} disabled={disabled} wrapperClassName="w-full"
    onChange={event=>edit({...value,[key]:event.target.value===''?null:event.target.value==='true'})}>
    <option value="">{t('继承')}</option><option value="true">{t('启用')}</option><option value="false">{t('关闭')}</option>
   </SelectField>
  </label>;
 }
 return <><div className="fields">
  {toggle('filtering',t('DNS 过滤'))}
  {toggle('family',t('家庭过滤'))}
  <label>{t('默认上游组')}
   <SelectField value={value.upstream??''} disabled={disabled} wrapperClassName="w-full" onChange={event=>edit({...value,upstream:event.target.value as Upstream})}>
    <option value="">{t('继承')}</option><option value="default">{t('按分流策略')}</option>
    <option value="domestic">{t('国内 DNS')}</option><option value="remote">{t('远程 DNS')}</option>
   </SelectField>
  </label>
 </div>
 {!global&&<ClientExtras value={value} edit={edit} disabled={disabled}/>}</>;
}

export function ClientPolicySettings(){
 return <ConfigSection<PolicySettings> name={t('客户端策略与家庭过滤')} group="advanced">{(draft,edit,pending)=>{
  const groups=draft.client_groups??[];
  const family=draft.family??{};
  return <>
   <p className="text-sm text-muted-foreground">{t('单个客户端优先于所属组和全局默认。显式分流和防泄漏仍优先。')}</p>
   <PolicyFields global value={draft.client_defaults??{}} edit={client_defaults=>edit({client_defaults})} disabled={pending}/>
   <GlobalServices draft={draft} edit={edit} pending={pending}/>
   {groups.map((group,index)=>{
    const update=(change:Partial<typeof group>)=>edit({client_groups:groups.map((g,i)=>i===index?{...g,...change}:g)});
    return <div className="stack rounded-lg border p-3" key={index}>
     <label>{t('策略组名称')}<Input required value={group.name} disabled={pending} onChange={e=>update({name:e.target.value})}/></label>
     <PolicyFields value={group.policy} edit={policy=>update({policy})} disabled={pending}/>
     <div className="actions"><Button type="button" disabled={pending} onClick={()=>edit({client_groups:groups.filter((_,i)=>i!==index)})}>{t('移除策略组')}</Button></div>
    </div>;
   })}
   <div className="actions"><Button type="button" disabled={pending} onClick={()=>edit({client_groups:[...groups,{name:'',policy:{}}]})}>{t('添加策略组')}</Button></div>
   <FamilyDomains domains={family.blocked_domains} disabled={pending} edit={blocked_domains=>edit({family:{...family,blocked_domains}})}/>
   <Schedule value={family.schedule} disabled={pending} label={t('家庭过滤计划')} edit={schedule=>edit({family:{...family,schedule,start:'',end:''}})}/>
   {(!family.schedule?.mode||family.schedule.mode==='always')&&<><div className="fields">
    <label>{t('家庭过滤开始时间')}<Input type="time" value={family.start??''} disabled={pending} onChange={e=>edit({family:{...family,start:e.target.value}})}/></label>
    <label>{t('家庭过滤结束时间')}<Input type="time" value={family.end??''} disabled={pending} onChange={e=>edit({family:{...family,end:e.target.value}})}/></label>
   </div>
   <p className="text-sm text-muted-foreground">{t('按设备本地时间执行。开始和结束同时留空时全天生效。')}</p>
   </>}
   <label className="check"><Checkbox checked={family.safe_search??false} disabled={pending} onChange={safe_search=>edit({family:{...family,safe_search}})}/>{t('启用安全搜索')}</label>
   {family.safe_search&&<>
    <EnginePicker value={family.engines?.length?family.engines:['google','bing']} disabled={pending} edit={engines=>edit({family:{...family,engines,safe_search:!!engines.length}})}/>
    <p className="text-xs text-muted-foreground">{t('仅适用于启用家庭过滤的设备。取消所有引擎会停用默认安全搜索。')}</p>
   </>}
   <label className="check"><Checkbox checked={family.force_search??false} disabled={pending} onChange={force_search=>edit({family:{...family,force_search}})}/>{t('订阅放行例外仍执行安全搜索')}</label>
   <p className="text-xs text-muted-foreground">{t('显式拦截和 DNS 重写优先。开启此项可避免第三方订阅的放行例外跳过安全搜索。')}</p>
  </>;
 }}</ConfigSection>;
}

export function EncryptedDNSSettings({canConfigure}:{canConfigure:boolean}){
 const config=useRead<components['schemas']['ConfigView']>('/config');
 const listeners=config.data?.encrypted_dns;
 return <Section name={t('加密 DNS 入站')}>
  <Notice error={config.error}/>
  <p className="text-sm text-muted-foreground">{t('在本机配置文件的 server.encrypted 中设置监听地址、证书和密钥，重启后应用地址。DoH 路径为 /dns-query。')}</p>
  {listeners&&<dl className="facts">{(['dot','doh','doq','doh3'] as const).map(protocol=><div key={protocol}>
   <dt>{{dot:'DoT',doh:'DoH',doq:'DoQ',doh3:'DoH / HTTP/3'}[protocol]}</dt>
   <dd>{listeners[protocol]||t('关闭')}</dd>
  </div>)}</dl>}
  {canConfigure&&config.data&&<>
   <DiscoverySettings/>
   <AppleSettings config={config.data}/>
  </>}
 </Section>;
}

const migrationStatuses={mapped:t('已映射'),partial:t('部分映射'),review:t('需手动处理'),ignored:t('已忽略')};

function ImportReport({preview}:{preview:ImportPreview}){
 const [filter,setFilter]=useState('');
 const [page,setPage]=useState(0);
 const fields=(preview.fields??[]).filter(row=>!filter||row.status===filter);
 const pageSize=25;
 const pages=Math.max(1,Math.ceil(fields.length/pageSize));
 function download(){
  const url=URL.createObjectURL(new Blob([JSON.stringify(preview,null,2)],{type:'application/json'}));
  const link=document.createElement('a');
  link.href=url;link.download='lynxdns-migration-report.json';link.click();
  setTimeout(()=>URL.revokeObjectURL(url),1000);
 }
 return <div className="stack text-sm">
  <p role="status">{t('可导入 {0} 个上游、{1} 份清单、{2} 个客户端和 {3} 条自定义规则。',preview.upstreams,preview.subscriptions,preview.clients,preview.custom_rules)}</p>
  {(!!preview.rewrites||!!preview.routes)&&<p>{t('另有 {0} 条 DNS 重写和 {1} 条分域路由。',preview.rewrites??0,preview.routes??0)}</p>}
  {preview.warnings.length>0&&<ul className="max-h-48 list-disc space-y-1 overflow-auto pl-5">{preview.warnings.map((warning,index)=><li key={index}>{warning}</li>)}</ul>}
  <div className="actions flex-wrap">
   {!!preview.fields?.length&&<SelectField aria-label={t('筛选迁移状态')} value={filter} onChange={event=>{setFilter(event.target.value);setPage(0)}}>
    <option value="">{t('全部字段')}</option>
    {Object.entries(migrationStatuses).map(([value,label])=><option key={value} value={value}>{label}</option>)}
   </SelectField>}
   <Button type="button" onClick={download}>{t('下载迁移报告')}</Button>
  </div>
  {!!preview.fields?.length&&<Table stackOnMobile aria-label={t('配置字段迁移结果')}>
   <TableHeader><TableRow>{[t('原配置字段'),t('迁移状态'),t('目标字段及说明')].map(label=><TableHead key={label}>{label}</TableHead>)}</TableRow></TableHeader>
   <TableBody>{fields.slice(page*pageSize,(page+1)*pageSize).map((row,index)=><TableRow key={index}>
    <TableCell mobileLabel={t('原配置字段')} className="whitespace-normal wrap-anywhere font-mono">{row.source}</TableCell>
    <TableCell mobileLabel={t('迁移状态')}>{migrationStatuses[row.status]??row.status}</TableCell>
    <TableCell mobileFullWidth mobileLabel={t('目标字段及说明')} className="whitespace-normal wrap-anywhere">{row.target&&<code>{row.target}</code>}{row.reason&&<p>{row.reason}</p>}</TableCell>
   </TableRow>)}</TableBody>
  </Table>}
  {!!preview.fields?.length&&!fields.length&&<p>{t('没有此状态的字段')}</p>}
  {pages>1&&<div className="actions">
   <Button type="button" disabled={page===0} onClick={()=>setPage(page-1)}>{t('上一页')}</Button>
   <span>{page+1} / {pages}</span>
   <Button type="button" disabled={page+1>=pages} onClick={()=>setPage(page+1)}>{t('下一页')}</Button>
  </div>}
 </div>;
}

export function AdGuardImportPreview(){
 const [yaml,setYaml]=useState('');
 const [file,setFile]=useState<File|null>(null);
 const fileInput=useRef<HTMLInputElement>(null);
 const [preview,setPreview]=useState<ImportPreview>();
 const action=useAction();
 return <Section name={t('AdGuard Home 迁移')}>
  <p className="text-sm text-muted-foreground">{t('粘贴配置获取迁移预览。使用 -import-adguard 和 -adguard-import-to 在本机生成独立配置。')}</p>
  <form className="stack" onSubmit={event=>{
   event.preventDefault();
   setPreview(undefined);
   void action.run(async()=>{
    if((file?.size??new Blob([yaml]).size)>2*1024*1024)throw new Error(t('配置文件超过 2 MiB'));
    return request<ImportPreview>('/migration/adguard/preview','POST',{yaml:file?await file.text():yaml});
   },[],'').then(result=>{if(result)setPreview(result)});
  }}>
   <label>{t('选择 AdGuardHome.yaml')}<Input ref={fileInput} type="file" accept=".yaml,.yml,application/yaml,text/yaml"
    disabled={action.pending} onChange={event=>{setFile(event.target.files?.[0]??null);setPreview(undefined);action.clearFeedback()}}/></label>
   {file?<Button type="button" disabled={action.pending} onClick={()=>{setFile(null);if(fileInput.current)fileInput.current.value='';setPreview(undefined);action.clearFeedback()}}>{t('移除文件')}</Button>:
    <label>{t('AdGuard Home 配置')}<Textarea required disabled={action.pending} value={yaml} spellCheck={false} onChange={event=>{setYaml(event.target.value);setPreview(undefined);action.clearFeedback()}}/></label>}
   <div className="actions"><Button disabled={action.pending||(!file&&!yaml.trim())}>{t('预览迁移')}</Button></div>
  </form>
  <Notice error={action.error}/>
  {preview&&<ImportReport preview={preview}/>}
 </Section>;
}
