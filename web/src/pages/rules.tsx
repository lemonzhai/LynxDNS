import {locale,t} from '../locale';
import {useRef,useState} from 'react';
import {request,useAction,useRead} from '../api';
import {ArrowDown,ArrowUp,Download,Ellipsis,ListFilter,Pencil,Plus,Search,Trash2} from 'lucide-react';
import {AlertDialog,AlertDialogAction,AlertDialogCancel,AlertDialogContent,AlertDialogDescription,AlertDialogFooter,AlertDialogHeader,AlertDialogTitle} from '../components/ui/alert-dialog';
import {DropdownMenu,DropdownMenuContent,DropdownMenuItem,DropdownMenuSeparator,DropdownMenuTrigger} from '../components/ui/dropdown-menu';
import {DrawerBody,DrawerFooter,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetClose,SheetDescription,SheetTitle} from '../components/ui/sheet';
import {Badge,Button,Checkbox,EmptyState,Input,Notice,Section,SelectField,StatusBadge,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {InputGroup,InputGroupAddon,InputGroupInput} from '../components/ui/input-group';
import type {components} from '../api-types';
import {CustomFilterRules} from './custom-filter-rules';
import {RuleImport} from './rule-import';

type Rule=components['schemas']['Rule'];
type Kind=Rule['type'];
const options:Record<Kind,string>={block:t("拦截"),allow:t("放行"),domestic:t("国内 DNS"),remote:t("远程 DNS"),redirect:t("重定向")};
const empty:Rule={id:'',domain:'',type:'block',target:'',enabled:true};

function RuleActions({name,pending,canMoveUp,canMoveDown,edit,remove,move}:{name:string;pending:boolean;canMoveUp:boolean;canMoveDown:boolean;edit:(source:HTMLButtonElement)=>void;remove:(source:HTMLButtonElement)=>void;move:(step:number)=>void}){
 const button=useRef<HTMLButtonElement>(null);
 const openingDialog=useRef(false);
 function open(action:(source:HTMLButtonElement)=>void){
  if(!button.current)return;
  openingDialog.current=true;
  action(button.current);
 }
 return <DropdownMenu>
  <DropdownMenuTrigger asChild><Button ref={button} type="button" variant="ghost" size="icon-sm" aria-label={t("操作 {0}", name)}><Ellipsis aria-hidden="true"/></Button></DropdownMenuTrigger>
  <DropdownMenuContent align="end" onCloseAutoFocus={event=>{if(openingDialog.current){event.preventDefault();openingDialog.current=false}}}>
   <DropdownMenuItem disabled={pending} onSelect={()=>open(edit)}><Pencil aria-hidden="true"/>{t("编辑")}</DropdownMenuItem>
   <DropdownMenuItem disabled={pending||!canMoveUp} onSelect={()=>move(-1)}><ArrowUp aria-hidden="true"/>{t("上移")}</DropdownMenuItem>
   <DropdownMenuItem disabled={pending||!canMoveDown} onSelect={()=>move(1)}><ArrowDown aria-hidden="true"/>{t("下移")}</DropdownMenuItem>
   <DropdownMenuSeparator/>
   <DropdownMenuItem variant="destructive" disabled={pending} onSelect={()=>open(remove)}><Trash2 aria-hidden="true"/>{t("删除")}</DropdownMenuItem>
  </DropdownMenuContent>
 </DropdownMenu>;
}

export default function Rules(){
 const q=useRead<{rules:Rule[]}>('/rules');
 const [draft,setDraft]=useState<Rule>(empty);
 const [filter,setFilter]=useState('');
 const [editor,setEditor]=useState(false);
 const trigger=useRef<HTMLButtonElement>(null);
 const addButton=useRef<HTMLButtonElement>(null);
 const [deleting,setDeleting]=useState<Rule|null>(null);
 const closingAfterDelete=useRef(false);
 function restoreFocus(preferAdd=false){
  (preferAdd||!trigger.current?.isConnected?addButton.current:trigger.current)?.focus();
 }
 const formAction=useAction();
 const domain=useRef<HTMLInputElement>(null);
 const a=useAction();
 const rules=q.data?.rules??[];
 const needle=filter.trim().toLowerCase();
 const visible=rules.map((rule,index)=>({rule,index})).filter(({rule})=>!needle||`${rule.domain} ${rule.target??''}`.toLowerCase().includes(needle));
 function reorder(i:number,j:number){
   if(j<0||j>=rules.length)return;
   const ids=rules.map(r=>r.id);[ids[i],ids[j]]=[ids[j],ids[i]];
   void a.run(()=>request('/rules/order','POST',{rule_ids:ids}),['/rules']);
 }
 function exportRules(){
  void a.run(async()=>{
   const table=await request<components['schemas']['RuleCSVFile']>(`/rules/export?format=csv&lang=${locale}`);
   const downloadURL=URL.createObjectURL(new Blob([table.csv],{type:'text/csv;charset=utf-8'}));
   const link=document.createElement('a');
   link.href=downloadURL;
   link.download='lynxdns-rules.csv';
   document.body.append(link);
   link.click();
   link.remove();
   window.setTimeout(()=>URL.revokeObjectURL(downloadURL),1000);
  },[],t("已导出规则"));
 }
 function edit(rule:Rule,button:HTMLButtonElement){setDraft(rule);formAction.clearFeedback();trigger.current=button;setEditor(true)}
 return <>
   <Section name={t("规则列表")} actions={<div className="actions phone:grid phone:w-full phone:grid-cols-2 phone:items-stretch">
     <InputGroup className="w-52 max-w-full phone:col-span-full phone:w-full"><InputGroupInput type="search" aria-label={t("搜索规则")} placeholder={t("搜索域名或目标")} value={filter} onChange={e=>setFilter(e.target.value)}/><InputGroupAddon><Search aria-hidden="true"/></InputGroupAddon></InputGroup>
     <RuleImport disabled={a.pending}/>
     <Button type="button" disabled={a.pending} onClick={exportRules}><Download aria-hidden="true"/>{t("导出规则")}</Button>
     <CustomFilterRules/>
     <Button ref={addButton} variant="default" onClick={e=>edit(empty,e.currentTarget)}><Plus aria-hidden="true"/>{t("添加规则")}</Button>
   </div>}>
     <Notice error={q.error||a.error}/>
     {visible.length===0?<EmptyState busy={q.isPending} icon={<ListFilter aria-hidden="true"/>}>{q.isPending?t("正在加载…"):needle?t("没有匹配的规则"):t("暂无规则")}</EmptyState>:
       <div className="tableWrap" role="region" aria-label={t("自定义规则表")} tabIndex={0}>
         <Table stackOnMobile className="min-w-[500px]">
           <TableHeader><TableRow>{[t("优先级"),t("域名模式"),t("动作"),t("目标"),t("状态"),t("操作")].map(n=><TableHead key={n} scope="col" className={n===t("操作")?'w-px text-right':undefined}>{n}</TableHead>)}</TableRow></TableHeader>
           <TableBody>{visible.map(({rule:r,index:i})=><TableRow key={r.id} className="phone:relative">
             <TableCell mobileLabel={t("优先级")} className="text-muted-foreground">{i+1}</TableCell>
             <TableCell mobileFullWidth className="mono w-1/3 whitespace-normal phone:order-first phone:font-medium"><div className="phone:mr-11 phone:min-h-6">{r.domain}</div></TableCell>
             <TableCell mobileLabel={t("动作")}><Badge tone={r.type==='block'?'error':r.type==='allow'?'ok':r.type==='redirect'?'accent':undefined}>{options[r.type]}</Badge></TableCell>
             <TableCell mobileLabel={t("目标")} className="mono whitespace-normal wrap-anywhere">{r.target||'—'}
              {r.type==='redirect'&&r.ttl!=null&&<span className="block text-xs text-muted-foreground">{t("TTL {0} 秒",r.ttl)}</span>}
             </TableCell>
             <TableCell mobileLabel={t("状态")}><StatusBadge state={r.enabled===false?'neutral':'ok'}>{r.enabled===false?t("停用"):t("启用")}</StatusBadge></TableCell>
             <TableCell className="text-right phone:absolute phone:top-1 phone:right-1"><RuleActions name={r.domain} pending={a.pending} canMoveUp={i>0} canMoveDown={i<rules.length-1}
              edit={button=>edit(r,button)} move={step=>reorder(i,i+step)} remove={button=>{trigger.current=button;closingAfterDelete.current=false;setDeleting(r)}}/></TableCell>
           </TableRow>)}</TableBody>
         </Table>
       </div>}
   </Section>
   <AlertDialog open={deleting!==null} onOpenChange={open=>{if(!open)setDeleting(null)}}>
    <AlertDialogContent onCloseAutoFocus={event=>{event.preventDefault();restoreFocus(closingAfterDelete.current)}}>
     <AlertDialogHeader><AlertDialogTitle>{t("删除规则")}</AlertDialogTitle><AlertDialogDescription>{t("删除规则")} {deleting?.domain}？</AlertDialogDescription></AlertDialogHeader>
     <AlertDialogFooter><AlertDialogCancel>{t("取消")}</AlertDialogCancel><AlertDialogAction variant="destructive" onClick={()=>{
      if(!deleting)return;
      closingAfterDelete.current=true;
      void a.run(()=>request(`/rules/${encodeURIComponent(deleting.id)}`,'DELETE'),['/rules'],t("已删除"));
     }}>{t("确认删除")}</AlertDialogAction></AlertDialogFooter>
    </AlertDialogContent>
   </AlertDialog>
   <Sheet open={editor} onOpenChange={open=>{if(!formAction.pending)setEditor(open)}}>
     <DrawerPanel showCloseButton={false} onOpenAutoFocus={e=>{e.preventDefault();domain.current?.focus()}} onCloseAutoFocus={e=>{e.preventDefault();restoreFocus()}}>
       <DrawerHeader><SheetTitle>{draft.id?t("编辑规则"):t("添加规则")}</SheetTitle><SheetDescription className="sr-only">{t("设置域名匹配条件和解析动作。")}</SheetDescription></DrawerHeader>
       <form className="flex min-h-0 flex-1 flex-col" onSubmit={e=>{
         e.preventDefault();
         const {id,...data}=draft;
         const payload={...data,target:data.type==='redirect'?data.target:'',ttl:data.type==='redirect'?(data.ttl??null):null};
         void formAction.run(async()=>{await request(id?`/rules/${encodeURIComponent(id)}`:'/rules',id?'PUT':'POST',payload);return true},['/rules'])
           .then(ok=>{if(ok)setEditor(false)});
       }}>
         <DrawerBody className="stack content-start">
          <div className="grid min-w-0 gap-2">
           <label>{t("域名模式")}<Input className="mono" ref={domain} required aria-describedby="custom-rule-domain-help" autoCapitalize="none" spellCheck={false} value={draft.domain} onChange={e=>setDraft({...draft,domain:e.target.value})}/></label>
           <p id="custom-rule-domain-help" className="text-sm text-muted-foreground">{t("{0} 只匹配该域名，{1} 匹配该域名及所有子域名。","example.com",".example.com")}</p>
          </div>
          <label>{t("动作")}<SelectField wrapperClassName="w-full" value={draft.type} onChange={e=>{
           const type=e.target.value as Kind;
           if(type!==draft.type)setDraft({...draft,type,target:'',ttl:null});
          }}>{Object.entries(options).map(([value,name])=><option key={value} value={value}>{name}</option>)}</SelectField></label>
          {draft.type==='allow'&&<p className="text-sm text-muted-foreground">{t("匹配时跳过广告过滤，继续按 DNS 分流策略解析。")}</p>}
          {draft.type==='redirect'&&<>
           <label>{t("目标地址")}<Input className="mono" required value={draft.target} onChange={e=>setDraft({...draft,target:e.target.value})}/></label>
           <div className="grid gap-2">
            <label>{t("重定向 TTL（秒）")}
             <Input type="number" min={0} max={2147483647} step={1} disabled={formAction.pending}
              placeholder={t("继承高级设置")} aria-describedby="rule-ttl-help" value={draft.ttl??''}
              onChange={e=>setDraft({...draft,ttl:e.target.value===''?null:e.target.valueAsNumber})}/>
            </label>
            <small id="rule-ttl-help">{t("留空使用高级设置中的默认重定向 TTL。填 0 表示应答仅用于本次查询。")}</small>
           </div>
          </>}
          <label className="check"><Checkbox aria-label={t("启用")} checked={draft.enabled!==false} onChange={checked=>setDraft({...draft,enabled:checked})}/>{t("启用")}</label>
          <Notice error={formAction.error}/>
         </DrawerBody>
         <DrawerFooter><SheetClose asChild><Button type="button" disabled={formAction.pending}>{t("取消")}</Button></SheetClose><Button variant="default" disabled={formAction.pending}>{draft.id?t("保存"):t("添加")}</Button></DrawerFooter>
       </form>
     </DrawerPanel>
   </Sheet>
 </>;
}
