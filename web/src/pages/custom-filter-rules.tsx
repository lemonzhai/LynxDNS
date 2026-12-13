import {useState} from 'react';
import type {components} from '../api-types';
import {APIError,request,useAction,useRead} from '../api';
import {locale,t} from '../locale';
import {Badge,Button,Notice,Textarea} from '../ui';
import {DrawerBody,DrawerFooter,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetDescription,SheetTitle,SheetTrigger} from '../components/ui/sheet';

const endpoint='/geo/filter-rules';
type RuleIssue=components['schemas']['FilterRuleIssue'];

const issues:Record<string,string>={
 cosmetic:t('页面元素隐藏规则只能在浏览器中生效'),
 invalid_hosts:t('Hosts 规则需要一个 IP 地址和至少一个有效域名'),
 trailing_dot:t('请去掉 Hosts、$denyallow 或 CNAME 重写域名末尾的点'),
 invalid_pattern:t('域名或匹配表达式无效'),
 invalid_regexp:t('正则表达式无效或不受支持'),
 unsupported_modifier:t('不支持这个 DNS 修饰符'),
 invalid_modifier:t('DNS 修饰符的参数无效或重复'),
 invalid_rewrite:t('DNS 重写的记录类型、数据或返回码无效'),
 line_limit:t('单行规则过长'),
 text_limit:t('过滤规则文本超过 256 KiB'),
 rule_limit:t('最多可保存 4,096 条规则'),
 pattern_limit:t('最多可保存 128 条通配或正则规则'),
 invalid_text:t('过滤规则必须是有效的 UTF-8 文本'),
 storage:t('无法读取已保存的过滤规则'),
};
const examples=[
 ['||ads.example.org^',t('匹配域名及其子域名')],
 ['@@||safe.ads.example.org^',t('放行匹配的域名')],
 ['||ads.example.org^$important',t('优先于普通放行规则')],
 ['||ads.example.org^$dnstype=HTTPS',t('只拦截指定的 DNS 记录类型')],
 ['||example.org^$denyallow=keep.example.org',t('排除指定域名及其子域名')],
 ['||ads.example.org^$client=192.0.2.0/24,ctag=device_pc',t('同时匹配客户端网段和标签')],
 ['||ads.example.org^$badfilter',t('禁用对应的普通拦截规则')],
 ['||app.example.org^$dnsrewrite=192.0.2.10',t('重写 DNS 应答')],
 ['192.0.2.10 app.example.org',t('为精确域名返回指定 IP')],
 ['/^(ads|track)\\./',t('按正则表达式拦截')],
] as const;

function describe(issue:RuleIssue){
 const message=issues[issue.reason]??t('过滤规则有误');
 return issue.line>0?t('第 {0} 行：{1}',issue.line,message):message;
}

export function SkippedFilterRules({count,first}:{count?:number;first?:RuleIssue}){
 if(!count||!first)return null;
 return <p className="whitespace-normal text-xs text-muted-foreground wrap-anywhere">
  {t('已跳过 {0} 行，首处为{1}。',count.toLocaleString(locale),describe(first))}
 </p>;
}

async function applyRules(text:string){
 try{await request(endpoint,'PUT',{text});return true}catch(error){
  if(error instanceof APIError && error.status===400 && error.data && typeof error.data==='object' && 'line' in error.data && 'reason' in error.data){
   const {line,reason}=error.data;
   if(typeof line==='number'&&typeof reason==='string')throw new Error(describe({line,reason}));
  }
  throw error;
 }
}

export function CustomFilterRules(){
 const [open,setOpen]=useState(false);
 const config=useRead<components['schemas']['CustomFilterConfig']>(endpoint,false,open);
 const save=useAction();
 const [draft,setDraft]=useState<string|null>(null);
 const editable=config.data?.can_configure===true;
 const text=draft??config.data?.text??'';
 const dirty=editable&&draft!==null&&text!==config.data?.text;
 const invalidSaved=config.data?.issue;

 return <Sheet open={open} onOpenChange={value=>{if(!save.pending)setOpen(value)}}>
   <SheetTrigger asChild><Button type="button">{t('批量过滤规则')}</Button></SheetTrigger>
   <DrawerPanel>
     <DrawerHeader>
       <SheetTitle>{t('批量过滤规则')}</SheetTitle>
       <SheetDescription>{t('每行一条。支持 Adblock、Hosts、纯域名和 DNS 修饰符。')}</SheetDescription>
     </DrawerHeader>
     <form className="flex min-h-0 flex-1 flex-col" onSubmit={async event=>{
       event.preventDefault();
       if(!editable||save.pending||(!dirty&&!invalidSaved))return;
       const result=await save.run(()=>applyRules(text),[endpoint]);
       if(result)setDraft(null);
     }}>
       <DrawerBody className="space-y-4">
         <Notice error={config.error||(invalidSaved&&describe(invalidSaved))}/>
         {config.data&&<Badge variant="outline">{t('已加载 {0} 条规则',config.data.rule_count.toLocaleString(locale))}</Badge>}
         {!dirty&&<SkippedFilterRules count={config.data?.skipped_lines} first={config.data?.first_skipped}/>}
         <label className="grid gap-2 text-sm font-medium">
           {t('规则文本')}
           <Textarea className="min-h-52 resize-y font-mono text-xs leading-relaxed" spellCheck={false} value={text} disabled={save.pending} readOnly={!editable} onChange={event=>{setDraft(event.target.value);save.clearFeedback()}}/>
         </label>
         <Notice error={save.error}/>
         <details className="text-sm">
           <summary className="cursor-pointer font-medium">{t('规则示例')}</summary>
           <ul className="mt-2 grid gap-2 text-muted-foreground">{examples.map(([rule,hint])=><li key={rule}><code className="mr-2 wrap-anywhere text-foreground">{rule}</code>{hint}</li>)}</ul>
           <p className="mt-2 text-muted-foreground">{t('在「高级设置」的「过滤客户端」中配置 $client 和 $ctag 所用的名称和标签。')}</p>
           <a className="mt-2 inline-block underline underline-offset-4" target="_blank" rel="noreferrer" href="https://github.com/AdguardTeam/AdGuardHome/wiki/Hosts-Blocklists">{t('AdGuard Home 语法参考')}</a>
         </details>
       </DrawerBody>
       {editable&&<DrawerFooter>
         <Button type="button" disabled={save.pending||!dirty} onClick={()=>{setDraft(null);save.clearFeedback()}}>{t('重置')}</Button>
         <Button type="submit" variant="default" disabled={save.pending||(!dirty&&!invalidSaved)}>{t('应用规则')}</Button>
       </DrawerFooter>}
     </form>
   </DrawerPanel>
 </Sheet>;
}
