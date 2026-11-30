import {useState,type ReactNode} from 'react';
import {request,useAction,useRead} from '../api';
import {Button,Notice,Section} from '../ui';

type ConfigFooter={feedback:ReactNode;actions:ReactNode};
type ConfigFields<T>=(draft:T,edit:(patch:Partial<T>)=>void,pending:boolean,footer:ConfigFooter)=>ReactNode;

type EditorProps<T>={group:string;children:ConfigFields<T>};

export function ConfigSection<T>({name,group,children}:{name:string;group:string;children:ConfigFields<T>}){
 return <Section name={name}><ConfigEditor<T> group={group}>{(draft,edit,pending,footer)=><>{children(draft,edit,pending,footer)}{footer.feedback}{footer.actions}</>}</ConfigEditor></Section>;
}

export function ConfigEditor<T>({group,children}:EditorProps<T>){
 const query=useRead<Record<string,T>>('/config');
 return <>
  <Notice error={query.error}/>
  {query.isPending&&<p role="status" className="text-sm text-muted-foreground">正在加载…</p>}
  {query.data&&<ConfigForm<T> key={group} initial={query.data[group]} group={group}>{children}</ConfigForm>}
 </>;
}

function ConfigForm<T>({initial,group,children}:EditorProps<T>&{initial:T}){
 const [patch,setPatch]=useState<Partial<T>>({});
 const a=useAction();
 const draft={...initial,...patch};
 const dirty=Object.keys(patch).length>0;
 const actions=<div className="actions"><Button variant="default" disabled={!dirty||a.pending}>保存</Button><Button type="button" disabled={!dirty||a.pending} onClick={()=>{setPatch({});a.clearFeedback()}}>重置</Button></div>;
 return <form className="stack" onSubmit={e=>{
   e.preventDefault();
   if(!dirty||a.pending)return;
   void a.run(async()=>{await request('/config','PATCH',{[group]:patch});return true},['/config']).then(ok=>{if(ok)setPatch({})});
 }}>
  {children(draft,section=>{setPatch(old=>({...old,...section}));a.clearFeedback()},a.pending,{
   feedback:<Notice error={a.error} status={a.status}/>,actions,
  })}
 </form>;
}
export const lines=(s:string)=>s.split('\n').map(v=>v.trim()).filter(Boolean);
