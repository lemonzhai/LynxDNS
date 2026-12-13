import {useMemo,useState,type ReactNode} from 'react';
import {ChevronDown,Pause,Play,Settings2,ShieldCheck,ShieldOff} from 'lucide-react';
import {useQueryClient} from '@tanstack/react-query';
import {request,useAction,useRead,when} from '../api';
import type {components} from '../api-types';
import {AlertDialog,AlertDialogAction,AlertDialogCancel,AlertDialogContent,AlertDialogDescription,AlertDialogFooter,AlertDialogHeader,AlertDialogTitle,AlertDialogTrigger} from '../components/ui/alert-dialog';
import {locale,t} from '../locale';
import {Button,Card,CardContent,Checkbox,Confirm,Notice,SelectField} from '../ui';
import {inheritedSettings,resetInherited} from './legacy-policy';

type Schema=components['schemas'];
type Lists=Schema['FilterLists'];
type Usage=NonNullable<Lists['usage']>;
const num=new Intl.NumberFormat(locale);
const mib=new Intl.NumberFormat(locale,{maximumFractionDigits:2});

function SubscriptionUsage({usage:u,legacyCount}:{usage:Usage;legacyCount:number}){
 return <details className="group/usage min-w-0 text-xs text-muted-foreground">
  <summary className="inline-flex min-h-6 cursor-pointer items-center gap-1 hover:text-foreground">
   {t('{0} 条订阅规则',num.format(u.active_rules+legacyCount))}<ChevronDown aria-hidden className="size-3.5 shrink-0 group-open/usage:rotate-180"/>
  </summary>
  <div className="mt-1 grid gap-1.5 wrap-anywhere tabular-nums">
   <span>{t('生效订阅规则 {0} / {1}',num.format(u.active_rules),num.format(u.active_rule_limit))}</span>
   {legacyCount>0&&<span>{t('旧版订阅另有 {0} 条，不占用上述额度。',num.format(legacyCount))}</span>}
   {u.unique_plain_rules!=null&&u.complex_rules!=null&&<span>{t('共享域名键 {0}，其余规则 {1}',num.format(u.unique_plain_rules),num.format(u.complex_rules))}</span>}
   {u.estimated_active_bytes!=null&&<span>{t('索引估算 {0} MiB',mib.format(u.estimated_active_bytes/1048576))}</span>}
   <span>{t('磁盘订阅缓存 {0} MiB',mib.format(u.cached_bytes/1048576))}</span>
   <span>{u.uncounted_cached_lists>0?t('已统计 {0} 条缓存规则，另有 {1} 份旧缓存待统计',num.format(u.cached_rules),num.format(u.uncounted_cached_lists)):t('缓存规则 {0} 条',num.format(u.cached_rules))}</span>
  </div>
 </details>;
}

export function FilterStatus({lists,disabled,change}:{lists:Lists;disabled:boolean;change:(patch:Schema['ProtectionConfig'])=>void}){
 const [duration,setDuration]=useState(5);
 const paused=lists.filter_paused;
 const Icon=paused?ShieldOff:ShieldCheck;
 return <Card className="min-w-0 py-4 phone:py-3"><CardContent className="flex min-w-0 flex-wrap items-start justify-between gap-3 phone:px-3">
  <div className="flex min-w-0 flex-1 items-start gap-3 phone:gap-2">
   <span className={`grid size-10 shrink-0 place-items-center rounded-lg max-[355px]:hidden phone:size-8 ${paused?'bg-amber-500/10 text-amber-700 dark:text-amber-300':'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'}`}><Icon className="size-5" aria-hidden/></span>
   <div className="min-w-0">
    <h2 className="text-sm font-semibold" aria-live="polite">{paused?t('过滤已暂停'):t('过滤已启用')}</h2>
    {paused?<p className="text-xs text-muted-foreground wrap-anywhere">{lists.paused_until?t('自动恢复时间 {0}',when(lists.paused_until*1000)):t('等待手动恢复')}</p>
     :lists.usage&&<SubscriptionUsage usage={lists.usage} legacyCount={lists.builtin?.active?lists.builtin.rule_count:0}/>}
   </div>
  </div>
  {lists.can_configure&&(paused?
   <Button variant="default" disabled={disabled} onClick={()=>change({disabled:false,paused_until:0})}><Play aria-hidden/>{t('恢复过滤')}</Button>:
   <AlertDialog>
    <AlertDialogTrigger asChild><Button disabled={disabled}><Pause aria-hidden/>{t('暂停过滤')}</Button></AlertDialogTrigger>
    <AlertDialogContent>
     <AlertDialogHeader>
      <AlertDialogTitle>{t('暂停过滤')}</AlertDialogTitle>
      <AlertDialogDescription>{t('所有设备的订阅、自定义过滤、服务和家庭策略将暂停。分流、访问控制与手动规则保持生效。')}</AlertDialogDescription>
      <label className="grid gap-2 text-sm">{t('暂停时长')}<SelectField wrapperClassName="w-full" value={duration} onChange={e=>setDuration(Number(e.target.value))}>
       {[5,15,30,60,1440].map(v=><option key={v} value={v}>{t('{0} 分钟',v)}</option>)}<option value="0">{t('直到手动恢复')}</option>
      </SelectField></label>
     </AlertDialogHeader>
     <AlertDialogFooter><AlertDialogCancel>{t('取消')}</AlertDialogCancel>
      <AlertDialogAction disabled={disabled} onClick={()=>change({disabled:duration===0,paused_until:duration?Math.floor(Date.now()/1000)+duration*60:0})}>{t('确认暂停')}</AlertDialogAction>
     </AlertDialogFooter>
    </AlertDialogContent>
   </AlertDialog>)}
 </CardContent></Card>;
}

