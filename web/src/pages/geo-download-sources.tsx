import {t} from '../locale';
import {useId,useRef,useState} from 'react';
import {ArrowUp,Plus,X} from 'lucide-react';
import {Badge,Button,Card,CardContent,CardHeader,CardTitle,Input,SelectField} from '../ui';
import {NativeSelectOption} from '../components/ui/native-select';

type Target='geosite'|'geoip'|'ad_filter';
const sourcePresets:Record<Target,readonly (readonly [label:string,url:string])[]>={
 geosite:[
  ['Loyalsoldier (GitHub)','https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download/geosite.dat'],
  ['Loyalsoldier (jsdelivr)','https://cdn.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geosite.dat'],
  ['v2fly (GitHub)','https://github.com/v2fly/domain-list-community/releases/latest/download/dlc.dat'],
  ['Loyalsoldier (fastly)','https://fastly.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release/geosite.dat'],
 ],
 geoip:[
  ['Loyalsoldier (GitHub)','https://github.com/Loyalsoldier/geoip/releases/latest/download/geoip.dat'],
  ['Loyalsoldier (jsdelivr)','https://cdn.jsdelivr.net/gh/Loyalsoldier/geoip@release/geoip.dat'],
  ['v2fly (GitHub)','https://github.com/v2fly/geoip/releases/latest/download/geoip.dat'],
  ['Loyalsoldier (fastly)','https://fastly.jsdelivr.net/gh/Loyalsoldier/geoip@release/geoip.dat'],
 ],
 ad_filter:[
  ['AdGuard SDNS Filter','https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt'],
  ['AdGuard SDNS (jsdelivr)','https://cdn.jsdelivr.net/gh/AdguardTeam/AdguardSDNSFilter@master/Filters/filter.txt'],
  [t("EasyList（仅域名规则）"),'https://easylist-downloads.adblockplus.org/easylist.txt'],
  ['Anti-AD','https://anti-ad.net/easylist.txt'],
 ],
};

export function sourcePresetName(target:Target,url:string){return sourcePresets[target].find(([,address])=>address===url)?.[0];}

const customSource='custom';
const sourcePosition=(index:number)=>index===0?t("主下载源"):t("备用源 {0}", index);

export function SourceList({target,name,sources,hasPrimary,pending,change}:{target:Target;name:string;sources:string[];hasPrimary:boolean;pending:boolean;change:(sources:string[],hasPrimary:boolean)=>void}){
 const [choice,setChoice]=useState('');
 const [custom,setCustom]=useState('');
 const [error,setError]=useState('');
 const id=useId();
 const picker=useRef<HTMLSelectElement>(null);
 const presets=sourcePresets[target];
 const isCustom=choice===customSource;
 const candidate=(isCustom?custom:choice).trim();
 function add(){
  if(!candidate||pending)return;
  try{
   if(!/^https?:\/\/[^/?#]+/i.test(candidate)||/[\s\\]/.test(candidate))throw new Error();
   const url=new URL(candidate);
   if(!url.hostname||url.username||url.password)throw new Error();
  }catch{setError(t("请输入有效的 HTTP 或 HTTPS 地址，不含账号密码。"));return}
  if(sources.includes(candidate)){setError(t("该下载源已添加。"));return}
  change(hasPrimary?[...sources,candidate]:[candidate,...sources],true);
  setChoice('');setCustom('');setError('');
  picker.current?.focus({preventScroll:true});
 }
 return <Card role="group" aria-label={name} className="min-w-0 gap-3 py-4">
  <CardHeader><CardTitle><h3>{name}</h3></CardTitle></CardHeader>
  <CardContent className="grid min-w-0 gap-3">
   {sources.length>0?<ol aria-label={t("{0}下载顺序", name)} className="divide-y overflow-hidden rounded-md border">
    {sources.map((url,index)=>{
     const label=sourcePresetName(target,url);
     const primary=index===0&&hasPrimary;
     const position=sourcePosition(index+(hasPrimary?0:1));
     return <li key={`${url}-${index}`} className="flex min-w-0 items-center gap-2 px-3 py-2.5">
      <div className="grid min-w-0 flex-1 gap-1">
       <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
        <Badge variant={primary?'secondary':'outline'}>{position}</Badge>
        {label&&<span className="font-medium">{label}</span>}
       </div>
       <span className="wrap-anywhere text-xs text-muted-foreground">{url}</span>
      </div>
      <div className="flex shrink-0 items-center">
       {!primary&&<Button type="button" variant="ghost" size="icon-sm" disabled={pending} title={t("设为主下载源")} aria-label={t("将{0}设为主下载源", position)} onClick={()=>{
        change([url,...sources.filter((_,i)=>i!==index)],true);picker.current?.focus({preventScroll:true});
       }}><ArrowUp aria-hidden="true"/></Button>}
       <Button type="button" variant="ghost" size="icon-sm" disabled={pending} className="text-muted-foreground hover:text-destructive" title={t("删除{0}", position)} aria-label={t("删除{0}", position)} onClick={()=>{
        change(sources.filter((_,i)=>i!==index),hasPrimary);picker.current?.focus({preventScroll:true});
       }}><X aria-hidden="true"/></Button>
      </div>
     </li>;
    })}
   </ol>:<p className="rounded-md border border-dashed p-3 text-sm text-muted-foreground">{t("未配置下载源，保存后将无法更新此数据。")}</p>}
   {sources.length>0&&!hasPrimary&&<p className="text-sm text-muted-foreground">{t("未配置主下载源，更新前请添加或指定主下载源。")}</p>}
   <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-2">
    <SelectField ref={picker} aria-label={t("{0}选择下载源", name)} wrapperClassName={isCustom?"col-span-full w-full":"w-full"} value={choice} disabled={pending} onChange={e=>{setChoice(e.target.value);setCustom('');setError('')}}>
     <NativeSelectOption value="" disabled>{t("选择下载源")}</NativeSelectOption>
     {presets.map(([label,url])=><NativeSelectOption key={url} value={url} disabled={sources.includes(url)}>{label}{sources.includes(url)?t("（已添加）"):''}</NativeSelectOption>)}
     <NativeSelectOption value={customSource}>{t("自定义地址")}</NativeSelectOption>
    </SelectField>
    {isCustom&&<Input type="text" inputMode="url" autoComplete="off" spellCheck={false} aria-label={t("{0}自定义地址", name)} aria-invalid={error?true:undefined} aria-describedby={error?id:undefined} placeholder="https://" disabled={pending} value={custom} onChange={e=>{setCustom(e.target.value);setError('')}} onKeyDown={e=>{if(e.key==='Enter'){e.preventDefault();add()}}}/>}
    <Button type="button" variant="outline" disabled={pending||!candidate} onClick={add}><Plus aria-hidden="true"/>{t("添加")}</Button>
    {choice&&!isCustom&&<span className="col-span-full wrap-anywhere text-xs text-muted-foreground">{candidate}</span>}
    {error&&<p id={id} role="alert" className="col-span-full text-sm text-destructive">{error}</p>}
   </div>
  </CardContent>
 </Card>;
}
