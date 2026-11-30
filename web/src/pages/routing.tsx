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

type Mode='domestic'|'remote'|'ad_filter';
type Categories=Partial<Record<Mode,string[]>>;
interface Routing{geosite:Categories}
type Options=components['schemas']['RoutingOptions'];
const modes=['domestic','remote','ad_filter'] as const;
const labels={domestic:'国内 DNS',remote:'远程 DNS',ad_filter:'广告过滤'};
const categoryNames:Record<string,string>={
 cn:'中国大陆域名', 'apple-cn':'Apple 中国服务','google-cn':'Google 中国服务','geolocation-!cn':'非中国大陆域名',
 gfw:'GFW 列表','category-ads-all':'通用广告列表','category-ads':'广告域名','tld-cn':'中国域名后缀',
 baidu:'百度',bilibili:'哔哩哔哩',alibaba:'阿里巴巴',taobao:'淘宝',jd:'京东',tencent:'腾讯',netease:'网易',
 google:'Google',github:'GitHub',telegram:'Telegram',youtube:'YouTube',netflix:'Netflix',spotify:'Spotify',
};
const quick:Record<Mode,string[]>={
 domestic:['cn','apple-cn','google-cn','tld-cn','bilibili','baidu','alibaba','taobao','jd','tencent','netease'],
 remote:['geolocation-!cn','google','github','gfw','telegram','youtube','netflix','spotify'],
 ad_filter:['category-ads-all','category-ads'],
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
  <SheetTrigger asChild><Button type="button" variant="outline" size="sm" disabled={pending||!categories.length} aria-label={`添加${labels[mode]} 分类`}><Plus aria-hidden="true"/>添加分类</Button></SheetTrigger>
  <DrawerPanel aria-describedby={undefined}>
   <DrawerHeader>
    <SheetTitle>添加{labels[mode]} 分类</SheetTitle>
    <Input type="search" aria-label="搜索 GeoSite 分类" placeholder="搜索分类名称或代码" value={search} onChange={e=>setSearch(e.target.value)} spellCheck={false}/>
   </DrawerHeader>
   <DrawerBody className="space-y-2" role="region" aria-label="可用分类" tabIndex={0}>
    {results.length>0?<ul className="divide-y rounded-md border">{results.map(tag=>{
     const added=selected.has(tag);
     return <li className="flex min-w-0 items-center justify-between gap-2 p-2.5" key={tag}>
      <div className="min-w-0"><code className="block font-mono text-sm wrap-anywhere">{tag}</code>{categoryName(tag)&&<span className="block text-xs text-muted-foreground">{categoryName(tag)}</span>}</div>
      <Button type="button" size="sm" variant="outline" disabled={pending||added} aria-label={`${added?'已添加':'添加'} ${tag}`} onClick={()=>add(tag)}>{added?'已添加':'添加'}</Button>
     </li>;
    })}</ul>:<p className="p-2 text-sm text-muted-foreground" role="status">没有匹配的分类</p>}
    {term&&matches.length>30&&<p className="text-xs text-muted-foreground">匹配 {matches.length} 项，细化搜索可查看更多。</p>}
   </DrawerBody>
  </DrawerPanel>
 </Sheet>;
}

function TemplatePicker({options,selected,add,pending}:{options:Options|undefined;selected:Categories;add:(geosite:Categories)=>void;pending:boolean}){
 const [open,setOpen]=useState(false);
 const available=new Set(options?.categories);
 const templates:[string,Categories][]=[
  ['默认分流',options?.defaults??{}],
  ['国内常用服务',{domestic:['bilibili','baidu','alibaba','taobao','jd','tencent','netease']}],
  ['海外常用服务',{remote:['google','github','telegram','youtube','netflix','spotify']}],
  ['基础广告过滤',{ad_filter:['category-ads-all']}],
 ];
 return <Sheet open={open} onOpenChange={setOpen}>
  <SheetTrigger asChild><Button type="button" size="sm" disabled={pending||!available.size}><Layers2 aria-hidden="true"/>规则模板</Button></SheetTrigger>
  <DrawerPanel aria-describedby={undefined}>
   <DrawerHeader><SheetTitle>规则模板</SheetTitle></DrawerHeader>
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
      <div className="flex flex-wrap items-center justify-between gap-2"><h3 className="text-sm font-semibold">{title}</h3><Button type="button" size="sm" disabled={!additions||pending} aria-label={`添加${title}模板`} onClick={()=>{add(next);setOpen(false)}}>{additions?`添加 ${additions} 项`:'无可新增项'}</Button></div>
      {modes.filter(mode=>plan[mode]?.length).map(mode=><div className="grid min-w-0 gap-1.5 sm:grid-cols-[5rem_minmax(0,1fr)]" key={mode}>
       <span className="self-center text-xs text-muted-foreground">{labels[mode]}</span>
       <ul className="flex min-w-0 flex-wrap gap-1.5">{plan[mode]?.map(tag=>{
        const loaded=available.has(tag);
        return <li className="min-w-0" key={tag}><StatusBadge state={loaded?'neutral':'warn'} className="max-w-full whitespace-normal wrap-anywhere"><code>{tag}</code>{!loaded&&' · 库中缺失'}</StatusBadge></li>;
       })}</ul>
      </div>)}
     </section>;
    })}
   </DrawerBody>
  </DrawerPanel>
 </Sheet>;
}

