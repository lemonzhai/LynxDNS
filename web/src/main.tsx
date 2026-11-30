import { Suspense, lazy, useEffect, useState, useRef } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider, useQueryClient } from '@tanstack/react-query';
import { Link, Outlet, RouterProvider, createRootRoute, createRoute, createRouter, useLocation, useNavigate } from '@tanstack/react-router';
import { APIError, request, useAction, useRead } from './api';
import type { components } from './api-types';
import { useTheme, type Theme } from './theme';
import { ChartNoAxesCombined, Download, GitFork, Globe2, ListFilter, ListTree, Search, Server, SlidersHorizontal, SquareTerminal } from 'lucide-react';
import { Button, Input, Notice, SelectField } from './ui';
import { Card, CardContent, CardHeader, CardTitle } from './components/ui/card';
import { Field, FieldGroup, FieldLabel } from './components/ui/field';
import { Kbd } from './components/ui/kbd';
import { Separator } from './components/ui/separator';
import { CommandDrawer, CommandEmpty, CommandInput, CommandItem, CommandList } from './components/ui/command';
import { SidebarAccount } from './components/sidebar-account';
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarHeader, SidebarInset, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarSeparator, SidebarTrigger, useSidebar } from './components/ui/sidebar';
import lynxMark from './assets/lynxdns-mark.svg';
import {consoleBasePath} from './console-location';
import './style.css';

const nav = [
  ['/', '概览', ChartNoAxesCombined], ['/logs', '运行日志', SquareTerminal], ['/dns', 'DNS 服务器', Server],
  ['/routing', '分流规则', GitFork], ['/rules', '自定义规则', ListFilter], ['/geo', 'Geo 数据', Globe2],
  ['/lookup', '查询测试', ListTree], ['/advanced', '高级设置', SlidersHorizontal], ['/updates', '内核更新', Download],
] as const;

