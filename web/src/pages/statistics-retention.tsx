import {t} from '../locale';
import {useState} from 'react';
import {request,useAction} from '../api';
import {Button,Confirm,Input,Notice,SelectField} from '../ui';

const presets={'1':t("24 小时"),'7':t("7 天"),'30':t("30 天"),'90':t("90 天")};

export function StatisticsRetention({days,canConfigure}:{days:number;canConfigure:boolean}){
 const [draft,setDraft]=useState<{preset:string;customDays:string}|null>(null);
 const action=useAction();
 const current=presets[String(days) as keyof typeof presets]??t("{0} 天", days);
 const preset=draft?.preset??(Object.hasOwn(presets,days)?String(days):'');
 const customDays=draft?.customDays??String(days);
 const selected=Number(preset||customDays);
 const valid=Number.isInteger(selected)&&selected>=1&&selected<=90;
 if(!canConfigure)return <span>{t("统计保留")} {current}</span>;

 return <form className="stack" onSubmit={async event=>{
   event.preventDefault();
   if(action.pending||!valid||selected===days)return;
   const result=await action.run(()=>request<null>('/overview/retention','PATCH',{retention_days:selected}),['/overview']);
   if(result!==undefined)setDraft(null);
 }}>
   <div className="fields">
     <div className="grid min-w-0 gap-2">
       <label htmlFor="statistics-retention-period">{t("保留周期")}</label>
       <SelectField id="statistics-retention-period" wrapperClassName="w-full" value={preset} onChange={event=>{setDraft({preset:event.target.value,customDays});action.clearFeedback()}} disabled={action.pending}>
         {Object.entries(presets).map(([value,label])=><option key={value} value={value}>{label}</option>)}
         <option value="">{t("自定义")}</option>
       </SelectField>
     </div>
     {!preset&&<label>{t("保留天数")}<Input type="number" min={1} max={90} step={1} required value={customDays} onChange={event=>{setDraft({preset,customDays:event.target.value});action.clearFeedback()}} disabled={action.pending}/></label>}
   </div>
   {valid&&selected<days&&<p className="text-sm text-muted-foreground">{t("保存后会清理超出新周期的统计数据。")}</p>}
   <Notice error={action.error}/>
   <div className="actions">
     <Button type="submit" variant="default" disabled={action.pending||!valid||selected===days}>{t("保存")}</Button>
     <Button type="button" disabled={action.pending||!draft} onClick={()=>{setDraft(null);action.clearFeedback()}}>{t("重置")}</Button>
     <Confirm label={t("清空统计")} description={t("清空概览中的计数、趋势和排行，之后的 DNS 查询将重新统计。")}
       action={()=>void action.run(()=>request<null>('/overview/statistics','DELETE'),['/overview','/metrics?range=5m','/metrics?range=15m','/metrics?range=1h'],t("已清空统计"))}
       danger disabled={action.pending}/>
   </div>
 </form>;
}
