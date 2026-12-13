import {useState} from 'react';
import type {components} from '../api-types';
import {useRead} from '../api';
import {t} from '../locale';
import {Button,Checkbox,Input,Notice,SelectField} from '../ui';

type Policy=components['schemas']['ClientPolicy'];
type Services=components['schemas']['ServicePolicy'];
type Service=components['schemas']['FilterService'];
type Week=components['schemas']['WeeklySchedule'];
type Window=components['schemas']['WeeklyWindow'];

const weekDays=[t('周日'),t('周一'),t('周二'),t('周三'),t('周四'),t('周五'),t('周六')];
const categories:Record<string,string>={
 ai:'AI',cdn:'CDN',dating:t('交友'),gambling:t('博彩'),gaming:t('游戏'),hosting:t('文件与图片'),
 messenger:t('即时通讯'),privacy:t('隐私服务'),shopping:t('购物'),social_network:t('社交网络'),
 software:t('软件'),streaming:t('影音'),
};
const localNames:Record<string,string>={
 icloud_private_relay:t('iCloud 专用代理'),bilibili:t('哔哩哔哩'),wechat:t('微信'),iqiyi:t('爱奇艺'),
 weibo:t('微博'),zhihu:t('知乎'),douban:t('豆瓣'),xiaohongshu:t('小红书'),coolapk:t('酷安'),
 qwen:t('通义千问'),qq:'QQ',
};
const providers:Record<string,string>={google:'Google',bing:'Bing',duckduckgo:'DuckDuckGo',ecosia:'Ecosia',pixabay:'Pixabay',yandex:'Yandex',youtube:'YouTube'};
function toggle<T>(items:T[],id:T,on:boolean){return on?[...items,id]:items.filter(item=>item!==id)}
function newWindow():Window{return {days:[1,2,3,4,5],start:'08:00',end:'18:00'}}

export function Schedule({value={},edit,disabled,label}:{value?:Week;edit:(v:Week)=>void;disabled:boolean;label:string}){
 const mode=value.mode||'always';
 const windows=value.windows??[];
 return <fieldset className="stack" disabled={disabled}>
  <legend className="mb-2 text-sm font-medium">{label}</legend>
  <div className="fields">
   <label>{t('生效时段')}<SelectField wrapperClassName="w-full" value={mode} onChange={e=>{
    const m=e.target.value as Week['mode'];
    edit({...value,mode:m,windows:m==='always'?[]:windows.length?windows:[newWindow()]});
   }}>
    <option value="always">{t('全天生效')}</option><option value="only">{t('仅在以下时段生效')}</option><option value="except">{t('在以下时段暂停')}</option>
   </SelectField></label>
   {mode!=='always'&&<label>{t('时区')}<Input placeholder={t('使用设备时区')} value={value.time_zone??''} onChange={e=>edit({...value,time_zone:e.target.value})}/></label>}
  </div>
  {mode!=='always'&&<>
   <p className="text-xs text-muted-foreground">{t('时区可填 Asia/Shanghai。结束时间早于开始时间时跨至次日，星期按开始日计算。')}</p>
   {windows.map((window,index)=>{
    const update=(patch:Partial<Window>)=>edit({...value,windows:windows.map((v,i)=>i===index?{...v,...patch}:v)});
    return <div key={index} className="grid min-w-0 gap-3 rounded-lg border p-3">
     <div className="flex flex-wrap gap-1.5" role="group" aria-label={t('第 {0} 个时段',index+1)}>
      {[1,2,3,4,5,6,0].map(day=><Button key={day} type="button" size="sm" aria-pressed={window.days.includes(day)} variant={window.days.includes(day)?'default':'outline'}
        onClick={()=>update({days:toggle(window.days,day,!window.days.includes(day))})}>{weekDays[day]}</Button>)}
     </div>
     <div className="grid grid-cols-2 gap-3 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
      <label>{t('开始')}<Input required type="time" value={window.start} onChange={e=>update({start:e.target.value})}/></label>
      <label>{t('结束')}<Input required type="time" value={window.end==='24:00'?'00:00':window.end} onChange={e=>update({end:e.target.value==='00:00'?'24:00':e.target.value})}/></label>
      <Button type="button" className="max-sm:col-span-2" onClick={()=>windows.length===1?edit({...value,mode:'always',windows:[]}):edit({...value,windows:windows.filter((_,i)=>i!==index)})}>{t('移除时段')}</Button>
     </div>
     {(!window.days.length||window.start===window.end)&&<Notice error={t('请选择星期，并填写不同的起止时间。')}/>}
    </div>;
   })}
   <div><Button type="button" disabled={windows.length>=64} onClick={()=>edit({...value,windows:[...windows,newWindow()]})}>{t('添加时段')}</Button></div>
  </>}
 </fieldset>;
}

export function EnginePicker({value,edit,disabled}:{value:string[];edit:(v:string[])=>void;disabled:boolean}){
 return <div className="grid min-w-0 grid-cols-[repeat(auto-fit,minmax(min(100%,8rem),1fr))] gap-2">
  {Object.entries(providers).map(([id,name])=><label key={id} className="check rounded-md border px-2 text-sm">
   <Checkbox disabled={disabled} checked={value.includes(id)} onChange={on=>edit(toggle(value,id,on))}/>{name}
  </label>)}
 </div>;
}