function RoutingFields({draft,edit,pending,options,optionsError,feedback,actions}:{draft:Routing;edit:(patch:Partial<Routing>)=>void;pending:boolean;options:Options|undefined;optionsError:unknown;feedback:ReactNode;actions:ReactNode}){
 const geosite=draft.geosite??{};
 const categories=options?.categories??[];
 const available=new Set(categories);
 const domestic=asSet(geosite.domestic);
 const shared=Array.from(asSet(geosite.remote)).filter(tag=>domestic.has(tag)&&available.has(tag));
 const setMode=(mode:Mode,values:string[])=>edit({geosite:{...geosite,[mode]:values}});
 return <>
  <Card className="min-w-0 gap-4">
   <CardHeader className="flex flex-wrap items-center justify-between gap-2">
    <CardTitle><h2>匹配分组</h2></CardTitle>
    <div className="flex flex-wrap gap-2"><Button asChild variant="ghost" size="sm"><Link to="/rules">管理自定义规则</Link></Button><TemplatePicker options={options} selected={geosite} add={value=>edit({geosite:value})} pending={pending}/></div>
   </CardHeader>
   <CardContent className="grid min-w-0 gap-3">
    <Notice error={optionsError}/>
    {options&&!options.geosite_loaded&&<div className="flex flex-wrap items-center gap-2"><StatusBadge state="warn">GeoSite 未加载</StatusBadge><Link to="/geo" className="text-sm underline underline-offset-4">打开 Geo 数据</Link></div>}
    {options?.geosite_loaded&&!categories.length&&<Notice error="当前 GeoSite 没有可用分类"/>}
    <div className="divide-y overflow-hidden rounded-lg border">
     {modes.map(mode=>{
      const values=geosite[mode]??[];
      return <section aria-label={labels[mode]} key={mode} className="grid min-w-0 items-start gap-2 p-3 sm:grid-cols-[7.5rem_minmax(0,1fr)_auto] sm:gap-3">
       <div className="flex flex-wrap items-center gap-1 pt-1"><h3 className="text-sm font-medium">{labels[mode]}</h3>{mode==='ad_filter'&&options?.ad_filter_enabled===false&&<Link to="/advanced" className="text-xs text-muted-foreground underline underline-offset-4">已关闭</Link>}</div>
       {values.length>0?<ul className="flex min-w-0 flex-wrap gap-1.5">
        {values.map((tag,index)=>{
         const missing=options?.geosite_loaded&&!available.has(tag.trim().toLowerCase());
         return <li className="flex min-w-0 max-w-full items-center gap-1 rounded-md border bg-muted/40 py-0.5 pr-0.5 pl-2 text-sm" key={`${tag}:${index}`}>
          <code className="min-w-0 font-mono text-xs wrap-anywhere">{tag}</code>
          {missing&&<StatusBadge state="warn">库中缺失</StatusBadge>}
          <Button type="button" variant="ghost" size="icon-xs" className="shrink-0" aria-label={`移除 ${labels[mode]} ${tag}`} disabled={pending} onClick={()=>setMode(mode,values.filter((_,i)=>i!==index))}><X aria-hidden="true"/></Button>
         </li>;
        })}
       </ul>:<p className="py-1 text-sm text-muted-foreground">未配置分类</p>}
       <div className="justify-self-start sm:justify-self-end"><CategoryPicker mode={mode} categories={categories} values={values} pending={pending} add={tag=>{if(!asSet(values).has(tag))setMode(mode,[...values,tag])}}/></div>
      </section>;
     })}
    </div>
    {shared.length>0&&<Notice status={`两组都包含 ${shared.join('、')}；${options?.protection_mode==='loose'?'国内':'远程'} DNS 优先。`}/>}
    {options?.protection_mode&&options.protection_mode!=='loose'&&<p className="text-sm text-muted-foreground">{options.protection_mode==='strict'?'严格模式：国内和远程分类可用时，未分类的公网域名会被拦截。':'标准模式：国内和远程分类可用时，未分类的公网域名使用远程 DNS。'}</p>}
    <p className="text-sm text-muted-foreground">GeoIP 数据目前不参与 DNS 分流。</p>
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
