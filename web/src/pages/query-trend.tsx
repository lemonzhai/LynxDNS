import {t,locale} from '../locale';
import {useState} from 'react';
import {Area,AreaChart,CartesianGrid,Line,LineChart,XAxis,YAxis} from 'recharts';
import type {components} from '../api-types';
import {ChartContainer,ChartTooltip,ChartTooltipContent,type ChartConfig} from '../components/ui/chart';
import {Tabs,TabsContent,TabsList,TabsTrigger} from '../components/ui/tabs';
import {EmptyState} from '../ui';

type Window=components['schemas']['MetricWindow'];
export const trendColors={
 qps:'var(--metric-query-rate)',
 p95_ms:'var(--metric-latency)',
 timeout_pct:'var(--destructive)',
} as const;
const measures=[
 {key:'qps',label:t("查询速率"),unit:t("次/秒"),color:trendColors.qps},
 {key:'p95_ms',label:t("P95 延迟"),unit:'ms',color:trendColors.p95_ms},
 {key:'timeout_pct',label:t("超时率"),unit:'%',color:trendColors.timeout_pct},
] as const;
const clock=new Intl.DateTimeFormat(locale,{hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
const detailedClock=new Intl.DateTimeFormat(locale,{hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'});
const day=new Intl.DateTimeFormat(locale,{month:'numeric',day:'numeric'});
const dateClock=new Intl.DateTimeFormat(locale,{month:'numeric',day:'numeric',hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
const sampleClock=new Intl.DateTimeFormat(locale,{year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
const format=new Intl.NumberFormat(locale,{maximumFractionDigits:2});
const fineRate=new Intl.NumberFormat(locale,{maximumFractionDigits:6});

export function MetricSparkline({label,window,values,color,unit,percentage=false,pending=false}:{label:string;window?:Window;values:(number|null)[];color:string;unit?:string;percentage?:boolean;pending?:boolean}){
 if(!window||!values.length)return <div className="flex h-8 items-center px-1"><span className="sr-only">{pending?t("正在加载趋势…"):t("暂无趋势样本")}</span><span className="w-full border-b border-dashed border-muted-foreground/30" aria-hidden="true"/></div>;
 const data=values.map((value,index)=>({
  time:window.points[index]?.time??window.from+index*window.step_seconds*1000,
  value:value??0,
  missing:value===null,
 }));
 const allZero=data.every(point=>point.value===0);
 const valueFormat=unit===t("次/秒")?fineRate:format;
 return <ChartContainer className="aspect-auto h-8 w-full" initialDimension={{width:120,height:32}} config={{value:{label,color}}} role="img" aria-label={label}>
   <LineChart data={data} accessibilityLayer margin={{top:3,right:3,bottom:3,left:3}}>
     <XAxis hide dataKey="time"/>
     <YAxis hide domain={percentage?[0,100]:[0,allZero?1:'auto']}/>
     <ChartTooltip cursor={{stroke:'var(--muted-foreground)',strokeDasharray:'2 2'}} allowEscapeViewBox={{y:true}} wrapperStyle={{zIndex:20}} content={
       <ChartTooltipContent hideIndicator labelFormatter={(_label,items)=>{
         const time=items[0]?.payload?.time;
         return typeof time==='number'?sampleClock.format(time):'';
       }} formatter={(value,_name,item)=><div className="flex flex-col gap-1">
         <span className="font-medium tabular-nums">{valueFormat.format(Number(value))}{percentage?'%':unit?` ${unit}`:''}</span>
         {item.payload?.missing&&<span className="text-muted-foreground">{t("暂无趋势样本")}</span>}
       </div>}/>
     }/>
     <Line dataKey="value" stroke={color} strokeWidth={1.75} isAnimationActive={false} dot={false} activeDot={false}/>
   </LineChart>
 </ChartContainer>;
}

export function QueryTrend({window,pending}:{window?:Window;pending:boolean}){
 const [selected,setSelected]=useState<typeof measures[number]['key']>('qps');
 const measure=measures.find(item=>item.key===selected)??measures[0];
 const from=window?.from??0;
 const step=(window?.step_seconds??5)*1000;
 const points=window?.points.map((point,index)=>{
  const value=point?.[measure.key];
  return {time:point?.time??from+index*step,value:value??0,missing:value==null};
 })??[];
 const allZero=points.every(point=>point.value===0);
 const end=window?.to??from+points.length*step;
 const multipleDays=end-from>86400000;
 const smallRates=measure.key==='qps'&&points.every(point=>point.value<0.1);
 const valueFormat=smallRates?fineRate:format;
 const config={value:{label:measure.label,color:measure.color}} satisfies ChartConfig;
 const ticks=Array.from({length:4},(_,i)=>from+(end-from)*i/3);
 return <Tabs value={selected} onValueChange={key=>{if(measures.some(item=>item.key===key))setSelected(key as typeof selected)}}>
   <TabsList aria-label={t("趋势指标")} className="max-w-full">{measures.map(item=><TabsTrigger value={item.key} key={item.key}>{item.label}</TabsTrigger>)}</TabsList>
   <TabsContent value={selected} className="min-w-0">
     {points.length>0?<div className="min-w-0" role="img" aria-label={t("{0}时间趋势", measure.label)}>
       <ChartContainer config={config} className="aspect-auto h-60 w-full">
         <AreaChart accessibilityLayer data={points} margin={{left:0,right:12}}>
           <CartesianGrid vertical={false}/>
           <XAxis type="number" scale="time" dataKey="time" domain={[from,end]} ticks={ticks} interval="preserveStartEnd" tickFormatter={value=>(multipleDays?day:clock).format(value)} tick={{fill:'var(--muted-foreground)'}} tickLine={false} axisLine={false} tickMargin={8}/>
           <YAxis domain={measure.key==='timeout_pct'?[0,100]:[0,allZero?1:'auto']} tickCount={4} width={smallRates?58:39} tickFormatter={value=>`${valueFormat.format(value)}${measure.key==='timeout_pct'?'%':''}`} tick={{fill:'var(--muted-foreground)'}} tickLine={false} axisLine={false}/>
           <ChartTooltip cursor={false} content={<ChartTooltipContent indicator="line" labelFormatter={label=>typeof label==='number'?(window?.to?dateClock:detailedClock).format(label):label} formatter={(value,_name,item)=><span className="font-mono font-medium tabular-nums">{valueFormat.format(Number(value))} {measure.unit}{item.payload?.missing&&<span className="ml-2 text-muted-foreground">{t("暂无趋势样本")}</span>}</span>}/>}/>
           <Area dataKey="value" type="linear" isAnimationActive={false} fill="var(--color-value)" fillOpacity={0.4} stroke="var(--color-value)" dot={false} activeDot={false}/>
         </AreaChart>
       </ChartContainer>
     </div>:<EmptyState busy={pending}>{pending?t("正在加载…"):t("暂无趋势数据")}</EmptyState>}
   </TabsContent>
 </Tabs>;
}
