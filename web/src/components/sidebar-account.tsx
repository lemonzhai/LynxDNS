import {t} from '../locale';
import {EllipsisVertical,LogOut,UserRound} from 'lucide-react';
import {Avatar,AvatarFallback} from './ui/avatar';
import {DropdownMenu,DropdownMenuContent,DropdownMenuItem,DropdownMenuLabel,DropdownMenuSeparator,DropdownMenuTrigger} from './ui/dropdown-menu';
import {SidebarMenu,SidebarMenuButton,SidebarMenuItem,useSidebar} from './ui/sidebar';

function AccountInfo({name,role,hideLabel=false}:{name:string;role:string;hideLabel?:boolean}){
 return <>
  <Avatar className="rounded-lg" aria-hidden="true"><AvatarFallback className="rounded-lg"><UserRound className="size-4"/></AvatarFallback></Avatar>
  <div className={`grid min-w-0 flex-1 text-left text-sm leading-tight${hideLabel?' group-data-[collapsible=icon]:hidden':''}`}>
   <span className="truncate font-medium">{name}</span>
   <span className="truncate text-xs text-muted-foreground">{role}</span>
  </div>
 </>;
}

export function SidebarAccount({observer,pending,logout}:{observer:boolean;pending:boolean;logout:()=>void}){
 const {isMobile,setOpenMobile}=useSidebar();
 // The console session recognizes two fixed accounts, identified by the server's observer flag.
 const name=observer?'observer':'root';
 const role=observer?t("观察员 · 只读"):t("管理员");
 return <SidebarMenu>
  <SidebarMenuItem>
   <DropdownMenu>
    <DropdownMenuTrigger asChild>
     <SidebarMenuButton type="button" size="lg" aria-label={t("账号菜单：{0}", name)} disabled={pending}>
      <AccountInfo name={name} role={role} hideLabel/>
      <EllipsisVertical aria-hidden="true" className="ml-auto group-data-[collapsible=icon]:hidden"/>
     </SidebarMenuButton>
    </DropdownMenuTrigger>
    <DropdownMenuContent className="w-(--radix-dropdown-menu-trigger-width) min-w-56 rounded-lg" side={isMobile?'top':'right'} align="end" collisionPadding={8}>
     <DropdownMenuLabel className="p-0 font-normal">
      <div className="flex items-center gap-2 px-1 py-1.5"><AccountInfo name={name} role={role}/></div>
     </DropdownMenuLabel>
     <DropdownMenuSeparator/>
     <DropdownMenuItem onSelect={()=>{if(isMobile)setOpenMobile(false);logout()}}><LogOut aria-hidden="true"/>{t("退出登录")}</DropdownMenuItem>
    </DropdownMenuContent>
   </DropdownMenu>
  </SidebarMenuItem>
 </SidebarMenu>;
}