export function InheritedSettings({children,lists,canConfigure}:{children:ReactNode;lists:number;canConfigure:boolean}){
 const config=useRead<Schema['ConfigView']>('/config',false,canConfigure);
 const cache=useQueryClient();
 const action=useAction();
 const [selected,setSelected]=useState<Set<string>>(new Set());
 const fields=useMemo(()=>canConfigure&&config.data?inheritedSettings(config.data.advanced):[],[config.data,canConfigure]);
 const count=fields.length+lists;
 if(!count)return <Notice error={config.error}/>;
 async function reset(){
  const ok=await action.run(async()=>{
   // A client or group may have been added since the page was opened.
   const latest=await request<Schema['ConfigView']>('/config');
   const advanced=resetInherited(latest.advanced,selected);
   await request('/config','PATCH',{advanced});
   return true;
  },['/config','/protection/status','/geo/filter-lists'],t('已恢复所选设置'));
  if(ok)setSelected(new Set());
  else await cache.invalidateQueries({queryKey:['/config']});
 }
 return <details className="group/legacy min-w-0">
  <summary className="flex min-h-10 cursor-pointer items-center justify-between gap-2 text-sm text-muted-foreground hover:text-foreground">
   <span className="flex items-center gap-2"><Settings2 aria-hidden className="size-4 shrink-0"/>{t('沿用旧版设置 · {0} 项',count)}</span>
   <ChevronDown aria-hidden className="size-4 shrink-0 group-open/legacy:rotate-180"/>
  </summary>
  <div className="mt-2 grid min-w-0 gap-4 rounded-xl border bg-card p-4 text-sm phone:p-3">
   <Notice error={action.error||config.error}/>
   {!!fields.length&&<>
    <p className="text-muted-foreground">{t('勾选要恢复的设置。未勾选的项目、独立订阅和自定义规则保持不变。')}</p>
    <div className="divide-y">{fields.map(field=><label key={field.id} className="flex min-w-0 cursor-pointer items-start gap-3 py-3">
     <Checkbox className="mt-0.5" aria-label={field.name} disabled={action.pending} checked={selected.has(field.id)} onChange={checked=>{
      const next=new Set(selected);
      if(checked)next.add(field.id);else next.delete(field.id);
      setSelected(next);action.clearFeedback();
     }}/>
     <span className="min-w-0 wrap-anywhere">{field.name}<span className="mt-1 block text-xs text-muted-foreground">{field.effect}</span></span>
    </label>)}</div>
    <div className="flex flex-wrap gap-2">
     <Confirm label={t('恢复所选设置')} description={t('将恢复 {0} 项设置。设备将继承策略组或全局设置，可能改变实际拦截结果。',selected.size)}
       disabled={!selected.size||action.pending} action={()=>void reset()}/>
     <Button type="button" disabled={!selected.size||action.pending} onClick={()=>{setSelected(new Set());action.clearFeedback()}}>{t('取消选择')}</Button>
    </div>
   </>}
   {!!lists&&<p className="text-muted-foreground">{t('原有分类订阅仅对启用相应分类的设备生效。启用的清单仍会更新并占用规则容量，可单独停用或删除。')}</p>}
   {children}
  </div>
 </details>;
}
