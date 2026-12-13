import type {components} from '../api-types';
import {t} from '../locale';

type Advanced=components['schemas']['AdvancedSettings'];
type Policy=components['schemas']['ClientPolicy'];
type Category='parental'|'safe_browsing';
type Scope='client_defaults'|'client_groups'|'filter_clients';
type Reset={id:string;name:string;effect:string;apply:(patch:Advanced)=>void};

const categories:Record<Category,string>={safe_browsing:t('恶意网站过滤'),parental:t('成人内容过滤')};
const modes={
 default:t('全零地址，保留 Hosts 映射'),
 null_ip:t('全零地址'),custom_ip:t('自定义 IP 地址'),nxdomain:'NXDOMAIN',refused:'REFUSED',
};

// A false override can deliberately opt out of a parent. Only null means inherit.
// Keep reset operations narrow: config PATCH merges objects, but replaces lists.
export function inheritedSettings(config:Advanced){
 const fields:Reset[]=[];
 const defaults=config.client_defaults??{};
 const groups=config.client_groups??[];
 const clients=config.filter_clients??[];
 function policyFields(scope:Scope,index:number,label:string,policy:Policy,parent?:Policy){
  for(const key of Object.keys(categories) as Category[]){
   const value=policy[key];
   if(value==null)continue;
   const action=scope==='client_defaults'?t('恢复默认（关闭）'):t('恢复继承');
   const inherited=parent?.[key]??defaults[key]??false;
   fields.push({
    id:JSON.stringify([scope,index,label,key,value,scope==='client_defaults'?null:inherited]),
    name:t('{0} · {1}',label,categories[key]),
    effect:t('{0} → {1}',value?t('已启用'):t('已关闭'),action),
    apply(patch){
     if(scope==='client_defaults'){
      patch.client_defaults={...patch.client_defaults,[key]:null};
     }else if(scope==='client_groups'){
      const row=(patch.client_groups??=structuredClone(groups))[index];
      row.policy={...row.policy,[key]:null};
     }else{
      const row=(patch.filter_clients??=structuredClone(clients))[index];
      row.policy={...row.policy,[key]:null};
     }
    },
   });
  }
 }
 policyFields('client_defaults',0,t('全局默认'),defaults);
 groups.forEach((row,i)=>policyFields('client_groups',i,t('策略组 {0}',row.name),row.policy));
 const byName=new Map(groups.map(g=>[g.name,g.policy]));
 clients.forEach((row,i)=>policyFields('filter_clients',i,t('客户端 {0}',row.name),row.policy??{},byName.get(row.group??'')));

 const p=config.protection??{};
 const mode=p.blocking_mode;
 if(mode&&mode!=='empty'){
  const current=mode==='custom_ip'?[p.blocking_ipv4,p.blocking_ipv6].filter(Boolean).join(' / '):modes[mode];
  fields.push({
   id:JSON.stringify(['mode',mode,current]),name:t('拦截应答'),effect:t('{0} → 空应答',current),
   apply(patch){patch.protection={...patch.protection,blocking_mode:'empty',blocking_ipv4:'',blocking_ipv6:''}},
  });
 }
 if(p.blocked_response_ttl!=null){
  fields.push({
   id:'ttl-'+p.blocked_response_ttl,name:t('拦截 TTL（秒）'),effect:t('{0} → 使用默认值',p.blocked_response_ttl),
   apply(patch){patch.protection={...patch.protection,blocked_response_ttl:null}},
  });
 }
 return fields;
}

export function resetInherited(config:Advanced,selected:ReadonlySet<string>){
 const fields=inheritedSettings(config).filter(field=>selected.has(field.id));
 if(!fields.length||fields.length!==selected.size)throw new Error(t('设置已变更，请刷新后重新选择。'));
 const patch:Advanced={};
 for(const field of fields)field.apply(patch);
 return patch;
}
