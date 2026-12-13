import {t} from '../locale';
import {useState,type ReactNode} from 'react';
import {Link} from '@tanstack/react-router';
import {Layers2,Plus,X} from 'lucide-react';
import {useRead} from '../api';
import type {components} from '../api-types';
import {Card,CardContent,CardFooter,CardHeader,CardTitle} from '../components/ui/card';
import {DrawerBody,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetTitle,SheetTrigger} from '../components/ui/sheet';
import {Button,Input,Notice,StatusBadge} from '../ui';
import {ConfigEditor} from './config-form';

type Mode='domestic'|'remote';
type Categories=Partial<Record<Mode,string[]>>;
interface Routing{geosite:Categories}
type Options=components['schemas']['RoutingOptions'];
const modes=['domestic','remote'] as const;
const labels={domestic:t("国内 DNS"),remote:t("远程 DNS")};
const categoryNames:Record<string,string>={
 cn:t("中国大陆域名"), 'apple-cn':t("Apple 中国服务"),'google-cn':t("Google 中国服务"),'geolocation-!cn':t("非中国大陆域名"),
 gfw:t("GFW 列表"),'category-ads-all':t("通用广告列表"),'category-ads':t("广告域名"),'tld-cn':t("中国域名后缀"),
 baidu:t("百度"),bilibili:t("哔哩哔哩"),alibaba:t("阿里巴巴"),taobao:t("淘宝"),jd:t("京东"),tencent:t("腾讯"),netease:t("网易"),
 google:'Google',github:'GitHub',telegram:'Telegram',youtube:'YouTube',netflix:'Netflix',spotify:'Spotify',
};
const quick:Record<Mode,string[]>={
 domestic:['cn','apple-cn','google-cn','tld-cn','bilibili','baidu','alibaba','taobao','jd','tencent','netease'],
 remote:['geolocation-!cn','google','github','gfw','telegram','youtube','netflix','spotify'],
};
const asSet=(values:string[]=[])=>new Set(values.map(value=>value.trim().toLowerCase()));
const categoryName=(tag:string)=>Object.hasOwn(categoryNames,tag)?categoryNames[tag]:undefined;

function CategoryPicker({mode,categories,values,pending,add}:{mode:Mode;categories:string[];values:string[];pending:boolean;add:(tag:string)=>void}){
 const [search,setSearch]=useState('');
 const term=search.trim().toLowerCase();
 const selected=asSet(values);
 const matches=term?categories.filter(tag=>tag.includes(term)||categoryName(tag)?.toLowerCase().includes(term)):
  quick[mode].filter(tag=>categories.includes(tag));
 const results=(term?matches:matches.length?matches:categories).slice(0,30);
 return <Sheet onOpenChange={open=>{if(open)setSearch('')}}>
  <SheetTrigger asChild><Button type="button" variant="outline" size="sm" disabled={pending||!categories.length} aria-label={t("添加{0} 分类", labels[mode])}><Plus aria-hidden="true"/>{t("添加分类")}</Button></SheetTrigger>
  <DrawerPanel aria-describedby={undefined}>
   <DrawerHeader>
    <SheetTitle>{t("添加")}{labels[mode]} {t("分类")}</SheetTitle>
    <Input type="search" aria-label={t("搜索 GeoSite 分类")} placeholder={t("搜索分类名称或代码")} value={search} onChange={e=>setSearch(e.target.value)} spellCheck={false}/>
   </DrawerHeader>
   <DrawerBody className="space-y-2" role="region" aria-label={t("可用分类")} tabIndex={0}>
    {results.length>0?<ul className="divide-y rounded-md border">{results.map(tag=>{
     const added=selected.has(tag);
     return <li className="flex min-w-0 items-center justify-between gap-2 p-2.5" key={tag}>
      <div className="min-w-0"><code className="block font-mono text-sm wrap-anywhere">{tag}</code>{categoryName(tag)&&<span className="block text-xs text-muted-foreground">{categoryName(tag)}</span>}</div>
      <Button type="button" size="sm" variant="outline" disabled={pending||added} aria-label={`${added?t("已添加"):t("添加")} ${tag}`} onClick={()=>add(tag)}>{added?t("已添加"):t("添加")}</Button>
     </li>;
    })}</ul>:<p className="p-2 text-sm text-muted-foreground" role="status">{t("没有匹配的分类")}</p>}
    {term&&matches.length>30&&<p className="text-xs text-muted-foreground">{t("匹配")} {matches.length} {t("项，细化搜索可查看更多。")}</p>}
   </DrawerBody>
  </DrawerPanel>
 </Sheet>;
}

