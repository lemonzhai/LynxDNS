import {t} from '../locale';
import {useState,type ReactNode} from 'react';
import {useQueryClient} from '@tanstack/react-query';
import {request,useAction,useRead} from '../api';
import {Button,Notice,Section} from '../ui';

type ConfigFooter={feedback:ReactNode;actions:ReactNode};
type ConfigFields<T>=(draft:T,edit:(patch:Partial<T>)=>void,pending:boolean,footer:ConfigFooter)=>ReactNode;

type EditorProps<T>={group:string;children:ConfigFields<T>;extraActions?:(pending:boolean)=>ReactNode};

export function ConfigSection<T>({name,group,children,extraActions}:EditorProps<T>&{name:string}){
 return <Section name={name}><ConfigEditor<T> group={group} extraActions={extraActions}>{(draft,edit,pending,footer)=><>{children(draft,edit,pending,footer)}{footer.feedback}{footer.actions}</>}</ConfigEditor></Section>;
}

export function ConfigEditor<T>({group,children,extraActions}:EditorProps<T>){
 const query=useRead<Record<string,T>>('/config');
 return <>
  <Notice error={query.error}/>
  {query.isPending&&<p role="status" className="text-sm text-muted-foreground">{t("正在加载…")}</p>}
  {query.data&&<ConfigForm<T> key={group} initial={query.data[group]} group={group} extraActions={extraActions}>{children}</ConfigForm>}
 </>;
}

function ConfigForm<T>({initial,group,children,extraActions}:EditorProps<T>&{initial:T}){
 const [patch,setPatch]=useState<Partial<T>>({});
 const cache=useQueryClient();
 const a=useAction();
 const draft={...initial,...patch};
 const dirty=Object.keys(patch).length>0;
 const actions=<div className="actions phone:w-full phone:[&>button]:flex-auto">
  <Button variant="default" disabled={!dirty||a.pending}>{t("保存")}</Button>
  <Button type="button" disabled={!dirty||a.pending} onClick={()=>{setPatch({});a.clearFeedback()}}>{t("重置")}</Button>
  {extraActions?.(a.pending)}
 </div>;
 return <form className="stack" onSubmit={e=>{
   e.preventDefault();
   if(!dirty||a.pending)return;
   void a.run(async()=>{
    await request('/config','PATCH',{[group]:patch});
    if(group==='log'){
     cache.removeQueries({queryKey:['query-history']});
     await cache.invalidateQueries({queryKey:['/queries/history/status']});
    }
    return true;
   },group==='advanced'?['/config','/protection/status','/protection/services']:['/config']).then(ok=>{if(ok)setPatch({})});
 }}>
  {children(draft,section=>{setPatch(old=>({...old,...section}));a.clearFeedback()},a.pending,{
   feedback:<Notice error={a.error}/>,actions,
  })}
 </form>;
}
export const lines=(s:string)=>s.split('\n').map(v=>v.trim()).filter(Boolean);
