import {useState} from 'react';
import {Area,AreaChart,CartesianGrid,XAxis,YAxis} from 'recharts';
import type {components} from '../api-types';
import {ChartContainer,ChartTooltip,ChartTooltipContent,type ChartConfig} from '../components/ui/chart';
import {Tabs,TabsContent,TabsList,TabsTrigger} from '../components/ui/tabs';
import {EmptyState} from '../ui';

type Window=components['schemas']['MetricWindow'];
const measures=[
 {key:'qps',label:'查询速率',unit:'次/秒',color:'var(--chart-1)'},
 {key:'p95_ms',label:'P95 延迟',unit:'ms',color:'var(--chart-2)'},
 {key:'timeout_pct',label:'超时率',unit:'%',color:'var(--chart-3)'},
] as const;
const clock=new Intl.DateTimeFormat('zh-CN',{hour:'2-digit',minute:'2-digit',hourCycle:'h23'});
const detailedClock=new Intl.DateTimeFormat('zh-CN',{hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'});
const format=new Intl.NumberFormat('zh-CN',{maximumFractionDigits:2});

export function QueryTrend({window,pending}:{window?:Window;pending:boolean}){
 const [selected,setSelected]=useState<typeof measures[number]['key']>('qps');
 const measure=measures.find(item=>item.key===selected)??measures[0];
 const from=window?.from??0;
 const step=(window?.step_seconds??5)*1000;
 const points=window?.points.map((point,index)=>({time:point?.time??from+index*step,value:point?.[measure.key]??null}))??[];
 const end=from+points.length*step;
 const config={value:{label:measure.label,color:measure.color}} satisfies ChartConfig;
 const ticks=Array.from({length:4},(_,i)=>from+(end-from)*i/3);
 return <Tabs value={selected} onValueChange={key=>{if(measures.some(item=>item.key===key))setSelected(key as typeof selected)}}>
   <TabsList aria-label="趋势指标" className="max-w-full">{measures.map(item=><TabsTrigger value={item.key} key={item.key}>{item.label}</TabsTrigger>)}</TabsList>
   <TabsContent value={selected} className="min-w-0">
     {points.some(item=>item.value!==null)?<div className="min-w-0" role="img" aria-label={`${measure.label}时间趋势`}>
       <ChartContainer config={config} className="aspect-auto h-60 w-full">
         <AreaChart accessibilityLayer data={points} margin={{left:0,right:12}}>
           <CartesianGrid vertical={false}/>
           <XAxis type="number" scale="time" dataKey="time" domain={[from,end]} ticks={ticks} interval="preserveStartEnd" tickFormatter={value=>clock.format(value)} tick={{fill:'var(--muted-foreground)'}} tickLine={false} axisLine={false} tickMargin={8}/>
           <YAxis domain={measure.key==='timeout_pct'?[0,100]:[0,'auto']} tickCount={4} width={39} tickFormatter={value=>`${format.format(value)}${measure.key==='timeout_pct'?'%':''}`} tick={{fill:'var(--muted-foreground)'}} tickLine={false} axisLine={false}/>
           <ChartTooltip cursor={false} content={<ChartTooltipContent indicator="line" labelFormatter={label=>typeof label==='number'?detailedClock.format(label):label} formatter={value=><span className="font-mono font-medium tabular-nums">{format.format(Number(value))} {measure.unit}</span>}/>}/>
           <Area dataKey="value" type="linear" connectNulls={false} isAnimationActive={false} fill="var(--color-value)" fillOpacity={0.4} stroke="var(--color-value)" dot={({cx,cy,index})=>typeof cx==='number'&&typeof cy==='number'&&points[index]?.value!=null&&points[index-1]?.value==null&&points[index+1]?.value==null?<circle key={index} cx={cx} cy={cy} r={3} fill="var(--color-value)"/>:<g key={index}/>}/>
         </AreaChart>
       </ChartContainer>
     </div>:<EmptyState busy={pending}>{pending?'正在加载…':window?.points.some(Boolean)?'该时段没有查询样本':'暂无趋势数据'}</EmptyState>}
   </TabsContent>
 </Tabs>;
}
