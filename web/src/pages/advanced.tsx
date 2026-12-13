import {locale,t} from '../locale';
import {useQueryClient} from '@tanstack/react-query';
import {request,useAction,useRead} from '../api';
import type {components} from '../api-types';
import {NativeSelectOption} from '../components/ui/native-select';
import {useToast} from '../components/toast';
import {Button,Checkbox,Confirm,Input,Notice,Section,SelectField} from '../ui';
import {ConfigSection} from './config-form';
import {AccessSettings,ResolverOptions} from './advanced-dns';
import {FilterClients} from './filter-clients';
import {StatisticsRetention} from './statistics-retention';
import {AdGuardImportPreview,ClientPolicySettings,EncryptedDNSSettings} from './product-settings';

interface Advanced{
 protection?:components['schemas']['ProtectionConfig'];
 concurrency:number;
 idle_timeout:number;
 cache:{enabled:boolean;lazy:boolean;size:number;client_ttl_max?:number|null;redirect_ttl?:number|null};
 leak_protection:{enabled:boolean;mode:string};
}
interface Log{level:string;query_level:string;max_size:number;cache_log_interval:number;retention_seconds:number;query_privacy?:string;persist_queries?:boolean;query_retention_seconds?:number;query_history_size_mb?:number}
interface GeoStorageConfig{data_dir:string;active_data_dir:string;storage_root:string}
const explain:Record<string,string>={loose:t("按宽松策略检查匹配结果。"),standard:t("按标准策略处理可疑的解析结果。"),strict:t("采用最严格的防泄漏策略。"),off:t("停用防泄漏检查，保留原来选用的策略。")};
const cachePresets=[
 [1024,t("1,024 · 轻量")],
 [2048,t("2,048 · 约 1–3 人")],
 [4096,t("4,096 · 约 4–10 人（默认）")],
 [8192,t("8,192 · 约 11–30 人")],
 [16384,t("16,384 · 约 31–60 人")],
 [32768,t("32,768 · 多设备网络")],
 [65536,t("65,536 · 高查询量")],
] as const;

function GeoStorage({canConfigure}:{canConfigure:boolean}){
 const config=useRead<{geo:GeoStorageConfig}>('/config',false,!canConfigure);
 if(canConfigure)return <ConfigSection<GeoStorageConfig> name={t("存储")} group="geo">{(d,edit,pending)=><>
  <label className="max-w-lg">{t("Geo 数据目录")}<Input required value={d.data_dir} disabled={pending} aria-describedby="geo-storage-help" onChange={e=>edit({data_dir:e.target.value})}/></label>
  <p id="geo-storage-help" className="text-sm text-muted-foreground wrap-anywhere">{t("可选择 {0} 内的子目录。重启 LynxDNS 进程后生效。",d.storage_root)}</p>
  {d.active_data_dir&&d.active_data_dir!==config.data?.geo.data_dir&&<div className="space-y-1 text-sm text-muted-foreground wrap-anywhere">
   <p>{t("当前使用的目录：{0}",d.active_data_dir)}</p>
   <p>{t("如果新目录为空，重启后可在「Geo 数据」重新下载数据库。")}</p>
  </div>}
 </>}</ConfigSection>;
 return <Section name={t("存储")}>
  <Notice error={config.error}/>
  {config.isPending&&<p role="status" className="text-sm text-muted-foreground">{t("正在加载…")}</p>}
  {config.data&&<label className="max-w-lg">{t("Geo 数据目录")}<Input value={config.data.geo.data_dir} readOnly/></label>}
 </Section>;
}

