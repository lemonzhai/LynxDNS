import { useQuery, useQueryClient, type UseQueryOptions } from '@tanstack/react-query';
import { useState } from 'react';
import {consoleBasePath, consoleCSRFToken} from './console-location';
import {t,locale} from './locale';
import {useToast} from './components/toast';
export class APIError extends Error { constructor(public status:number, message:string, public data?:unknown){super(message)} }
export async function request<T>(path:string,method='GET',body?:unknown,signal?:AbortSignal):Promise<T>{
 const timeout=AbortSignal.timeout(20000);
 const base=consoleBasePath();
 const payload=body===undefined?undefined:JSON.stringify(body);
 // uhttpd CGI does not pass custom write headers through to LuCI.
 const proxied=base!==''&&method!=='GET';
 const requestBody=proxied?JSON.stringify({token:consoleCSRFToken(),payload}):payload;
 const response=await fetch(base+'/web/api/v1'+path,{method,headers:{...(!proxied&&method!=='GET'?{'X-LynxDNS-Request':'1'}:{}),...(requestBody===undefined?{}:{'Content-Type':'application/json'})},body:requestBody,signal:signal?AbortSignal.any([signal,timeout]):timeout});
 const result=await response.json().catch(()=>null);
 if (!response.ok || result?.code!==0){
  if(response.status===401 && path!=='/login' && path!=='/session' && path!=='/reauth') window.dispatchEvent(new Event('lynxdns-login-required'));
  throw new APIError(response.status,t(result?.message||`HTTP ${response.status}`),result?.data);
 }
 return result.data as T;
}
export function useRead<T>(path:string,interval:UseQueryOptions<T>['refetchInterval']=false,enabled=true){return useQuery({queryKey:[path],queryFn:()=>request<T>(path),refetchInterval:interval,enabled,retry:false,refetchIntervalInBackground:false,refetchOnWindowFocus:enabled})}
export function useAction(){
 const client=useQueryClient();const [pending,setPending]=useState(false);const [error,setError]=useState('');
 const notify=useToast();
 async function run<T>(fn:()=>Promise<T>, keys:string[]=[], done=t("已保存")){
  setPending(true);
  setError('');
  try{
   const value=await fn();
   await Promise.all(keys.map(key=>client.invalidateQueries({queryKey:[key]})));
   if(done)notify(done);
   return value;
  }catch(cause){
   setError(cause instanceof Error?cause.message:t("操作失败"));
   return undefined;
  }finally{setPending(false)}
 }
 return {pending,error,run,clearFeedback:()=>setError('')};
}
export const when=(date:string|number)=>new Date(date).toLocaleString(locale,{hour12:false});
export const ms=(value:number|null|undefined)=>value==null?'—':`${value.toLocaleString(locale,{maximumFractionDigits:2})} ms`;
export const pct=(value:number|null|undefined)=>value==null?'—':`${value.toFixed(1)}%`;