function TemplatePicker({options,selected,add,pending}:{options:Options|undefined;selected:Categories;add:(geosite:Categories)=>void;pending:boolean}){
 const [open,setOpen]=useState(false);
 const available=new Set(options?.categories);
 const templates:[string,Categories][]=[
  [t("默认分流"),{domestic:options?.defaults.domestic,remote:options?.defaults.remote}],
  [t("国内常用服务"),{domestic:['bilibili','baidu','alibaba','taobao','jd','tencent','netease']}],
  [t("海外常用服务"),{remote:['google','github','telegram','youtube','netflix','spotify']}],
 ];
 return <Sheet open={open} onOpenChange={setOpen}>
  <SheetTrigger asChild><Button type="button" size="sm" disabled={pending||!available.size}><Layers2 aria-hidden="true"/>{t("规则模板")}</Button></SheetTrigger>
  <DrawerPanel aria-describedby={undefined}>
   <DrawerHeader><SheetTitle>{t("规则模板")}</SheetTitle></DrawerHeader>
   <DrawerBody className="space-y-3">
    {templates.map(([title,plan])=>{
     const next={...selected};
     let additions=0;
     for(const mode of modes){
      const present=asSet(selected[mode]);
      const missing=plan[mode]?.filter(tag=>available.has(tag)&&!present.has(tag))??[];
      if(missing.length){next[mode]=[...(selected[mode]??[]),...missing];additions+=missing.length}
     }
     return <section aria-label={title} className="grid gap-3 rounded-lg border p-3" key={title}>
      <div className="flex flex-wrap items-center justify-between gap-2"><h3 className="text-sm font-semibold">{title}</h3><Button type="button" size="sm" disabled={!additions||pending} aria-label={t("添加{0}模板", title)} onClick={()=>{add(next);setOpen(false)}}>{additions?t("添加 {0} 项", additions):t("无可新增项")}</Button></div>
      {modes.filter(mode=>plan[mode]?.length).map(mode=><div className="grid min-w-0 gap-1.5 sm:grid-cols-[5rem_minmax(0,1fr)]" key={mode}>
       <span className="self-center text-xs text-muted-foreground">{labels[mode]}</span>
       <ul className="flex min-w-0 flex-wrap gap-1.5">{plan[mode]?.map(tag=>{
        const loaded=available.has(tag);
        return <li className="min-w-0" key={tag}><StatusBadge state={loaded?'neutral':'warn'} className="max-w-full whitespace-normal wrap-anywhere"><code>{tag}</code>{!loaded&&` ${t("· 库中缺失")}`}</StatusBadge></li>;
       })}</ul>
      </div>)}
     </section>;
    })}
   </DrawerBody>
  </DrawerPanel>
 </Sheet>;
}