export default function AdvancedPage(){
 const overview=useRead<components['schemas']['OverviewSnapshot']>('/overview');
 const session=useRead<components['schemas']['Session']>('/session');
 const canConfigure=session.data?.observer===false;
 const cacheAction=useAction();
 const historyAction=useAction();
 const queryCache=useQueryClient();
 const archive=useRead<components['schemas']['QueryArchiveStatus']>('/queries/history/status',5000);
 const notify=useToast();
 async function clearDNSCache(){
  const result=await cacheAction.run(()=>request<components['schemas']['DNSCacheClearResult']>('/dns/cache','DELETE'),[],'');
  if(result)notify(t("已清空 DNS 缓存（{0} 条）",result.cleared_entries.toLocaleString(locale)));
 }
 return <>
  <ConfigSection<Advanced> name={t("解析与防护")} group="advanced" extraActions={pending=>canConfigure&&
   <Button type="button" disabled={pending||cacheAction.pending} onClick={()=>void clearDNSCache()}>{t("清空缓存")}</Button>
  }>{(d,edit,pending)=>{
   const mode=d.leak_protection.enabled?d.leak_protection.mode:'off';
   const preset=cachePresets.find(([size])=>size===d.cache.size)?.[0];
   const setCacheSize=(size:number)=>edit({cache:{...d.cache,size}});
   const redirectTTL=d.cache.redirect_ttl===undefined?60:d.cache.redirect_ttl;
   return <>
    <div className="fields">
     <label>{t("并发数")}<Input type="number" min="1" max="64" value={d.concurrency} onChange={e=>edit({concurrency:e.target.valueAsNumber})}/></label>
     <label>{t("空闲超时（秒）")}<Input type="number" min="1" max="300" value={d.idle_timeout} onChange={e=>edit({idle_timeout:e.target.valueAsNumber})}/></label>
     <div className="grid min-w-0 gap-2">
      <label>{t("防护模式")}<SelectField wrapperClassName="w-full" value={mode} aria-describedby="protection-mode-help" onChange={e=>edit({leak_protection:{enabled:e.target.value!=='off',mode:e.target.value==='off'?d.leak_protection.mode:e.target.value}})}>
       <NativeSelectOption value="loose">{t("宽松")}</NativeSelectOption>
       <NativeSelectOption value="standard">{t("标准")}</NativeSelectOption>
       <NativeSelectOption value="strict">{t("严格")}</NativeSelectOption>
       <NativeSelectOption value="off">{locale==='en'?'Off':t("关闭")}</NativeSelectOption>
      </SelectField></label>
      <small id="protection-mode-help">{explain[mode]}</small>
     </div>
    </div>
    <div className="fields">
     <div className="grid min-w-0 gap-2">
      <label>{t("缓存档位")}<SelectField wrapperClassName="w-full" value={preset??''} disabled={pending} aria-describedby="cache-preset-help" onChange={e=>{if(e.target.value)setCacheSize(Number(e.target.value))}}>
       {preset===undefined&&<NativeSelectOption value="" disabled>{t("自定义")}</NativeSelectOption>}
       {cachePresets.map(([size,label])=><NativeSelectOption key={size} value={size}>{label}</NativeSelectOption>)}
      </SelectField></label>
      <small id="cache-preset-help">{t("人数仅供参考，可按查询量和可用内存调整。")}</small>
     </div>
     <label>{t("缓存条数")}<Input type="number" min="1" max="1000000" required value={Number.isFinite(d.cache.size)?d.cache.size:''} disabled={pending} onChange={e=>setCacheSize(e.target.valueAsNumber)}/></label>
    </div>
    <div className="grid min-w-0 gap-2">
     <div className="fields">
      <label>{t("普通应答 TTL 上限（秒）")}
       <Input type="number" min={0} max={2147483647} step={1} disabled={pending}
        placeholder={t("跟随上游")} aria-describedby="cache-ttl-help" value={d.cache.client_ttl_max??''}
        onChange={e=>edit({cache:{...d.cache,client_ttl_max:e.target.value===''?null:e.target.valueAsNumber}})}/>
      </label>
      <label>{t("默认重定向 TTL（秒）")}
       <Input type="number" min={0} max={2147483647} step={1} required disabled={pending}
        aria-describedby="cache-ttl-help" value={redirectTTL??''}
        onChange={e=>edit({cache:{...d.cache,redirect_ttl:e.target.value===''?null:e.target.valueAsNumber}})}/>
      </label>
     </div>
     <small id="cache-ttl-help">{t("上限留空时跟随上游。新 TTL 在终端下次向 LynxDNS 查询时生效，0 秒表示应答仅用于本次查询。")}</small>
    </div>
    <div className="actions switches">
     <label className="check"><Checkbox checked={d.cache.enabled} onChange={checked=>edit({cache:{...d.cache,enabled:checked}})}/>{t("启用缓存")}</label>
     <label className="check"><Checkbox checked={d.cache.lazy} onChange={checked=>edit({cache:{...d.cache,lazy:checked}})}/>{t("懒缓存")}</label>
    </div>
    {canConfigure&&<ResolverOptions value={d.protection} pending={pending} edit={protection=>edit({protection})}/>}
    <Notice error={cacheAction.error}/>
   </>;
  }}</ConfigSection>
  {canConfigure&&<FilterClients/>}
  {canConfigure&&<ClientPolicySettings/>}
  {canConfigure&&<AccessSettings/>}
  <EncryptedDNSSettings canConfigure={canConfigure}/>
  {canConfigure&&<AdGuardImportPreview/>}
  <ConfigSection<Log> name={t("日志设置")} group="log" extraActions={pending=>canConfigure&&
   <Confirm label={t('清空查询记录')} description={t('同时删除内存记录和本地查询历史。')} danger disabled={pending||historyAction.pending} action={()=>{
    void historyAction.run(async()=>{
     await request('/queries/history','DELETE');
     queryCache.removeQueries({queryKey:['query-history']});
    },['/queries/history/status'],t('已清空查询记录'));
   }}/>}
  >{(d,edit,pending)=><>
  <fieldset className="fields" disabled={!canConfigure||pending}>
   <label>{t("运行级别")}<SelectField wrapperClassName="w-full" value={d.level} onChange={e=>edit({level:e.target.value})}>
    {['debug','info','warn','error'].map(v=><NativeSelectOption key={v}>{v}</NativeSelectOption>)}
   </SelectField></label>
   <label>{t("查询级别")}<SelectField wrapperClassName="w-full" value={d.query_level} onChange={e=>edit({query_level:e.target.value})}>
    {['off','debug','info'].map(v=><NativeSelectOption key={v}>{v}</NativeSelectOption>)}
   </SelectField></label>
   <label>{t("保留时长（秒，0 为不限）")}<Input type="number" min="0" max="2592000" value={d.retention_seconds} onChange={e=>edit({retention_seconds:e.target.valueAsNumber})}/></label>
   <label>{t("缓存日志间隔（秒）")}<Input type="number" min="0" max="2592000" value={d.cache_log_interval} onChange={e=>edit({cache_log_interval:e.target.valueAsNumber})}/></label>
   <label>{t("单文件大小（MB，重启后生效）")}<Input type="number" min="1" value={d.max_size} onChange={e=>edit({max_size:e.target.valueAsNumber})}/></label>
   <label>{t('查询隐私')}<SelectField wrapperClassName="w-full" value={d.query_privacy||'full'} onChange={e=>edit({query_privacy:e.target.value})}>
    <NativeSelectOption value="full">{t('完整记录')}</NativeSelectOption>
    <NativeSelectOption value="redacted">{t('隐藏查询身份')}</NativeSelectOption>
    <NativeSelectOption value="off">{t('关闭查询记录')}</NativeSelectOption>
   </SelectField></label>
   <label className="check"><Checkbox checked={d.persist_queries??false} onChange={persist_queries=>edit({persist_queries})}/>{t('在本地保留查询历史')}</label>
   <label>{t('查询历史保留时长（秒）')}<Input type="number" required min="0" max="2147483647" value={Number.isNaN(d.query_retention_seconds)?'':d.query_retention_seconds??0} onChange={e=>edit({query_retention_seconds:e.target.valueAsNumber})}/></label>
   {d.persist_queries&&<label>{t('查询归档容量（MiB）')}<Input type="number" min="1" max="1024" step="1" placeholder="64"
    value={d.query_history_size_mb||''} onChange={e=>edit({query_history_size_mb:e.target.value===''?0:e.target.valueAsNumber})}/></label>}
  </fieldset>
  <Notice error={historyAction.error||archive.error}/>
  {archive.data?.unavailable&&<p role="alert">{t('查询归档不可用。请检查存储；清空查询记录后可重建归档。')}</p>}
  {archive.data?.enabled&&<p className="text-sm text-muted-foreground" role="status">{t('已写入 {0} 个归档分段，占用 {1} / {2} MiB',
   archive.data.segments,(archive.data.bytes/1048576).toLocaleString(locale,{maximumFractionDigits:2}),archive.data.limit_bytes/1048576)}</p>}
  {archive.data&&(archive.data.dropped>0||archive.data.write_errors>0||archive.data.read_errors>0)&&<p role="status" className="text-sm">
   {t('本次运行未归档 {0} 条，写入错误 {1} 次，读取错误 {2} 次。',archive.data.dropped,archive.data.write_errors,archive.data.read_errors)}
  </p>}
  </>}</ConfigSection>
  <Section name={t("概览统计")}>
   <Notice error={overview.error}/>
   <p className="text-sm text-muted-foreground">{t("概览指标、折线和排行按此周期统计。数据按小时归档。")}</p>
   {overview.data&&<StatisticsRetention days={overview.data.retention_days} canConfigure={overview.data.can_configure}/>}
  </Section>
  <GeoStorage canConfigure={canConfigure}/>
 </>;
}