function ThemeSelect() {
  const theme = useTheme();
  return <SelectField className="max-w-27" aria-label="主题" value={theme.preference} onChange={e=>theme.setTheme(e.target.value as Theme)}>
    <option value="system">跟随系统</option><option value="light">浅色</option><option value="dark">深色</option>
  </SelectField>;
}
function AppFrame({observer,pending,logout,error}:{observer:boolean;pending:boolean;logout:()=>void;error:string}){
  const pathname=useLocation({select:location=>location.pathname});
  const active=pathname.replace(/\/$/,'')||'/';
  const page=nav.find(([to])=>to===active);
  const logsPage=active==='/logs';
  const navigate=useNavigate();
  const {isMobile,open,openMobile,setOpenMobile}=useSidebar();
  const [finder,setFinder]=useState(false);
  const finderButton=useRef<HTMLButtonElement>(null);
  const shortcut=/Mac|iPhone|iPad/.test(navigator.userAgent)?'⌘ K':'Ctrl K';
  useEffect(()=>{
    const listener=(event:KeyboardEvent)=>{if(!event.repeat&&!event.isComposing&&(event.ctrlKey||event.metaKey)&&event.key.toLowerCase()==='k'){event.preventDefault();setFinder(value=>!value)}};
    window.addEventListener('keydown',listener);
    return ()=>window.removeEventListener('keydown',listener);
  },[]);
  function links(entries:ReadonlyArray<typeof nav[number]>){return <SidebarMenu>{entries.map(([to,label,Icon])=><SidebarMenuItem key={to}>
    <SidebarMenuButton asChild tooltip={label} isActive={active===to}>
      <Link to={to} activeOptions={{exact:true}} aria-current={active===to?'page':undefined} aria-label={label} onClick={()=>{if(isMobile)setOpenMobile(false)}}><Icon aria-hidden="true"/><span>{label}</span></Link>
    </SidebarMenuButton>
  </SidebarMenuItem>)}</SidebarMenu>}
  return <>
    <a className="skip" href="#main">跳到内容</a>
    <Sidebar variant="inset" collapsible="icon">
      <SidebarHeader><SidebarMenu><SidebarMenuItem><SidebarMenuButton asChild size="lg" tooltip="LynxDNS">
        <Link to="/" search={{range:undefined}} aria-label="LynxDNS" onClick={()=>{if(isMobile)setOpenMobile(false)}}><img src={lynxMark} width={32} height={32} alt="" className="size-8 shrink-0"/><span className="truncate font-semibold">LynxDNS</span></Link>
      </SidebarMenuButton></SidebarMenuItem></SidebarMenu></SidebarHeader>
      <SidebarContent>
        <nav aria-label="控制台"><SidebarGroup>{links(nav.slice(0,2))}</SidebarGroup><SidebarSeparator/><SidebarGroup>{links(nav.slice(2))}</SidebarGroup></nav>
      </SidebarContent>
      <SidebarFooter><SidebarAccount observer={observer} pending={pending} logout={logout}/></SidebarFooter>
    </Sidebar>
    <SidebarInset className={logsPage?"h-[max(30rem,100dvh)] min-w-0 md:h-[max(30rem,calc(100dvh-1rem))]":"min-w-0"} id="main" tabIndex={-1}>
      <header role="banner" className="sticky top-0 z-10 flex min-h-12 shrink-0 flex-wrap items-center gap-1.5 border-b bg-background px-3 py-2 md:rounded-t-xl lg:gap-2 lg:px-6">
        <SidebarTrigger className="-ml-1" aria-label="切换导航" aria-expanded={isMobile?openMobile:open}/>
        <Separator orientation="vertical" className="mx-1 data-[orientation=vertical]:h-4"/>
        <h1 className="text-base font-medium">{page?.[1]??'LynxDNS'}</h1>
        <div className="ml-auto flex items-center gap-1.5 lg:gap-2">
          <Button ref={finderButton} type="button" className="max-sm:size-9 max-sm:p-0" aria-label="快速查找页面" aria-keyshortcuts="Control+K Meta+K" onClick={()=>setFinder(true)}><Search aria-hidden="true"/><span className="hidden sm:inline">快速查找</span><Kbd className="hidden lg:inline-flex">{shortcut}</Kbd></Button>
          <ThemeSelect/>
        </div>
      </header>
      <div className={`@container/main min-w-0 gap-4 p-3 md:p-4 lg:p-6 ${logsPage?"flex min-h-0 flex-1 flex-col overflow-y-auto":"grid content-start"}`}><Notice error={error}/><Suspense fallback={<div role="status" className="text-sm text-muted-foreground">加载中…</div>}><Outlet/></Suspense></div>
    </SidebarInset>
    <CommandDrawer title="快速查找页面" open={finder} onOpenChange={setFinder} onCloseAutoFocus={e=>{e.preventDefault();finderButton.current?.focus()}}>
      <CommandInput aria-label="搜索页面" placeholder="搜索页面…"/>
      <CommandList className="min-h-0 max-h-none flex-1 overscroll-contain px-2 py-1"><CommandEmpty>没有匹配的页面</CommandEmpty>{nav.map(([to,label,Icon])=><CommandItem value={label} keywords={[to]} key={to} onSelect={()=>{setFinder(false);void navigate({to})}}><Icon aria-hidden="true"/>{label}</CommandItem>)}</CommandList>
    </CommandDrawer>
  </>;
}
function startConsoleSetup():Promise<string>|null {
  if(consoleBasePath()||!window.location.hash.startsWith('#setup='))return null;
  const ticket=window.location.hash.slice('#setup='.length);
  window.history.replaceState(window.history.state,'',window.location.pathname+window.location.search);
  if(!/^[a-f0-9]{64}$/.test(ticket))return Promise.resolve('无效的首次设置凭证，请从 iStoreOS 重新初始化。');
  return request('/setup','POST',{ticket} satisfies components['schemas']['ConsoleSetupRequest']).then(()=>'',err=>err instanceof Error?err.message:'首次设置失败，请从 iStoreOS 重试。');
}
const setupResult=startConsoleSetup();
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
  if(setup.pending||session.isPending)return <div className="grid min-h-svh place-content-center gap-4 p-6" role="status">正在连接控制台…</div>;
  const userSession=session.isError?undefined:session.data;
  if(userSession?.password_change_required){
    return <main className="flex min-h-svh flex-col items-center justify-center gap-6 p-6 md:p-10">
      <div className="absolute top-4 right-4"><ThemeSelect/></div>
      <div className="w-full max-w-sm"><Card>
        <CardHeader><CardTitle><h1 className="text-2xl">设置新密码</h1></CardTitle></CardHeader>
        <CardContent><form onSubmit={e=>{e.preventDefault();void login.run(async()=>{
          if(newPass!==confirmPass)throw new Error('两次输入的密码不一致');
          if(new TextEncoder().encode(newPass).length>128)throw new Error('密码最多 128 字节');
          await request('/initial-password','POST',{password:newPass});
          setNewPass('');setConfirmPass('');setPasswordChanged(true);
        },['/session'],'')}}>
          <FieldGroup>
            <Field><FieldLabel htmlFor="initial-password">新密码</FieldLabel><Input id="initial-password" name="password" type="password" autoComplete="new-password" required value={newPass} onChange={e=>setNewPass(e.target.value)}/></Field>
            <Field><FieldLabel htmlFor="confirm-password">确认密码</FieldLabel><Input id="confirm-password" name="confirm-password" type="password" autoComplete="new-password" required value={confirmPass} onChange={e=>setConfirmPass(e.target.value)}/></Field>
            <Field><Notice error={login.error}/><div className="flex flex-wrap justify-end gap-2"><Button type="button" variant="outline" disabled={login.pending} onClick={()=>void login.run(async()=>{await request('/logout','POST');setNewPass('');setConfirmPass('')},['/session'],'')}>退出</Button><Button disabled={login.pending}>保存密码</Button></div></Field>
          </FieldGroup>
        </form></CardContent>
      </Card></div>
    </main>;
  }
  if(!userSession?.authenticated){
    const unavailable=session.error&&(!(session.error instanceof APIError)||session.error.status!==401);
    if(unavailable)return <main className="grid min-h-svh place-content-center gap-4 p-6"><Notice error={session.error}/><Button onClick={()=>void session.refetch()}>重新连接</Button></main>;
    return <main className="flex min-h-svh flex-col items-center justify-center gap-6 p-6 md:p-10">
      <div className="absolute top-4 right-4"><ThemeSelect/></div>
      <div className="w-full max-w-sm"><Card>
        <CardHeader><CardTitle><h1 className="text-2xl">登录 LynxDNS</h1></CardTitle></CardHeader>
        <CardContent><form onSubmit={e=>{e.preventDefault();setPasswordChanged(false);void login.run(()=>request('/login','POST',{username,password:pass} satisfies components['schemas']['LoginRequest']),['/session'],'');setPass('')}}>
          <FieldGroup>
            <Field><FieldLabel htmlFor="login-username">账号</FieldLabel><Input id="login-username" name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} value={username} required onChange={e=>setUsername(e.target.value)}/></Field>
            <Field><FieldLabel htmlFor="login-password">密码</FieldLabel><Input id="login-password" name="password" autoComplete="current-password" type="password" value={pass} required onChange={e=>setPass(e.target.value)}/></Field>
            <Field>{passwordChanged&&<p role="status" className="text-sm">密码已设置，请用新密码登录。</p>}<Notice error={login.error||setup.error}/><Button variant="default" disabled={login.pending}>登录</Button></Field>
          </FieldGroup>
        </form></CardContent>
      </Card></div>
    </main>;
  }
  // Follow the registry dashboard example: initialise from SidebarProvider's cookie.
  const sidebarOpen=document.cookie.split('; ').find(entry=>entry.startsWith('sidebar_state='))!=='sidebar_state=false';
  return <SidebarProvider defaultOpen={sidebarOpen}><AppFrame observer={userSession.observer} pending={login.pending} error={login.error} logout={()=>void login.run(async()=>{await request('/logout','POST');client.clear();await session.refetch()},[],'')}/></SidebarProvider>;
}
const root=createRootRoute({component:Shell});
const overview=createRoute({getParentRoute:()=>root,path:'/',validateSearch:(search:Record<string,unknown>)=>({range:search.range==='5m'||search.range==='1h'?search.range:undefined}),component: lazy(() => import('./pages/overview'))});
const dns=createRoute({getParentRoute:()=>root,path:'/dns',component: lazy(() => import('./pages/dns'))});
const lookup=createRoute({getParentRoute:()=>root,path:'/lookup',component: lazy(() => import('./pages/lookup'))});
const advanced=createRoute({getParentRoute:()=>root,path:'/advanced',component: lazy(() => import('./pages/advanced'))});
const routing=createRoute({getParentRoute:()=>root,path:'/routing',component: lazy(() => import('./pages/routing'))});
const rules=createRoute({getParentRoute:()=>root,path:'/rules',component: lazy(() => import('./pages/rules'))});
const geo=createRoute({getParentRoute:()=>root,path:'/geo',component: lazy(() => import('./pages/geo'))});
const logs=createRoute({getParentRoute:()=>root,path:'/logs',component: lazy(() => import('./pages/logs'))});
const updates=createRoute({getParentRoute:()=>root,path:'/updates',component: lazy(() => import('./pages/updates'))});
const router=createRouter({basepath:consoleBasePath()||'/',routeTree:root.addChildren([overview,dns,lookup,advanced,routing,rules,geo,logs,updates]),defaultNotFoundComponent:()=> <Notice error="页面不存在"/>});
declare module '@tanstack/react-router' {interface Register {router:typeof router}}
const client=new QueryClient({defaultOptions:{queries:{staleTime:3000,refetchOnWindowFocus:false,retry:false}}});
createRoot(document.getElementById('root')!).render(<QueryClientProvider client={client}><RouterProvider router={router}/></QueryClientProvider>);
