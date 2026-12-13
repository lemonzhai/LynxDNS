import { Suspense, lazy, useEffect, useState, useRef, type ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider, useQueryClient } from '@tanstack/react-query';
import { Link, Outlet, RouterProvider, createRootRoute, createRoute, createRouter, redirect, useLocation, useNavigate } from '@tanstack/react-router';
import { APIError, request, useAction, useRead } from './api';
import type { components } from './api-types';
import { useTheme, type Theme } from './theme';
import { ChartNoAxesCombined, Download, GitFork, Globe2, ListFilter, Monitor, Moon, Search, Server, Shield, SlidersHorizontal, SquareTerminal, Sun } from 'lucide-react';
import { Button, Input, Notice, StatusBadge } from './ui';
import { Card, CardContent, CardHeader, CardTitle } from './components/ui/card';
import { Field, FieldGroup, FieldLabel } from './components/ui/field';
import { Kbd } from './components/ui/kbd';
import { Separator } from './components/ui/separator';
import { CommandDrawer, CommandEmpty, CommandInput, CommandItem, CommandList } from './components/ui/command';
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from './components/ui/dropdown-menu';
import { SidebarAccount } from './components/sidebar-account';
import { ToastProvider } from './components/toast';
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarHeader, SidebarInset, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarSeparator, SidebarTrigger, useSidebar } from './components/ui/sidebar';
import lynxMark from './assets/lynxdns-mark.svg';
import {consoleBasePath} from './console-location';
import {locale,selectLocale,type Locale,t} from './locale';
import './style.css';

const nav = [
  ['/', t("概览"), ChartNoAxesCombined], ['/logs', t("运行日志"), SquareTerminal], ['/dns', t("DNS 服务器"), Server],
  ['/routing', t("分流规则"), GitFork], ['/geo', t("Geo 数据"), Globe2],
  ['/filters', t("DNS 过滤"), Shield], ['/rules', t("自定义规则"), ListFilter],
  ['/advanced', t("高级设置"), SlidersHorizontal], ['/updates', t("内核更新"), Download],
] as const;

const themes={system:{label:t("跟随系统"),Icon:Monitor},light:{label:t("浅色"),Icon:Sun},dark:{label:t("深色"),Icon:Moon}};
const languages={'zh-CN':'简体中文',en:'English'};

