import {test,expect,type Page} from '@playwright/test';
import {execFileSync,spawn,type ChildProcess} from 'node:child_process';
import {mkdtempSync,mkdirSync,appendFileSync,writeFileSync,readFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import net from 'node:net';
import dgram from 'node:dgram';
import http from 'node:http';
import {randomBytes,randomInt} from 'node:crypto';
const admin=randomBytes(16).toString('hex');const observer=randomBytes(16).toString('hex');
let dir:string,binary:string,config:string,url:string,port:number,dnsPort:number,upstream:dgram.Socket,server:ChildProcess,stderr='';
const pause=(ms:number)=>new Promise(resolve=>setTimeout(resolve,ms));
async function free(){return new Promise<number>((resolve,reject)=>{const s=net.createServer();s.once('error',reject);s.listen(0,'127.0.0.1',()=>{const port=(s.address() as net.AddressInfo).port;s.close(()=>resolve(port));})})}
async function freeDNS(){
 // A range auto-assigned by one protocol can be reserved by the other on Windows.
 // Probe independently chosen candidates while holding the UDP socket open.
 for(let attempt=0;attempt<32;attempt++){
  const port=randomInt(18000,49000);
  const socket=dgram.createSocket('udp4');
  const udp=await new Promise<boolean>(resolve=>{
   socket.once('error',()=>resolve(false));
   socket.bind(port,'127.0.0.1',()=>resolve(true));
  });
  try{
   if(!udp)continue;
   const tcp=await new Promise<boolean>(resolve=>{
    const server=net.createServer();
    server.once('error',()=>resolve(false));
    server.listen(port,'127.0.0.1',()=>server.close(()=>resolve(true)));
   });
   if(tcp)return port;
  }finally{await new Promise<void>(resolve=>socket.close(resolve))}
 }
 throw new Error('Could not find a port available for both TCP and UDP');
}
async function start(){
 server=spawn(binary,['-config',config],{stdio:['ignore','pipe','pipe']});server.stdout?.on('data',d=>{stderr=(stderr+d).slice(-4000)});server.stderr?.on('data',d=>{stderr=(stderr+d).slice(-4000)});
 for(let i=0;i<100;i++){try{if((await fetch(url)).ok)return}catch{};if(server.exitCode!==null)break;await pause(100)}
 let serviceLog='';try{serviceLog=readFileSync(join(dir,'lynxdns.log'),'utf8').slice(-2500)}catch{}
 throw new Error(`Console never started (exit ${server.exitCode}): ${stderr}\n${serviceLog}`);
}
async function stop(){if(server&&server.exitCode===null&&!server.killed){const end=new Promise(resolve=>server.once('exit',resolve));server.kill();await end}}
async function login(page:Page,password=admin,username:'root'|'observer'='root'){
 await page.goto(url);await expect(page.getByLabel('登录身份')).toHaveCount(0);await expect(page.getByLabel('账号',{exact:true})).toHaveValue('root');await page.getByLabel('账号',{exact:true}).fill(username);await page.getByLabel('密码',{exact:true}).fill(password);await page.getByRole('button',{name:'登录',exact:true}).click();await expect(page.getByRole('navigation',{name:'控制台'})).toBeVisible();
}
function dnsQuery(name:string){
 return new Promise<void>((resolve,reject)=>{const s=dgram.createSocket('udp4');const timer=setTimeout(()=>{s.close();reject(new Error('DNS timeout'))},4000);
 const query=Buffer.concat([Buffer.from([0x18,0x22,1,0,0,1,0,0,0,0,0,0]),...name.split('.').map(part=>Buffer.concat([Buffer.from([part.length]),Buffer.from(part)])),Buffer.from([0,0,1,0,1])]);
 s.on('message',data=>{clearTimeout(timer);s.close();if(data[3]&15)reject(new Error(`rcode ${data[3]&15}`));else resolve()});s.send(query,dnsPort,'127.0.0.1');});
}
test.beforeAll(async()=>{
 dir=mkdtempSync(join(tmpdir(),'lynxdns-web-e2e-'));binary=process.env.LYNX_TEST_BINARY??join(dir,process.platform==='win32'?'lynxdns.exe':'lynxdns');config=join(dir,'config.yaml');
 if(!process.env.LYNX_TEST_BINARY)execFileSync('go',['build','-o',binary,'./cmd/lynxdns'],{cwd:resolve('../lynxdns-core'),stdio:'inherit'});
 port=await free();dnsPort=await freeDNS();const apiPort=await free();url=`http://127.0.0.1:${port}`;
 upstream=dgram.createSocket('udp4');await new Promise<void>(resolve=>upstream.bind(0,'127.0.0.1',resolve));
 upstream.on('message',(msg,remote)=>{
   // Copy the question without the query's EDNS additional record.
   let end=12;
   while(end<msg.length&&msg[end]!==0)end+=1+msg[end];
   if(end+5>msg.length)return;
   const data=Buffer.from(msg.subarray(0,end+5));
   data.writeUInt16BE(0x8180,2);data.writeUInt16BE(1,6);data.writeUInt16BE(0,8);data.writeUInt16BE(0,10);
   const records=[Buffer.from([0xc0,0x0c,0,1,0,1,0,0,0,30,0,4,192,0,2,42])];
   if(msg[12]===13&&msg.subarray(13,26).toString()==='cache-answers'){
    data.writeUInt16BE(2,6);
    records.push(Buffer.from([0xc0,0x0c,0,1,0,1,0,0,0,30,0,4,192,0,2,43]));
   }
   upstream.send(Buffer.concat([data,...records]),remote.port,remote.address);
 });
 writeFileSync(config,JSON.stringify({server:{enabled:true,listen_addr:'127.0.0.1',listen_port:dnsPort},api:{addr:'127.0.0.1',port:apiPort},web:{addr:'127.0.0.1',port},log:{file:join(dir,'lynxdns.log')},geo:{data_dir:join(dir,'data')},dns:{domestic:[`udp://127.0.0.1:${upstream.address().port}`]}}));
 mkdirSync(join(dir,'data'));
 writeFileSync(join(dir,'data','geosite.dat'),'@cn\n.domestic.fixture.example\n@apple-cn\n.apple.fixture.example\n@google-cn\n.google-cn.fixture.example\n@geolocation-!cn\n.remote.fixture.example\n@google\n.google.fixture.example\n@github\n.github.fixture.example\n@gfw\n.example-gfw.test\n@category-ads-all\n.ads.fixture.example\n@bilibili\n.bilibili.fixture.example\n@telegram\n.telegram.fixture.example\n@empty-fixture\n');
 for(const [flag,password] of [['-console-set-password',admin],['-console-set-observer-password',observer]])execFileSync(binary,['-config',config,flag],{input:password+'\n'});
 await start();
});
test.afterAll(async()=>{await stop();upstream?.close();if(dir)rmSync(dir,{recursive:true,force:true});});
test('real login, responsive themes, DNS traffic and time range',async({page})=>{
 const errors:string[]=[];page.on('pageerror',e=>errors.push(e.message));const calls:string[]=[];page.on('request',r=>calls.push(r.url()));
 await page.goto(url);await expect(page.getByRole('button',{name:'登录',exact:true})).toBeVisible();expect(calls.some(v=>/overview-.*\.js/.test(v))).toBe(false);
 await login(page);await expect(page.getByText('DNS 服务',{exact:true})).toBeVisible();
 const navLinks=await page.getByRole('navigation',{name:'控制台'}).getByRole('link').allTextContents();
 expect(navLinks.slice(navLinks.indexOf('Geo 数据'),navLinks.indexOf('Geo 数据')+3)).toEqual(['Geo 数据','查询测试','高级设置']);
 await page.getByLabel('主题').selectOption('dark');await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
 await page.reload();await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
 await page.getByLabel('主题').selectOption('system');await page.emulateMedia({colorScheme:'light'});await expect(page.locator('html')).toHaveAttribute('data-theme','light');
 await page.emulateMedia({colorScheme:'dark'});await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
 await dnsQuery('chart.acceptance.example');await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible({timeout:9000});
 await page.getByLabel('时间范围').selectOption('1h');await expect(page).toHaveURL(/range=1h/);await page.getByRole('button',{name:'暂停刷新'}).click();await expect(page.getByRole('button',{name:'恢复刷新'})).toBeVisible();
 await page.setViewportSize({width:390,height:800});await expect.poll(()=>page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
 expect(errors).toEqual([]);
});
test('compact rule menu edits, reorders and confirms deletion; changes survive restart',async({page})=>{
 await login(page);await page.getByRole('link',{name:'自定义规则'}).click();
 const add=page.getByRole('button',{name:'添加规则'});
 async function create(domain:string){
  await add.click();
  await expect(page.getByRole('dialog',{name:'添加规则'})).toHaveAttribute('data-side','right');
  await page.getByLabel('域名模式').fill(domain);
  await page.getByRole('button',{name:'添加',exact:true}).click();
 }
 await create('blocked.acceptance.example');
 const target=page.getByRole('row',{name:/blocked\.acceptance\.example/});
 const more=target.getByRole('button',{name:'操作 blocked.acceptance.example',exact:true});
 const menu=page.getByRole('menu');
 await expect(target.locator('[data-status="ok"]')).toHaveText('启用');
 await more.focus();await page.keyboard.press('Enter');
 await expect(menu.getByRole('menuitem',{name:'上移',exact:true})).toBeDisabled();
 await page.keyboard.press('Home');await page.keyboard.press('Enter');
 await expect(page.getByRole('dialog',{name:'编辑规则'})).toHaveAttribute('data-side','right');
 await expect(page.getByLabel('域名模式')).toBeFocused();
 await page.getByLabel('启用',{exact:true}).uncheck();
 await page.getByRole('button',{name:'保存',exact:true}).click();
 await expect(target.locator('[data-status="neutral"]')).toHaveText('停用');
 await expect(more).toBeFocused();
 await create('second.acceptance.example');
 const other=page.getByRole('row',{name:/second\.acceptance\.example/});
 const otherMenu=other.getByRole('button',{name:'操作 second.acceptance.example'});
 await expect(other.getByRole('cell').first()).toHaveText('2');
 await otherMenu.click();await menu.getByRole('menuitem',{name:'上移',exact:true}).click();
 await expect(other.getByRole('cell').first()).toHaveText('1');
 await expect(target.getByRole('cell').first()).toHaveText('2');
 await stop();await start();await login(page);await page.getByRole('link',{name:'自定义规则'}).click();
 await expect(target.locator('[data-status="neutral"]')).toHaveText('停用');
 await expect(other.getByRole('cell').first()).toHaveText('1');
 await more.click();await menu.getByRole('menuitem',{name:'删除',exact:true}).click();
 const confirm=page.getByRole('alertdialog',{name:'删除规则'});
 await expect(confirm).toHaveAttribute('data-side','right');
 await expect(confirm.getByRole('button',{name:'取消'})).toBeFocused();
 await page.keyboard.press('Escape');await expect(more).toBeFocused();await expect(target).toHaveCount(1);
 for(const [button,row] of [[more,target],[otherMenu,other]]){
  await button.click();await menu.getByRole('menuitem',{name:'删除',exact:true}).click();
  await confirm.getByRole('button',{name:'确认删除'}).click();await expect(row).toHaveCount(0);
  await expect(add).toBeFocused();
 }
});
test('API authorization, observer access and safe upgrade disabled state',async({page})=>{
 const absent=await fetch(`${url}/web/api/v1/config`);expect(absent.status).toBe(401);
 expect((await fetch(`${url}/web/api/v1/queries/history`)).status).toBe(401);
 await login(page,observer,'observer');await expect(page.getByText('观察员 · 只读')).toBeVisible();
 expect(await page.evaluate(async()=>Promise.all(['/web/api/v1/queries/history','/web/api/v1/queries/history?before=bad'].map(async path=>(await fetch(path)).status)))).toEqual([200,400]);
 const codes=await page.evaluate(async()=>{const r=await fetch('/web/api/v1/config',{method:'PATCH',headers:{'X-LynxDNS-Request':'1','Content-Type':'application/json'},body:JSON.stringify({dns:{default:'remote'}})});return r.status});expect(codes).toBe(403);
 await page.getByRole('link',{name:'内核更新'}).click();await expect(page.getByText('当前安装由本机部署工具更新')).toBeVisible();await expect(page.getByRole('button',{name:'检查更新'})).toBeDisabled();
 await page.getByRole('button',{name:'账号菜单：observer'}).click();
 await page.getByRole('menuitem',{name:'退出登录'}).click();await expect(page.getByRole('button',{name:'登录',exact:true})).toBeVisible();
});

test('kernel confirmations keep warnings and require password after consent',async({page})=>{
 await login(page);
 await page.route('**/web/api/v1/updates',route=>route.fulfill({json:{code:0,data:{enabled:true,rollback:true,current:'1.0.3',platform:'fixture'}}}));
 await page.route('**/web/api/v1/updates/check',route=>route.fulfill({json:{code:0,data:{available:true,release:{version:'1.0.4',size:1048576}}}}));
 const jobs:string[]=[];
 await page.route('**/web/api/v1/updates/jobs',route=>{jobs.push(route.request().url());return route.abort()});
 await page.getByRole('link',{name:'内核更新'}).click();
 await page.getByRole('button',{name:'检查更新'}).click();
 for(const name of ['更新内核','回滚内核']){
  const button=page.getByRole('button',{name,exact:true});
  await button.click();
  const drawer=page.getByRole('alertdialog',{name});
  await expect(drawer).toHaveAttribute('data-side','right');
  await expect(drawer).toContainText('重启期间 DNS 可能短暂中断');
  await expect(drawer.getByRole('button',{name:'取消',exact:true})).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(button).toBeFocused();
  await expect(page.getByLabel('重新验证管理员密码')).toHaveCount(0);
 }
 await page.getByRole('button',{name:'回滚内核',exact:true}).click();
 await page.getByRole('alertdialog',{name:'回滚内核'}).getByRole('button',{name:'确认',exact:true}).click();
 await expect(page.getByLabel('重新验证管理员密码')).toBeVisible();
 expect(jobs).toHaveLength(0);
});

test('DNS template drawer saves DoH; logs and Geo update use existing cards',async({page})=>{
 await login(page); await page.getByRole('link',{name:'DNS 服务器'}).click();
 const domestic=page.getByRole('group',{name:'国内 DNS',exact:true});
 const remote=page.getByRole('group',{name:'远程 DNS',exact:true});
 const bootstrap=page.getByRole('group',{name:'引导 DNS（UDP）',exact:true});
 const preferred=page.getByRole('combobox',{name:'默认解析'});
 await expect(preferred).toHaveValue('domestic');
 await preferred.selectOption('remote');
 await expect(bootstrap.getByRole('button',{name:/添加.*模板/})).toBeVisible();
 const custom=remote.getByRole('button',{name:'自定义 远程 DNS 服务器'});
 await custom.click();
 const added=remote.getByLabel('远程 DNS 2',{exact:true});
 await expect(added).toBeFocused();
 await added.fill('udp://192.0.2.53:53');
 await remote.getByRole('button',{name:'删除 远程 DNS 2',exact:true}).click();
 await expect(added).toHaveCount(0);
 await expect(remote.getByLabel('远程 DNS 1',{exact:true})).toBeFocused();
 await page.getByRole('button',{name:'重置',exact:true}).click();
 await expect(preferred).toHaveValue('domestic');
 await expect(page.getByRole('button',{name:'保存',exact:true})).toBeDisabled();
 const preset=domestic.getByRole('button',{name:'添加国内 DNS 模板'});
 await preset.focus();await page.keyboard.press('Enter');
 const templates=page.getByRole('dialog',{name:'国内 DNS 模板'});
 await expect(templates).toHaveAttribute('data-slot','sheet-content');
 await expect(templates.getByRole('combobox',{name:'模板协议'})).toBeFocused();
 await expect(templates.getByText('https://dns.alidns.com/dns-query',{exact:true})).toBeVisible();
 await expect(templates.getByText('udp://223.6.6.6:53',{exact:true})).toBeVisible();
 await templates.getByRole('combobox',{name:'模板协议'}).selectOption('DoH');
 await expect(templates.getByText('udp://223.6.6.6:53',{exact:true})).toHaveCount(0);
 await templates.getByRole('button',{name:'添加 https://dns.alidns.com/dns-query',exact:true}).click();
 await expect(domestic.getByLabel('国内 DNS 2',{exact:true})).toHaveValue('https://dns.alidns.com/dns-query');
 await preset.click();
 await expect(templates.getByRole('button',{name:'已添加 https://dns.alidns.com/dns-query',exact:true})).toBeDisabled();
 await page.keyboard.press('Escape');
 await expect(templates).toBeHidden();
 await expect(preset).toBeFocused();
 const desktop=page.viewportSize()!;
 await page.setViewportSize({width:390,height:600});
 const remotePreset=remote.getByRole('button',{name:'添加远程 DNS 模板'});
 await remotePreset.click();
 const remoteDrawer=page.getByRole('dialog',{name:'远程 DNS 模板'});
 const list=remoteDrawer.getByRole('region',{name:'DNS 模板列表'});
 await expect.poll(async()=>Math.round((await remoteDrawer.boundingBox())!.x)).toBe(0);
 await expect.poll(()=>list.evaluate(el=>el.scrollHeight-el.clientHeight)).toBeGreaterThan(0);
 await list.evaluate(el=>el.scrollTo(0,el.scrollHeight));
 await expect(list.getByRole('button',{name:'添加 udp://149.112.112.112:53'})).toBeInViewport();
 await remoteDrawer.getByRole('combobox',{name:'模板协议'}).selectOption('DoT');
 await expect.poll(()=>list.evaluate(el=>el.scrollTop)).toBe(0);
 await expect(list.getByText('tls://one.one.one.one:853',{exact:true})).toBeVisible();
 await remoteDrawer.getByRole('button',{name:'关闭',exact:true}).click();
 await expect(remotePreset).toBeFocused();
 const bootstrapPreset=bootstrap.getByRole('button',{name:'添加引导 DNS（UDP） 模板'});
 await bootstrapPreset.click();
 const bootstrapDrawer=page.getByRole('dialog',{name:'引导 DNS（UDP） 模板'});
 await expect(bootstrapDrawer.getByRole('combobox',{name:'模板协议'})).toHaveCount(0);
 await expect(bootstrapDrawer.getByText('udp://223.5.5.5:53',{exact:true})).toBeVisible();
 await expect(bootstrapDrawer.getByText('https://dns.alidns.com/dns-query',{exact:true})).toHaveCount(0);
 await page.keyboard.press('Escape');
 await expect(bootstrapPreset).toBeFocused();
 await page.setViewportSize(desktop);
 await page.getByRole('button',{name:'保存',exact:true}).click();await expect(page.getByRole('status').filter({hasText:'已保存'})).toBeVisible();
 await page.reload();await expect(domestic.getByLabel('国内 DNS 2',{exact:true})).toHaveValue('https://dns.alidns.com/dns-query');
 await expect(page.getByLabel('测试域名')).toHaveCount(0);
 await page.getByRole('link',{name:'查询测试',exact:true}).click();
 await expect(page.getByRole('heading',{level:1,name:'查询测试'})).toBeVisible();
 await page.getByLabel('测试域名').fill('lookup.acceptance.example');
 await page.getByRole('button',{name:'查询',exact:true}).click();
 await expect(page.getByRole('status').filter({hasText:'解析结果'})).toContainText('192.0.2.42');
 await page.getByRole('link',{name:'运行日志',exact:true}).click();await expect(page.getByRole('tab',{name:'查询记录'})).toHaveAttribute('aria-selected','true');await expect(page.getByRole('columnheader',{name:'域名'})).toBeVisible();await page.getByRole('tab',{name:'运行日志'}).click();await expect(page.getByRole('columnheader',{name:'级别'})).toBeVisible();
 const data=Buffer.from(Array.from({length:1000},(_,i)=>`||ads-${String(i).padStart(4,'0')}.fixture.example^\n`).join(''));
 let download:http.ServerResponse|undefined;
 const fixture=http.createServer((_,res)=>{download=res;res.writeHead(200,{'Content-Length':data.length});res.flushHeaders()});
 await new Promise<void>(resolve=>fixture.listen(0,'127.0.0.1',resolve));
 try{
  const address=fixture.address() as net.AddressInfo;
  await page.getByRole('link',{name:'Geo 数据'}).click();
  await expect(page.getByRole('combobox',{name:'更新日期',exact:true})).toHaveValue('*');
  await expect(page.getByRole('combobox',{name:'更新时间',exact:true})).toHaveValue('3');
  for(const [name,choice,source,primary] of [
   ['GeoSite 域名库','v2fly (GitHub)',/v2fly\/domain-list-community.*dlc\.dat$/,/Loyalsoldier\/v2ray-rules-dat.*geosite\.dat$/],
   ['GeoIP 地址库','v2fly (GitHub)',/v2fly\/geoip.*geoip\.dat$/,/Loyalsoldier\/geoip.*geoip\.dat$/],
   ['广告过滤规则','Anti-AD',/anti-ad\.net\/easylist\.txt$/,/AdGuardSDNSFilter\/Filters\/filter\.txt$/],
  ] as const){
   const sourceCard=page.getByRole('group',{name,exact:true});
   const select=sourceCard.getByRole('combobox',{name:/选择下载源/});
   const rows=sourceCard.getByRole('listitem');
   await expect(select.locator('option')).toHaveCount(6);
   await expect(rows.first()).toHaveText(primary);
   const count=await rows.count();
   await select.selectOption({label:choice});
   await expect(rows).toHaveCount(count);
   await sourceCard.getByRole('button',{name:'添加',exact:true}).click();
   await expect(rows).toHaveCount(count+1);
   await expect(rows.first()).toHaveText(primary);
   await expect(rows.last()).toHaveText(source);
  }
  await page.getByRole('button',{name:'重置',exact:true}).click();
  const adSources=page.getByRole('group',{name:'广告过滤规则',exact:true});
  const fixtureURL=`http://127.0.0.1:${address.port}/filter.txt`;
  await adSources.getByRole('combobox',{name:/选择下载源/}).selectOption('custom');
  await adSources.getByRole('textbox',{name:/自定义地址/}).fill(fixtureURL);
  await adSources.getByRole('button',{name:'添加',exact:true}).click();
  await adSources.getByRole('listitem').filter({hasText:fixtureURL}).getByRole('button',{name:/设为主下载源/}).click();
  await page.getByRole('button',{name:'保存',exact:true}).click();
  await expect(page.getByRole('status').filter({hasText:'已保存'})).toBeVisible();
  const sourceCards=await Promise.all(['GeoSite 域名库','GeoIP 地址库','广告过滤规则'].map(name=>page.getByRole('group',{name,exact:true}).boundingBox()));
  for(let i=1;i<sourceCards.length;i++){
   expect(sourceCards[i]!.x).toBe(sourceCards[0]!.x);
   expect(sourceCards[i]!.width).toBe(sourceCards[0]!.width);
   expect(sourceCards[i]!.y).toBeGreaterThan(sourceCards[i-1]!.y+sourceCards[i-1]!.height);
  }
  const card=page.getByRole('article').filter({has:page.getByRole('heading',{name:'广告过滤规则'})});
  const button=card.getByRole('button',{name:'更新 广告过滤'});
  const bar=card.getByRole('progressbar',{name:'广告过滤规则更新进度'});
  const initialHeight=(await card.boundingBox())!.height;
  await button.click();
  await expect(bar).toHaveAttribute('data-state','indeterminate');
  await expect(button).toBeDisabled();
  await expect(page.getByRole('article')).toHaveCount(3);
  await expect.poll(()=>Boolean(download)).toBe(true);
  await pause(250); // Give the downloader time to publish its next sample.
  const quarter=data.length/4;
  download!.write(data.subarray(0,quarter));
  await expect(bar).toHaveAttribute('aria-valuenow','25');
  const indicator=bar.locator('[data-slot=progress-indicator]');
  await expect(indicator).toHaveCSS('transition-property','transform');
  expect((await card.boundingBox())!.height).toBe(initialHeight);
  await pause(230);
  download!.write(data.subarray(quarter,quarter*2));
  await expect(bar).toHaveAttribute('aria-valuenow','50');
  await page.emulateMedia({reducedMotion:'reduce'});
  await expect(indicator).toHaveCSS('transition-duration','0s');
  download!.end(data.subarray(quarter*2));
  await expect(card.getByText('更新完成',{exact:true})).toBeVisible();
  await expect(bar).toHaveAttribute('aria-valuenow','100');
  await expect(card.getByText('已加载',{exact:true})).toBeVisible();
  await expect(button).toBeEnabled();
  expect((await card.boundingBox())!.height).toBe(initialHeight);
 }finally{fixture.closeAllConnections();await new Promise<void>(resolve=>fixture.close(()=>resolve()));}
});

test('advanced cache presets save, preserve custom sizes and keep ad filtering on by default',async({page})=>{
 await login(page);
 const route=url+'/web/api/v1/config';
 const read=async()=>(await (await page.request.get(route)).json()).data.advanced;
 const original=await read();
 expect(original.ad_filter.enabled).toBe(true);
 expect(original.cache.size).toBe(4096);
 await page.getByRole('link',{name:'高级设置',exact:true}).click();
 const settings=page.locator('form').filter({has:page.getByRole('spinbutton',{name:'缓存条数',exact:true})});
 const preset=settings.getByRole('combobox',{name:'缓存档位',exact:true});
 const size=settings.getByRole('spinbutton',{name:'缓存条数',exact:true});
 const save=settings.getByRole('button',{name:'保存',exact:true});
 await expect(settings.getByRole('checkbox',{name:'广告过滤',exact:true})).toBeChecked();
 await expect(preset).toHaveValue('4096');
 try{
  await preset.selectOption('8192');
  await expect(size).toHaveValue('8192');
  await size.fill('');
  await save.click();
  expect(await size.evaluate((el:HTMLInputElement)=>el.validity.valueMissing)).toBe(true);
  await size.fill('6000');
  await expect(preset).toHaveValue('');
  await save.click();
  await expect(settings.getByRole('status').filter({hasText:'已保存'})).toBeVisible();
  expect(await read()).toEqual({...original,cache:{...original.cache,size:6000}});
  await page.reload();
  await expect(size).toHaveValue('6000');
  await expect(preset).toHaveValue('');
  await preset.selectOption('16384');
  await expect(size).toHaveValue('16384');
  await settings.getByRole('button',{name:'重置',exact:true}).click();
  await expect(size).toHaveValue('6000');
  await expect(preset).toHaveValue('');
 }finally{
  const restore=await page.request.patch(route,{headers:{Origin:url,'X-LynxDNS-Request':'1'},data:{advanced:{cache:original.cache}}});
  expect(restore.ok()).toBe(true);
 }
});

test('Geo schedule hides when off and preserves custom and selected schedules',async({page})=>{
 await login(page);
 const route=url+'/web/api/v1/config',headers={Origin:url,'X-LynxDNS-Request':'1'};
 const original=(await (await page.request.get(route)).json()).data.geo;
 const stored=async()=>(await (await page.request.get(route)).json()).data.geo;
 const custom='15 4 * * 1,3';
 try{
  expect((await page.request.patch(route,{headers,data:{geo:{auto_update:false,update_cron:custom}}})).ok()).toBe(true);
  await page.goto(url+'/geo');
  const toggle=page.getByRole('checkbox',{name:'自动更新'});
  const day=page.getByRole('combobox',{name:'更新日期',exact:true}),hour=page.getByRole('combobox',{name:'更新时间',exact:true});
  const save=page.getByRole('button',{name:'保存',exact:true});
  await expect(toggle).not.toBeChecked();
  await expect(day).toHaveCount(0);await expect(hour).toHaveCount(0);
  await expect(page.getByLabel(/数据目录/)).toHaveCount(0);
  await toggle.check();
  await expect(day).toHaveValue('custom');await expect(hour).toBeDisabled();
  await expect(page.getByLabel('当前计划表达式')).toHaveText(custom);
  await save.click();
  await expect(page.getByRole('status').filter({hasText:'已保存'})).toBeVisible();
  expect(await stored()).toMatchObject({auto_update:true,update_cron:custom});
  await day.selectOption({label:'周一至周五'});
  await expect(hour).toHaveValue('3');
  await hour.selectOption({label:'06:00'});
  await save.click();
  await expect(page.getByRole('status').filter({hasText:'已保存'})).toBeVisible();
  expect(await stored()).toMatchObject({auto_update:true,update_cron:'0 6 * * 1-5'});
  await page.reload();
  await expect(day).toHaveValue('1-5');await expect(hour).toHaveValue('6');
  await toggle.uncheck();
  await expect(hour).toHaveCount(0);
  await save.click();
  await expect(page.getByRole('status').filter({hasText:'已保存'})).toBeVisible();
  expect(await stored()).toMatchObject({auto_update:false,update_cron:'0 6 * * 1-5'});
  await toggle.check();
  await expect(day).toHaveValue('1-5');await expect(hour).toHaveValue('6');
  await expect(page.getByLabel(/数据目录/)).toHaveCount(0);
  await page.getByRole('link',{name:'高级设置',exact:true}).click();
  const directory=page.getByRole('textbox',{name:'Geo 数据目录',exact:true});
  await expect(directory).toHaveValue(original.data_dir);
  await expect(directory).toHaveAttribute('readonly','');
 }finally{
  expect((await page.request.patch(route,{headers,data:{geo:{auto_update:original.auto_update,update_cron:original.update_cron}}})).ok()).toBe(true);
 }
});

test('Geo sources validate, delete individually, reset and preserve an empty list after restart',async({page})=>{
 await login(page);
 const route=url+'/web/api/v1/config',headers={Origin:url,'X-LynxDNS-Request':'1'};
 const stored=async()=>(await (await page.request.get(route)).json()).data.geo;
 const {geosite_url:primary,geosite_backup_url:backups}=await stored();
 await page.goto(url+'/geo');
 const card=page.getByRole('group',{name:'GeoSite 域名库',exact:true});
 const rows=card.getByRole('listitem');
 const select=card.getByRole('combobox',{name:/选择下载源/});
 const add=card.getByRole('button',{name:'添加',exact:true});
 const input=card.getByRole('textbox',{name:/自定义地址/});
 const save=page.getByRole('button',{name:'保存',exact:true});
 const saved=page.getByRole('status').filter({hasText:'已保存'});
 try{
  await expect(select.locator('option').filter({hasText:'Loyalsoldier (GitHub)'})).toBeDisabled();
  await select.selectOption('custom');
  await input.fill('ftp://invalid.example/geo.dat');
  await add.click();
  await expect(input).toHaveAttribute('aria-invalid','true');
  await input.fill(primary);
  await input.press('Enter');
  await expect(card.getByRole('alert')).toHaveText('该下载源已添加。');
  await input.fill('https://mirror.example.test/geo.dat');
  await input.press('Enter');
  await expect(rows.last()).toContainText('https://mirror.example.test/geo.dat');
  await card.getByRole('button',{name:'删除主下载源',exact:true}).click();
  await expect(rows.first()).toContainText(backups[0]);
  await page.getByRole('button',{name:'重置',exact:true}).click();
  await expect(rows).toHaveCount(1+backups.length);
  await expect(rows.first()).toContainText(primary);
  for(const _ of backups) await card.getByRole('button',{name:'删除备用源 1',exact:true}).click();
  await save.click();
  await expect(saved).toBeVisible();
  expect((await stored()).geosite_backup_url??[]).toEqual([]);
  await stop();await start();await login(page);await page.goto(url+'/geo');
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText(primary);
  await card.getByRole('button',{name:'删除主下载源',exact:true}).click();
  await expect(card.getByText('未配置下载源，保存后将无法更新此数据。')).toBeVisible();
  await save.click();
  await expect(saved).toBeVisible();
  expect((await stored()).geosite_url).toBe('');
 }finally{
  expect((await page.request.patch(route,{headers,data:{geo:{geosite_url:primary,geosite_backup_url:backups}}})).ok()).toBe(true);
 }
});

test('routing templates merge loaded categories and saved rules drive DNS lookups',async({page})=>{
 await login(page);
 const configRoute='/web/api/v1/config';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const seeded=await page.request.patch(url+configRoute,{headers,data:{routing:{geosite:{domestic:['cn','bilibili'],remote:[],ad_filter:['category-ads-all']},geoip:{remote:['!cn']}},dns:{remote:[`udp://127.0.0.1:${upstream.address().port}`]}}});
 expect(seeded.ok()).toBeTruthy();
 await page.reload();
 await page.getByRole('link',{name:'分流规则',exact:true}).click();
 const section=(name:string)=>page.getByRole('region',{name,exact:true});
 const domestic=section('国内 DNS'),remote=section('远程 DNS');
 const save=page.getByRole('button',{name:'保存',exact:true});
 const templateButton=page.getByRole('button',{name:'规则模板',exact:true});
 await templateButton.click();
 const templates=page.getByRole('dialog',{name:'规则模板'});
 await expect(templates).toHaveAttribute('data-side','right');
 await expect(templates.getByRole('region',{name:'默认分流'}).getByText('geolocation-!cn',{exact:true})).toBeVisible();
 await expect(templates.getByRole('region',{name:'海外常用服务'}).getByText('netflix · 库中缺失',{exact:true})).toBeVisible();
 await expect(templates.getByRole('button',{name:'添加基础广告过滤模板'})).toBeDisabled();
 await templates.getByRole('button',{name:'添加默认分流模板'}).click();
 await expect(domestic.getByText('bilibili',{exact:true})).toBeVisible();
 await expect(domestic.getByText('cn',{exact:true})).toHaveCount(1);
 await expect(remote.getByText('geolocation-!cn',{exact:true})).toBeVisible();
 await templateButton.click();
 await expect(templates.getByRole('button',{name:'添加默认分流模板'})).toBeDisabled();
 await page.keyboard.press('Escape');
 await remote.getByRole('button',{name:'添加远程 DNS 分类'}).click();
 const picker=page.getByRole('dialog',{name:'添加远程 DNS 分类'});
 await expect(picker).toHaveAttribute('data-side','right');
 await expect(picker.getByRole('searchbox')).toBeFocused();
 await picker.getByRole('searchbox').fill('empty-fixture');
 await expect(picker.getByText('没有匹配的分类')).toBeVisible();
 await picker.getByRole('searchbox').fill('Telegram');
 await picker.getByRole('button',{name:'添加 telegram',exact:true}).click();
 await expect(picker.getByRole('button',{name:'已添加 telegram',exact:true})).toBeDisabled();
 await page.keyboard.press('Escape');
 await save.click();
 await expect(page.getByRole('status').filter({hasText:'已保存'})).toBeVisible();
 await page.reload();
 await expect(remote.getByText('telegram',{exact:true})).toBeVisible();
 await remote.getByRole('button',{name:'移除 远程 DNS telegram'}).click();
 await expect(remote.getByText('telegram',{exact:true})).toHaveCount(0);
 await page.getByRole('button',{name:'重置',exact:true}).click();
 await expect(remote.getByText('telegram',{exact:true})).toBeVisible();
 await expect(save).toBeDisabled();
 const saved=await (await page.request.get(url+configRoute)).json();
 expect(saved.data.routing.geoip.remote).toEqual(['!cn']);
 for(const [domain,action] of [['test.apple.fixture.example','domestic'],['test.telegram.fixture.example','remote']]){
  const res=await page.request.post(url+'/web/api/v1/dns/lookup',{headers,data:{domain,type:'A'}});
  expect(res.ok()).toBeTruthy();
  expect((await res.json()).data).toMatchObject({action,ips:['192.0.2.42']});
 }
});

test('live logs follow new entries, hold the reading position and recover after a refresh failure',async({page})=>{
  test.setTimeout(45_000);
  const timestamp=()=>new Date(Date.now()-new Date().getTimezoneOffset()*60000).toISOString().slice(0,19).replace('T',' ');
  const append=(message:string,level='INFO')=>appendFileSync(join(dir,'lynxdns.log'),`[${timestamp()}] ${level} ${message}\n`);
  for(let i=0;i<32;i++)append(`log-board-fixture ${i}`,i%3===0?'WARN':'INFO');
  await page.setViewportSize({width:1250,height:780});
  await login(page);
  await page.getByRole('link',{name:'运行日志',exact:true}).click();
  await page.getByRole('tab',{name:'运行日志'}).click();
  const board=page.getByRole('region',{name:'日志记录'});
  const status=(text:string)=>page.getByRole('status').getByText(text,{exact:true});
  const entry=(text:string)=>board.getByRole('cell',{name:text,exact:true});
  await expect(status('实时更新')).toBeVisible();
  await expect(entry('log-board-fixture 31')).toBeVisible();
  await expect.poll(()=>board.evaluate(el=>innerHeight-el.getBoundingClientRect().bottom)).toBeLessThan(115);
  const clearDisplay=page.getByRole('button',{name:'清空显示'});
  await clearDisplay.click();
  const clearDrawer=page.getByRole('alertdialog',{name:'清空显示'});
  await expect(clearDrawer).toHaveAttribute('data-side','right');
  await expect(clearDrawer).toContainText('原始轮转文件仍按保留规则管理');
  await page.mouse.click(10,100);
  await expect(clearDrawer).toBeVisible();
  await clearDrawer.getByRole('button',{name:'取消',exact:true}).click();
  await expect(clearDisplay).toBeFocused();
  await expect(entry('log-board-fixture 31')).toBeVisible();
  await expect(page.getByText(/^更新于/)).toBeVisible();
  append('log-board-live-first','ERROR');
  await expect(entry('log-board-live-first')).toBeVisible({timeout:7000});
  await expect(board.getByRole('row').nth(1)).toContainText('log-board-live-first');
  await expect.poll(()=>board.evaluate(el=>el.scrollTop)).toBe(0);

  await board.evaluate(el=>{el.scrollTop=270});
  await expect(status('查看旧日志')).toBeVisible();
  const oldPosition=await board.evaluate(el=>el.scrollTop);
  const settledRequests:string[]=[];
  page.on('request',r=>{if(r.method()==='GET'&&new URL(r.url()).pathname.endsWith('/web/api/v1/logs'))settledRequests.push(r.url())});
  append('log-board-read-hold');
  await new Promise(r=>setTimeout(r,2300));
  expect(settledRequests).toHaveLength(0);
  expect(await board.evaluate(el=>el.scrollTop)).toBe(oldPosition);
  await expect(entry('log-board-read-hold')).toHaveCount(0);
  await page.getByRole('button',{name:'回到最新',exact:true}).click();
  await expect(entry('log-board-read-hold')).toBeVisible();
  await expect(board).toBeFocused();

  await page.getByRole('button',{name:'暂停刷新',exact:true}).click();
  await expect(status('已暂停')).toBeVisible();
  const beforePause=settledRequests.length;
  append('log-board-manual-hold');
  await new Promise(r=>setTimeout(r,2300));
  expect(settledRequests).toHaveLength(beforePause);
  await expect(entry('log-board-manual-hold')).toHaveCount(0);
  await page.getByRole('button',{name:'恢复刷新',exact:true}).click();
  await expect(entry('log-board-manual-hold')).toBeVisible();

  let failed=true;
  await page.route('**/web/api/v1/logs?*',route=>failed?route.fulfill({status:503,json:{code:503,message:'测试：日志暂时无法读取'}}):route.continue());
  await expect(status('刷新失败')).toBeVisible({timeout:7000});
  await expect(entry('log-board-manual-hold')).toBeVisible();
  failed=false;
  await expect(status('实时更新')).toBeVisible({timeout:7000});
  const output=process.env.LYNX_UI_REVIEW_DIR;
  if(output)await page.screenshot({path:join(output,'live-logs-light-1250.png'),animations:'disabled'});
  await page.getByRole('tab',{name:'查询记录'}).click();
  await dnsQuery('live-log.acceptance.example');
  await expect(page.getByRole('region',{name:'查询记录列表'}).getByRole('cell',{name:'live-log.acceptance.example',exact:true})).toBeVisible({timeout:7000});
  if(output){
    await page.getByRole('tab',{name:'运行日志'}).click();
    await page.getByLabel('主题').selectOption('dark');
    await page.setViewportSize({width:390,height:844});
    await expect(status('实时更新')).toBeVisible();
    await expect.poll(()=>board.evaluate(el=>el.scrollWidth-el.clientWidth)).toBe(0);
    await expect(entry('log-board-manual-hold')).toBeInViewport();
    await expect(entry('log-board-manual-hold')).toHaveCSS('white-space','pre-wrap');
    await page.screenshot({path:join(output,'live-logs-dark-390.png'),animations:'disabled'});
  }
});

test('all console pages fit desktop and phone in both themes', async({page})=>{
  test.setTimeout(65_000);
  await page.emulateMedia({reducedMotion:'reduce'});
  const labelFor = ['概览','DNS 服务器','高级设置','分流规则','自定义规则','Geo 数据','运行日志','内核更新','查询测试'];
  const contentFor = ['运行状态','上游配置','解析与防护','匹配分组','规则列表','数据库状态','','版本管理',''];
  const output=process.env.LYNX_UI_REVIEW_DIR;
  const errors:string[]=[];
  page.on('pageerror',error=>errors.push(error.message));
  await page.setViewportSize({width:1440,height:920});
  await page.goto(url);
  await expect(page.getByRole('button',{name:'登录',exact:true})).toBeVisible();
  if(output)await page.screenshot({path:join(output,'login.png'),animations:'disabled'});
  await login(page);
  await dnsQuery('ui-review.acceptance.example');await dnsQuery('ui-review.acceptance.example');
  await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible({timeout:9000});
  await page.getByRole('link',{name:'自定义规则',exact:true}).click();
  const testDomain='visual-review.example';
  await page.getByRole('button',{name:'添加规则'}).click();
  await page.getByLabel('域名模式').fill(testDomain);
  await page.getByRole('button',{name:'添加',exact:true}).click();
  const row=page.getByRole('row',{name:new RegExp(testDomain)});
  await expect(row).toBeVisible();
  await page.getByRole('searchbox',{name:'搜索规则'}).fill('no-match');
  await expect(page.getByText('没有匹配的规则')).toBeVisible();
  await page.getByRole('searchbox',{name:'搜索规则'}).fill('visual-review');
  await expect(row).toBeVisible();
  await page.getByRole('searchbox',{name:'搜索规则'}).fill('');
  for(const [width,theme] of [[1440,'light'],[1440,'dark'],[390,'light'],[390,'dark']] as const){
    await page.setViewportSize({width,height:920});
    await page.getByLabel('主题').selectOption(theme);
    await expect(page.locator('html')).toHaveAttribute('data-theme',theme);
    for(const [i,label] of labelFor.entries()){
      if(width<768){await page.getByRole('button',{name:'切换导航'}).click();await expect(page.getByRole('dialog',{name:'控制台导航'})).toBeVisible();}
      await page.getByRole('link',{name:label,exact:true}).click();
      if(width<768)await expect(page.getByRole('dialog',{name:'控制台导航'})).toHaveCount(0);
      await expect(page.getByRole('heading',{level:1,name:label,exact:true})).toBeVisible();
      if(contentFor[i])await expect(page.getByRole('heading',{level:2,name:contentFor[i],exact:true})).toBeVisible();
      if(label==='运行日志')await expect(page.getByRole('tab',{name:'查询记录'})).toBeVisible();
      if(label==='查询测试')await expect(page.getByRole('textbox',{name:'测试域名'})).toBeVisible();
      await expect.poll(()=>page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      if(i===1)await expect.poll(async()=>Math.round((await page.getByRole('heading',{name:'默认解析',exact:true}).boundingBox())!.height)).toBeLessThanOrEqual(22);
      if(output && (width===1440||[0,1,3,4].includes(i))){
        if(i===0)await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible();
        await page.screenshot({path:join(output,`${['overview','dns','advanced','routing','rules','geo','logs','updates','lookup'][i]}-${theme}-${width}.png`),animations:'disabled',fullPage:true});
      }
    }
  }
  expect(errors).toEqual([]);
});


test('query trend distinguishes missing samples and the header stays at the top while scrolling',async({page})=>{
  const output=process.env.LYNX_UI_REVIEW_DIR;
  await page.setViewportSize({width:1440,height:780});
  const now=Math.floor(Date.now()/5000)*5000;
  await page.route('**/web/api/v1/metrics?*',async route=>{
    const range=new URL(route.request().url()).searchParams.get('range');
    const step=range==='1h'?30:5;
    const span=range==='5m'?300:range==='1h'?3600:900;
    const from=now-span*1000;
    const points=Array.from({length:span/step},(_,i)=>{
      if(i<8)return null;
      const active=range==='15m'&&i!==35;
      return {time:from+i*step*1000,qps:active?Math.round((Math.sin(i*.2)+1.25)*5+i*.04):0,p95_ms:active?8+i%9:null,timeout_pct:active?i%23===0?4:0:null};
    });
    await route.fulfill({json:{code:0,data:{from,step_seconds:step,points}}});
  });
  await login(page);
  await expect(page.getByRole('img',{name:'查询速率时间趋势'})).toBeVisible();
  await page.getByRole('tab',{name:'P95 延迟',exact:true}).click();
  await expect(page.getByRole('img',{name:'P95 延迟时间趋势'})).toBeVisible();
  await expect(page.getByRole('tab',{name:'P95 延迟',exact:true})).toHaveAttribute('aria-selected','true');
  await page.getByRole('tab',{name:'超时率',exact:true}).click();
  await expect(page.getByRole('img',{name:'超时率时间趋势'})).toBeVisible();
  await page.getByLabel('时间范围').selectOption('1h');
  await expect(page.getByText('该时段没有查询样本',{exact:true})).toBeVisible();
  await page.getByRole('tab',{name:'查询速率',exact:true}).click();
  await expect(page.getByRole('img',{name:'查询速率时间趋势'})).toBeVisible();
  await page.getByLabel('时间范围').selectOption('15m');
  await expect(page.getByRole('img',{name:'查询速率时间趋势'})).toBeVisible();
  await dnsQuery('trend-review.acceptance.example');
  await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible({timeout:9000});
  const header=page.getByRole('banner');
  for(const [width,height,theme] of [[1440,680,'light'],[1440,680,'dark'],[390,760,'dark']] as const){
    await page.getByLabel('主题').selectOption(theme);
    await page.setViewportSize({width,height});
    await page.evaluate(()=>scrollTo(0,0));
    await expect.poll(async()=>Math.round((await header.boundingBox())!.y)).toBeLessThanOrEqual(8);
    if(output)await page.screenshot({path:join(output,`trend-${theme}-${width}.png`),animations:'disabled'});
    await page.evaluate(()=>scrollTo(0,400));
    await expect.poll(()=>page.evaluate(()=>scrollY)).toBeGreaterThan(50);
    await expect.poll(async()=>Math.round((await header.boundingBox())!.y)).toBe(0);
    await expect(page.getByLabel('主题')).toBeInViewport();
    await expect.poll(()=>page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  }
});


test('shadcn navigation: desktop collapse, keyboard finder, and mobile sheet',async({page})=>{
  await page.setViewportSize({width:1300,height:820});
  await login(page);
  const menu=page.getByRole('button',{name:'切换导航'});
  await expect(menu).toHaveAttribute('aria-expanded','true');
  const content=page.locator('[data-sidebar=content]');
  await expect.poll(()=>content.evaluate(el=>el.scrollWidth-el.clientWidth)).toBe(0);
  const account=page.getByRole('button',{name:'账号菜单：root'});
  await expect(account.getByText('管理员')).toBeVisible();
  await expect(page.getByRole('banner').getByRole('button',{name:/退出/})).toHaveCount(0);
  await menu.click();await expect(menu).toHaveAttribute('aria-expanded','false');
  await expect(page.getByRole('link',{name:'DNS 服务器',exact:true})).toBeVisible();
  await page.reload();await expect(menu).toHaveAttribute('aria-expanded','false');
  await expect.poll(()=>content.evaluate(el=>el.scrollWidth-el.clientWidth)).toBe(0);
  await account.focus(); await page.keyboard.press('Enter');
  await expect(page.getByRole('menuitem',{name:'退出登录'})).toBeFocused();
  await page.keyboard.press('Escape'); await expect(account).toBeFocused();
  await page.keyboard.press('Control+k');
  const finder=page.getByRole('dialog',{name:'快速查找页面'});
  await expect(finder).toHaveAttribute('data-side','right');
  await expect(finder).toBeVisible();
  const field=finder.getByPlaceholder('搜索页面…');
  await expect(field).toBeFocused();
  await field.fill('Geo');await expect(finder.getByRole('option')).toHaveCount(1);
  await field.press('Enter');
  await expect(page.getByRole('heading',{level:1,name:'Geo 数据'})).toBeVisible();
  await expect(finder).toHaveCount(0);
  await expect(page.getByRole('button',{name:'快速查找页面'})).toBeFocused();
  await page.setViewportSize({width:390,height:760});
  await menu.click();
  const drawer=page.getByRole('dialog',{name:'控制台导航'});
  await expect(drawer.getByRole('link',{name:'Geo 数据'})).toHaveAttribute('aria-current','page');
  await drawer.getByRole('link',{name:'概览'}).click();
  await expect(drawer).toHaveCount(0);
  await expect(page.getByRole('heading',{level:1,name:'概览'})).toBeVisible();
  await page.setViewportSize({width:390,height:400});
  await menu.click();
  await expect.poll(()=>drawer.locator('[data-sidebar=content]').evaluate(el=>el.scrollWidth-el.clientWidth)).toBe(0);
  await expect.poll(()=>drawer.locator('[data-sidebar=content]').evaluate(el=>el.scrollHeight-el.clientHeight)).toBeGreaterThan(0);
  const mobileAccount=drawer.getByRole('button',{name:'账号菜单：root'});
  await expect(mobileAccount).toBeInViewport();
  await mobileAccount.click();
  await expect(page.getByRole('menuitem',{name:'退出登录'})).toBeInViewport();
  await page.getByRole('menuitem',{name:'退出登录'}).click();
  await expect(page.getByRole('button',{name:'登录',exact:true})).toBeVisible();
});


test('query log automatically pages without moving the snapshot and filters records beyond the latest page',async({page})=>{
  for(let i=0;i<93;i++)await dnsQuery(`page-fixture-${String(i).padStart(2,'0')}.acceptance.example`);
  await page.setViewportSize({width:1157,height:893});
  await login(page);
  await page.getByRole('link',{name:'运行日志',exact:true}).click();
  await expect(page.getByRole('tab',{name:'查询记录'})).toHaveAttribute('aria-selected','true');
  await expect(page.getByRole('heading',{name:'日志',exact:true})).toHaveCount(0);
  const board=page.getByRole('region',{name:'查询记录列表'});
  const table=board.getByRole('table');
  const status=(text:string)=>page.getByRole('status').getByText(text,{exact:true});
  const cell=(text:string)=>board.getByRole('cell',{name:text,exact:true});
  await expect(table).toHaveAttribute('aria-rowcount','41');
  await expect(cell('page-fixture-92.acceptance.example')).toBeVisible();
  const remaining=()=>board.evaluate(el=>innerHeight-el.getBoundingClientRect().bottom);
  await expect.poll(remaining).toBeLessThan(64);
  const original=(await board.boundingBox())!.height;
  await page.setViewportSize({width:1157,height:1080});
  await expect.poll(remaining).toBeLessThan(64);
  await expect.poll(async()=>(await board.boundingBox())!.height).toBeGreaterThan(original+175);
  await page.setViewportSize({width:390,height:700});
  await expect.poll(remaining).toBeLessThan(48);
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBe(390);
  await page.setViewportSize({width:1157,height:893});
  await expect.poll(remaining).toBeLessThan(64);
  const headingY=(await board.getByRole('columnheader',{name:'时间',exact:true}).boundingBox())!.y;
  const older=page.waitForResponse(response=>new URL(response.url()).searchParams.has('before')&&response.ok());
  await board.evaluate(el=>{el.scrollTop=el.scrollHeight});
  await older;
  await expect(status('查看旧记录')).toBeVisible();
  await expect(table).toHaveAttribute('aria-rowcount','81');
  await expect(cell('page-fixture-53.acceptance.example')).toBeInViewport();
  expect((await board.getByRole('columnheader',{name:'时间',exact:true}).boundingBox())!.y).toBeCloseTo(headingY,0);
  expect(await table.getByRole('row').count()).toBeLessThan(40);
  await dnsQuery('new-while-browsing.acceptance.example');
  await expect(cell('new-while-browsing.acceptance.example')).toHaveCount(0);
  await page.getByRole('button',{name:'回到最新'}).click();
  await expect(cell('new-while-browsing.acceptance.example')).toBeVisible();
  await page.getByRole('searchbox',{name:'域名',exact:true}).fill('page-fixture-00');
  await page.getByRole('searchbox',{name:'客户端 IP'}).fill('127.0.0.1');
  await page.getByRole('combobox',{name:'记录类型'}).selectOption('A');
  await page.getByRole('searchbox',{name:'上游地址'}).fill('127.0.0.1');
  await expect(cell('page-fixture-00.acceptance.example')).toBeVisible();
  const action=await table.getByRole('row').nth(1).getByRole('cell').nth(5).innerText();
  await page.getByRole('combobox',{name:'动作',exact:true}).selectOption({label:action});
  await expect(cell('page-fixture-00.acceptance.example')).toBeVisible();
  await page.getByRole('combobox',{name:'记录类型'}).selectOption('AAAA');
  await expect(page.getByText('没有匹配的查询记录')).toBeVisible();
  await page.getByRole('button',{name:'清除筛选'}).click();
  await expect(table).toHaveAttribute('aria-rowcount','41');
});

test('query log shows actual DNS answers for both uncached queries and cache hits',async({page})=>{
  const domain='cache-answers.acceptance.example';
  await dnsQuery(domain);
  await dnsQuery(domain);
  await login(page);
  await page.getByRole('link',{name:'运行日志',exact:true}).click();
  const filtered=page.waitForResponse(r=>r.ok()&&r.url().includes('/queries/history')&&new URL(r.url()).searchParams.get('domain')===domain);
  await page.getByRole('searchbox',{name:'域名',exact:true}).fill(domain);
  await filtered;
  const rows=page.getByRole('table',{name:'查询记录'}).getByRole('row');
  const matchingRows=rows.filter({has:page.getByRole('cell',{name:domain,exact:true})});
  const cached=matchingRows.filter({hasText:'缓存命中'});
  await expect(cached).toHaveCount(1);
  const preview=cached.getByRole('button',{name:`查看 ${domain} 的解析结果，2 条`});
  await expect(preview).toContainText('192.0.2.42');
  await expect(preview).toContainText('+1');
  await expect(cached.getByRole('cell').last()).toHaveText('—');
  const resolved=matchingRows.filter({hasText:'默认解析'});
  await expect(resolved.getByRole('cell').last()).toHaveText(/^127\.0\.0\.1:\d+$/);
  await expect(resolved).toContainText('192.0.2.42');
  await preview.focus();
  await page.keyboard.press('Enter');
  const drawer=page.getByRole('dialog',{name:'解析结果'});
  await expect(drawer.getByRole('listitem')).toHaveText(['192.0.2.42','192.0.2.43']);
  await page.keyboard.press('Escape');
  await expect(drawer).toBeHidden();
  await expect(preview).toBeFocused();
});

test('query log keeps long timings separate and shares wide-screen space among text columns',async({page})=>{
  await page.setViewportSize({width:1157,height:893});
  await login(page);
  await page.route('**/web/api/v1/queries/history*',route=>route.fulfill({json:{code:0,data:{entries:[{
    id:'1',timestamp:'2026-11-30T16:59:25+08:00',domain:'api.long-subdomain.acceptance.example',type:'HTTPS',
    client_ip:'127.0.0.1:54821',action:'domestic',latency_ms:1234.56,server_used:'https://dns.example.com/dns-query',ips:['HTTPS:example.com.'],
  }]}}}));
  await page.getByRole('link',{name:'运行日志',exact:true}).click();
  const board=page.getByRole('region',{name:'查询记录列表'});
  const row=board.getByRole('row').nth(1);
  await expect(row.getByRole('cell').nth(6)).toHaveText(/234\.56 ms$/);
  const dimensions=()=>row.evaluate(el=>{
    const table=el.closest('table')!, board=table.parentElement!;
    const cells=Array.from(el.querySelectorAll('td'),td=>{
      const container=td.firstElementChild!;
      const clip=container.matches('.truncate')?container:container.querySelector('.truncate');
      const text=document.createRange();text.selectNodeContents(clip??container);
      const box=text.getBoundingClientRect();
      const clippingBox=clip?.getBoundingClientRect();
      // Range reports the entire text even when a platform font triggers ellipsis.
      const left=clippingBox?Math.max(box.left,clippingBox.left):box.left;
      const right=clippingBox?Math.min(box.right,clippingBox.right):box.right;
      return {left,right,width:td.getBoundingClientRect().width,visible:!clip||clip.scrollWidth<=clip.clientWidth};
    });
    return {cells,overflow:board.scrollWidth-board.clientWidth, upstreamStart:(cells[7].left-table.getBoundingClientRect().left)/table.getBoundingClientRect().width};
  });
  const compact=await dimensions();
  expect(compact.overflow).toBeLessThanOrEqual(1);
  expect(compact.cells[0].visible).toBe(true);
  expect(compact.cells[4].left-compact.cells[3].right).toBeGreaterThan(8);
  expect(compact.cells[6].visible).toBe(true);
  expect(compact.cells[7].left-compact.cells[6].right).toBeGreaterThanOrEqual(24);
  await page.getByLabel('主题').selectOption('dark');
  for(const width of [1920,2560]){
    await page.setViewportSize({width,height:1000});
    const wide=await dimensions();
    expect(wide.overflow).toBeLessThanOrEqual(1);
    for(const index of [1,4,7]){
      expect(wide.cells[index].width).toBeGreaterThan(compact.cells[index].width+80);
      expect(wide.cells[index].visible,`column ${index} at ${width}px: ${JSON.stringify(wide.cells[index])}`).toBe(true);
    }
    expect(wide.upstreamStart).toBeGreaterThan(.72);
  }
  await page.setViewportSize({width:390,height:700});
  expect(await page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  expect((await dimensions()).overflow).toBeGreaterThan(0);
  await board.evaluate(el=>{el.scrollLeft=el.scrollWidth});
  await expect(row.getByRole('cell').nth(7)).toBeInViewport();
});

const screenshotDir=process.env.LYNX_README_SCREENSHOTS;
test('capture README from the real console using local fixture data',async({page})=>{
 test.skip(!screenshotDir,'Set LYNX_README_SCREENSHOTS to regenerate the documentation preview');
 const output=resolve(screenshotDir!);
 mkdirSync(output,{recursive:true});
 await page.setViewportSize({width:1440,height:900});
 await page.emulateMedia({colorScheme:'light'});
 await login(page);
 await page.getByLabel('主题').selectOption('light');
 await page.getByRole('link',{name:'自定义规则',exact:true}).click();
 const domains=['ads.example.com','tracker.example.net','telemetry.example.org'];
 for(const name of domains){
  await page.getByRole('button',{name:'添加规则'}).click();
  await page.getByLabel('域名模式').fill(name);
  await page.getByRole('button',{name:'添加',exact:true}).click();
  await expect(page.getByRole('row',{name:new RegExp(name.replaceAll('.','\\.'))})).toBeVisible();
 }
 const capture=async (name:string)=>{
  await page.evaluate(()=>document.fonts.ready.then(()=>undefined));
  await page.screenshot({path:join(output,`${name}.png`),animations:'disabled'});
 };
 await capture('rules');
 for(let i=0;i<24;i++)await dnsQuery(['www.example.com','docs.example.net','assets.example.org','img.example.com',...domains][i%7]);
 await page.getByRole('link',{name:'概览',exact:true}).click();
 await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible({timeout:9000});
 await capture('overview');
 await page.getByRole('link',{name:'DNS 服务器',exact:true}).click();
 await expect(page.getByRole('group',{name:'国内 DNS',exact:true})).toBeVisible();
 await capture('dns');
 await page.getByRole('link',{name:'运行日志',exact:true}).click();
 await expect(page.getByRole('region',{name:'查询记录列表'}).getByRole('cell',{name:'www.example.com',exact:true}).first()).toBeVisible();
 await capture('logs');
});
