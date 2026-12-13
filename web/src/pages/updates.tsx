import {t} from '../locale';
import type {components} from '../api-types';
import {useState} from 'react';
import {request,useAction,useRead,when} from '../api';
import {Button,Confirm,EmptyState,Input,Notice,Progress,Section,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';



type Job=components['schemas']['UpdateJob'];type UpdateStatus=components['schemas']['UpdateStatus'];type ReleaseOffer=components['schemas']['ReleaseOffer'];
const phases:Record<string,string>={queued:t("等待执行"),downloading:t("下载并验签"),validating:t("预检配置"),backing_up:t("备份旧版本"),switching:t("切换并重启"),checking:t("健康检查"),restoring:t("正在回滚"),success:t("完成"),failed:t("失败"),rolled_back:t("旧版本已恢复"),recovery_failed:t("回滚未成功")};
const active=(phase?:string)=>!!phase&&!['success','failed','rolled_back','recovery_failed'].includes(phase);
export default function Updates(){
 const info=useRead<UpdateStatus>('/updates',2000);const history=useRead<Job[]>('/updates/history',4000);const [offer,setOffer]=useState<ReleaseOffer|null>(null);const [pass,setPass]=useState('');const [intent,setIntent]=useState<'update'|'rollback'|null>(null);const [localJob,setLocalJob]=useState<Job|null>(null);const a=useAction();const last=info.data?.latest??localJob;const busy=active(last?.phase);
 function start(action:'update'|'rollback'){setIntent(null);void a.run(async()=>{await request('/reauth','POST',{password:pass});setPass('');return request<Job>('/updates/jobs','POST',{action,version:action==='update'?offer?.release.version??'':'',build:action==='update'?offer?.release.build??'':''})},['/updates','/updates/history'],'').then(j=>{if(j){setOffer(null);setLocalJob(j)}})}
 return <><Section name={t("版本管理")} actions={<Button type="button" disabled={!info.data?.enabled||a.pending||busy} onClick={()=>{setOffer(null);void a.run(()=>request<ReleaseOffer>('/updates/check','POST'),[],'').then(r=>{if(r)setOffer(r)})}}>{t("检查更新")}</Button>}><div className="stack"><dl className="facts"><div><dt>{t("当前版本")}</dt><dd>{info.data?.current??'—'}</dd></div><div><dt>{t("平台")}</dt><dd>{info.data?.platform??'—'}</dd></div></dl>{info.data?.reason&&<Notice status={info.data.reason}/>}<Notice error={a.error||(!busy?info.error:null)}/>{busy&&info.error&&<Notice status={t("控制台正在重连，重启不会终止更新。")}/>}{offer&&<><div>{offer.available?t("可用版本：{0} · {1} MB", offer.release.version, (offer.release.size/1048576).toFixed(1)):t("当前没有可用升级")}</div>{offer.available&&offer.release.notes&&<p className="whitespace-pre-wrap wrap-anywhere">{offer.release.notes}</p>}</>}<div className="actions">{offer?.available&&<Confirm label={t("更新内核")} description={t("更新到 {0}。重启期间 DNS 可能短暂中断。", offer.release.version)} disabled={busy||a.pending} action={()=>setIntent('update')}/>}<Confirm label={t("回滚内核")} description={t("回滚到设备保留的旧版本。重启期间 DNS 可能短暂中断。")} disabled={!info.data?.rollback||busy||a.pending} danger action={()=>setIntent('rollback')}/></div>{intent&&<form className="inlineField reauthForm" onSubmit={e=>{e.preventDefault();start(intent)}}><Input aria-label={t("重新验证管理员密码")} type="password" autoComplete="current-password" required value={pass} onChange={e=>setPass(e.target.value)}/><Button variant="default" disabled={a.pending}>{intent==='update'?t("验证并更新"):t("验证并回滚")}</Button><Button type="button" onClick={()=>{setIntent(null);setPass('')}}>{t("取消")}</Button></form>}{last&&<div className="stack" role="status"><span>{t("任务：")}{phases[last.phase]??last.phase}{last.version?` · ${last.version}`:''}</span>{busy&&<Progress aria-label={last.phase==='downloading'?t("内核下载进度"):t("内核更新阶段")} max={last.phase==='downloading'&&last.total_bytes?last.total_bytes:undefined} value={last.phase==='downloading'&&last.total_bytes?last.downloaded_bytes??0:undefined}/>}{last.message&&<span className="wrap-anywhere">{last.message}</span>}{last.phase==='recovery_failed'&&<span>{t("请通过 LuCI 或本机终端恢复服务。")}</span>}</div>}</div></Section>
  <Section name={t("升级记录")}>
   <Notice error={history.error&&!busy?history.error:null}/>
   {history.data?.length?<div className="tableWrap">
    <Table stackOnMobile>
     <TableHeader><TableRow>{[t("时间"),t("操作"),t("版本"),t("状态")].map(label=><TableHead key={label} scope="col">{label}</TableHead>)}</TableRow></TableHeader>
     <TableBody>{history.data.map(j=><TableRow key={j.id}>
      <TableCell mobileLabel={t("时间")}>{when(j.updated)}</TableCell>
      <TableCell mobileLabel={t("操作")}>{j.action==='update'?t("更新"):t("回滚")}</TableCell>
      <TableCell mobileLabel={t("版本")}>{j.version||'—'}</TableCell>
      <TableCell mobileLabel={t("状态")}>{phases[j.phase]??j.phase}</TableCell>
     </TableRow>)}</TableBody>
    </Table>
   </div>:<EmptyState>{t("暂无升级记录")}</EmptyState>}
  </Section>
 </>;
}
