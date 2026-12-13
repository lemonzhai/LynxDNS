import {locale,t} from '../locale';
import {useRef,useState} from 'react';
import {ChevronRight,Clock,Pencil,Plus,RefreshCw} from 'lucide-react';
import type {components} from '../api-types';
import {request,useAction,useRead,when} from '../api';
import {Button,Checkbox,Confirm,EmptyState,Input,Notice,Progress,Section,SelectField,StatusBadge,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {DrawerBody,DrawerFooter,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetDescription,SheetTitle} from '../components/ui/sheet';
import {Tabs,TabsContent,TabsList,TabsTrigger} from '../components/ui/tabs';
import {SourceList,sourcePresetName} from './geo-download-sources';
import {FilterStatus,InheritedSettings} from './filter-status';
import {SkippedFilterRules} from './custom-filter-rules';

const endpoint='/geo/filter-lists';
const legacyID='builtin-ad-filter';
const adGuardURL='https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt';
const commonBlocklists=[
 {name:'AdGuard DNS filter',url:adGuardURL,description:t("通用广告与跟踪拦截")},
 {name:'1Hosts (Lite)',url:'https://cdn.jsdelivr.net/gh/badmojr/1Hosts@master/Lite/adblock.txt',description:t("拦截广告、跟踪器和恶意域名")},
 {name:'AdGuard DNS Popup Hosts filter',url:'https://adguardteam.github.io/AdGuardSDNSFilter/Filters/adguard_popup_filter.txt',description:t("拦截弹窗广告域名")},
 {name:"HaGeZi's Normal Blocklist",url:'https://cdn.jsdelivr.net/gh/hagezi/dns-blocklists@latest/adblock/multi.txt',description:t("通用广告与跟踪拦截")},
 {name:'OISD Blocklist Small',url:'https://small.oisd.nl/',description:t("拦截广告和跟踪器，兼顾站点可用性")},
 {name:"Steven Black's List",url:'https://raw.githubusercontent.com/StevenBlack/hosts/master/hosts',description:t("Hosts 格式的广告和恶意域名清单")},
];
const intervals=[0,1,3,6,12,24,48,168];
const intervalLabel=(hours:number)=>hours===0?t("自动更新已关闭"):t("每 {0} 小时更新",hours);
type InputData=components['schemas']['FilterListInput'];
type Source=components['schemas']['FilterListSource'];
type Kind=InputData['kind'];
const labels={block:t("DNS 黑名单"),allow:t("DNS 白名单"),threat:t('恶意网站'),adult:t('成人内容')};
const listKinds=['block','allow'] as const;
const categoryKinds=['threat','adult'] as const;
const inputOf=({name,url,kind,enabled}:InputData)=>({name,url,kind,enabled});
const listNumber=new Intl.NumberFormat(locale);
const failureMessages:Record<string,string>={
 dns:t("设备无法解析清单来源的域名。"),
 certificate:t("清单来源的 HTTPS 证书验证失败。"),
 timeout:t("下载清单超时。"),
 redirect:t("清单来源的重定向无效。"),
 connection:t("设备连接清单来源或读取响应失败。"),
 size_limit:t("清单文件超过大小上限。"),
 invalid_list:t("返回的文件没有受支持的 DNS 规则。"),
 list_rule_limit:t("此清单超出单个清单的规则上限。"),
 list_pattern_limit:t("此清单的正则或通配规则超出编译预算。"),
 rule_limit:t("已达到生效订阅的规则上限。"),
 storage_failed:t("无法保存下载的清单。"),
 storage_sync_failed:t("已载入新规则，磁盘目录同步失败。"),
 storage_limit:t("订阅缓存已达到磁盘预算，本次更新未生效。"),
 cache_unavailable:t("无法加载本地清单缓存。"),
};

function SubscriptionStatus({source,progress,paused}:{source:Source;progress?:number|null;paused:boolean}){
 const phase=source.phase==='pending'?t("排队中"):source.phase==='loading'?t("加载中"):t("下载中");
 const [label,tone]=source.updating?[phase,'accent'] as const
  :source.error?[t("更新失败"),'error'] as const
  :source.active?(paused?[t("已暂停"),'warn'] as const:[t("已生效"),'ok'] as const)
  :[source.enabled?t("未载入"):t("已停用"),'neutral'] as const;
 const detail=source.error_detail;
 const capacity=detail?.capacity;
 let failure=failureMessages[detail?.reason??'']??failureMessages[source.error??''];
 if(detail?.http_status)failure=t("清单来源返回 HTTP {0}。",detail.http_status);
 if(capacity)failure=t("此清单需要 {0} 条规则，当前可用 {1} 条。",listNumber.format(capacity.requested_rules),listNumber.format(capacity.available_rules));
 return <div className="min-w-0 space-y-1" role="status">
  <StatusBadge state={tone}>{label}</StatusBadge>
  <SkippedFilterRules count={source.skipped_lines} first={source.first_skipped}/>
  {failure&&<p className="text-xs text-muted-foreground wrap-anywhere whitespace-normal">{failure}</p>}
  {source.active&&(source.updating||(source.error&&source.error!=='storage_sync_failed'))&&<p className="whitespace-normal text-xs text-muted-foreground">{t("沿用上次成功载入的规则")}</p>}
  {progress!==undefined&&<Progress aria-label={t("{0}更新进度",t("广告过滤规则"))} className="geo-download-progress h-1.5" value={progress??undefined}/>}
 </div>;
}

export default function FilterSubscriptions(){
 const [expanded,setExpanded]=useState<string>();
 const [tab,setTab]=useState<typeof listKinds[number]>('block');
 const [draft,setDraft]=useState<(InputData&{id?:string})|null>(null);
 const [addMode,setAddMode]=useState<'template'|'manual'>('manual');
 const [builtinDraft,setBuiltinDraft]=useState<{url:string;backups:string[]}|null>(null);
 const editorTrigger=useRef<HTMLButtonElement>(null);
 const state=useRead<components['schemas']['FilterLists']>(endpoint,query=>{
  if(query.state.data?.builtin?.updating)return 500;
  return query.state.data?.sources.some(source=>source.updating)?1500:5000;
 });
 const action=useAction();
 const builtin=state.data?.builtin;
 const sources=state.data?.sources??[];
 const legacyName=builtin?.url===adGuardURL?'AdGuard DNS filter':t("旧版订阅");
 const rows:Source[]=builtin?[{...builtin,id:legacyID,name:legacyName,kind:'block'},...sources]:sources;
 const busy=sources.some(source=>source.updating);
 const canConfigure=state.data?.can_configure===true;
 const hours=state.data?.update_interval_hours??0;
 const updateOptions=intervals.includes(hours)?intervals:[...intervals,hours].sort((a,b)=>a-b);
 const canRefresh=rows.some(source=>source.kind===tab&&source.enabled&&source.url&&!source.updating);
 const blocklistExists=(url:string)=>rows.some(row=>row.kind===tab&&row.url===url);
 const templates=tab==='block'?commonBlocklists:[];
 const addingTemplate=draft&&!draft.id&&draft.kind==='block';
 const manualFields=draft&&<>
   <label className="grid gap-2">{t("清单名称")}<Input required maxLength={80} value={draft.name} onChange={e=>setDraft({...draft,name:e.target.value})}/></label>
   <label className="grid gap-2">{t("清单地址")}<Input type="url" placeholder="https://" maxLength={2048} required value={draft.url} onChange={e=>setDraft({...draft,url:e.target.value})}/></label>
 </>;

 function open(source?:Source){
  action.clearFeedback();
  setAddMode(!source&&tab!=='allow'?'template':'manual');
  setDraft(source?{...inputOf(source),id:source.id}:{kind:tab,name:'',url:'',enabled:true});
 }
 function run(path:string,method:string,body?:unknown,done=t("已保存")){
  return action.run(()=>request(path,method,body),[endpoint],done);
 }

 function patchConfig(body:unknown,message=t('已保存')){
  return action.run(()=>request('/config','PATCH',body),[endpoint,'/config','/protection/status'],message);
 }

 function restoreFocus(event:Event){
  event.preventDefault();
  editorTrigger.current?.focus();
 }

 function list(kind:Kind){
  const entries=rows.filter(source=>source.kind===kind);
  if(!entries.length)return <EmptyState busy={state.isPending}>{state.isPending?t("正在加载…"):t("尚未添加清单")}</EmptyState>;
  return <div className="min-w-0 rounded-lg border">
   <Table role="table" className="subscription-table" aria-label={labels[kind]}>
    <TableHeader className="sr-only"><TableRow>{[t("启用"),t("名称"),t("状态"),t("规则数"),t("操作")].map(name=><TableHead key={name} scope="col">{name}</TableHead>)}</TableRow></TableHeader>
     <TableBody>{entries.map(source=>{
       const internal=source.id===legacyID;
       const preset=internal&&sourcePresetName('ad_filter',source.url);
       const completed=internal&&builtin?.phase==='completed';
       return <TableRow key={source.id} className="subscription-row">
       <TableCell className="subscription-enabled">{canConfigure?<Checkbox className="subscription-toggle" aria-label={t("启用 {0}",source.name)} checked={source.enabled} disabled={action.pending} onChange={enabled=>void (internal?patchConfig({geo:{ad_filter_enabled:enabled}}):run(endpoint+'/'+source.id,'PUT',{...inputOf(source),enabled}))}/>:source.enabled?t("已启用"):t("已停用")}</TableCell>
       <TableCell className="subscription-title">
         <button type="button" aria-expanded={expanded===source.id} aria-label={t('管理 {0}',source.name)}
           className="grid w-full min-w-0 cursor-pointer gap-0.5 text-left" onClick={()=>setExpanded(expanded===source.id?undefined:source.id)}>
          <span className="truncate font-medium" title={source.name}>{source.name}</span>
          <span className="truncate text-xs text-muted-foreground" title={source.url}>
           {source.updated_at?t('更新于 {0}',when(source.updated_at)):preset||source.url||'—'}
          </span>
          <ChevronRight aria-hidden className="size-4 text-muted-foreground"/>
         </button>
       </TableCell>
       <TableCell className="subscription-state"><SubscriptionStatus source={source} paused={!!state.data?.filter_paused} progress={internal&&(source.updating||completed)?builtin?.percent??null:undefined}/></TableCell>
       <TableCell className="subscription-number text-xs text-muted-foreground tabular-nums">{source.cached_bytes&&source.rule_count===0?'—':t('{0} 条',listNumber.format(source.rule_count))}</TableCell>
       <TableCell className="subscription-actions" hidden={expanded!==source.id}>
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-3 border-t pt-3">
         <div className="min-w-0 flex-[1_1_16rem] whitespace-normal text-xs text-muted-foreground wrap-anywhere">
          {preset&&<div className="font-medium text-foreground">{preset}</div>}{source.url||'—'}
         </div>
         {canConfigure&&<div className="flex flex-wrap items-center gap-2 phone:w-full phone:[&>button]:flex-auto">
         <Button type="button" size="sm" aria-label={t("更新 {0}", source.name)} title={t("更新清单")} disabled={(internal?source.updating||!source.url:busy)||action.pending} onClick={()=>void run(endpoint+'/refresh','POST',{id:source.id},'')}><RefreshCw aria-hidden="true"/>{t("更新")}</Button>
         <Button type="button" size="sm" aria-label={t("编辑 {0}", source.name)} title={t("编辑清单")} disabled={action.pending||internal&&source.updating} onClick={event=>{
          editorTrigger.current=event.currentTarget;
          if(internal){action.clearFeedback();setBuiltinDraft({url:source.url,backups:builtin?.backup_urls??[]});}else open(source);
         }}><Pencil aria-hidden="true"/>{t("编辑")}</Button>
         <Confirm label={t("删除")} description={t("删除后，{0} 中的规则将停止生效。", source.name)} action={()=>void run(`${endpoint}/${source.id}`,'DELETE',undefined,t("已删除"))} danger disabled={action.pending}/>
         </div>}
        </div>
       </TableCell>
     </TableRow>})}</TableBody>
   </Table>
  </div>;
 }
 const categories=categoryKinds.filter(kind=>sources.some(source=>source.kind===kind));
 return <>
  {state.data&&<FilterStatus lists={state.data} disabled={action.pending||state.isError} change={protection=>void patchConfig({advanced:{protection}},state.data?.filter_paused?t('已恢复过滤'):t('已暂停过滤'))}/>}
  <Section name={t("订阅清单")} actions={state.data&&<div className="flex min-w-0 flex-wrap items-center gap-2 text-sm text-muted-foreground">
   <Clock className="size-4 phone:hidden" aria-hidden/>
   <span className="sr-only">{t("过滤清单自动更新")}</span>
   {canConfigure?<SelectField aria-label={t("过滤清单自动更新")} value={hours} disabled={action.pending} onChange={event=>void patchConfig({geo:{ad_filter_update_hours:Number(event.target.value)}})}>
     {updateOptions.map(value=><option key={value} value={value}>{intervalLabel(value)}</option>)}
   </SelectField>:<span>{intervalLabel(hours)}</span>}
  </div>}>
   <Notice error={state.error||(!draft&&!builtinDraft&&action.error)}/>
   <Tabs value={tab} onValueChange={value=>{setExpanded(undefined);setTab(value as typeof tab)}} className="min-w-0 gap-4">
     <div className="flex flex-wrap items-center justify-between gap-3">
       <TabsList className="max-w-full phone:grid phone:grid-cols-2" aria-label={t("过滤清单类型")}>
         {listKinds.map(k=><TabsTrigger key={k} value={k}>{labels[k]}</TabsTrigger>)}
       </TabsList>
       {canConfigure&&<div className="flex flex-wrap gap-2 phone:w-full phone:[&>button]:flex-auto">
         <Button type="button" disabled={busy||action.pending||!canRefresh} onClick={()=>void run(endpoint+'/refresh','POST',{kind:tab},'')}><RefreshCw aria-hidden="true"/>{t("立即更新")}</Button>
         <Button type="button" variant="default" disabled={action.pending} onClick={event=>{editorTrigger.current=event.currentTarget;open()}}><Plus aria-hidden="true"/>{t("添加清单")}</Button>
       </div>}
     </div>
     {listKinds.map(kind=><TabsContent key={kind} value={kind} className="min-w-0">{list(kind)}</TabsContent>)}
   </Tabs>
  </Section>
  <InheritedSettings lists={sources.filter(s=>s.kind==='threat'||s.kind==='adult').length} canConfigure={canConfigure}>
   {categories.map(kind=><section key={kind} className="grid min-w-0 gap-2"><h3 className="font-medium">{labels[kind]}</h3>{list(kind)}</section>)}
  </InheritedSettings>
   <Sheet open={builtinDraft!==null} onOpenChange={open=>{if(!open&&!action.pending)setBuiltinDraft(null)}}>
     {builtinDraft&&<DrawerPanel onCloseAutoFocus={restoreFocus}>
       <DrawerHeader><SheetTitle>{t("编辑 {0}",legacyName)}</SheetTitle><SheetDescription>{t("备用地址只在主地址下载失败时使用，同一份清单只统计一次。")}</SheetDescription></DrawerHeader>
       <form className="flex min-h-0 flex-1 flex-col" onSubmit={async event=>{
         event.preventDefault();
         if(action.pending)return;
         const result=await patchConfig({geo:{ad_filter_url:builtinDraft.url,ad_filter_backup_url:builtinDraft.backups}});
         if(result!==undefined)setBuiltinDraft(null);
       }}>
         <DrawerBody className="space-y-4">
           <SourceList target="ad_filter" name={t("广告过滤规则")} pending={action.pending} sources={[builtinDraft.url,...builtinDraft.backups].filter(Boolean)} hasPrimary={Boolean(builtinDraft.url)} change={(next,hasPrimary)=>setBuiltinDraft({url:hasPrimary?(next[0]??''):'',backups:hasPrimary?next.slice(1):next})}/>
           <Notice error={action.error}/>
         </DrawerBody>
         <DrawerFooter><Button type="button" disabled={action.pending} onClick={()=>setBuiltinDraft(null)}>{t("取消")}</Button><Button type="submit" variant="default" disabled={action.pending}>{t("保存")}</Button></DrawerFooter>
       </form>
     </DrawerPanel>}
   </Sheet>
   <Sheet open={draft!==null} onOpenChange={open=>{if(!open&&!action.pending)setDraft(null)}}>
     {draft&&<DrawerPanel onCloseAutoFocus={restoreFocus}>
       <DrawerHeader><SheetTitle>{draft.id?t("编辑清单"):t("添加清单")}</SheetTitle><SheetDescription>{draft.kind==='allow'?t("白名单优先于自定义过滤和黑名单。"):draft.kind==='block'?t("启用后，命中黑名单的域名会被拦截。"):labels[draft.kind]} {t("支持域名、Hosts 和 Adblock DNS 规则。")}</SheetDescription></DrawerHeader>
       <form className="flex min-h-0 flex-1 flex-col" onSubmit={async event=>{
        event.preventDefault();
        if(action.pending)return;
        const result=await run(draft.id?`${endpoint}/${draft.id}`:endpoint,draft.id?'PUT':'POST',inputOf(draft));
        if(result!==undefined)setDraft(null);
       }}>
         <DrawerBody className="space-y-4">
         {addingTemplate?<Tabs value={addMode} onValueChange={value=>{
           setAddMode(value as typeof addMode);
           action.clearFeedback();
         }}>
           <TabsList aria-label={t("添加方式")}><TabsTrigger value="template" disabled={action.pending}>{t("从模板添加")}</TabsTrigger><TabsTrigger value="manual" disabled={action.pending}>{t("自定义地址")}</TabsTrigger></TabsList>
           <TabsContent value="template">
             <fieldset className="mt-2 grid gap-1" disabled={action.pending}>
               <legend className="mb-2 text-sm font-medium">{t("常用黑名单")}</legend>
               {templates.map(source=>{
                 const exists=blocklistExists(source.url);
                 return <label key={source.url} className="flex items-start gap-3 rounded-md px-2 py-1.5 text-sm hover:bg-muted">
                   <input type="radio" name="filter-template" className="mt-1 accent-primary" disabled={exists} checked={draft.url===source.url&&draft.name===source.name} onChange={()=>setDraft({...draft,name:source.name,url:source.url})} aria-label={source.name}/>
                   <span className="min-w-0">
                     <span className="font-medium">{source.name}</span>
                     {exists&&<span className="ml-2 text-xs text-muted-foreground">{t("已添加")}</span>}
                     <span className="block text-xs text-muted-foreground">{source.description}</span>
                   </span>
                 </label>;
               })}
             </fieldset>
           </TabsContent>
           <TabsContent value="manual" className="mt-2 grid gap-4">{manualFields}</TabsContent>
         </Tabs>:manualFields}
         <label className="flex items-center gap-2"><Checkbox checked={draft.enabled} onChange={enabled=>setDraft({...draft,enabled})}/>{t("启用清单")}</label>
         <Notice error={action.error}/>
         </DrawerBody>
         <DrawerFooter><Button type="button" onClick={()=>setDraft(null)} disabled={action.pending}>{t("取消")}</Button><Button type="submit" variant="default" disabled={action.pending||(addMode==='template'&&(blocklistExists(draft.url)||!templates.some(source=>source.url===draft.url&&source.name===draft.name)))}>{t("保存")}</Button></DrawerFooter>
       </form>
     </DrawerPanel>}
   </Sheet>
 </>;
}