export function ServiceEditor({value,edit,disabled}:{value:Services;edit:(v:Services)=>void;disabled:boolean}){
 const query=useRead<Service[]>('/protection/services');
 const [search,setSearch]=useState('');
 const [filter,setFilter]=useState('');
 const [scope,setScope]=useState('');
 const entries=query.data??[];
 const selected=value.ids??[];
 const term=search.trim().toLowerCase();
 const shown=entries.filter(row=>(!filter||(filter==='selected'?selected.includes(row.id):row.group===filter))&&
  (!term||[row.name,row.id,localNames[row.id]??'',...row.domains].some(s=>s.toLowerCase().includes(term))));
 const current=entries.find(row=>row.id===scope);
 return <div className="stack">
  <Notice error={query.error}/>
  <div className="flex flex-wrap items-end gap-3">
    <label className="min-w-0 flex-auto">{t('搜索服务')}<Input type="search" placeholder={t('服务名称或域名')} value={search} onChange={e=>setSearch(e.target.value)}/></label>
    <label className="min-w-36 flex-auto">{t('服务分类')}<SelectField wrapperClassName="w-full" value={filter} onChange={e=>setFilter(e.target.value)}>
      <option value="">{t('全部服务')} · {entries.length}</option>
      <option value="selected">{t('已选服务')} · {selected.length}</option>
      {Object.entries(categories).map(([id,name])=><option key={id} value={id}>{name}</option>)}
    </SelectField></label>
  </div>
  <div className="flex flex-wrap items-center justify-between gap-2">
   <p role="status" className="text-sm text-muted-foreground">{t('显示 {0} 项，已选 {1} 项',shown.length,selected.length)}</p>
   <Button type="button" size="sm" variant="ghost" disabled={disabled||!selected.length} onClick={()=>edit({...value,ids:[]})}>{t('清除选择')}</Button>
  </div>
  <div className="grid max-h-96 [contain:layout_paint] min-w-0 grid-cols-1 gap-px overflow-y-auto overscroll-contain rounded-lg border bg-border @2xl/main:grid-cols-2 @5xl/main:grid-cols-3" role="group" aria-label={t('拦截服务列表')}>
   {shown.map(row=>{
    const on=selected.includes(row.id);
    return <div key={row.id} className={`flex min-w-0 items-center gap-1 p-2 ${on?'bg-accent':'bg-card'}`}>
     <label className="check min-w-0 flex-1 cursor-pointer px-1">
      <Checkbox aria-label={localNames[row.id]??row.name} disabled={disabled} checked={on} onChange={enabled=>edit({...value,ids:toggle(selected,row.id,enabled)})}/>
      <span className="min-w-0 truncate text-sm" title={row.name}>{localNames[row.id]??row.name}</span>
     </label>
     <Button type="button" size="sm" variant="ghost" aria-expanded={scope===row.id} aria-label={t('查看 {0} 的域名',row.name)}
      className="text-xs text-muted-foreground" onClick={()=>setScope(scope===row.id?'':row.id)}>{t('域名')} {row.domains.length}</Button>
    </div>;
   })}
   {!shown.length&&<p className="col-span-full bg-card p-4 text-center text-sm text-muted-foreground">{query.isPending?t('正在加载…'):t('没有匹配的服务')}</p>}
  </div>
  {current&&<div className="grid gap-2 rounded-lg bg-muted/60 p-3 text-sm">
   <div className="flex flex-wrap items-center justify-between gap-2"><strong>{current.name}</strong><button type="button" className="underline" onClick={()=>setScope('')}>{t('收起')}</button></div>
   <p className="text-xs text-muted-foreground">{t('默认包含子域名，= 表示精确匹配，! 表示排除。')}</p>
   <code className="wrap-anywhere text-xs leading-5">{current.domains.join('  ')}</code>
  </div>}
  {selected.includes('icloud_private_relay')&&<Notice status={t('这会使目标设备上的 iCloud 专用代理可能不可用，降低隐私保护。不能保证 Safari 的所有加密查询都会转到本机。')}/>}
  {selected.includes('cloudflare')&&<Notice status={t('拦截共享 CDN 可能影响其他网站，请先查看域名范围。')}/>}
  <Schedule value={value.schedule} disabled={disabled} edit={schedule=>edit({...value,schedule})} label={t('服务拦截计划')}/>
 </div>;
}

export function ClientExtras({value,edit,disabled}:{value:Policy;edit:(p:Policy)=>void;disabled:boolean}){
 const [open,setOpen]=useState(false);
 return <details className="rounded-lg border p-3" open={open} onToggle={e=>setOpen(e.currentTarget.open)}>
  <summary className="cursor-pointer text-sm font-medium">{t('服务拦截与搜索引擎')} · {value.blocked_services?t('已选 {0} 项',value.blocked_services.ids?.length??0):t('继承')}</summary>
  {open&&<div className="mt-4 grid min-w-0 gap-4">
   <label className="check"><Checkbox disabled={disabled} checked={value.blocked_services!=null} onChange={on=>edit({...value,blocked_services:on?{ids:[]}:null})}/>{t('单独指定服务和时段')}</label>
   {value.blocked_services!=null&&<>
    <p className="text-xs text-muted-foreground">{t('留空表示不拦截服务。取消单独指定可恢复继承。')}</p>
    <ServiceEditor value={value.blocked_services} edit={v=>edit({...value,blocked_services:v})} disabled={disabled}/>
   </>}
   <label className="check"><Checkbox disabled={disabled} checked={value.search_engines!=null} onChange={on=>edit({...value,search_engines:on?[]:null})}/>{t('单独指定安全搜索引擎')}</label>
   {value.search_engines!=null&&<>
    <p className="text-xs text-muted-foreground">{t('覆盖继承的安全搜索设置，留空表示停用。遵循家庭过滤时段。')}</p>
    <EnginePicker value={value.search_engines} edit={v=>edit({...value,search_engines:v})} disabled={disabled}/>
   </>}
  </div>}
 </details>;
}