function RoutingFields({draft,edit,pending,options,optionsError,feedback,actions}:{draft:Routing;edit:(patch:Partial<Routing>)=>void;pending:boolean;options:Options|undefined;optionsError:unknown;feedback:ReactNode;actions:ReactNode}){
 const geosite:Categories={domestic:draft.geosite?.domestic??[],remote:draft.geosite?.remote??[]};
 const categories=options?.categories??[];
 const available=new Set(categories);
 const domestic=asSet(geosite.domestic);
 const shared=Array.from(asSet(geosite.remote)).filter(tag=>domestic.has(tag)&&available.has(tag));
 const setMode=(mode:Mode,values:string[])=>edit({geosite:{...geosite,[mode]:values}});
 return <>
  <Card className="min-w-0 gap-4">
   <CardHeader className="flex flex-wrap items-center justify-between gap-2">
    <CardTitle><h2>{t("匹配分组")}</h2></CardTitle>
    <div className="flex flex-wrap gap-2"><Button asChild variant="ghost" size="sm"><Link to="/rules">{t("管理自定义规则")}</Link></Button><TemplatePicker options={options} selected={geosite} add={value=>edit({geosite:value})} pending={pending}/></div>
   </CardHeader>
   <CardContent className="grid min-w-0 gap-3">
    <Notice error={optionsError}/>
    {options&&!options.geosite_loaded&&<div className="flex flex-wrap items-center gap-2"><StatusBadge state="warn">{t("GeoSite 未加载")}</StatusBadge><Link to="/geo" className="text-sm underline underline-offset-4">{t("打开 Geo 数据")}</Link></div>}
    {options?.geosite_loaded&&!categories.length&&<Notice error={t("当前 GeoSite 没有可用分类")}/>}
    <div className="divide-y overflow-hidden rounded-lg border">
     {modes.map(mode=>{
      const values=geosite[mode]??[];
      return <section aria-label={labels[mode]} key={mode} className="grid min-w-0 items-start gap-2 p-3 sm:grid-cols-[7.5rem_minmax(0,1fr)_auto] sm:gap-3">
       <h3 className="pt-1 text-sm font-medium">{labels[mode]}</h3>
       {values.length>0?<ul className="flex min-w-0 flex-wrap gap-1.5">
        {values.map((tag,index)=>{
         const missing=options?.geosite_loaded&&!available.has(tag.trim().toLowerCase());
         return <li className="flex min-w-0 max-w-full items-center gap-1 rounded-md border bg-muted/40 py-0.5 pr-0.5 pl-2 text-sm" key={`${tag}:${index}`}>
          <code className="min-w-0 font-mono text-xs wrap-anywhere">{tag}</code>
          {missing&&<StatusBadge state="warn">{t("库中缺失")}</StatusBadge>}
          <Button type="button" variant="ghost" size="icon-xs" className="shrink-0" aria-label={t("移除 {0} {1}", labels[mode], tag)} disabled={pending} onClick={()=>setMode(mode,values.filter((_,i)=>i!==index))}><X aria-hidden="true"/></Button>
         </li>;
        })}
       </ul>:<p className="py-1 text-sm text-muted-foreground">{t("未配置分类")}</p>}
       <div className="justify-self-start sm:justify-self-end"><CategoryPicker mode={mode} categories={categories} values={values} pending={pending} add={tag=>{if(!asSet(values).has(tag))setMode(mode,[...values,tag])}}/></div>
      </section>;
     })}
    </div>
    {shared.length>0&&<Notice status={t("两组都包含 {0}；{1} DNS 优先。", shared.join('、'), options?.protection_mode==='loose'?t('国内'):t('远程'))}/>}
    {options?.protection_mode&&options.protection_mode!=='loose'&&<p className="text-sm text-muted-foreground">{options.protection_mode==='strict'?t("严格模式：国内和远程分类可用时，未分类的公网域名会被拦截。"):t("标准模式：国内和远程分类可用时，未分类的公网域名使用远程 DNS。")}</p>}
    <p className="text-sm text-muted-foreground">{t("GeoIP 数据目前不参与 DNS 分流。")}</p>
    {feedback}
   </CardContent>
   <CardFooter className="justify-end border-t">{actions}</CardFooter>
  </Card>
 </>;
}

export default function RoutingPage(){
 const options=useRead<Options>('/routing/options');
 return <div className="mx-auto grid w-full max-w-6xl min-w-0 gap-4">
  <ConfigEditor<Routing> group="routing">
   {(draft,edit,pending,footer)=><RoutingFields draft={draft} edit={edit} pending={pending} options={options.data} optionsError={options.error} {...footer}/>}
  </ConfigEditor>
 </div>;
}
