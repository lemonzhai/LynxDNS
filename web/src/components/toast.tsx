import {createContext,useCallback,useContext,useEffect,useRef,useState,type ReactNode} from 'react';
import {CheckCircle2,X} from 'lucide-react';
import {t} from '../locale';

const ToastContext=createContext<(message:string)=>void>(()=>{});

function ToastItem({id,message,dismiss}:{id:number;message:string;dismiss:(id:number)=>void}){
 const [focused,setFocused]=useState(false);
 useEffect(()=>{
  if(focused)return;
  const timeout=window.setTimeout(()=>dismiss(id),4000);
  return ()=>window.clearTimeout(timeout);
 },[dismiss,focused,id]);
 return <li className="flex animate-in items-center gap-3 rounded-lg border bg-popover px-4 py-3 text-sm text-popover-foreground shadow-lg fade-in-0 slide-in-from-bottom-2 motion-reduce:animate-none">
  <CheckCircle2 className="size-4 shrink-0 text-emerald-600 dark:text-emerald-400" aria-hidden="true"/>
  <span role="status" className="min-w-0 flex-1 wrap-anywhere font-medium">{message}</span>
  <button type="button" aria-label={t("关闭提示")} className="pointer-events-auto grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring phone:size-11" onFocus={()=>setFocused(true)} onBlur={()=>setFocused(false)} onClick={()=>dismiss(id)}>
   <X aria-hidden="true" className="size-4"/>
  </button>
 </li>;
}

export function ToastProvider({children}:{children:ReactNode}){
 const serial=useRef(0);
 const [messages,setMessages]=useState<{id:number;message:string}[]>([]);
 const notify=useCallback((message:string)=>{
  const id=++serial.current;
  setMessages(items=>[...items.slice(-2),{id,message}]);
 },[]);
 const dismiss=useCallback((id:number)=>setMessages(items=>items.filter(item=>item.id!==id)),[]);

 return <ToastContext.Provider value={notify}>
  {children}
  <div role="region" aria-label={t("操作提示")} className="pointer-events-none fixed right-0 bottom-0 z-[60] w-full max-w-sm">
   <ul className="m-0 flex list-none flex-col gap-2 p-4 pr-[max(1rem,env(safe-area-inset-right))] pb-[max(1rem,env(safe-area-inset-bottom))] pl-[max(1rem,env(safe-area-inset-left))]">
    {messages.map(({id,message})=><ToastItem key={id} id={id} message={message} dismiss={dismiss}/>)}
   </ul>
  </div>
 </ToastContext.Provider>;
}

export function useToast(){return useContext(ToastContext)}
