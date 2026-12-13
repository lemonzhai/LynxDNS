import {useRef,useState} from 'react';
import type {components} from '../api-types';
import {request,useAction,useRead} from '../api';
import {t} from '../locale';
import {Button,Checkbox,Input,Notice,Section,SelectField} from '../ui';
import {PolicyFields,type ClientPolicy} from './product-settings';

type Profile=components['schemas']['FilterClient'];
type ProfileDraft={key:string;name:string;clientID:string;label:string;macs:string;addresses:string;tags:string;group:string;policy:ClientPolicy};
const split=(value:string)=>value.split(/[\s,]+/).filter(Boolean);

export function FilterClients(){
 const config=useRead<components['schemas']['ConfigView']>('/config');
 const save=useAction();
 const nextID=useRef(0);
 const [edit,setEdit]=useState<ProfileDraft[]|null>(null);
 const [leases,setLeases]=useState<boolean|null>(null);
 const dirty=edit!==null||leases!==null;
 const saved=config.data?.advanced.filter_clients??[];
 const rows=edit??saved.map((client,index)=>({
  key:'saved-'+index,name:client.name,clientID:client.client_id??'',label:client.dns_label??'',macs:client.macs?.join(', ')??'',addresses:client.addresses?.join(', ')??'',tags:client.tags?.join(' ')??'',
  group:client.group??'',policy:client.policy??{},
 }));
 const update=(key:string,field:Partial<ProfileDraft>)=>{
  setEdit(rows.map(row=>row.key===key?{...row,...field}:row));
  save.clearFeedback();
 };
 return <Section name={t('过滤客户端')}>
  <p className="text-sm text-muted-foreground">{t('给 $client 和 $ctag 规则提供客户端名称和标签。IP 或 CIDR 可用逗号隔开。')}</p>
  <Notice error={config.error||save.error}/>
  {config.data&&<form className="stack" onSubmit={async event=>{
   event.preventDefault();
   if(!dirty||save.pending)return;
   const profiles:Profile[]|undefined=edit?.map(client=>({
    name:client.name.trim(),client_id:client.clientID.trim()||undefined,dns_label:client.label.trim()||undefined,macs:split(client.macs),addresses:split(client.addresses),tags:split(client.tags),group:client.group,policy:client.policy,
   }));
   const result=await save.run(async()=>{
    await request('/config','PATCH',{advanced:{filter_clients:profiles,discovery:leases===null?undefined:{dhcp_leases:leases}}});
    return true;
   },['/config']);
   if(result){setEdit(null);setLeases(null)}
  }}>
   <label className="check"><Checkbox checked={leases??!!config.data.advanced.discovery?.dhcp_leases} disabled={save.pending} onChange={v=>{setLeases(v);save.clearFeedback()}}/>{t('使用 dnsmasq 的 IPv4 租约匹配客户端 MAC')}</label>
   {rows.map(row=><div className="stack rounded-lg border p-3" key={row.key}>
    <div className="fields">
    <label className="min-w-40 flex-1">{t('客户端名称')}
     <Input required disabled={save.pending} value={row.name} onChange={event=>update(row.key,{name:event.target.value})}/>
    </label>
    <label className="min-w-48 flex-1">{t('IP 地址或 CIDR')}
     <Input required={!row.clientID.trim()&&!row.label.trim()&&!row.macs.trim()} disabled={save.pending} value={row.addresses} onChange={event=>update(row.key,{addresses:event.target.value})}/>
    </label>
    <label className="min-w-40 flex-1">{t('证书客户端 ID')}
     <Input pattern="[a-z0-9-]{1,63}" disabled={save.pending} value={row.clientID} onChange={event=>update(row.key,{clientID:event.target.value})}/>
    </label>
    <label>{t('DNS 客户端标签')}
      <Input pattern="[a-z0-9-]{1,63}" disabled={save.pending} value={row.label} onChange={event=>update(row.key,{label:event.target.value})}/>
    </label>
    <label>{t('MAC 地址（可选）')}
      <Input disabled={save.pending} value={row.macs} onChange={event=>update(row.key,{macs:event.target.value})}/>
    </label>
    <label className="min-w-36 flex-1">{t('客户端标签')}
     <Input disabled={save.pending} placeholder="device_pc os_linux" value={row.tags} onChange={event=>update(row.key,{tags:event.target.value})}/>
    </label>
    <label>{t('客户端策略组')}
     <SelectField value={row.group} disabled={save.pending} wrapperClassName="w-full" onChange={event=>update(row.key,{group:event.target.value})}>
      <option value="">{t('继承全局默认')}</option>
      {config.data?.advanced.client_groups?.map(group=><option key={group.name} value={group.name}>{group.name}</option>)}
     </SelectField>
    </label>
    </div>
    <p className="text-xs text-muted-foreground">{t('DNS 标签需配置 server.encrypted.client_id_host，MAC 需启用本地租约匹配。这两项仅用于选择策略，不用于验证身份。')}</p>
    <PolicyFields value={row.policy} edit={policy=>update(row.key,{policy})} disabled={save.pending}/>
    <div className="actions">
    <Button type="button" variant="outline" disabled={save.pending} onClick={()=>{
     setEdit(rows.filter(client=>client.key!==row.key));
     save.clearFeedback();
    }}>{t('移除客户端')}</Button>
    </div>
   </div>)}
   <div className="actions">
    <Button type="button" variant="outline" disabled={save.pending} onClick={()=>{
     const key='new-'+nextID.current++;
     setEdit([...rows,{key,name:'',clientID:'',label:'',macs:'',addresses:'',tags:'',group:'',policy:{}}]);
    }}>{t('添加客户端')}</Button>
    <Button type="submit" variant="default" disabled={!dirty||save.pending}>{t('保存')}</Button>
    <Button type="button" disabled={!dirty||save.pending} onClick={()=>{setEdit(null);setLeases(null);save.clearFeedback();}}>{t('重置')}</Button>
   </div>
  </form>}
 </Section>;
}
