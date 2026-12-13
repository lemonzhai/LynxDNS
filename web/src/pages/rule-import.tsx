import {useState} from 'react';
import {Upload} from 'lucide-react';
import {APIError,request,useAction,useRead} from '../api';
import type {components} from '../api-types';
import {DrawerBody,DrawerFooter,DrawerHeader,DrawerPanel} from '../components/drawer-panel';
import {Sheet,SheetClose,SheetDescription,SheetTitle,SheetTrigger} from '../components/ui/sheet';
import {useToast} from '../components/toast';
import {locale,t} from '../locale';
import {Button,Input,Notice} from '../ui';

type ImportResult=components['schemas']['RuleImportResult'];

async function importFile(file:File){
 const csv=file.name.toLowerCase().endsWith('.csv');
 let input:unknown;
 try{
  const text=new TextDecoder('utf-8',{fatal:true}).decode(await file.arrayBuffer());
  input=csv?{csv:text}:JSON.parse(text);
 }catch{
  throw new Error(csv?t("请将 CSV 保存为 UTF-8 编码"):t("规则文件格式无效"));
 }
 try{
  return await request<ImportResult>(csv?'/rules/import?format=csv':'/rules/import','POST',input);
 }catch(error){
  if(error instanceof APIError&&error.status===400&&error.data&&typeof error.data==='object'&&'reason' in error.data&&typeof error.data.reason==='string'){
   const reason=t(error.data.reason);
   if('line' in error.data&&typeof error.data.line==='number'&&error.data.line>0)throw new Error(t("CSV 第 {0} 行有误（{1}）",error.data.line,reason));
   if('index' in error.data&&typeof error.data.index==='number'&&error.data.index>0)throw new Error(t("第 {0} 条规则有误（{1}）",error.data.index,reason));
   throw new Error(reason);
  }
  throw error;
 }
}

export function RuleImport({disabled}:{disabled:boolean}){
 const session=useRead<components['schemas']['Session']>('/session');
 const [open,setOpen]=useState(false);
 const [file,setFile]=useState<File|null>(null);
 const action=useAction();
 const notify=useToast();

 function changeOpen(value:boolean){
  setOpen(value);
  if(!value)setFile(null);
  action.clearFeedback();
 }

 if(session.data?.observer!==false)return null;
 return <Sheet open={open} onOpenChange={value=>{if(!action.pending)changeOpen(value)}}>
  <SheetTrigger asChild><Button type="button" disabled={disabled}><Upload aria-hidden="true"/>{t("导入规则")}</Button></SheetTrigger>
  <DrawerPanel>
   <DrawerHeader>
    <SheetTitle>{t("导入规则")}</SheetTitle>
    <SheetDescription>{t("可用导出的 CSV 作模板。新规则按行追加，重复规则会跳过。")}</SheetDescription>
   </DrawerHeader>
   <form className="flex min-h-0 flex-1 flex-col" onSubmit={async event=>{
    event.preventDefault();
    if(!file||action.pending)return;
    const result=await action.run(()=>importFile(file),['/rules'],'');
    if(result){
     notify(t("导入完成，新增 {0} 条，跳过 {1} 条重复规则",result.added.toLocaleString(locale),result.skipped.toLocaleString(locale)));
     changeOpen(false);
    }
   }}>
    <DrawerBody className="space-y-4">
     <label className="grid gap-2 text-sm font-medium">
      {t("CSV 或 JSON 规则文件")}
      <Input type="file" accept=".csv,.json,text/csv,application/json" required disabled={action.pending} onChange={event=>{setFile(event.target.files?.[0]??null);action.clearFeedback()}}/>
     </label>
     <p className="text-sm text-muted-foreground">{t("表格请保存为 CSV UTF-8。TTL 留空时继承默认值。")}</p>
     <Notice error={action.error}/>
    </DrawerBody>
    <DrawerFooter>
     <SheetClose asChild><Button type="button" disabled={action.pending}>{t("取消")}</Button></SheetClose>
     <Button type="submit" variant="default" disabled={!file||action.pending}>{action.pending?t("导入中…"):t("导入")}</Button>
    </DrawerFooter>
   </form>
  </DrawerPanel>
 </Sheet>;
}