function ThemeMenu() {
  const theme = useTheme();
  const {Icon,label}=themes[theme.preference];
  return <DropdownMenu>
    <DropdownMenuTrigger asChild>
      <Button type="button" size="icon" aria-label={t("主题")} title={t("{0}：{1}",t("主题"),label)}><Icon aria-hidden="true"/></Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="end">
      <DropdownMenuRadioGroup aria-label={t("主题")} value={theme.preference} onValueChange={value=>theme.setTheme(value as Theme)}>
        {Object.entries(themes).map(([value,{label,Icon}])=><DropdownMenuRadioItem key={value} value={value}><Icon aria-hidden="true"/>{label}</DropdownMenuRadioItem>)}
      </DropdownMenuRadioGroup>
    </DropdownMenuContent>
  </DropdownMenu>;
}
function LanguageMenu(){
  return <DropdownMenu>
    <DropdownMenuTrigger asChild>
      <Button type="button" size="icon" aria-label={t("语言")} title={t("{0}：{1}",t("语言"),languages[locale])}><Globe2 aria-hidden="true"/></Button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="end">
      <DropdownMenuRadioGroup aria-label={t("语言")} value={locale} onValueChange={value=>selectLocale(value as Locale)}>
        {Object.entries(languages).map(([value,label])=><DropdownMenuRadioItem key={value} value={value} lang={value}>{label}</DropdownMenuRadioItem>)}
      </DropdownMenuRadioGroup>
    </DropdownMenuContent>
  </DropdownMenu>;
}
function HeaderStatus({version}:{version?:string}){
  const status=useRead<{dns_ready:boolean}>('/status',5000);
  const ready=status.isSuccess&&status.data.dns_ready;
  return <div className="ml-auto flex shrink-0 items-center gap-2 text-xs phone:col-start-2 phone:row-start-2 phone:ml-0 phone:min-w-0 phone:self-start">
    {version&&<span className="text-muted-foreground tabular-nums phone:hidden" title={t("内核版本")}><span className="sr-only">{t("内核版本")} </span>{version}</span>}
    <StatusBadge state={ready?'ok':status.isSuccess?'warn':'neutral'} role="status" title={t("DNS 服务")} className="gap-1.5 phone:max-w-full phone:wrap-anywhere phone:whitespace-normal">
      {ready&&<span aria-hidden="true" className="size-1.5 rounded-full bg-emerald-500 dark:bg-emerald-400"/>}
      {ready?t("运行中"):status.isError?t("状态未知"):status.isSuccess?t("未就绪"):'—'}
    </StatusBadge>
  </div>;
}
function AppFrame({observer,pending,logout,error}:{observer:boolean;pending:boolean;logout:()=>void;error:string}){
  const pathname=useLocation({select:location=>location.pathname});
  const active=pathname.replace(/\/$/,'')||'/';
  const navPath=active==='/lookup'?'/logs':active;
  const page=nav.find(([to])=>to===active);
  const logsPage=active==='/logs';
  const navigate=useNavigate();
  const {isMobile,open,openMobile,setOpenMobile}=useSidebar();
  const version=useRead<{version:string}>('/version').data?.version;
  const [finder,setFinder]=useState(false);
  const finderButton=useRef<HTMLButtonElement>(null);
  const navButton=useRef<HTMLButtonElement>(null);
  const shortcut=/Mac|iPhone|iPad/.test(navigator.userAgent)?'⌘ K':'Ctrl K';
  useEffect(()=>{
    const listener=(event:KeyboardEvent)=>{if(!event.repeat&&!event.isComposing&&(event.ctrlKey||event.metaKey)&&event.key.toLowerCase()==='k'){event.preventDefault();setFinder(value=>!value)}};
    window.addEventListener('keydown',listener);
    return ()=>window.removeEventListener('keydown',listener);
  },[]);
  function links(entries:ReadonlyArray<typeof nav[number]>){return <SidebarMenu>{entries.map(([to,label,Icon])=><SidebarMenuItem key={to}>
    <SidebarMenuButton asChild tooltip={label} isActive={navPath===to} className="phone:h-11">
      <Link to={to} activeOptions={{exact:true}} aria-current={active===to?'page':undefined} aria-label={label} onClick={()=>{if(isMobile)setOpenMobile(false)}}><Icon aria-hidden="true"/><span>{label}</span></Link>
    </SidebarMenuButton>
  </SidebarMenuItem>)}</SidebarMenu>}
  return <>
    <a className="skip" href="#main">{t("跳到内容")}</a>
    <Sidebar variant="inset" collapsible="icon" mobileTriggerRef={navButton}>
      <SidebarHeader className="shrink-0 phone:pr-14"><SidebarMenu><SidebarMenuItem><SidebarMenuButton asChild size="lg" tooltip="LynxDNS">
        <Link to="/" search={{range:undefined}} aria-label="LynxDNS" onClick={()=>{if(isMobile)setOpenMobile(false)}}><img src={lynxMark} width={32} height={32} alt="" className="size-8 shrink-0"/><span className="truncate font-semibold">LynxDNS</span></Link>
      </SidebarMenuButton></SidebarMenuItem></SidebarMenu>
      {isMobile&&version&&<p className="px-2 text-xs text-muted-foreground wrap-anywhere">{t("内核版本")} {version}</p>}
      </SidebarHeader>
      <SidebarContent>
        <nav aria-label={t("控制台")}><SidebarGroup>{links(nav.slice(0,2))}</SidebarGroup><SidebarSeparator/><SidebarGroup>{links(nav.slice(2))}</SidebarGroup></nav>
      </SidebarContent>
      <SidebarFooter className="shrink-0"><SidebarAccount observer={observer} pending={pending} logout={logout}/></SidebarFooter>
    </Sidebar>
    <SidebarInset className={logsPage?"h-[max(30rem,100dvh)] min-w-0 md:h-[max(30rem,calc(100dvh-1rem))] phone:h-[max(24rem,100dvh)]":"min-w-0"} id="main" tabIndex={-1}>
      <header role="banner" className="console-header sticky top-0 z-10 flex min-h-12 shrink-0 flex-wrap items-center gap-1.5 border-b bg-background px-3 py-2 md:rounded-t-xl lg:gap-2 lg:px-6 phone:grid phone:grid-cols-[auto_minmax(0,1fr)_auto] phone:gap-x-1 phone:gap-y-0.5">
        <SidebarTrigger ref={navButton} className="-ml-1 phone:col-start-1 phone:row-span-2 phone:row-start-1 phone:ml-0" aria-label={t("切换导航")} aria-expanded={isMobile?openMobile:open}/>
        <Separator orientation="vertical" className="mx-1 data-[orientation=vertical]:h-4 phone:hidden"/>
        <h1 className="min-w-0 text-base font-medium phone:col-start-2 phone:row-start-1 phone:self-end phone:text-sm phone:leading-tight phone:wrap-anywhere">{active==='/lookup'?t('查询测试'):page?.[1]??'LynxDNS'}</h1>
        <HeaderStatus version={version}/>
        <div className="flex items-center gap-1.5 lg:gap-2 phone:col-start-3 phone:row-span-2 phone:row-start-1 phone:gap-1">
          <Button ref={finderButton} type="button" className="phone:w-11 phone:p-0!" aria-label={t("快速查找页面")} aria-keyshortcuts="Control+K Meta+K" onClick={()=>setFinder(true)}><Search aria-hidden="true"/><span className="phone:hidden">{t("快速查找")}</span><Kbd className="hidden lg:inline-flex phone:hidden">{shortcut}</Kbd></Button>
          <ThemeMenu/>
          <LanguageMenu/>
        </div>
      </header>
      {/* Keep sticky table headers and chart tooltips in the page's stacking context. */}
      <div className={`console-content @container/main isolate min-w-0 gap-4 p-3 md:p-4 lg:p-6 ${logsPage?"flex min-h-0 flex-1 flex-col overflow-y-auto":"grid content-start"}`}>
        <Notice error={error}/>
        <Suspense fallback={<div role="status" className="text-sm text-muted-foreground">{t("加载中…")}</div>}><Outlet/></Suspense>
      </div>
    </SidebarInset>
    <CommandDrawer title={t("快速查找页面")} open={finder} onOpenChange={setFinder} onCloseAutoFocus={e=>{e.preventDefault();finderButton.current?.focus()}}>
      <CommandInput aria-label={t("搜索页面")} placeholder={t("搜索页面…")}/>
      <CommandList className="min-h-0 max-h-none flex-1 overscroll-contain px-2 py-1"><CommandEmpty>{t("没有匹配的页面")}</CommandEmpty>{nav.map(([to,label,Icon])=><CommandItem value={label} keywords={[to]} key={to} onSelect={()=>{setFinder(false);void navigate({to})}}><Icon aria-hidden="true"/>{label}</CommandItem>)}</CommandList>
    </CommandDrawer>
  </>;
}
function startConsoleSetup():Promise<string>|null {
  if(consoleBasePath()||!window.location.hash.startsWith('#setup='))return null;
  const ticket=window.location.hash.slice('#setup='.length);
  window.history.replaceState(window.history.state,'',window.location.pathname+window.location.search);
  if(!/^[a-f0-9]{64}$/.test(ticket))return Promise.resolve(t("无效的首次设置凭证，请从 iStoreOS 重新初始化。"));
  return request('/setup','POST',{ticket} satisfies components['schemas']['ConsoleSetupRequest']).then(()=>'',err=>err instanceof Error?err.message:t("首次设置失败，请从 iStoreOS 重试。"));
}
const setupResult=startConsoleSetup();
function AuthScreen({title,children}:{title:string;children:ReactNode}){
  return <main className="auth-screen grid min-h-dvh grid-rows-[auto_1fr] gap-4 p-4 md:p-6">
    <div className="flex justify-end gap-2"><ThemeMenu/><LanguageMenu/></div>
    <Card className="mx-auto w-full max-w-sm self-center">
      <CardHeader><CardTitle><h1 className="text-2xl">{title}</h1></CardTitle></CardHeader>
      <CardContent>{children}</CardContent>
    </Card>
  </main>;
}
function Shell() {
  const [setup,setSetup]=useState({pending:!!setupResult,error:''});
  useEffect(()=>{if(setupResult)void setupResult.then(error=>setSetup({pending:false,error}));},[]);
  const session=useRead<components['schemas']['Session']>('/session', false, !setup.pending);
  const client=useQueryClient();
  const login=useAction();
  const [pass,setPass]=useState('');
  const [username,setUsername]=useState('root');
  const [newPass,setNewPass]=useState('');
  const [confirmPass,setConfirmPass]=useState('');
  const [passwordChanged,setPasswordChanged]=useState(false);
  useEffect(()=>{const expired=()=>{client.clear();void session.refetch()};window.addEventListener('lynxdns-login-required',expired);return ()=>window.removeEventListener('lynxdns-login-required',expired)},[client,session.refetch]);
  if(setup.pending||session.isPending)return <div className="grid min-h-svh place-content-center gap-4 p-6" role="status">{t("正在连接控制台…")}</div>;
  const userSession=session.isError?undefined:session.data;
  if(userSession?.password_change_required){
    return <AuthScreen title={t("设置新密码")}>
        <form onSubmit={e=>{e.preventDefault();void login.run(async()=>{
          if(newPass!==confirmPass)throw new Error(t("两次输入的密码不一致"));
          if(new TextEncoder().encode(newPass).length>128)throw new Error(t("密码最多 128 字节"));
          await request('/initial-password','POST',{password:newPass});
          setNewPass('');setConfirmPass('');setPasswordChanged(true);
        },['/session'],'')}}>
          <FieldGroup>
            <Field><FieldLabel htmlFor="initial-password">{t("新密码")}</FieldLabel><Input id="initial-password" name="password" type="password" autoComplete="new-password" required value={newPass} onChange={e=>setNewPass(e.target.value)}/></Field>
            <Field><FieldLabel htmlFor="confirm-password">{t("确认密码")}</FieldLabel><Input id="confirm-password" name="confirm-password" type="password" autoComplete="new-password" required value={confirmPass} onChange={e=>setConfirmPass(e.target.value)}/></Field>
            <Field><Notice error={login.error}/><div className="flex flex-wrap justify-end gap-2"><Button type="button" variant="outline" disabled={login.pending} onClick={()=>void login.run(async()=>{await request('/logout','POST');setNewPass('');setConfirmPass('')},['/session'],'')}>{t("退出")}</Button><Button disabled={login.pending}>{t("保存密码")}</Button></div></Field>
          </FieldGroup>
        </form>
    </AuthScreen>;
  }
  if(!userSession?.authenticated){
    const unavailable=session.error&&(!(session.error instanceof APIError)||session.error.status!==401);
    if(unavailable)return <main className="grid min-h-svh place-content-center gap-4 p-6"><Notice error={session.error}/><Button onClick={()=>void session.refetch()}>{t("重新连接")}</Button></main>;
    return <AuthScreen title={t("登录 LynxDNS")}>
        <form onSubmit={e=>{e.preventDefault();setPasswordChanged(false);void login.run(()=>request('/login','POST',{username,password:pass} satisfies components['schemas']['LoginRequest']),['/session'],'');setPass('')}}>
          <FieldGroup>
            <Field><FieldLabel htmlFor="login-username">{t("账号")}</FieldLabel><Input id="login-username" name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} value={username} required onChange={e=>setUsername(e.target.value)}/></Field>
            <Field><FieldLabel htmlFor="login-password">{t("密码")}</FieldLabel><Input id="login-password" name="password" autoComplete="current-password" type="password" value={pass} required onChange={e=>setPass(e.target.value)}/></Field>
            <Field>{passwordChanged&&<p role="status" className="text-sm">{t("密码已设置，请用新密码登录。")}</p>}<Notice error={login.error||setup.error}/><Button variant="default" disabled={login.pending}>{t("登录")}</Button></Field>
          </FieldGroup>
        </form>
    </AuthScreen>;
  }
  // Follow the registry dashboard example: initialise from SidebarProvider's cookie.
  const sidebarOpen=document.cookie.split('; ').find(entry=>entry.startsWith('sidebar_state='))!=='sidebar_state=false';
  return <SidebarProvider defaultOpen={sidebarOpen}><AppFrame observer={userSession.observer} pending={login.pending} error={login.error} logout={()=>void login.run(async()=>{await request('/logout','POST');client.clear();await session.refetch()},[],'')}/></SidebarProvider>;
}
const root=createRootRoute({component:Shell});
const overview=createRoute({getParentRoute:()=>root,path:'/',validateSearch:(search:Record<string,unknown>):{range?:'5m'|'15m'|'1h'|'retention'}=>({range:search.range==='5m'||search.range==='15m'||search.range==='1h'||search.range==='retention'?search.range:undefined}),component: lazy(() => import('./pages/overview'))});
const dns=createRoute({getParentRoute:()=>root,path:'/dns',component: lazy(() => import('./pages/dns'))});
const lookup=createRoute({getParentRoute:()=>root,path:'/lookup',component: lazy(() => import('./pages/lookup'))});
const advanced=createRoute({getParentRoute:()=>root,path:'/advanced',component: lazy(() => import('./pages/advanced'))});
const routing=createRoute({getParentRoute:()=>root,path:'/routing',component: lazy(() => import('./pages/routing'))});
const rules=createRoute({getParentRoute:()=>root,path:'/rules',component: lazy(() => import('./pages/rules'))});
const geo=createRoute({getParentRoute:()=>root,path:'/geo',component: lazy(() => import('./pages/geo'))});
// Keep saved console URLs working, including the LuCI proxy base path.
const protection=createRoute({getParentRoute:()=>root,path:'/protection',beforeLoad:()=>{throw redirect({to:'/filters',replace:true})}});
const filters=createRoute({getParentRoute:()=>root,path:'/filters',component: lazy(() => import('./pages/filter-subscriptions'))});
const logs=createRoute({getParentRoute:()=>root,path:'/logs',component: lazy(() => import('./pages/logs'))});
const updates=createRoute({getParentRoute:()=>root,path:'/updates',component: lazy(() => import('./pages/updates'))});
const router=createRouter({basepath:consoleBasePath()||'/',routeTree:root.addChildren([overview,dns,lookup,advanced,routing,rules,geo,filters,protection,logs,updates]),defaultNotFoundComponent:()=> <Notice error={t("页面不存在")}/>});
declare module '@tanstack/react-router' {interface Register {router:typeof router}}
const client=new QueryClient({defaultOptions:{queries:{staleTime:3000,refetchOnWindowFocus:false,retry:false}}});
createRoot(document.getElementById('root')!).render(<QueryClientProvider client={client}><ToastProvider><RouterProvider router={router}/></ToastProvider></QueryClientProvider>);
