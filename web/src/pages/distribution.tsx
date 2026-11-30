import {Label,Pie,PieChart} from 'recharts';
import {ChartContainer,ChartTooltip,ChartTooltipContent,type ChartConfig} from '../components/ui/chart';
import {pct} from '../api';

type Datum={key:string;name:string;value:number;color:string};
export function Distribution({items,total}:{items:Datum[];total:number}){
 const slices=items.map((item,index)=>({...item,seriesKey:`slice${index}`,fill:`var(--color-slice${index})`}));
 const config=Object.fromEntries(slices.map(item=>[item.seriesKey,{label:item.name,color:item.color}])) satisfies ChartConfig;
 return <div className="grid min-w-0 gap-4">
   <div role="img" aria-label="查询分布环图">
     <ChartContainer config={config} className="mx-auto aspect-square max-h-[190px]">
       <PieChart accessibilityLayer>
         <ChartTooltip cursor={false} content={<ChartTooltipContent hideLabel nameKey="seriesKey"/>}/>
         <Pie data={slices} dataKey="value" nameKey="seriesKey" innerRadius={55} strokeWidth={5} isAnimationActive={false}>
           <Label content={({viewBox})=>viewBox&&'cx'in viewBox&&'cy'in viewBox?<text x={viewBox.cx} y={viewBox.cy} textAnchor="middle" dominantBaseline="middle"><tspan x={viewBox.cx} y={viewBox.cy} className="fill-foreground text-3xl font-bold">{total.toLocaleString()}</tspan><tspan x={viewBox.cx} y={(viewBox.cy??0)+24} className="fill-muted-foreground text-sm">次</tspan></text>:null}/>
         </Pie>
       </PieChart>
     </ChartContainer>
   </div>
   <ul className="divide-y text-sm tabular-nums">{items.map(item=><li className="grid grid-cols-[minmax(0,1fr)_auto_4rem] items-center gap-2 py-1.5" key={item.key}><span className="flex items-center gap-2"><i className="size-2 shrink-0 rounded-xs" style={{background:item.color}}/>{item.name}</span><span className="font-medium">{item.value.toLocaleString()}</span><span className="text-right text-muted-foreground">{pct(item.value*100/total)}</span></li>)}</ul>
 </div>;
}
