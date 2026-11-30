import {useRef,useState} from 'react';
import {request,useAction,useRead} from '../api';
import {ArrowDown,ArrowUp,Ellipsis,ListFilter,Pencil,Plus,Search,Trash2} from 'lucide-react';
import {AlertDialog,AlertDialogAction,AlertDialogCancel,AlertDialogContent,AlertDialogDescription,AlertDialogFooter,AlertDialogHeader,AlertDialogTitle} from '../components/ui/alert-dialog';
import {DropdownMenu,DropdownMenuContent,DropdownMenuItem,DropdownMenuSeparator,DropdownMenuTrigger} from '../components/ui/dropdown-menu';
import {DrawerBody,DrawerFooter,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetClose,SheetDescription,SheetTitle} from '../components/ui/sheet';
import {Badge,Button,Checkbox,EmptyState,Input,Notice,Section,SelectField,StatusBadge,Table,TableBody,TableCell,TableHead,TableHeader,TableRow} from '../ui';
import {InputGroup,InputGroupAddon,InputGroupInput} from '../components/ui/input-group';

type Kind='block'|'domestic'|'remote'|'redirect';
type Rule={id:string;type:Kind;domain:string;target:string;enabled:boolean|null};
const options:Record<Kind,string>={block:'拦截',domestic:'国内 DNS',remote:'远程 DNS',redirect:'重定向'};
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
  <DropdownMenuTrigger asChild><Button ref={button} type="button" variant="ghost" size="icon-sm" aria-label={`操作 ${name}`}><Ellipsis aria-hidden="true"/></Button></DropdownMenuTrigger>
  <DropdownMenuContent align="end" onCloseAutoFocus={event=>{if(openingDialog.current){event.preventDefault();openingDialog.current=false}}}>
   <DropdownMenuItem disabled={pending} onSelect={()=>open(edit)}><Pencil aria-hidden="true"/>编辑</DropdownMenuItem>
   <DropdownMenuItem disabled={pending||!canMoveUp} onSelect={()=>move(-1)}><ArrowUp aria-hidden="true"/>上移</DropdownMenuItem>
   <DropdownMenuItem disabled={pending||!canMoveDown} onSelect={()=>move(1)}><ArrowDown aria-hidden="true"/>下移</DropdownMenuItem>
   <DropdownMenuSeparator/>
   <DropdownMenuItem variant="destructive" disabled={pending} onSelect={()=>open(remove)}><Trash2 aria-hidden="true"/>删除</DropdownMenuItem>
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
 function edit(rule:Rule,button:HTMLButtonElement){setDraft(rule);formAction.clearFeedback();trigger.current=button;setEditor(true)}
 return <>
   <Section name="规则列表" actions={<div className="actions">
     <InputGroup className="w-52 max-w-full"><InputGroupInput type="search" aria-label="搜索规则" placeholder="搜索域名或目标" value={filter} onChange={e=>setFilter(e.target.value)}/><InputGroupAddon><Search aria-hidden="true"/></InputGroupAddon></InputGroup>
     <Button ref={addButton} variant="default" onClick={e=>edit(empty,e.currentTarget)}><Plus aria-hidden="true"/>添加规则</Button>
   </div>}>
     <Notice error={q.error||a.error} status={a.status}/>
     {visible.length===0?<EmptyState busy={q.isPending} icon={<ListFilter aria-hidden="true"/>}>{q.isPending?'正在加载…':needle?'没有匹配的规则':'暂无规则'}</EmptyState>:
       <div className="tableWrap" role="region" aria-label="自定义规则表" tabIndex={0}>
         <Table className="min-w-[500px]">
           <TableHeader><TableRow>{['优先级','域名模式','动作','目标','状态','操作'].map(n=><TableHead key={n} scope="col" className={n==='操作'?'w-px text-right':undefined}>{n}</TableHead>)}</TableRow></TableHeader>
           <TableBody>{visible.map(({rule:r,index:i})=><TableRow key={r.id}>
             <TableCell className="text-muted-foreground">{i+1}</TableCell><TableCell className="mono w-1/3 whitespace-normal">{r.domain}</TableCell>
             <TableCell><Badge tone={r.type==='block'?'error':r.type==='redirect'?'accent':undefined}>{options[r.type]}</Badge></TableCell>
             <TableCell className="mono whitespace-normal wrap-anywhere">{r.target||'—'}</TableCell>
             <TableCell><StatusBadge state={r.enabled===false?'neutral':'ok'}>{r.enabled===false?'停用':'启用'}</StatusBadge></TableCell>
             <TableCell className="text-right"><RuleActions name={r.domain} pending={a.pending} canMoveUp={i>0} canMoveDown={i<rules.length-1}
              edit={button=>edit(r,button)} move={step=>reorder(i,i+step)} remove={button=>{trigger.current=button;closingAfterDelete.current=false;setDeleting(r)}}/></TableCell>
           </TableRow>)}</TableBody>
         </Table>
       </div>}
   </Section>
   <AlertDialog open={deleting!==null} onOpenChange={open=>{if(!open)setDeleting(null)}}>
    <AlertDialogContent onCloseAutoFocus={event=>{event.preventDefault();restoreFocus(closingAfterDelete.current)}}>
     <AlertDialogHeader><AlertDialogTitle>删除规则</AlertDialogTitle><AlertDialogDescription>删除规则 {deleting?.domain}？</AlertDialogDescription></AlertDialogHeader>
     <AlertDialogFooter><AlertDialogCancel>取消</AlertDialogCancel><AlertDialogAction variant="destructive" onClick={()=>{
      if(!deleting)return;
      closingAfterDelete.current=true;
      void a.run(()=>request(`/rules/${encodeURIComponent(deleting.id)}`,'DELETE'),['/rules'],'已删除');
     }}>确认删除</AlertDialogAction></AlertDialogFooter>
    </AlertDialogContent>
   </AlertDialog>
   <Sheet open={editor} onOpenChange={open=>{if(!formAction.pending)setEditor(open)}}>
     <DrawerPanel showCloseButton={false} onOpenAutoFocus={e=>{e.preventDefault();domain.current?.focus()}} onCloseAutoFocus={e=>{e.preventDefault();restoreFocus()}}>
       <DrawerHeader><SheetTitle>{draft.id?'编辑规则':'添加规则'}</SheetTitle><SheetDescription className="sr-only">设置域名匹配条件和解析动作。</SheetDescription></DrawerHeader>
       <form className="flex min-h-0 flex-1 flex-col" onSubmit={e=>{
         e.preventDefault();
         const {id,...data}=draft;
         void formAction.run(async()=>{await request(id?`/rules/${encodeURIComponent(id)}`:'/rules',id?'PUT':'POST',{...data,target:draft.type==='redirect'?data.target:''});return true},['/rules'],'')
           .then(ok=>{if(ok)setEditor(false)});
       }}>
         <DrawerBody className="stack content-start">
          <label>域名模式<Input className="mono" ref={domain} required value={draft.domain} onChange={e=>setDraft({...draft,domain:e.target.value})}/></label>
          <label>动作<SelectField wrapperClassName="w-full" value={draft.type} onChange={e=>setDraft({...draft,type:e.target.value as Kind})}>{Object.entries(options).map(([value,name])=><option key={value} value={value}>{name}</option>)}</SelectField></label>
          {draft.type==='redirect'&&<label>目标地址<Input className="mono" required value={draft.target} onChange={e=>setDraft({...draft,target:e.target.value})}/></label>}
          <label className="check"><Checkbox aria-label="启用" checked={draft.enabled!==false} onChange={checked=>setDraft({...draft,enabled:checked})}/>启用</label>
          <Notice error={formAction.error}/>
         </DrawerBody>
         <DrawerFooter><SheetClose asChild><Button type="button" disabled={formAction.pending}>取消</Button></SheetClose><Button variant="default" disabled={formAction.pending}>{draft.id?'保存':'添加'}</Button></DrawerFooter>
       </form>
     </DrawerPanel>
   </Sheet>
 </>;
}
