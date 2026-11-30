import {useRead} from '../api';
import {NativeSelectOption} from '../components/ui/native-select';
import {Checkbox,Input,Notice,Section,SelectField} from '../ui';
import {ConfigSection} from './config-form';

interface Advanced{concurrency:number;idle_timeout:number;cache:{enabled:boolean;lazy:boolean;size:number};leak_protection:{enabled:boolean;mode:string};ad_filter:{enabled:boolean}}
interface Log{level:string;query_level:string;max_size:number;cache_log_interval:number;retention_seconds:number}
const explain:Record<string,string>={loose:'按宽松策略检查匹配结果。',standard:'按标准策略处理可疑的解析结果。',strict:'采用最严格的防泄漏策略。',off:'停用防泄漏检查，保留原来选用的策略。'};
const cachePresets=[
 [2048,'2,048 · 约 1–3 人'],
 [4096,'4,096 · 约 4–10 人（默认）'],
 [8192,'8,192 · 约 11–30 人'],
 [16384,'16,384 · 约 31–60 人'],
] as const;

function GeoStorage(){
 const config=useRead<{geo:{data_dir:string}}>('/config');
 return <Section name="存储">
  <Notice error={config.error}/>
  {config.isPending&&<p role="status" className="text-sm text-muted-foreground">正在加载…</p>}
  {config.data&&<label className="max-w-lg">Geo 数据目录<Input value={config.data.geo.data_dir} readOnly/></label>}
 </Section>;
}

export default function AdvancedPage(){
 return <>
  <ConfigSection<Advanced> name="解析与防护" group="advanced">{(d,edit,pending)=>{
   const mode=d.leak_protection.enabled?d.leak_protection.mode:'off';
   const preset=cachePresets.find(([size])=>size===d.cache.size)?.[0];
   const setCacheSize=(size:number)=>edit({cache:{...d.cache,size}});
   return <>
    <div className="fields">
     <label>并发数<Input type="number" min="1" max="64" value={d.concurrency} onChange={e=>edit({concurrency:e.target.valueAsNumber})}/></label>
     <label>空闲超时（秒）<Input type="number" min="1" max="300" value={d.idle_timeout} onChange={e=>edit({idle_timeout:e.target.valueAsNumber})}/></label>
     <div className="grid min-w-0 gap-2">
      <label>防护模式<SelectField wrapperClassName="w-full" value={mode} aria-describedby="protection-mode-help" onChange={e=>edit({leak_protection:{enabled:e.target.value!=='off',mode:e.target.value==='off'?d.leak_protection.mode:e.target.value}})}>
       <NativeSelectOption value="loose">宽松</NativeSelectOption>
       <NativeSelectOption value="standard">标准</NativeSelectOption>
       <NativeSelectOption value="strict">严格</NativeSelectOption>
       <NativeSelectOption value="off">关闭</NativeSelectOption>
      </SelectField></label>
      <small id="protection-mode-help">{explain[mode]}</small>
     </div>
    </div>
    <div className="fields">
     <div className="grid min-w-0 gap-2">
      <label>缓存档位<SelectField wrapperClassName="w-full" value={preset??''} disabled={pending} aria-describedby="cache-preset-help" onChange={e=>{if(e.target.value)setCacheSize(Number(e.target.value))}}>
       {preset===undefined&&<NativeSelectOption value="" disabled>自定义</NativeSelectOption>}
       {cachePresets.map(([size,label])=><NativeSelectOption key={size} value={size}>{label}</NativeSelectOption>)}
      </SelectField></label>
      <small id="cache-preset-help">人数仅供参考，可按查询量和可用内存调整。</small>
     </div>
     <label>缓存条数<Input type="number" min="1" max="1000000" required value={Number.isFinite(d.cache.size)?d.cache.size:''} disabled={pending} onChange={e=>setCacheSize(e.target.valueAsNumber)}/></label>
    </div>
    <div className="actions switches">
     <label className="check"><Checkbox checked={d.cache.enabled} onChange={checked=>edit({cache:{...d.cache,enabled:checked}})}/>启用缓存</label>
     <label className="check"><Checkbox checked={d.cache.lazy} onChange={checked=>edit({cache:{...d.cache,lazy:checked}})}/>懒缓存</label>
     <label className="check"><Checkbox checked={d.ad_filter.enabled} onChange={checked=>edit({ad_filter:{enabled:checked}})}/>广告过滤</label>
    </div>
   </>;
  }}</ConfigSection>
  <ConfigSection<Log> name="日志设置" group="log">{(d,edit)=><div className="fields">
   <label>运行级别<SelectField wrapperClassName="w-full" value={d.level} onChange={e=>edit({level:e.target.value})}>
    {['debug','info','warn','error'].map(v=><NativeSelectOption key={v}>{v}</NativeSelectOption>)}
   </SelectField></label>
   <label>查询级别<SelectField wrapperClassName="w-full" value={d.query_level} onChange={e=>edit({query_level:e.target.value})}>
    {['off','debug','info'].map(v=><NativeSelectOption key={v}>{v}</NativeSelectOption>)}
   </SelectField></label>
   <label>保留时长（秒，0 为不限）<Input type="number" min="0" max="2592000" value={d.retention_seconds} onChange={e=>edit({retention_seconds:e.target.valueAsNumber})}/></label>
   <label>缓存日志间隔（秒）<Input type="number" min="0" max="2592000" value={d.cache_log_interval} onChange={e=>edit({cache_log_interval:e.target.valueAsNumber})}/></label>
   <label>单文件大小（MB，重启后生效）<Input type="number" min="1" value={d.max_size} onChange={e=>edit({max_size:e.target.valueAsNumber})}/></label>
  </div>}</ConfigSection>
  <GeoStorage/>
 </>;
}
