import english from './locales/en.json';

export type Locale='zh-CN'|'en';
const key='lynxdns-language';
const catalog:Record<string,string>=english;

function preferredLocale():Locale{
 if(typeof document==='undefined')return 'zh-CN';
 try{
  const saved=localStorage.getItem(key);
  if(saved==='en'||saved==='zh-CN')return saved;
 }catch{/* The cookie also supports consoles with local storage disabled. */}
 return document.cookie.split(';').some(part=>part.trim()===`${key}=en`)?'en':'zh-CN';
}

export const locale=preferredLocale();
if(typeof document!=='undefined')document.documentElement.lang=locale;

export function selectLocale(value:Locale){
 if(value===locale)return;
 try{localStorage.setItem(key,value)}catch{/* Persist with the cookie below. */}
 document.cookie=`${key}=${value}; Max-Age=31536000; Path=/; SameSite=Lax${location.protocol==='https:'?'; Secure':''}`;
 location.reload();
}

export function t(source:string,...values:unknown[]):string{
 const label=locale==='en'?(Object.hasOwn(catalog,source)?catalog[source]:source):source;
 return values.length?label.replace(/\{(\d+)\}/g,(match,i)=>Number(i)<values.length?String(values[Number(i)]):match):label;
}
