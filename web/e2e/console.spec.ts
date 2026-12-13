import {test,expect,type Page} from '@playwright/test';
import {execFileSync,spawn,type ChildProcess} from 'node:child_process';
import {mkdtempSync,mkdirSync,appendFileSync,writeFileSync,readFileSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';
import net from 'node:net';
import dgram from 'node:dgram';
import {Resolver as DNSResolver} from 'node:dns/promises';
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
 await page.goto(url);await expect(page.getByLabel('登录身份')).toHaveCount(0);await expect(page.getByLabel('账号',{exact:true})).toHaveValue('root');await page.getByLabel('账号',{exact:true}).fill(username);await page.getByLabel('密码',{exact:true}).fill(password);await page.getByRole('button',{name:'登录',exact:true}).click();await expect(page.getByRole('button',{name:'切换导航',exact:true})).toBeVisible();
}
async function setTheme(page:Page,theme:'system'|'light'|'dark'){
 await page.getByRole('button',{name:'主题',exact:true}).click();
 await page.getByRole('menuitemradio',{name:{system:'跟随系统',light:'浅色',dark:'深色'}[theme],exact:true}).click();
}
const notifications=(page:Page)=>page.getByRole('region',{name:/^操作提示/});
const savedToast=(page:Page)=>notifications(page).getByText('已保存',{exact:true}).last();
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
   if(msg[12]===12&&msg.subarray(13,25).toString()==='redirect-ttl')records[0].writeUInt32BE(600,6);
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
 await login(page);
 const header=page.getByRole('banner');
 await expect(header.getByRole('status')).toHaveText('运行中');
 await expect(header.getByRole('status')).toHaveAttribute('data-status','ok');
 const version=(await (await page.request.get(url+'/web/api/v1/version')).json()).data.version;
 await expect(header.getByTitle('内核版本',{exact:true})).toContainText(version);
 const range=page.getByLabel('时间范围');
 await expect(range).toHaveValue('5m');
 expect(calls).toContain(url+'/web/api/v1/metrics?range=5m');
 const navLinks=await page.getByRole('navigation',{name:'控制台'}).getByRole('link').allTextContents();
 expect(navLinks).toEqual(['概览','运行日志','DNS 服务器','分流规则','Geo 数据','DNS 过滤','自定义规则','高级设置','内核更新']);
 await setTheme(page,'dark');await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
 await page.reload();await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
 await setTheme(page,'system');await page.emulateMedia({colorScheme:'light'});await expect(page.locator('html')).toHaveAttribute('data-theme','light');
 await page.emulateMedia({colorScheme:'dark'});await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
 const domain='very-long-dashboard-rank-hostname-for-ellipsis-check.chart.acceptance.example';
 await dnsQuery(domain);await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible({timeout:9000});
 await expect(page.getByRole('heading',{name:'查询统计',exact:true})).toHaveCount(0);
 const runtime=page.locator('section').filter({has:page.getByRole('heading',{name:'运行状态',exact:true})});
 await expect(runtime.getByText('查询次数',{exact:true})).toHaveCount(0);
 await expect(runtime.getByText('运行中',{exact:true})).toHaveCount(0);
 for(const name of ['拦截次数','广告拦截','规则拦截','防泄漏拦截'])await expect(runtime.getByText(name,{exact:true})).toBeVisible();
 await expect(runtime.getByText('平均记录耗时',{exact:true})).toHaveCount(0);
 const latencyCard=runtime.getByText('P95 延迟',{exact:true}).locator('xpath=ancestor::div[@data-slot="card"][1]');
 await expect(latencyCard.getByText('平均延迟',{exact:true})).toBeVisible();
 for(const name of ['客户端排行','请求域名排行','被拦截域名排行'])await expect(page.getByRole('heading',{name,exact:true})).toBeVisible();
 const ranked=page.getByRole('table',{name:'请求域名排行'}).getByRole('cell',{name:domain,exact:true});
 await expect(ranked).toBeVisible({timeout:9000});
 await expect(ranked).toHaveAttribute('title',domain);
 await expect(page.getByRole('table',{name:'客户端排行'}).getByRole('cell',{name:'127.0.0.1',exact:true})).toBeVisible();
 await expect.poll(async()=>{
  await dnsQuery(domain);
  return page.getByRole('img',{name:'P95 延迟趋势',exact:true}).isVisible();
 },{timeout:15000,intervals:[1000]}).toBe(true);
 for(const name of ['分时查询量趋势','每秒查询量趋势','缓存命中率趋势','P95 延迟趋势','成功率趋势','超时率趋势']){
  await expect(page.getByRole('img',{name,exact:true})).toBeVisible({timeout:9000});
 }
 const metricsResponse=page.waitForResponse(response=>response.url()===url+'/web/api/v1/metrics?range=1h'&&response.ok());
 await page.getByLabel('时间范围').selectOption('1h');await expect(page).toHaveURL(/range=1h/);
 await metricsResponse;
 const totals=(await (await page.request.get(url+'/web/api/v1/overview')).json()).data.totals;
 const duration=(value:number|null|undefined)=>value==null?'—':`${value.toLocaleString('zh-CN',{maximumFractionDigits:2})} ms`;
 await expect(latencyCard.locator('dd')).toHaveText([duration(totals.p95_ms),duration(totals.avg_ms)],{timeout:9000});
 await expect(page.locator('p').filter({hasText:/^最近 (15 分钟|1 小时)$/})).toHaveCount(0);
 await expect(ranked).toBeVisible();
 await page.getByRole('button',{name:'暂停刷新'}).click();await expect(page.getByRole('button',{name:'恢复刷新'})).toBeVisible();
 await page.setViewportSize({width:390,height:800});await expect.poll(()=>page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
 await expect(ranked).toHaveCSS('white-space','nowrap');
 await expect(ranked).toHaveCSS('text-overflow','ellipsis');
 await expect.poll(()=>ranked.evaluate(cell=>cell.scrollWidth>cell.clientWidth)).toBe(true);
 expect(errors).toEqual([]);
});
test('overview retention updates the archive window and is read-only for observers',async({page})=>{
 await login(page);
 const endpoint=url+'/web/api/v1/overview';
 const overview=async()=>(await (await page.request.get(endpoint)).json()).data;
 const initial=await overview();
 expect(initial.retention_days).toBe(7);
 expect(initial.window.to-initial.window.from).toBeGreaterThanOrEqual(7*86400000);
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 expect((await page.request.patch(endpoint+'/retention',{headers,data:{retention_days:91}})).status()).toBe(400);
 await expect(page.getByRole('button',{name:/统计保留/})).toHaveCount(0);
 await page.getByRole('link',{name:'高级设置',exact:true}).click();
 const section=page.locator('section').filter({has:page.getByRole('heading',{name:'概览统计',exact:true})});
 const period=section.getByRole('combobox',{name:'保留周期',exact:true});
 const custom=section.getByLabel('保留天数',{exact:true});
 await expect(period).toHaveValue('7');
 await period.selectOption('30');
 await section.getByRole('button',{name:'重置',exact:true}).click();
 await expect(period).toHaveValue('7');
 await period.selectOption('');
 await custom.fill('3');
 await expect(section.getByText('保存后会清理超出新周期的统计数据。')).toBeVisible();
 await section.getByRole('button',{name:'保存',exact:true}).click();
 await expect(savedToast(page)).toBeVisible();
 const changed=await overview();
 expect(changed.retention_days).toBe(3);
 expect(changed.window.to-changed.window.from).toBeLessThan(4*86400000);
 await page.reload();
 await expect(period).toHaveValue('');
 await expect(custom).toHaveValue('3');
 expect((await page.request.patch(endpoint+'/retention',{headers,data:{retention_days:7}})).ok()).toBe(true);
 await page.getByRole('button',{name:'账号菜单：root'}).click();
 await page.getByRole('menuitem',{name:'退出登录'}).click();
 await login(page,observer,'observer');
 await page.getByRole('link',{name:'高级设置',exact:true}).click();
 await expect(page.getByText('统计保留 7 天',{exact:true})).toBeVisible();
 await expect(period).toHaveCount(0);
 await expect(section.getByRole('button',{name:'清空统计',exact:true})).toHaveCount(0);
 expect((await page.request.patch(endpoint+'/retention',{headers,data:{retention_days:30}})).status()).toBe(403);
 expect((await page.request.delete(endpoint+'/statistics',{headers})).status()).toBe(403);
 expect((await page.request.delete(url+'/web/api/v1/dns/cache',{headers})).status()).toBe(403);
 expect((await page.request.patch(url+'/web/api/v1/config',{headers,data:{geo:{data_dir:join(dir,'observer-data')}}})).status()).toBe(403);
});
test('clear overview statistics and start counting DNS traffic again',async({page})=>{
 await login(page);
 const api=url+'/web/api/v1';
 const overview=async()=>(await (await page.request.get(api+'/overview')).json()).data;
 const previousDomain='before-overview-clear.test';
 await dnsQuery(previousDomain);
 const before=await overview();
 expect(before.totals.queries).toBeGreaterThan(0);

 await page.getByRole('link',{name:'高级设置',exact:true}).click();
 const section=page.locator('section').filter({has:page.getByRole('heading',{name:'概览统计',exact:true})});
 await expect(section.locator('.actions').getByRole('button')).toHaveText(['保存','重置','清空统计']);
 const clear=section.getByRole('button',{name:'清空统计',exact:true});
 const confirm=page.getByRole('alertdialog',{name:'清空统计'});
 await clear.click();
 await confirm.getByRole('button',{name:'取消',exact:true}).click();
 expect((await overview()).totals.queries).toBe(before.totals.queries);

 await clear.click();
 await confirm.getByRole('button',{name:'确认',exact:true}).click();
 await expect(notifications(page).getByText('已清空统计',{exact:true})).toBeVisible();
 const empty=await overview();
 expect(empty.retention_days).toBe(before.retention_days);
 expect(empty.totals.queries).toBe(0);
 expect(empty.by_action).toEqual({});
 expect(empty.window.points.every((point:unknown)=>point===null)).toBe(true);
 expect([empty.clients,empty.domains,empty.blocked_domains]).toEqual([[],[],[]]);
 const history=(await (await page.request.get(api+'/queries/history',{params:{domain:previousDomain}})).json()).data;
 expect(history.entries.some((entry:{domain:string})=>entry.domain===previousDomain)).toBe(true);

 const freshDomain='after-overview-clear.test';
 await dnsQuery(freshDomain);
 const recorded=await overview();
 expect(recorded.totals.queries).toBe(1);
 expect(recorded.domains).toEqual([{name:freshDomain,count:1}]);
 const refreshed=page.waitForResponse(response=>response.url()===api+'/overview'&&response.ok(),{timeout:10000});
 await page.getByRole('link',{name:'概览',exact:true}).click();
 await refreshed;
 await expect(page.getByRole('table',{name:'请求域名排行'}).getByRole('cell',{name:freshDomain,exact:true})).toBeVisible();
 await expect(page.getByRole('table',{name:'请求域名排行'}).getByRole('cell',{name:previousDomain,exact:true})).toHaveCount(0);
});
test('overview query distribution keeps distinct category colors across themes and sorting',async({page})=>{
 const actions=['cache_hit','domestic','remote','ad_block','leak_block','rule_block','redirected','default','failed'];
 let reverseRanking=false;
 await page.route('**/web/api/v1/overview',async route=>{
  const response=await route.fetch();
  const json=await response.json();
  json.data.by_action=Object.fromEntries(actions.map((action,index)=>[action,reverseRanking?index+1:actions.length-index]));
  json.data.totals.queries=45;
  await route.fulfill({response,json});
 });
 await login(page);

 const distribution=page.locator('section').filter({has:page.getByRole('heading',{name:'查询分布',exact:true})});
 const legend=distribution.getByRole('listitem');
 const sectors=distribution.getByRole('img',{name:'查询分布环图'}).locator('path.recharts-sector');
 async function palette(){
  await expect(legend).toHaveCount(actions.length);
  await expect(sectors).toHaveCount(actions.length);
  const labelsAndColors=await legend.evaluateAll(items=>items.map(item=>[
   item.firstElementChild!.textContent!,getComputedStyle(item.querySelector('i')!).backgroundColor,
  ]));
  const legendColors=labelsAndColors.map(([,color])=>color);
  expect(new Set(legendColors).size).toBe(actions.length);
  expect(await sectors.evaluateAll(paths=>paths.map(path=>getComputedStyle(path).fill))).toEqual(legendColors);
  return Object.fromEntries(labelsAndColors);
 }
 await setTheme(page,'light');
 await expect(page.locator('html')).toHaveAttribute('data-theme','light');
 await palette();
 await setTheme(page,'dark');
 await expect(page.locator('html')).toHaveAttribute('data-theme','dark');
 const darkPalette=await palette();

 reverseRanking=true;
 await page.reload();
 await expect(legend.first()).toContainText('失败');
 expect(await palette()).toEqual(darkPalette);
});

test('overview fills the client ranking card and keeps independent scrolling',async({page})=>{
 await page.setViewportSize({width:1168,height:893});
 let clients=10;
 await page.route('**/web/api/v1/overview',async route=>{
  const response=await route.fetch();
  const json=await response.json();
  for(const key of ['clients','domains','blocked_domains']){
   json.data[key]=Array.from({length:key==='clients'?clients:10},(_,index)=>({name:`${key}-${index}.example`,count:key==='clients'&&clients===1?55:10-index}));
  }
  json.data.by_action={ad_block:20,rule_block:15,redirected:10,default:10};
  json.data.totals.queries=55;
  await route.fulfill({response,json});
 });
 await login(page);
 const dnsTable=page.getByRole('region',{name:'DNS 服务器状态表',exact:true});
 const frame=(node:HTMLElement)=>{
  const css=getComputedStyle(node);
  return [css.borderWidth,css.borderStyle,css.borderColor,css.borderTopLeftRadius,css.borderBottomRightRadius];
 };
 const dnsFrame=await dnsTable.evaluate(frame);
 expect(dnsFrame[0]).toBe('1px');
 expect(parseFloat(dnsFrame[3])).toBeGreaterThan(0);
 const titles=['客户端排行','请求域名排行','被拦截域名排行'];
 const regions=titles.map(name=>page.getByRole('region',{name,exact:true}));
 for(const [index,region] of regions.entries()){
  expect(await region.evaluate(frame)).toEqual(dnsFrame);
  await expect(region.getByRole('columnheader').first()).toHaveCSS('box-shadow',/inset/);
  await expect.poll(()=>region.evaluate(node=>node.scrollHeight-node.clientHeight)).toBeGreaterThan(0);
  const row=region.getByRole('row').nth(1);
  await expect(row.getByText('10',{exact:true})).toBeVisible();
  await expect(row.getByText(index===2?'28.6%':'18.2%',{exact:true})).toBeVisible();
  const track=row.locator('[data-slot="progress"]');
  const bar=await track.evaluate(node=>{
   const bounds=node.getBoundingClientRect();
   const fill=node.querySelector('[data-slot="progress-indicator"]')!.getBoundingClientRect();
   return {
    share:(Math.min(bounds.right,fill.right)-Math.max(bounds.left,fill.left))/bounds.width,
    belowText:bounds.top>=node.previousElementSibling!.getBoundingClientRect().bottom,
   };
  });
  expect(bar.belowText).toBe(true);
  expect(bar.share).toBeCloseTo(index===2?10/35:10/55,2);
  expect(await region.evaluate(node=>{
   const title=node.closest('[data-slot=card]')!.querySelector('h2')!;
   return node.getBoundingClientRect().top-title.getBoundingClientRect().bottom;
  })).toBeCloseTo(20);
 }
 const headings=await page.locator('main h2').allTextContents();
 const distribution=headings.indexOf('查询分布');
 expect(headings.slice(distribution,distribution+5)).toEqual(['查询分布',titles[0],'DNS 服务器状态',...titles.slice(1)]);
 const section=(name:string)=>page.locator('section').filter({has:page.getByRole('heading',{name,exact:true})});
 const positions=()=>Promise.all([section('查询分布').boundingBox(),section(titles[0]).boundingBox()]);
 const [chart,client]=await positions();
 expect(client!.y).toBeCloseTo(chart!.y);
 expect(client!.width).toBeCloseTo(chart!.width);
 expect(client!.x).toBeGreaterThan(chart!.x+chart!.width);
 expect(client!.height).toBeCloseTo(chart!.height);
 const [list,domains,blocked]=regions;
 await expect.poll(()=>list.evaluate(node=>{
  const card=node.closest<HTMLElement>('[data-slot=card]')!;
  const {paddingBottom,borderBottomWidth}=getComputedStyle(card);
  return Math.abs(card.getBoundingClientRect().bottom-node.getBoundingClientRect().bottom-parseFloat(paddingBottom)-parseFloat(borderBottomWidth));
 })).toBeLessThanOrEqual(1);
 await expect.poll(()=>list.evaluate(node=>node.clientHeight)).toBeGreaterThan(240);
 await list.hover();
 await page.mouse.wheel(0,160);
 await expect.poll(()=>list.evaluate(node=>node.scrollTop)).toBeGreaterThan(0);
 await expect.poll(()=>list.evaluate(node=>{
  const head=node.querySelector('thead')!;
  return Math.abs(head.getBoundingClientRect().top-node.getBoundingClientRect().top-node.clientTop);
 })).toBeLessThanOrEqual(1);
 expect(await domains.evaluate(node=>node.scrollTop)).toBe(0);
 expect(await blocked.evaluate(node=>node.scrollTop)).toBe(0);
 await list.focus();
 await page.keyboard.press('End');
 await expect.poll(()=>list.evaluate(node=>node.scrollHeight-node.clientHeight-node.scrollTop)).toBeLessThanOrEqual(1);
 // A short window lets even the rankings at the end of the page scroll under the banner.
 await page.setViewportSize({width:1168,height:240});
 for(const [index,region] of regions.entries()){
  const layers=await region.evaluate(node=>{
   const banner=document.querySelector('[role="banner"]')!;
   const head=node.querySelector('thead')!;
   const bannerHeight=banner.getBoundingClientRect().height;
   window.scrollBy(0,head.getBoundingClientRect().top-bannerHeight/2);
   const headerRect=banner.getBoundingClientRect();
   const tableRect=head.getBoundingClientRect();
   const top=Math.max(headerRect.top,tableRect.top);
   const bottom=Math.min(headerRect.bottom,tableRect.bottom);
   const stack=top<bottom?document.elementsFromPoint(tableRect.left+tableRect.width/2,(top+bottom)/2):[];
   return {tableUnderBanner:stack.some(element=>head.contains(element)),bannerOnTop:banner.contains(stack[0]??null)};
  });
  expect(layers,titles[index]).toEqual({tableUnderBanner:true,bannerOnTop:true});
 }
 await page.setViewportSize({width:390,height:844});
 await expect.poll(async()=>{
  const [chart,client]=await positions();
  return client!.x===chart!.x&&client!.y>chart!.y+chart!.height;
 }).toBe(true);
 await expect.poll(()=>list.evaluate(node=>node.clientHeight)).toBeLessThanOrEqual(240);
 await expect.poll(()=>list.evaluate(node=>node.scrollHeight-node.clientHeight)).toBeGreaterThan(0);
 for(const region of regions)await expect.poll(()=>region.evaluate(node=>node.scrollWidth-node.clientWidth)).toBe(0);
 clients=1;
 await page.setViewportSize({width:1168,height:893});
 await page.reload();
 await expect(list.getByRole('row')).toHaveCount(2);
 await expect(list.getByText('100.0%',{exact:true})).toBeVisible();
 await expect(list.locator('[data-slot="progress"]')).toHaveAttribute('data-state','complete');
 expect(await list.evaluate(node=>({
  overflow:node.scrollHeight-node.clientHeight,
  gap:node.getBoundingClientRect().bottom-node.querySelector('table')!.getBoundingClientRect().bottom,
 }))).toEqual({overflow:0,gap:1});
});
test('console language switches across pages and persists after reload',async({page})=>{
 await login(page);
 await page.getByRole('button',{name:'语言',exact:true}).focus();
 await page.keyboard.press('Enter');
 await expect(page.getByRole('menuitemradio',{name:'简体中文'})).toHaveAttribute('aria-checked','true');
 await page.getByRole('menuitemradio',{name:'English'}).click();
 await expect(page.locator('html')).toHaveAttribute('lang','en');
 await expect(page.getByRole('heading',{name:'Service status',exact:true})).toBeVisible();
 await page.getByRole('link',{name:'Geo data',exact:true}).click();
 await expect(page.getByRole('heading',{name:'Database status',exact:true})).toBeVisible();
 await expect(page.getByRole('tab',{name:'DNS allowlists'})).toHaveCount(0);
 await page.getByRole('link',{name:'DNS filtering',exact:true}).click();
 await expect(page.getByRole('heading',{name:'DNS filtering',exact:true})).toBeVisible();
 await expect(page.getByRole('button',{name:'Bulk filter rules',exact:true})).toHaveCount(0);
 await expect(page.getByRole('tab',{name:'DNS allowlists'})).toBeVisible();
 await page.reload();
 await page.getByRole('button',{name:'Language',exact:true}).click();
 await expect(page.getByRole('menuitemradio',{name:'English'})).toHaveAttribute('aria-checked','true');
 await page.keyboard.press('Escape');
 await page.getByRole('link',{name:'Custom rules',exact:true}).click();
 await expect(page.getByRole('button',{name:'Bulk filter rules',exact:true})).toBeVisible();
 await page.getByRole('link',{name:'Advanced settings',exact:true}).click();
 await expect(page.getByRole('heading',{name:'Resolution and protection'})).toBeVisible();
 await page.setViewportSize({width:390,height:844});
 await expect.poll(()=>page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
 await page.getByRole('button',{name:'Language',exact:true}).click();
 await page.getByRole('menuitemradio',{name:'简体中文'}).click();
 await expect(page.getByRole('heading',{name:'解析与防护'})).toBeVisible();
});
test('filter subscription shows the upstream HTTP error and keeps the active list',async({page})=>{
 let unavailable=false;
 const fixture=http.createServer((_,res)=>{
  res.statusCode=unavailable?503:200;
  res.end(unavailable?'Unavailable':'||subscription-status.fixture.example^\n');
 });
 await new Promise<void>(resolve=>fixture.listen(0,'127.0.0.1',resolve));
 const endpoint=url+'/web/api/v1/geo/filter-lists';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const name='Fixture subscription status';
 let id:string|undefined;
 try{
  await login(page);
  const created=await page.request.post(endpoint,{headers,data:{name,url:`http://127.0.0.1:${(fixture.address() as net.AddressInfo).port}/list`,kind:'block',enabled:true}});
  expect(created.ok()).toBe(true);
  id=(await created.json()).data.id;
  await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
  const row=page.getByRole('row').filter({hasText:name});
  const status=row.getByRole('status');
  await expect(status).toHaveText('已生效');
  unavailable=true;
  await row.getByRole('button',{name:/^管理 /}).click();
  await row.getByRole('button',{name:`更新 ${name}`,exact:true}).click();
  await expect(status).toContainText('更新失败');
  await expect(status).toContainText('清单来源返回 HTTP 503。');
  await expect(status).toContainText('沿用上次成功载入的规则');
  unavailable=false;
  await row.getByRole('button',{name:`更新 ${name}`,exact:true}).click();
  await expect(status).toHaveText('已生效');
  await expect(page.getByText('1 条订阅规则',{exact:true})).toBeVisible();
  await page.getByText('1 条订阅规则',{exact:true}).click();
  await expect(page.getByText('生效订阅规则 1 / 500,000',{exact:true})).toBeVisible();
  const enabled=row.getByRole('checkbox',{name:`启用 ${name}`,exact:true});
  await enabled.click();
  await expect(status).toHaveText('已停用');
  await expect(page.getByText('生效订阅规则 0 / 500,000',{exact:true})).toBeVisible();
  await expect(page.getByText('缓存规则 1 条',{exact:true})).toBeVisible();
  unavailable=true;
  await enabled.click();
  await expect(status).toHaveText('已生效');
  await expect(page.getByText('生效订阅规则 1 / 500,000',{exact:true})).toBeVisible();
 }finally{
  if(id)await page.request.delete(`${endpoint}/${id}`,{headers});
  await new Promise<void>(resolve=>fixture.close(()=>resolve()));
 }
});

test('DNS filter subscriptions combine addresses and allowlists take priority',async({page})=>{
 test.setTimeout(60000);
 const entries:Record<string,string>={'/one':'||multi-list.block.example\n||multi-list.block.example^\n','/two':'0.0.0.0 second-list.block.example\n||page-only.example^$script\n','/allow':'@@||multi-list.block.example^\n'};
 let holdRefresh=false;
 let heldResponse:http.ServerResponse|undefined;
 const fixture=http.createServer((req,res)=>{
  if(holdRefresh&&req.url==='/one'){
   heldResponse=res;
   return;
  }
  res.end(entries[req.url??'']??'');
 });
 await new Promise<void>(resolve=>fixture.listen(0,'127.0.0.1',resolve));
 const address=`http://127.0.0.1:${(fixture.address() as net.AddressInfo).port}`;
 const api=url+'/web/api/v1';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 try{
  await login(page);
  await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
  await expect(page).toHaveURL(url+'/filters');
  const dialog=page.getByRole('dialog',{name:'添加清单',exact:true});
  await expect(page.getByText('尚未添加清单',{exact:true})).toBeVisible();
  await expect(page.getByRole('region',{name:'旧版 GeoSite 广告分类',exact:true})).toHaveCount(0);
  expect(await resolutionAction('fresh-install.ads.fixture.example')).toBe('default');
  await page.getByRole('tab',{name:'DNS 白名单',exact:true}).click();
  await expect(page.getByText('尚未添加清单',{exact:true})).toBeVisible();
  await page.getByRole('tab',{name:'DNS 黑名单',exact:true}).click();
  const addList=page.getByRole('button',{name:'添加清单',exact:true});
  await page.setViewportSize({width:390,height:640});
  await addList.click();
  await expect(dialog).toHaveAttribute('data-slot','sheet-content');
  await expect(dialog).toHaveAttribute('data-side','right');
  await expect.poll(async()=>Math.round((await dialog.boundingBox())!.x)).toBe(0);
  await expect(dialog.getByRole('button',{name:'保存',exact:true})).toBeDisabled();
  const template='1Hosts (Lite)';
  const templateRadio=dialog.getByRole('radio',{name:template,exact:true});
  await templateRadio.check();
  await dialog.getByRole('tab',{name:'自定义地址',exact:true}).click();
  await expect(dialog.getByLabel('清单名称')).toHaveValue(template);
  await dialog.getByLabel('清单名称').fill('Custom name');
  await dialog.getByRole('tab',{name:'从模板添加',exact:true}).click();
  await expect(templateRadio).not.toBeChecked();
  await templateRadio.check();
  await dialog.getByRole('checkbox',{name:'启用清单'}).click();
  await dialog.getByRole('button',{name:'保存',exact:true}).click();
  await expect(savedToast(page)).toBeVisible();
  await expect(addList).toBeFocused();
  await expect(page.locator('main').getByText('已保存',{exact:true})).toHaveCount(0);
  await notifications(page).getByRole('button',{name:'关闭提示',exact:true}).click();
  await expect(savedToast(page)).toHaveCount(0);
  await page.setViewportSize({width:1168,height:893});
  const templateRow=page.getByRole('row').filter({hasText:template});
  await expect(templateRow.getByRole('checkbox')).not.toBeChecked();
  await expect(templateRow.getByText('已停用',{exact:true})).toBeVisible();
  await page.getByRole('button',{name:'添加清单',exact:true}).click();
  await expect(dialog.getByRole('radio',{name:template,exact:true})).toBeDisabled();
  await dialog.getByRole('button',{name:'取消',exact:true}).click();
  await templateRow.getByRole('button',{name:/^管理 /}).click();
  await templateRow.getByRole('button',{name:'删除',exact:true}).click();
  await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click();
  await expect(templateRow).toHaveCount(0);
  async function add(name:string,path:string){
   await page.getByRole('button',{name:'添加清单',exact:true}).click();
   const manual=dialog.getByRole('tab',{name:'自定义地址',exact:true});
   if(await manual.isVisible())await manual.click();
   await dialog.getByLabel('清单名称').fill(name);
   await dialog.getByLabel('清单地址').fill(address+path);
   await dialog.getByRole('button',{name:'保存',exact:true}).click();
   await expect(dialog).toHaveCount(0);
   const row=page.getByRole('row').filter({hasText:name});
   await expect(row.getByRole('cell').nth(3)).toHaveText(path==='/one'?'2 条':'1 条');
   await expect(row.getByText('已生效',{exact:true})).toBeVisible();
   if(path==='/two')await expect(row.getByRole('status')).toContainText('已跳过 1 行，首处为第 2 行');
  }
  await add('Fixture list one','/one');
  await add('Fixture list two','/two');
  for(const width of [320,390,768,1168]){
   await page.setViewportSize({width,height:812});
   await expect.poll(()=>page.evaluate(()=>{
    const list=document.querySelector('.subscription-table')!;
    return Math.max(document.documentElement.scrollWidth-innerWidth,list.scrollWidth-list.clientWidth);
   })).toBeLessThanOrEqual(1);
   if(process.env.LYNX_UI_REVIEW_DIR)await page.screenshot({path:join(process.env.LYNX_UI_REVIEW_DIR,'subscriptions-'+width+'.png'),animations:'disabled'});
  }
  async function resolutionAction(domain:string){
   await dnsQuery(domain);
   const result=await page.request.get(`${api}/queries/history?domain=${domain}`);
   expect(result.ok()).toBe(true);
   return (await result.json()).data.entries[0].action;
  }
  expect(await resolutionAction('multi-list.block.example')).toBe('ad_block');
  expect(await resolutionAction('second-list.block.example')).toBe('ad_block');
  await page.getByRole('button',{name:'暂停过滤',exact:true}).click();
  await page.getByRole('combobox',{name:'暂停时长'}).selectOption('0');
  await page.getByRole('button',{name:'确认暂停'}).click();
  await expect(page.getByText('等待手动恢复')).toBeVisible();
  expect(await resolutionAction('second-list.block.example')).not.toBe('ad_block');
  await page.getByRole('button',{name:'恢复过滤'}).click();
  await expect(page.getByText('过滤已启用')).toBeVisible();
  expect(await resolutionAction('second-list.block.example')).toBe('ad_block');
  holdRefresh=true;
  const firstList=page.getByRole('row').filter({hasText:'Fixture list one'});
  await firstList.getByRole('button',{name:/^管理 /}).click();
  await expect(firstList.getByText(address+'/one',{exact:true})).toBeVisible();
  await firstList.getByRole('button',{name:'更新 Fixture list one'}).click();
  await expect(firstList.getByText('下载中',{exact:true})).toBeVisible();
  await expect.poll(()=>Boolean(heldResponse)).toBe(true);
  heldResponse!.end('<html>Invalid subscription</html>');
  await expect(firstList.getByRole('status')).toContainText('更新失败');
  await expect(firstList.getByRole('status')).toContainText('返回的文件没有受支持的 DNS 规则。');
  expect(await resolutionAction('multi-list.block.example')).toBe('ad_block');
  await page.getByRole('tab',{name:'DNS 白名单',exact:true}).click();
  await add('Fixture allowlist','/allow');
  expect(await resolutionAction('multi-list.block.example')).not.toBe('ad_block');
  expect(await resolutionAction('second-list.block.example')).toBe('ad_block');
  await page.getByRole('checkbox',{name:'启用 Fixture allowlist'}).click();
  await expect(page.getByRole('checkbox',{name:'启用 Fixture allowlist'})).not.toBeChecked();
  expect(await resolutionAction('multi-list.block.example')).toBe('ad_block');
 }finally{
  if(heldResponse&&!heldResponse.writableEnded)heldResponse.end();
  const response=await page.request.get(api+'/geo/filter-lists');
  if(response.ok())for(const source of (await response.json()).data.sources){
   if(source.url.startsWith(address+'/'))await page.request.delete(api+'/geo/filter-lists/'+source.id,{headers});
  }
  await new Promise<void>(resolve=>fixture.close(()=>resolve()));
 }
});
test('DNS lookup shows the matched rule, response code and each record TTL',async({page})=>{
 const api=url+'/web/api/v1';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const editedIDs:string[]=[];
 await login(page);
 try{
  for(const rule of [
   {type:'redirect',domain:'redirect.lookup.test',target:'192.0.2.96',ttl:0},
   {type:'block',domain:'block.lookup.test'},
  ]){
   const created=await page.request.post(api+'/rules',{headers,data:rule});
   expect(created.ok()).toBe(true);
   editedIDs.push((await created.json()).data.id);
  }
  await page.getByRole('link',{name:'运行日志',exact:true}).click();
 await page.getByRole('link',{name:'查询测试',exact:true}).click();
  const result=page.getByRole('status').filter({hasText:'解析结果'});
  const query=async(domain:string)=>{
   await page.getByLabel('测试域名').fill(domain);
   await page.getByRole('button',{name:'查询',exact:true}).click();
   await expect(result.getByText('NOERROR',{exact:true})).toBeVisible();
  };
  await query('redirect.lookup.test');
  await expect(result.getByText('redirect.lookup.test',{exact:true})).toBeVisible();
  const answers=result.getByRole('table',{name:'应答记录'});
  await expect(answers.getByRole('row').nth(1).getByRole('cell')).toHaveText(['redirect.lookup.test.','A','192.0.2.96','0']);
  await query('block.lookup.test');
  await expect(result.getByText('规则拦截',{exact:true})).toBeVisible();
  await expect(result.getByText('block.lookup.test',{exact:true})).toBeVisible();
  await expect(result.getByText('无记录',{exact:true})).toBeVisible();
  await page.getByRole('checkbox',{name:'显示本次诊断追踪'}).check();
  await page.getByLabel('模拟客户端 IP（可选）').fill('192.0.2.77');
  await query('diag.domestic.fixture.example');
  await expect(result.getByRole('heading',{name:'诊断追踪'})).toBeVisible();
  await expect(result.getByText('上游尝试顺序',{exact:true})).toBeVisible();
  await expect(result.getByText(/192\.0\.2\.77/)).toBeVisible();
  await query('block.lookup.test');
  await expect(result.getByText('分流匹配',{exact:true})).toBeVisible();
  await expect(result.getByText('上游尝试顺序',{exact:true})).toHaveCount(0);
 }finally{
  for(const id of editedIDs)await page.request.delete(api+'/rules/'+id,{headers});
 }
});
test('DNS group tests probe draft addresses and leave saved settings and live statistics alone',async({page})=>{
 const fixture=dgram.createSocket('udp4');
 let reply=true;
 fixture.on('message',(input,peer)=>{
  if(!reply)return;
  const answer=Buffer.from(input);
  answer.writeUInt16BE(0x8182,2);
  fixture.send(answer,peer.port,peer.address);
 });
 await new Promise<void>(resolve=>fixture.bind(0,'127.0.0.1',resolve));
 try{
  await login(page);
  const api=url+'/web/api/v1';
  const headers={Origin:url,'X-LynxDNS-Request':'1'};
  const read=async(path:string)=>(await (await page.request.get(api+path)).json()).data;
  const beforeConfig=(await read('/config')).dns;
  const beforeStats=(await read('/status')).dns_servers;
  await page.getByRole('link',{name:'DNS 服务器',exact:true}).click();
  const domestic=page.getByRole('button',{name:'测试 国内 DNS',exact:true});
  const remote=page.getByRole('button',{name:'测试 远程 DNS',exact:true});
  const currentRemote=page.getByRole('textbox',{name:'远程 DNS 1',exact:true});
  const remoteResult=page.getByRole('status',{name:'远程 DNS 1 测试结果',exact:true});
  await expect(domestic).toBeEnabled();
  await currentRemote.fill(`udp://127.0.0.1:${fixture.address().port}`);
  await domestic.click();
  await remote.click();
  await expect(page.getByRole('status',{name:'国内 DNS 1 测试结果',exact:true})).toHaveText(/已连通 · .+ ms/);
  await expect(remoteResult).toContainText('DNS 响应异常 · SERVFAIL');
  reply=false;
  await remote.click();
  await expect(remoteResult).toHaveText('测试超时',{timeout:8000});
  await currentRemote.fill('invalid://dns.example');
  await expect(remoteResult).toHaveCount(0);
  await remote.click();
  await expect(remoteResult).toHaveText('无效的 DNS 上游地址');
  expect((await read('/config')).dns).toEqual(beforeConfig);
  expect((await read('/status')).dns_servers).toEqual(beforeStats);
  expect((await page.request.post(api+'/dns/test-upstream',{headers,data:{address:42}})).status()).toBe(400);
 }finally{
  fixture.close();
 }
});
test('manual blacklists and allowlists share the rules page with bulk filter editing',async({page})=>{
 await login(page);
 await page.getByRole('link',{name:'Geo 数据',exact:true}).click();
 await expect(page.getByRole('heading',{name:'数据库状态',exact:true})).toBeVisible();
 await expect(page.getByRole('tab',{name:'DNS 黑名单',exact:true})).toHaveCount(0);
 await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
 await expect(page.getByRole('tab',{name:'DNS 黑名单',exact:true})).toBeVisible();
 await expect(page.getByRole('tab',{name:'DNS 白名单',exact:true})).toBeVisible();
 await expect(page.getByRole('button',{name:'批量过滤规则',exact:true})).toHaveCount(0);
 await expect(page.getByRole('heading',{name:'过滤规则测试',exact:true})).toHaveCount(0);
 await page.getByRole('link',{name:'自定义规则',exact:true}).click();
 const bulk=page.getByRole('button',{name:'批量过滤规则',exact:true});
 await bulk.click();
 const panel=page.getByRole('dialog',{name:'批量过滤规则',exact:true});
 const text=panel.getByLabel('规则文本');
 await expect(text).toBeEditable();
 const before=await text.inputValue();
 const api=url+'/web/api/v1';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const domain='custom-filter.acceptance.example';
 const host='hosts-filter.acceptance.example';
 const blocked='manual-block.acceptance.example';
 const rules=`||${domain}^$important\n192.0.2.53 ${host}\n`;
 async function add(name:string,kind:'block'|'allow'){
  await page.getByRole('button',{name:'添加规则',exact:true}).click();
  const editor=page.getByRole('dialog',{name:'添加规则',exact:true});
  await editor.getByLabel('域名模式').fill(name);
  await editor.getByLabel('动作').selectOption(kind);
  await editor.getByRole('button',{name:'添加',exact:true}).click();
  await expect(editor).toHaveCount(0);
 }
 async function last(name:string){
  const history=await page.request.get(`${api}/queries/history?domain=${name}`);
  expect(history.ok()).toBe(true);
  return (await history.json()).data.entries[0];
 }
 try{
  await expect(panel.getByLabel('测试域名')).toHaveCount(0);
  await text.fill(rules+'||invalid.example^$client=127.0.0.1/99');
  await panel.getByRole('button',{name:'应用规则'}).click();
  await expect(panel.getByRole('alert')).toContainText('第 3 行');
  await text.fill(rules+'||invalid.example^$dnsrewrite=NOERROR;CNAME;target.example.');
  await panel.getByRole('button',{name:'应用规则'}).click();
  await expect(panel.getByRole('alert')).toContainText('CNAME 重写域名末尾的点');
  expect((await (await page.request.get(api+'/geo/filter-rules')).json()).data.text).toBe(before);
  await text.fill(rules);
  await panel.getByRole('button',{name:'应用规则'}).click();
  await expect(panel.getByText('已加载 2 条规则')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  await dnsQuery(domain);
  expect((await last(domain)).action).toBe('ad_block');
  await add(domain,'allow');
  await expect(page.getByRole('row').filter({hasText:domain}).getByText('放行',{exact:true})).toBeVisible();
  await dnsQuery(domain);
  expect((await last(domain)).ips).toContain('192.0.2.42');
  await add(blocked,'block');
  await expect(page.getByRole('row').filter({hasText:blocked}).getByText('拦截',{exact:true})).toBeVisible();
  await dnsQuery(blocked);
  expect((await last(blocked)).action).toBe('rule_block');
  await dnsQuery(host);
  const rewritten=await last(host);
  expect(rewritten.action).toBe('redirected');
  expect(rewritten.ips).toContain('192.0.2.53');
  await page.reload();
  await bulk.click();
  await expect(panel.getByLabel('规则文本')).toHaveValue(rules);
 }finally{
  expect((await page.request.put(api+'/geo/filter-rules',{headers,data:{text:before}})).ok()).toBe(true);
  const existing=(await (await page.request.get(api+'/rules')).json()).data.rules;
  for(const rule of existing)if(rule.domain===domain||rule.domain===blocked){
   expect((await page.request.delete(api+'/rules/'+rule.id,{headers})).ok()).toBe(true);
  }
 }
});
test('compact rule menu edits, reorders and confirms deletion; changes survive restart',async({page})=>{
 await login(page);await page.getByRole('link',{name:'自定义规则'}).click();
 const add=page.getByRole('button',{name:'添加规则'});
 async function create(domain:string,redirectTarget?:string){
  await add.click();
  await expect(page.getByRole('dialog',{name:'添加规则'})).toHaveAttribute('data-side','right');
  await page.getByLabel('域名模式').fill(domain);
  if(redirectTarget){
   await page.getByRole('combobox',{name:'动作',exact:true}).selectOption('redirect');
   await page.getByLabel('目标地址',{exact:true}).fill(redirectTarget);
  }
  await page.getByRole('button',{name:'添加',exact:true}).click();
 }
 await create('regexp:');
 const invalid=page.getByRole('dialog',{name:'添加规则'}).getByRole('alert');
 await expect(invalid).toHaveText('正则或关键词规则必须填写匹配内容');
 await page.getByLabel('域名模式').fill('keyword:');
 await page.getByRole('button',{name:'添加',exact:true}).click();
 await expect(invalid).toHaveText('正则或关键词规则必须填写匹配内容');
 await page.keyboard.press('Escape');
 await expect(invalid).toHaveCount(0);
 await create('blocked.acceptance.example','192.0.2.55');
 const target=page.getByRole('row',{name:/blocked\.acceptance\.example/});
 const more=target.getByRole('button',{name:'操作 blocked.acceptance.example',exact:true});
 const menu=page.getByRole('menu');
 await expect(target.locator('[data-status="ok"]')).toHaveText('启用');
 await expect(target.getByRole('cell').nth(3)).toHaveText('192.0.2.55');
 await more.focus();await page.keyboard.press('Enter');
 await expect(menu.getByRole('menuitem',{name:'上移',exact:true})).toBeDisabled();
 await page.keyboard.press('Home');await page.keyboard.press('Enter');
 await expect(page.getByRole('dialog',{name:'编辑规则'})).toHaveAttribute('data-side','right');
 await expect(page.getByLabel('域名模式')).toBeFocused();
 await page.getByRole('combobox',{name:'动作',exact:true}).selectOption('block');
 await page.getByLabel('启用',{exact:true}).uncheck();
 await page.getByRole('button',{name:'保存',exact:true}).click();
 await expect(target.locator('[data-status="neutral"]')).toHaveText('停用');
 await expect(target.getByRole('cell').nth(3)).toHaveText('—');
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
 await expect(target.getByRole('cell').nth(3)).toHaveText('—');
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
test('custom rules CSV export can be edited and reimported alongside JSON',async({page})=>{
 await login(page);
 const route=url+'/web/api/v1/rules';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const original=(await (await page.request.get(route)).json()).data.rules;
 const originalIDs=new Set<string>(original.map((rule:{id:string})=>rule.id));
 const entries=[
  {type:'redirect',domain:'redirect.bulk-transfer.test',target:'192.0.2.86',enabled:true,ttl:0},
  {type:'block',domain:'.block.bulk-transfer.test',enabled:false},
  {type:'remote',domain:'remote.bulk-transfer.test',enabled:true},
 ];
 await page.getByRole('link',{name:'自定义规则',exact:true}).click();
 const dialog=page.getByRole('dialog',{name:'导入规则',exact:true});
 const importFile=async (name:string,mimeType:string,text:string)=>{
  await page.getByRole('button',{name:'导入规则',exact:true}).click();
  await dialog.getByLabel('CSV 或 JSON 规则文件').setInputFiles({name,mimeType,buffer:Buffer.from(text)});
  await dialog.getByRole('button',{name:'导入',exact:true}).click();
 };
 try{
  await importFile('rules.json','application/json',JSON.stringify({version:1,rules:entries}));
  await expect(dialog).toBeHidden();
  await expect(notifications(page).getByText('导入完成，新增 3 条，跳过 0 条重复规则')).toBeVisible();
  await expect(page.getByRole('row').filter({hasText:'redirect.bulk-transfer.test'})).toContainText('TTL 0 秒');
  await expect(page.getByRole('row').filter({hasText:'.block.bulk-transfer.test'})).toContainText('停用');
  const resolver=new DNSResolver({timeout:2000,tries:1});
  resolver.setServers([`127.0.0.1:${dnsPort}`]);
  expect(await resolver.resolve4(entries[0].domain,{ttl:true})).toEqual([{address:'192.0.2.86',ttl:0}]);

  await page.getByRole('searchbox',{name:'搜索规则'}).fill('redirect.bulk-transfer.test');
  await expect(page.getByRole('cell',{name:'.block.bulk-transfer.test',exact:true})).toHaveCount(0);
  const download=page.waitForEvent('download');
  await page.getByRole('button',{name:'导出规则',exact:true}).click();
  const file=await download;
  expect(file.suggestedFilename()).toBe('lynxdns-rules.csv');
  const exported=readFileSync((await file.path())!,'utf8');
  const header='域名模式,动作,目标,启用,TTL（秒）\r\n';
  expect(exported.startsWith('\uFEFF'+header)).toBe(true);
  expect(exported.endsWith('redirect.bulk-transfer.test,重定向,192.0.2.86,启用,0\r\n.block.bulk-transfer.test,拦截,,停用,\r\nremote.bulk-transfer.test,远程 DNS,,启用,\r\n')).toBe(true);

  await importFile('rules.CSV','text/csv',exported+'edited.bulk-transfer.test,重定向,192.0.2.87,启用,\r\n');
  await expect(dialog).toBeHidden();
  await expect(notifications(page).getByText(`导入完成，新增 1 条，跳过 ${original.length+entries.length} 条重复规则`)).toBeVisible();
  await importFile('bad.csv','text/csv',header+'discard.bulk-transfer.test,放行,,启用,\r\ninvalid.bulk-transfer.test,重定向,hostname.test,启用,0\r\n');
  await expect(dialog.getByRole('alert')).toContainText('CSV 第 3 行有误');
  const unchanged=(await (await page.request.get(route)).json()).data.rules;
  expect(unchanged).toHaveLength(original.length+entries.length+1);
  expect(unchanged.at(-1)).toMatchObject({domain:'edited.bulk-transfer.test',target:'192.0.2.87'});
  expect(unchanged.at(-1).ttl).toBeUndefined();
  expect(unchanged.some((rule:{domain:string})=>rule.domain==='discard.bulk-transfer.test')).toBe(false);
 }finally{
  const response=await page.request.get(route);
  if(response.ok())for(const rule of (await response.json()).data.rules){
   if(!originalIDs.has(rule.id))await page.request.delete(`${route}/${rule.id}`,{headers});
  }
 }
});

test('TTL settings and per-rule overrides reach DNS clients immediately and survive restart',async({page})=>{
 await login(page);
 const api=url+'/web/api/v1';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const domain='redirect-ttl.acceptance.test';
 const resolver=new DNSResolver({timeout:2000,tries:1});
 resolver.setServers([`127.0.0.1:${dnsPort}`]);
 const answers=()=>resolver.resolve4(domain,{ttl:true});
 const readCache=async()=>(await (await page.request.get(api+'/config')).json()).data.advanced.cache;
 const original=await readCache();
 const section=page.locator('section').filter({has:page.getByRole('heading',{name:'解析与防护',exact:true})});
 const cap=section.getByRole('spinbutton',{name:'普通应答 TTL 上限（秒）',exact:true});
 const defaultTTL=section.getByRole('spinbutton',{name:'默认重定向 TTL（秒）',exact:true});
 const save=section.getByRole('button',{name:'保存',exact:true});
 const saveSettings=async()=>{
  const response=page.waitForResponse(r=>r.url()===api+'/config'&&r.request().method()==='PATCH');
  await save.click();
  expect((await response).status()).toBe(200);
 };
 const ruleRow=page.getByRole('row').filter({has:page.getByRole('cell',{name:domain,exact:true})});
 const editRule=async()=>{
  await ruleRow.getByRole('button',{name:`操作 ${domain}`,exact:true}).click();
  await page.getByRole('menuitem',{name:'编辑',exact:true}).click();
  return page.getByRole('dialog',{name:'编辑规则',exact:true});
 };
 const openAdvanced=()=>page.getByRole('link',{name:'高级设置',exact:true}).click();
 const openRules=()=>page.getByRole('link',{name:'自定义规则',exact:true}).click();
 try{
  await openAdvanced();
  await expect(cap).toHaveValue('');
  await expect(defaultTTL).toHaveValue('60');
  await cap.fill('2147483648');
  expect(await cap.evaluate((input:HTMLInputElement)=>input.validity.rangeOverflow)).toBe(true);
  await section.getByRole('button',{name:'重置',exact:true}).click();
  await expect(cap).toHaveValue('');
  await cap.fill('7');
  await defaultTTL.fill('42');
  expect(await answers()).toEqual([{address:'192.0.2.42',ttl:600}]);
  await saveSettings();
  await expect.poll(readCache).toMatchObject({client_ttl_max:7,redirect_ttl:42});
  expect(await answers()).toEqual([{address:'192.0.2.42',ttl:7}]);
  const history=await page.request.get(api+'/queries/history',{params:{domain}});
  expect((await history.json()).data.entries[0].action).toBe('cache_hit');
  expect(await resolver.resolve4('fresh-ttl.acceptance.test',{ttl:true})).toEqual([{address:'192.0.2.42',ttl:7}]);

  await openRules();
  await page.getByRole('button',{name:'添加规则',exact:true}).click();
  const create=page.getByRole('dialog',{name:'添加规则',exact:true});
  await create.getByLabel('域名模式',{exact:true}).fill(domain);
  await create.getByRole('combobox',{name:'动作',exact:true}).selectOption('redirect');
  await create.getByLabel('目标地址',{exact:true}).fill('192.0.2.10');
  await expect(create.getByRole('spinbutton',{name:'重定向 TTL（秒）',exact:true})).toHaveValue('');
  await create.getByRole('button',{name:'添加',exact:true}).click();
  await expect(create).toBeHidden();
  expect(await answers()).toEqual([{address:'192.0.2.10',ttl:42}]);

  let edit=await editRule();
  await edit.getByLabel('目标地址',{exact:true}).fill('192.0.2.11');
  await edit.getByRole('spinbutton',{name:'重定向 TTL（秒）',exact:true}).fill('0');
  await edit.getByRole('button',{name:'保存',exact:true}).click();
  await expect(edit).toBeHidden();
  expect(await answers()).toEqual([{address:'192.0.2.11',ttl:0}]);
  await stop();await start();await login(page);
  expect(await answers()).toEqual([{address:'192.0.2.11',ttl:0}]);
  await openRules();
  edit=await editRule();
  const override=edit.getByRole('spinbutton',{name:'重定向 TTL（秒）',exact:true});
  await expect(override).toHaveValue('0');
  await override.fill('');
  await edit.getByRole('button',{name:'保存',exact:true}).click();
  await expect(edit).toBeHidden();
  expect(await answers()).toEqual([{address:'192.0.2.11',ttl:42}]);
  await openAdvanced();
  await expect(cap).toHaveValue('7');
  await cap.fill('0');
  await defaultTTL.fill('0');
  await saveSettings();
  await expect.poll(readCache).toMatchObject({client_ttl_max:0,redirect_ttl:0});
  expect(await answers()).toEqual([{address:'192.0.2.11',ttl:0}]);
  expect(await resolver.resolve4('zero-cap.acceptance.test',{ttl:true})).toEqual([{address:'192.0.2.42',ttl:0}]);
  await expect(save).toBeDisabled();
  await cap.fill('');
  await saveSettings();
  await expect.poll(async()=>(await readCache()).client_ttl_max??null).toBeNull();
  expect(await resolver.resolve4('upstream-ttl.acceptance.test',{ttl:true})).toEqual([{address:'192.0.2.42',ttl:30}]);
 }finally{
  const response=await page.request.get(api+'/rules');
  if(response.ok())for(const rule of (await response.json()).data.rules){
   if(rule.domain===domain)expect((await page.request.delete(api+'/rules/'+rule.id,{headers})).ok()).toBe(true);
  }
  expect((await page.request.patch(api+'/config',{headers,data:{advanced:{cache:{...original,client_ttl_max:original.client_ttl_max??null}}}})).ok()).toBe(true);
 }
});

test('API authorization, observer access and safe upgrade disabled state',async({page})=>{
 const absent=await fetch(`${url}/web/api/v1/config`);expect(absent.status).toBe(401);
 expect((await fetch(`${url}/web/api/v1/queries/history`)).status).toBe(401);
 await login(page,observer,'observer');await expect(page.getByText('观察员 · 只读')).toBeVisible();
 expect(await page.evaluate(async()=>Promise.all(['/web/api/v1/queries/history','/web/api/v1/queries/history?before=bad'].map(async path=>(await fetch(path)).status)))).toEqual([200,400]);
 const codes=await page.evaluate(async()=>{const r=await fetch('/web/api/v1/config',{method:'PATCH',headers:{'X-LynxDNS-Request':'1','Content-Type':'application/json'},body:JSON.stringify({dns:{default:'remote'}})});return r.status});expect(codes).toBe(403);
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 expect((await page.request.post(url+'/web/api/v1/rules/import',{headers,data:{version:1,rules:[]}})).status()).toBe(403);
 expect((await page.request.get(url+'/web/api/v1/rules/export')).ok()).toBe(true);
 await page.getByRole('link',{name:'自定义规则',exact:true}).click();
 await expect(page.getByRole('button',{name:'导入规则',exact:true})).toHaveCount(0);
 await expect(page.getByRole('button',{name:'导出规则',exact:true})).toBeVisible();
 await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
 await expect(page.getByText('过滤已启用')).toBeVisible();
 await expect(page.getByRole('button',{name:/暂停过滤|恢复过滤|添加清单|立即更新|恢复所选设置/})).toHaveCount(0);
 await expect(page.getByRole('combobox',{name:'过滤清单自动更新'})).toHaveCount(0);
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
 await page.getByRole('button',{name:'保存',exact:true}).click();await expect(savedToast(page)).toBeVisible();
 await page.reload();await expect(domestic.getByLabel('国内 DNS 2',{exact:true})).toHaveValue('https://dns.alidns.com/dns-query');
 await expect(page.getByLabel('测试域名')).toHaveCount(0);
 await page.getByRole('link',{name:'运行日志',exact:true}).click();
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
 const configApi=url+'/web/api/v1/config';
 const originalGeo=(await (await page.request.get(configApi)).json()).data.geo;
 try{
  const address=fixture.address() as net.AddressInfo;
  await page.getByRole('link',{name:'Geo 数据'}).click();
  await expect(page.getByRole('combobox',{name:'更新日期',exact:true})).toHaveValue('*');
  await expect(page.getByRole('combobox',{name:'更新时间',exact:true})).toHaveValue('3');
  for(const [name,choice,source,primary] of [
   ['GeoSite 域名库','v2fly (GitHub)',/v2fly\/domain-list-community.*dlc\.dat$/,/Loyalsoldier\/v2ray-rules-dat.*geosite\.dat$/],
   ['GeoIP 地址库','v2fly (GitHub)',/v2fly\/geoip.*geoip\.dat$/,/Loyalsoldier\/geoip.*geoip\.dat$/],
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
  const geoPlan=page.locator('section').filter({has:page.getByRole('heading',{name:'Geo 库更新计划与下载源',exact:true})});
  await geoPlan.getByRole('button',{name:'重置',exact:true}).click();
  await expect(geoPlan.getByRole('group',{name:'广告过滤规则',exact:true})).toHaveCount(0);
  const sourceCards=await Promise.all(['GeoSite 域名库','GeoIP 地址库'].map(name=>page.getByRole('group',{name,exact:true}).boundingBox()));
  expect(sourceCards[1]!.x).toBe(sourceCards[0]!.x);
  expect(sourceCards[1]!.width).toBe(sourceCards[0]!.width);
  expect(sourceCards[1]!.y).toBeGreaterThan(sourceCards[0]!.y+sourceCards[0]!.height);
  await expect(page.getByRole('article')).toHaveCount(2);
  await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
  const headers={Origin:url,'X-LynxDNS-Request':'1'};
  expect((await page.request.patch(configApi,{headers,data:{geo:{ad_filter_url:'https://adguardteam.github.io/AdGuardSDNSFilter/Filters/filter.txt',ad_filter_enabled:true}}})).ok()).toBe(true);
  const card=page.getByRole('table',{name:'DNS 黑名单',exact:true}).getByRole('row').nth(1);
  const builtinToggle=card.getByRole('checkbox',{name:'启用 AdGuard DNS filter'});
  await expect(builtinToggle).toBeChecked();
  await builtinToggle.click();
  await expect(builtinToggle).not.toBeChecked();
  expect((await (await page.request.get(configApi)).json()).data.advanced.ad_filter.enabled).toBe(true);
  await builtinToggle.click();
  await expect(builtinToggle).toBeChecked();
  await card.getByRole('button',{name:/^管理 /}).click();
  await card.getByRole('button',{name:'编辑 AdGuard DNS filter',exact:true}).click();
  const editor=page.getByRole('dialog',{name:/^编辑 (AdGuard DNS filter|旧版订阅)$/});
  const adSources=editor.getByRole('group',{name:'广告过滤规则',exact:true});
  await expect(adSources.getByRole('combobox',{name:/选择下载源/}).locator('option')).toHaveCount(6);
  const fixtureURL=`http://127.0.0.1:${address.port}/filter.txt`;
  await adSources.getByRole('combobox',{name:/选择下载源/}).selectOption('custom');
  await adSources.getByRole('textbox',{name:/自定义地址/}).fill(fixtureURL);
  await adSources.getByRole('button',{name:'添加',exact:true}).click();
  await adSources.getByRole('listitem').filter({hasText:fixtureURL}).getByRole('button',{name:/设为主下载源/}).click();
  await editor.getByRole('button',{name:'保存',exact:true}).click();
  await expect(editor).toHaveCount(0);
  await expect(savedToast(page)).toBeVisible();
  const button=card.getByRole('button',{name:'更新 旧版订阅'});
  const bar=card.getByRole('progressbar',{name:'广告过滤规则更新进度'});
  await button.click();
  await expect(bar).toHaveAttribute('data-state','indeterminate');
  const loadingHeight=(await card.boundingBox())!.height;
  await expect(button).toBeDisabled();
  await expect(page.getByRole('heading',{name:'数据库状态',exact:true})).toHaveCount(0);
  await expect.poll(()=>Boolean(download)).toBe(true);
  await pause(250); // Give the downloader time to publish its next sample.
  const quarter=data.length/4;
  download!.write(data.subarray(0,quarter));
  await expect(bar).toHaveAttribute('aria-valuenow','25');
  const indicator=bar.locator('[data-slot=progress-indicator]');
  await expect(indicator).toHaveCSS('transition-property','transform');
  expect((await card.boundingBox())!.height).toBe(loadingHeight);
  await pause(230);
  download!.write(data.subarray(quarter,quarter*2));
  await expect(bar).toHaveAttribute('aria-valuenow','50');
  await page.emulateMedia({reducedMotion:'reduce'});
  await expect(indicator).toHaveCSS('transition-duration','0s');
  download!.end(data.subarray(quarter*2));
  await expect(card.getByText('已生效',{exact:true})).toBeVisible();
  await expect(bar).toHaveAttribute('aria-valuenow','100');
  await expect(card.getByRole('cell').nth(3)).toHaveText('1,000 条');
  await expect(card.getByText(/^更新于 /)).toBeVisible();
  await page.getByText('1,000 条订阅规则',{exact:true}).click();
  await expect(page.getByText('旧版订阅另有 1,000 条，不占用上述额度。')).toBeVisible();
  await expect(button).toBeEnabled();
  await card.getByRole('button',{name:'删除',exact:true}).click();
  await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click();
  await expect(card).toHaveCount(0);
  await page.reload();
  await expect(page.getByText('尚未添加清单',{exact:true})).toBeVisible();
  expect((await (await page.request.get(configApi)).json()).data.advanced.ad_filter.enabled).toBe(true);
 }finally{
  fixture.closeAllConnections();
  await new Promise<void>(resolve=>fixture.close(()=>resolve()));
  expect((await page.request.patch(configApi,{headers:{Origin:url,'X-LynxDNS-Request':'1'},data:{geo:{ad_filter_url:originalGeo.ad_filter_url,ad_filter_backup_url:originalGeo.ad_filter_backup_url,ad_filter_enabled:originalGeo.ad_filter_enabled}}})).ok()).toBe(true);
 }
});

test('advanced DNS capabilities expose migration preview and query privacy',async({page})=>{
 await login(page);
 await page.getByRole('link',{name:'高级设置',exact:true}).click();
 for(const heading of ['加密 DNS 入站','客户端策略与家庭过滤','AdGuard Home 迁移']){
  await expect(page.getByRole('heading',{name:heading,exact:true})).toBeVisible();
 }
 await page.getByLabel('AdGuard Home 配置',{exact:true}).fill('dns:\n  upstream_dns: [1.1.1.1]\nuser_rules: ["||blocked.example^"]');
 await page.getByRole('button',{name:'预览迁移',exact:true}).click();
 await expect(page.getByText('可导入 1 个上游、0 份清单、0 个客户端和 1 条自定义规则。',{exact:true})).toBeVisible();
 const secret=randomBytes(16).toString('hex');
 const source='dns:\n  upstream_dns: [1.1.1.1]\nusers:\n  - name: root\n    password: '+secret+'\n#'+'x'.repeat(1100000);
 await page.getByLabel('选择 AdGuardHome.yaml').setInputFiles({name:'AdGuardHome.yaml',mimeType:'application/yaml',buffer:Buffer.from(source)});
 await page.getByRole('button',{name:'预览迁移',exact:true}).click();
 const table=page.getByRole('table',{name:'配置字段迁移结果'});
 await expect(table.getByText('dns.upstream_dns',{exact:true})).toBeVisible();
 await page.getByLabel('筛选迁移状态').selectOption('review');
 await expect(table.getByText('users',{exact:true})).toBeVisible();
 const downloadPromise=page.waitForEvent('download');
 await page.getByRole('button',{name:'下载迁移报告',exact:true}).click();
 const download=await downloadPromise;
 expect(download.suggestedFilename()).toBe('lynxdns-migration-report.json');
 const reportPath=await download.path();
 const report=readFileSync(reportPath!,'utf8');
 expect(JSON.parse(report).fields).toContainEqual(expect.objectContaining({source:'dns.upstream_dns',status:'mapped'}));
 expect(report).not.toContain(secret);

 const api=`${url}/web/api/v1`;
 const readLog=async()=>(await (await page.request.get(`${api}/config`)).json()).data.log;
 const readRows=async()=>(await (await page.request.get(`${api}/queries/history`)).json()).data.entries;
 const readArchive=async()=>(await (await page.request.get(`${api}/queries/history/status`)).json()).data;
 const original=await readLog();
 const privacy=page.getByRole('combobox',{name:'查询隐私',exact:true});
 const settings=page.locator('form').filter({has:privacy});
 const witness=`query-privacy-${randomInt(1000000)}.fixture.test`;
 try{
  await privacy.selectOption('redacted');
  await settings.getByRole('checkbox',{name:'在本地保留查询历史'}).check();
  await settings.getByLabel('查询归档容量（MiB）').fill('2');
  await settings.getByRole('button',{name:'保存',exact:true}).click();
  await expect.poll(async()=>(await readLog()).query_privacy).toBe('redacted');
  await dnsQuery(witness);
  await expect.poll(async()=>(await readRows()).length).toBeGreaterThan(0);
  expect(JSON.stringify(await readRows())).not.toContain(witness);
  await expect.poll(async()=>(await readArchive()).segments).toBeGreaterThan(0);
  expect(await readArchive()).toMatchObject({enabled:true,limit_bytes:2*1024*1024});
  await settings.getByRole('button',{name:'清空查询记录',exact:true}).click();
  await page.getByRole('alertdialog',{name:'清空查询记录'}).getByRole('button',{name:'确认',exact:true}).click();
  await expect.poll(readRows).toEqual([]);
  await expect.poll(async()=>(await readArchive()).bytes).toBe(0);
 }finally{
  const restored=await page.request.patch(`${api}/config`,{
   headers:{Origin:url,'X-LynxDNS-Request':'1'},
   data:{log:{query_privacy:original.query_privacy||'full',persist_queries:!!original.persist_queries,query_history_size_mb:original.query_history_size_mb||0}},
  });
  expect(restored.ok()).toBe(true);
 }
});

test('advanced cache presets save and preserve custom sizes without a GeoSite ad switch',async({page})=>{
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
 const reset=settings.getByRole('button',{name:'重置',exact:true});
 await expect(settings.getByRole('checkbox',{name:'GeoSite 广告过滤',exact:true})).toHaveCount(0);
 await expect(preset).toHaveValue('4096');
 await expect(settings.locator('.actions').filter({has:page.getByRole('button',{name:'重置',exact:true})}).getByRole('button')).toHaveText(['保存','重置','清空缓存']);
 try{
  for(const capacity of ['1024','32768','65536']){
   await preset.selectOption(capacity);
   await expect(size).toHaveValue(capacity);
  }
  await save.click();
  await expect.poll(async()=>(await read()).cache.size).toBe(65536);
  await expect(save).toBeDisabled();
  await preset.selectOption('8192');
  await expect(size).toHaveValue('8192');
  await size.fill('');
  await save.click();
  expect(await size.evaluate((el:HTMLInputElement)=>el.validity.valueMissing)).toBe(true);
  await size.fill('6000');
  await expect(preset).toHaveValue('');
  await save.click();
  await expect(savedToast(page)).toBeVisible();
  await expect.poll(read).toEqual({...original,cache:{...original.cache,size:6000}});
  await page.reload();
  await expect(size).toHaveValue('6000');
  await expect(preset).toHaveValue('');
  await preset.selectOption('16384');
  await expect(size).toHaveValue('16384');
  await reset.click();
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
  const plan=page.locator('section').filter({has:page.getByRole('heading',{name:'Geo 库更新计划与下载源',exact:true})});
  const save=plan.getByRole('button',{name:'保存',exact:true});
  const interval=page.getByRole('combobox',{name:'过滤清单自动更新',exact:true});
  await expect(toggle).not.toBeChecked();
  await expect(day).toHaveCount(0);await expect(hour).toHaveCount(0);
  await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
  await interval.selectOption('6');
  await expect.poll(async()=>await stored()).toMatchObject({auto_update:false,ad_filter_update_hours:6});
  await page.getByRole('link',{name:'Geo 数据',exact:true}).click();
  await expect(page.getByLabel(/数据目录/)).toHaveCount(0);
  await toggle.check();
  await expect(day).toHaveValue('custom');await expect(hour).toBeDisabled();
  await expect(page.getByLabel('当前计划表达式')).toHaveText(custom);
  await save.click();
  await expect(savedToast(page)).toBeVisible();
  expect(await stored()).toMatchObject({auto_update:true,update_cron:custom,ad_filter_update_hours:6});
  await day.selectOption({label:'周一至周五'});
  await expect(hour).toHaveValue('3');
  await hour.selectOption({label:'06:00'});
  await save.click();
  await expect(savedToast(page)).toBeVisible();
  expect(await stored()).toMatchObject({auto_update:true,update_cron:'0 6 * * 1-5'});
  await page.reload();
  await expect(day).toHaveValue('1-5');await expect(hour).toHaveValue('6');
  await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
  await expect(interval).toHaveValue('6');
  await page.getByRole('link',{name:'Geo 数据',exact:true}).click();
  await toggle.uncheck();
  await expect(hour).toHaveCount(0);
  await save.click();
  await expect(savedToast(page)).toBeVisible();
  expect(await stored()).toMatchObject({auto_update:false,update_cron:'0 6 * * 1-5',ad_filter_update_hours:6});
  await toggle.check();
  await expect(day).toHaveValue('1-5');await expect(hour).toHaveValue('6');
  await expect(page.getByLabel(/数据目录/)).toHaveCount(0);
  await page.getByRole('link',{name:'高级设置',exact:true}).click();
  const directory=page.getByRole('textbox',{name:'Geo 数据目录',exact:true});
  await expect(directory).toHaveValue(original.data_dir);
  await expect(directory).toBeEditable();
 }finally{
  expect((await page.request.patch(route,{headers,data:{geo:{auto_update:original.auto_update,update_cron:original.update_cron,ad_filter_update_hours:original.ad_filter_update_hours}}})).ok()).toBe(true);
 }
});

test('Geo database file time and update history survive a service restart',async({page})=>{
 await login(page);
 const api=url+'/web/api/v1',headers={Origin:url,'X-LynxDNS-Request':'1'};
 const original=(await (await page.request.get(api+'/config')).json()).data.geo;
 const fixture=http.createServer((_request,response)=>response.end('CN\n192.0.2.0/24\n'));
 await new Promise<void>(resolve=>fixture.listen(0,'127.0.0.1',resolve));
 const source=`http://127.0.0.1:${(fixture.address() as net.AddressInfo).port}/geoip.dat`;
 try{
  expect((await page.request.patch(api+'/config',{headers,data:{geo:{geoip_url:source,geoip_backup_url:[]}}})).ok()).toBe(true);
  await page.getByRole('link',{name:'Geo 数据',exact:true}).click();
  await page.getByRole('button',{name:'更新 GeoIP',exact:true}).click();
  const history=page.locator('section').filter({has:page.getByRole('heading',{name:'更新记录',exact:true})});
  const updated=history.getByRole('row').filter({hasText:'GeoIP 地址库'}).last();
  const statusCard=page.locator('article').filter({has:page.getByRole('heading',{name:'GeoIP 地址库',exact:true})});
  const fileTime=statusCard.locator('time');
  await expect(updated.getByRole('cell',{name:'手动更新',exact:true})).toBeVisible();
  await expect(updated.getByRole('cell',{name:'成功',exact:true})).toBeVisible();
  await expect(fileTime).toHaveText(/^文件更新时间 /);
  const timestamp=await fileTime.getAttribute('datetime');
  const historyBefore=(await (await page.request.get(api+'/geo/history')).json()).data.history;

  await stop();
  await start();
  await login(page);
  await page.getByRole('link',{name:'Geo 数据',exact:true}).click();
  await expect(fileTime).toHaveAttribute('datetime',timestamp!);
  await expect(updated.getByRole('cell',{name:'手动更新',exact:true})).toBeVisible();
  expect((await (await page.request.get(api+'/geo/history')).json()).data.history).toEqual(historyBefore);
 }finally{
  await new Promise<void>(resolve=>fixture.close(()=>resolve()));
  expect((await page.request.patch(api+'/config',{headers,data:{geo:{geoip_url:original.geoip_url,geoip_backup_url:original.geoip_backup_url}}})).ok()).toBe(true);
 }
});

test('advanced settings clear DNS cache and save Geo storage for the next process start',async({page})=>{
 await login(page);
 const api=url+'/web/api/v1';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const getGeo=async()=>(await (await page.request.get(api+'/config')).json()).data.geo;
 const original=await getGeo();
 const selected=join(dir,'advanced-geo-data');
 const domain='clear-dns-cache.acceptance.example';
 const history=async()=>(await (await page.request.get(api+'/queries/history',{params:{domain}})).json()).data.entries;
 await page.getByRole('link',{name:'高级设置',exact:true}).click();
 await dnsQuery(domain);
 await dnsQuery(domain);
 expect((await history())[0].action).toBe('cache_hit');
 const cleared=page.waitForResponse(response=>response.ok()&&response.url()===api+'/dns/cache');
 await page.getByRole('button',{name:'清空缓存',exact:true}).click();
 expect((await (await cleared).json()).data.cleared_entries).toBeGreaterThan(0);
 await expect(notifications(page).getByText(/已清空 DNS 缓存/)).toBeVisible();
 await dnsQuery(domain);
 expect((await history())[0].action).not.toBe('cache_hit');
 const section=page.locator('section').filter({has:page.getByRole('heading',{name:'存储',exact:true})});
 const field=section.getByRole('textbox',{name:'Geo 数据目录',exact:true});
 const save=section.getByRole('button',{name:'保存',exact:true});
 try{
  const outside=resolve(dir,'..','unapproved-lynxdns-geo');
  await field.fill(outside);
  await save.click();
  await expect(section.getByRole('alert')).toHaveText('请输入应用目录内有效的 Geo 数据子目录');
  expect((await getGeo()).data_dir).toBe(original.data_dir);
  await section.getByRole('button',{name:'重置',exact:true}).click();
  await expect(field).toHaveValue(original.data_dir);
  await expect(section.getByRole('alert')).toHaveCount(0);
  await field.fill(selected);
  await save.click();
  await expect(savedToast(page)).toBeVisible();
  expect(await getGeo()).toMatchObject({data_dir:selected,active_data_dir:original.data_dir,storage_root:dir});
  await expect(section.getByText(`当前使用的目录：${original.data_dir}`,{exact:true})).toBeVisible();
  await stop();await start();await login(page);
  await page.getByRole('link',{name:'高级设置',exact:true}).click();
  await expect(field).toHaveValue(selected);
  expect(await getGeo()).toMatchObject({data_dir:selected,active_data_dir:selected});
 }finally{
  expect((await page.request.patch(api+'/config',{headers,data:{geo:{data_dir:original.data_dir}}})).ok()).toBe(true);
  await stop();await start();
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
 const plan=page.locator('section').filter({has:page.getByRole('heading',{name:'Geo 库更新计划与下载源',exact:true})});
 const save=plan.getByRole('button',{name:'保存',exact:true});
 const saved=savedToast(page);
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
  await plan.getByRole('button',{name:'重置',exact:true}).click();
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
 const seeded=await page.request.patch(url+configRoute,{headers,data:{routing:{geosite:{domestic:['cn','bilibili'],remote:[]},geoip:{remote:['!cn']}},dns:{remote:[`udp://127.0.0.1:${upstream.address().port}`]}}});
 expect(seeded.ok()).toBeTruthy();
 await page.reload();
 await page.getByRole('link',{name:'分流规则',exact:true}).click();
 const section=(name:string)=>page.getByRole('region',{name,exact:true});
 const domestic=section('国内 DNS'),remote=section('远程 DNS');
 await expect(section('广告过滤')).toHaveCount(0);
 const save=page.getByRole('button',{name:'保存',exact:true});
 const templateButton=page.getByRole('button',{name:'规则模板',exact:true});
 await templateButton.click();
 const templates=page.getByRole('dialog',{name:'规则模板'});
 await expect(templates).toHaveAttribute('data-side','right');
 await expect(templates.getByRole('region',{name:'默认分流'}).getByText('geolocation-!cn',{exact:true})).toBeVisible();
 await expect(templates.getByRole('region',{name:'海外常用服务'}).getByText('netflix · 库中缺失',{exact:true})).toBeVisible();
 await expect(templates.getByRole('region',{name:'基础广告过滤',exact:true})).toHaveCount(0);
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
 await expect(savedToast(page)).toBeVisible();
 await page.reload();
 await expect(remote.getByText('telegram',{exact:true})).toBeVisible();
 await remote.getByRole('button',{name:'移除 远程 DNS telegram'}).click();
 await expect(remote.getByText('telegram',{exact:true})).toHaveCount(0);
 await page.getByRole('button',{name:'重置',exact:true}).click();
 await expect(remote.getByText('telegram',{exact:true})).toBeVisible();
 await expect(save).toBeDisabled();
 const saved=await (await page.request.get(url+configRoute)).json();
 expect(saved.data.routing.geoip.remote).toEqual(['!cn']);
 expect(saved.data.routing.geosite.ad_filter).toBeUndefined();
 for(const [domain,action] of [['test.apple.fixture.example','domestic'],['test.telegram.fixture.example','remote']]){
  const res=await page.request.post(url+'/web/api/v1/dns/lookup',{headers,data:{domain,type:'A'}});
  expect(res.ok()).toBeTruthy();
  expect((await res.json()).data).toMatchObject({action,ips:['192.0.2.42']});
 }
});

test('retired GeoSite ad categories are discarded and the filter lists stay clean',async({page})=>{
 await login(page);
 const api=url+'/web/api/v1';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const actionFor=async(domain:string)=>{
  await dnsQuery(domain);
  const history=await page.request.get(api+'/queries/history',{params:{domain}});
  expect(history.ok()).toBe(true);
  return (await history.json()).data.entries[0].action;
 };
 const update=await page.request.patch(api+'/config',{headers,data:{routing:{geosite:{ad_filter:['category-ads-all']}}}});
 expect(update.ok()).toBe(true);
 const saved=(await (await page.request.get(api+'/config')).json()).data;
 expect(saved.routing.geosite.ad_filter).toBeUndefined();
 await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
 const legacy=page.getByRole('region',{name:'旧版 GeoSite 广告分类',exact:true});
 await expect(legacy).toHaveCount(0);
 expect(await actionFor('retired-category.ads.fixture.example')).toBe('default');
 await stop();
 await start();
 await login(page);
 await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
 await expect(legacy).toHaveCount(0);
 expect(await actionFor('after-restart.ads.fixture.example')).toBe('default');
});

test('live logs follow new entries, hold the reading position and recover after a refresh failure',async({page})=>{
  test.setTimeout(45_000);
  const logFile=join(dir,'lynxdns.log');
  const append=(message:string,level='INFO')=>appendFileSync(logFile,`[${new Date().toISOString()}] ${level} ${message}\n`);
  for(let i=0;i<32;i++)append(`log-board-fixture ${i}`,i%3===0?'WARN':'INFO');
  await page.setViewportSize({width:1250,height:780});
  await login(page);
  await page.getByRole('link',{name:'运行日志',exact:true}).click();
  await page.getByRole('tab',{name:'运行日志'}).click();
  const board=page.getByRole('region',{name:'日志记录'});
  const status=(text:string)=>page.getByRole('status').getByText(text,{exact:true});
  const entry=(text:string)=>board.getByRole('cell',{name:text,exact:true});
  await expect(status('实时更新')).toBeVisible();
  await expect(entry('LynxDNS started successfully').first()).toBeVisible();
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
  await expect.poll(()=>board.evaluate(node=>{
    const head=node.querySelector('th')!;
    return Math.abs(head.getBoundingClientRect().top-node.getBoundingClientRect().top-node.clientTop);
  })).toBeLessThanOrEqual(1);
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
  const domain='live-log.acceptance.example';
  await dnsQuery(domain);
  await expect(page.getByRole('region',{name:'查询记录列表'}).getByRole('cell',{name:domain,exact:true})).toBeVisible({timeout:7000});
  await expect.poll(()=>readFileSync(logFile,'utf8')).toContain(domain);
  const runtimeResponse=page.waitForResponse(response=>response.url().startsWith(url+'/web/api/v1/logs?')&&response.ok());
  await page.getByRole('tab',{name:'运行日志'}).click();
  const runtimeEntries=(await (await runtimeResponse).json()).data.entries as {message:string}[];
  expect(runtimeEntries.some(row=>row.message.includes(domain))).toBe(false);
  await setTheme(page,'dark');
  await page.setViewportSize({width:390,height:844});
  await expect(status('实时更新')).toBeVisible();
  const tabs=page.getByRole('tablist',{name:'日志类型'});
  expect(await tabs.evaluate(node=>{
    const card=node.closest('[data-slot=card]')!.getBoundingClientRect();
    const bounds=node.getBoundingClientRect();
    return Math.min(bounds.top-card.top,bounds.left-card.left,card.right-bounds.right);
  })).toBeGreaterThanOrEqual(12);
  await expect.poll(()=>board.evaluate(el=>el.scrollWidth-el.clientWidth)).toBe(0);
  await expect(entry('log-board-manual-hold')).toBeInViewport();
  await expect(entry('log-board-manual-hold')).toHaveCSS('white-space','pre-wrap');
  if(output)await page.screenshot({path:join(output,'live-logs-dark-390.png'),animations:'disabled'});
});

test('simplified DNS filtering, service schedules and legacy responses survive restart',async({page})=>{
 test.setTimeout(90_000);
 page.setDefaultTimeout(6500);
 const errors:string[]=[];
 page.on('pageerror',e=>errors.push(e.message));
 await login(page);
 const api=url+'/web/api/v1';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const read=async()=>(await (await page.request.get(api+'/config')).json()).data.advanced;
 const lookup=async(domain:string,type='A')=>(await (await page.request.post(api+'/dns/lookup',{headers,data:{domain,type,trace:true}})).json()).data;
 const initial=await read();
 const snapshot=process.env.LYNX_UI_REVIEW_DIR;
 async function fits(){
  const size=await page.evaluate(()=>[document.documentElement.scrollWidth,window.innerWidth]);
  expect(size[0]).toBeLessThanOrEqual(size[1]+1);
 }
 try{
  await page.goto(url+'/protection');
  await expect(page).toHaveURL(url+'/filters');
  await expect(page.getByRole('heading',{level:1,name:'DNS 过滤',exact:true})).toBeVisible();
  await expect(page.getByRole('tab')).toHaveText(['DNS 黑名单','DNS 白名单']);
  await expect(page.getByText(/沿用旧版设置/)).toHaveCount(0);
  await expect(page.getByRole('combobox',{name:'响应模式'})).toHaveCount(0);
  expect((await page.request.post(api+'/protection/path-test',{headers,data:{action:'start'}})).status()).toBe(404);
  await page.getByRole('link',{name:'高级设置',exact:true}).click();
  const policy=page.locator('section').filter({has:page.getByRole('heading',{name:'客户端策略与家庭过滤'})});
  const services=policy.locator('details').filter({has:page.locator('summary',{hasText:'全局服务拦截'})});
  await expect(page.getByRole('searchbox',{name:'搜索服务'})).toHaveCount(0);
  await services.getByText(/全局服务拦截/).click();
  await expect(page.getByText('显示 142 项，已选 0 项')).toBeVisible();
  const save=policy.getByRole('button',{name:'保存',exact:true});
  await page.getByRole('searchbox',{name:'搜索服务'}).fill('icloud');
  await page.getByRole('checkbox',{name:'iCloud 专用代理'}).check();
  await expect(page.getByText(/可能不可用，降低隐私保护/)).toBeVisible();
  await page.getByRole('button',{name:/查看 iCloud Private Relay 的域名/}).click();
  await expect(page.getByText(/=mask-canary.icloud.com/)).toBeVisible();
  await services.getByRole('combobox',{name:'生效时段'}).selectOption('only');
  await expect(services.getByRole('button',{name:'周一'})).toHaveAttribute('aria-pressed','true');
  await services.getByRole('button',{name:'周日'}).click();
  await services.getByLabel('时区',{exact:true}).fill('Asia/Shanghai');
  await save.click();
  await expect.poll(async()=>(await read()).client_defaults.blocked_services?.schedule?.windows?.[0]?.days).toContain(0);
  await services.getByRole('combobox',{name:'生效时段'}).selectOption('always');
  await save.click();
  await expect.poll(async()=>(await lookup('mask.icloud.com')).rcode).toBe('NXDOMAIN');
  await expect.poll(async()=>(await read()).client_defaults.blocked_services.schedule.mode).toBe('always');
  await page.getByRole('searchbox',{name:'搜索服务'}).fill('');
  await page.getByRole('checkbox',{name:'YouTube',exact:true}).check();
  await save.click();
  await expect.poll(async()=>(await lookup('www.youtube.com')).trace?.filter?.source).toBe('service');
  // Old and imported response modes remain effective without a mode selector.
  const response={blocking_mode:'custom_ip',blocking_ipv4:'192.0.2.21',blocking_ipv6:'2001:db8::21',blocked_response_ttl:23};
  expect((await page.request.patch(api+'/config',{headers,data:{advanced:{protection:response,client_defaults:{safe_browsing:true}}}})).ok()).toBe(true);
  await page.goto(url+'/filters');
  await expect(page.getByText('沿用旧版设置 · 3 项')).toBeVisible();
  await expect.poll(async()=>(await lookup('www.youtube.com')).answers?.[0]?.ttl).toBe(23);
  expect((await lookup('www.youtube.com')).answers[0].data).toBe('192.0.2.21');
  expect((await lookup('mask.icloud.com')).rcode).toBe('NXDOMAIN');
  await page.getByRole('button',{name:'暂停过滤',exact:true}).click();
  await page.getByRole('combobox',{name:'暂停时长'}).selectOption('5');
  await page.getByRole('button',{name:'确认暂停',exact:true}).click();
  await expect(page.getByRole('button',{name:'恢复过滤'})).toBeVisible();
  expect((await lookup('mask.icloud.com')).rcode).toBe('NOERROR');
  await page.getByRole('button',{name:'恢复过滤'}).click();
  await expect.poll(async()=>(await lookup('mask.icloud.com')).rcode).toBe('NXDOMAIN');
  expect((await read()).protection).toMatchObject(response);
  await page.getByRole('link',{name:'高级设置',exact:true}).click();
  await page.getByText('客户端访问控制',{exact:true}).click();
  await page.getByLabel('拒绝的客户端').fill('192.0.2.7\n2001:db8::/64');
  await page.getByLabel('入口拒绝域名').fill('||skip.audit.example^');
  await page.locator('form').filter({has:page.getByLabel('入口拒绝域名')}).getByRole('button',{name:'保存'}).click();
  await expect.poll(async()=>(await lookup('skip.audit.example')).rcode).toBe('REFUSED');
  await page.getByText('加密 DNS 发现',{exact:true}).click();
  await expect(page.getByRole('button',{name:'下载描述文件'})).toHaveCount(0);
  await page.getByRole('checkbox',{name:/向 Firefox/}).check();
  await page.locator('form').filter({has:page.getByRole('checkbox',{name:/向 Firefox/})}).getByRole('button',{name:'保存'}).click();
  await expect.poll(async()=>(await lookup('use-application-dns.net')).rcode).toBe('NXDOMAIN');
  await stop();await start();await login(page);
  expect((await lookup('mask.icloud.com')).rcode).toBe('NXDOMAIN');
  expect((await lookup('www.youtube.com','AAAA')).answers[0].data).toBe('2001:db8::21');
  await page.getByRole('link',{name:'高级设置',exact:true}).click();
  await services.getByText(/全局服务拦截/).click();
  await expect(page.getByText('显示 142 项，已选 2 项')).toBeVisible();
  await page.getByText('客户端访问控制',{exact:true}).click();
  await page.getByText('加密 DNS 发现',{exact:true}).click();
  await page.getByText('IPv6、Hosts 与异常地址',{exact:true}).click();
  for(const width of [320,390,768]){
   await page.setViewportSize({width,height:840});
   await fits();
  }
  await page.goto(url+'/filters');
  const legacy=page.getByText('沿用旧版设置 · 3 项');
  await legacy.click();
  await expect(page.getByText(/192.0.2.21 .*2001:db8::21/)).toBeVisible();
  for(const width of [320,390,768]){
   await page.setViewportSize({width,height:840});
   await fits();
   if(snapshot&&width===390)await page.screenshot({path:join(snapshot,'legacy-phone.png'),animations:'disabled',fullPage:true});
  }
  await page.getByRole('checkbox',{name:'拦截 TTL（秒）'}).check();
  await page.getByRole('button',{name:'恢复所选设置'}).click();
  await page.getByRole('alertdialog').getByRole('button',{name:'取消'}).click();
  expect((await read()).protection).toMatchObject(response);
  await page.getByRole('button',{name:'恢复所选设置'}).click();
  await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click();
  await expect(page.getByText('沿用旧版设置 · 2 项')).toBeVisible();
  expect((await read()).protection.blocked_response_ttl).toBeNull();
  expect((await lookup('www.youtube.com')).answers[0].data).toBe('192.0.2.21');
  await page.getByRole('checkbox',{name:'拦截应答'}).check();
  await page.getByRole('checkbox',{name:/全局默认.*恶意网站过滤/}).check();
  await page.getByRole('button',{name:'恢复所选设置'}).click();
  await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click();
  await expect(page.getByText(/沿用旧版设置/)).toHaveCount(0);
  expect((await read()).client_defaults.safe_browsing).toBeNull();
  expect((await read()).protection.blocking_mode).toBe('empty');
  const reply=await lookup('www.youtube.com');
  expect(reply.trace.filter.source).toBe('service');
  expect(reply.answers??[]).toHaveLength(0);
  expect((await lookup('mask.icloud.com')).rcode).toBe('NXDOMAIN');
  expect(errors).toEqual([]);
 }finally{
  const result=await page.request.patch(api+'/config',{headers,data:{advanced:initial}});
  expect(result.ok()).toBe(true);
 }
});

test('policy overrides and classification subscriptions work independently',async({page})=>{
 test.setTimeout(75_000);
 page.setDefaultTimeout(7000);
 await login(page);
 const api=url+'/web/api/v1';
 const headers={Origin:url,'X-LynxDNS-Request':'1'};
 const initial=(await (await page.request.get(api+'/config')).json()).data.advanced;
 const settings=async()=>(await (await page.request.get(api+'/config')).json()).data.advanced;
 const lookup=async(domain:string,ip:string)=>(await (await page.request.post(api+'/dns/lookup',{headers,data:{domain,type:'A',trace:true,client_ip:ip}})).json()).data;
 const sub=http.createServer((req,res)=>{res.writeHead(200,{'Content-Type':'text/plain'});res.end('||classification.example.org^\n')});
 await new Promise<void>(resolve=>sub.listen(0,'127.0.0.1',resolve));
 const listurl='http://127.0.0.1:'+(sub.address() as net.AddressInfo).port+'/fixture';
 const listName='e2e-threat';
 try{
  // Simulate a category subscription saved before the console was simplified.
  expect((await page.request.post(api+'/geo/filter-lists',{headers,data:{name:listName,url:listurl,kind:'threat',enabled:true}})).ok()).toBe(true);
  await page.getByRole('link',{name:'DNS 过滤',exact:true}).click();
  await expect(page.getByRole('tab',{name:'恶意网站',exact:true})).toHaveCount(0);
  await page.getByText('沿用旧版设置 · 1 项').click();
  await expect(page.getByText(listName,{exact:true})).toBeVisible();
  await expect.poll(async()=>((await (await page.request.get(api+'/geo/filter-lists')).json()).data.sources.find((row:{name:string})=>row.name===listName))?.active).toBe(true);
  const scoped='192.0.2.45',control='192.0.2.46';
  expect((await lookup('classification.example.org',scoped)).action).not.toBe('ad_block');
  await page.getByRole('link',{name:'高级设置',exact:true}).click();
  const section=page.locator('section').filter({has:page.getByRole('heading',{name:'过滤客户端',exact:true})});
  const client={name:'Test client',addresses:[scoped],macs:['02:11:22:33:44:55'],policy:{safe_browsing:true}};
  expect((await page.request.patch(api+'/config',{headers,data:{advanced:{filter_clients:[...initial.filter_clients??[],client]}}})).ok()).toBe(true);
  await page.reload();
  await expect(section.getByLabel('客户端名称',{exact:true}).last()).toHaveValue('Test client');
  await expect(section.getByRole('combobox',{name:'恶意网站过滤',exact:true})).toHaveCount(0);
  await section.getByRole('checkbox',{name:/使用 dnsmasq/}).check();
  await section.getByRole('button',{name:'保存',exact:true}).click();
  await expect.poll(async()=>(await settings()).discovery.dhcp_leases).toBe(true);
  expect((await settings()).filter_clients.at(-1).policy.safe_browsing).toBe(true);
  await section.getByText(/服务拦截与搜索引擎/).last().click();
  await section.getByRole('checkbox',{name:'单独指定服务和时段'}).last().check();
  await section.getByRole('searchbox',{name:'搜索服务'}).fill('steam');
  await section.getByRole('checkbox',{name:'Steam',exact:true}).check();
  await section.getByRole('checkbox',{name:'单独指定安全搜索引擎'}).check();
  await section.getByRole('checkbox',{name:'DuckDuckGo',exact:true}).check();
  await section.getByRole('button',{name:'保存',exact:true}).click();
  await expect.poll(async()=>(await settings()).filter_clients?.at(-1)?.policy?.blocked_services?.ids).toContain('steam');
  for(const [domain,source] of [['classification.example.org','threat'],['steamcommunity.com','service'],['duckduckgo.com','family']]){
   expect((await lookup(domain,scoped)).trace?.filter?.source).toBe(source);
   expect((await lookup(domain,control)).trace?.filter).toBeFalsy();
  }
  await page.reload();
  await expect(section.getByLabel('MAC 地址（可选）').last()).toHaveValue('02:11:22:33:44:55');
  await page.setViewportSize({width:340,height:790});
  await section.getByText(/服务拦截与搜索引擎/).last().click();
  await expect(section.getByRole('checkbox',{name:'DuckDuckGo'})).toBeChecked();
  for(const width of [320,340,390]){
   await page.setViewportSize({width,height:790});
   expect(await page.evaluate(()=>document.documentElement.scrollWidth-window.innerWidth)).toBeLessThanOrEqual(1);
  }
  await page.goto(url+'/filters');
  await page.getByText('沿用旧版设置 · 2 项').click();
  const row=page.getByRole('row').filter({hasText:listName});
  const on=row.getByRole('checkbox',{name:'启用 '+listName});
  // The checkbox follows the server-confirmed setting, including the subsequent list reload.
  await expect(on).toBeChecked();
  await on.click();
  await expect(on).not.toBeChecked();
  await expect(row.getByText('已停用',{exact:true})).toBeVisible();
  expect((await lookup('classification.example.org',scoped)).trace?.filter).toBeFalsy();
  await on.click();
  await expect(on).toBeChecked();
  await expect(row.getByText('已生效',{exact:true})).toBeVisible();
  expect((await lookup('classification.example.org',scoped)).trace?.filter?.source).toBe('threat');
  await page.getByRole('checkbox',{name:/客户端 Test client.*恶意网站过滤/}).check();
  await page.getByRole('button',{name:'恢复所选设置'}).click();
  await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click();
  await expect(page.getByText('沿用旧版设置 · 1 项')).toBeVisible();
  expect((await lookup('classification.example.org',scoped)).trace?.filter).toBeFalsy();
  expect((await lookup('steamcommunity.com',scoped)).trace?.filter?.source).toBe('service');
  expect((await settings()).filter_clients.at(-1).macs).toEqual(['02:11:22:33:44:55']);
  await row.getByRole('button',{name:/^管理 /}).click();
  await row.getByRole('button',{name:'删除'}).click();
  await page.getByRole('alertdialog').getByRole('button',{name:'确认',exact:true}).click();
  await expect(page.getByText(/沿用旧版设置/)).toHaveCount(0);
 }finally{
  sub.close();
  const current=(await (await page.request.get(api+'/geo/filter-lists')).json()).data.sources;
  for(const row of current)if(row.name===listName)await page.request.delete(api+'/geo/filter-lists/'+row.id,{headers});
  await page.request.patch(api+'/config',{headers,data:{advanced:{...initial,filter_clients:initial.filter_clients??[]}}});
 }
});

test('all console pages fit desktop and phone in both themes', async({page})=>{
  test.setTimeout(65_000);
  await page.emulateMedia({reducedMotion:'reduce'});
  const labelFor = ['概览','DNS 服务器','高级设置','分流规则','自定义规则','Geo 数据','运行日志','内核更新','查询测试','DNS 过滤'];
  const contentFor = ['运行状态','上游配置','解析与防护','匹配分组','规则列表','数据库状态','','版本管理','','订阅清单'];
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
    await setTheme(page,theme);
    await expect(page.locator('html')).toHaveAttribute('data-theme',theme);
    for(const [i,label] of labelFor.entries()){
      if(width<768){await page.getByRole('button',{name:'切换导航'}).click();await expect(page.getByRole('dialog',{name:'控制台导航'})).toBeVisible();}
      await page.getByRole('link',{name:label==='查询测试'?'运行日志':label,exact:true}).click();
      if(label==='查询测试')await page.getByRole('link',{name:label,exact:true}).click();
      if(width<768)await expect(page.getByRole('dialog',{name:'控制台导航'})).toHaveCount(0);
      await expect(page.getByRole('heading',{level:1,name:label,exact:true})).toBeVisible();
      if(contentFor[i])await expect(page.getByRole('heading',{level:2,name:contentFor[i],exact:true})).toBeVisible();
      if(label==='运行日志')await expect(page.getByRole('tab',{name:'查询记录'})).toBeVisible();
      if(label==='查询测试')await expect(page.getByRole('textbox',{name:'测试域名'})).toBeVisible();
      await expect.poll(()=>page.evaluate(()=>document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      if(i===1)await expect.poll(async()=>Math.round((await page.getByRole('heading',{name:'默认解析',exact:true}).boundingBox())!.height)).toBeLessThanOrEqual(22);
      if(output && (width===1440||[0,1,3,4,6,9].includes(i))){
        if(i===0)await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible();
        await page.screenshot({path:join(output,`${['overview','dns','advanced','routing','rules','geo','logs','updates','lookup','filters'][i]}-${theme}-${width}.png`),animations:'disabled',fullPage:true});
      }
    }
  }
  expect(errors).toEqual([]);
});

test.describe('touch layouts',()=>{
  test.use({hasTouch:true,isMobile:true,viewport:{width:320,height:568},reducedMotion:'reduce'});

  test('narrow phone navigation, rule actions and landscape drawers fit the viewport',async({page})=>{
    test.setTimeout(60_000);
    const domain=`${'long-subdomain-'.repeat(4)}a.${'more-subdomains-'.repeat(3)}b.example`;
    const target='2001:db8:1234:5678:90ab:cdef:1234:5678';
    await page.route('**/web/api/v1/rules',route=>route.fulfill({json:{code:0,data:{rules:[{id:'mobile-rule',domain,type:'redirect',target,enabled:true}]}}}));
    await dnsQuery(domain);
    await login(page);
    await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible();
    await page.getByRole('button',{name:'语言',exact:true}).tap();
    await page.getByRole('menuitemradio',{name:'English'}).tap();
    await expect(page.locator('html')).toHaveAttribute('lang','en');
    const toggle=page.getByRole('button',{name:'Toggle navigation',exact:true});
    const nav=page.getByRole('dialog',{name:'Console navigation'});
    const width=()=>page.evaluate(()=>document.documentElement.scrollWidth-document.documentElement.clientWidth);
    async function openPage(label:string){
      await toggle.tap();
      await nav.getByRole('link',{name:label,exact:true}).tap();
      await expect(nav).toHaveCount(0);
      await expect(page.getByRole('heading',{level:1,name:label,exact:true})).toBeVisible();
      await expect.poll(width,{message:`${label} fits the phone viewport`}).toBe(0);
    }
    for(const label of ['Overview','System log','DNS servers','Routing rules','Geo data','DNS filtering','Advanced settings','Core updates','Custom rules']){
      await openPage(label);
      if(label==='System log'){
       await page.getByRole('link',{name:'DNS test',exact:true}).tap();
       await expect(page.getByRole('heading',{level:1,name:'DNS test',exact:true})).toBeVisible();
       await expect.poll(width).toBe(0);
      }
    }
    const banner=page.getByRole('banner');
    expect(await banner.getByRole('button').evaluateAll(buttons=>buttons.every(button=>{
      const box=button.getBoundingClientRect();
      return box.width>=44&&box.height>=44&&box.left>=0&&box.right<=innerWidth;
    }))).toBe(true);
    const rules=page.getByRole('region',{name:'Custom rules table'});
    const row=rules.getByRole('row').filter({hasText:domain});
    await expect(row.getByText(target,{exact:true})).toBeInViewport();
    expect(await rules.evaluate(node=>node.scrollWidth-node.clientWidth)).toBe(0);
    const actions=row.getByRole('button',{name:`Actions for ${domain}`});
    await actions.tap();
    await page.getByRole('menuitem',{name:'Edit',exact:true}).tap();
    const editor=page.getByRole('dialog',{name:'Edit rule'});
    await expect(editor).toBeVisible();
    await expect(editor.getByRole('button',{name:'Save',exact:true})).toBeInViewport();

    await page.setViewportSize({width:844,height:390});
    await expect.poll(width).toBe(0);
    await expect(editor.getByRole('button',{name:'Cancel',exact:true})).toBeInViewport();
    await editor.getByRole('button',{name:'Cancel',exact:true}).tap();
    await toggle.tap();
    await expect(nav).toBeVisible();
    await nav.getByRole('button',{name:'Close',exact:true}).tap();
    await expect(toggle).toBeFocused();
    await openPage('System log');
    await expect(page.getByRole('button',{name:'Filters',exact:true})).toBeInViewport();
  });
});


test('overview trends fill gaps with zero and the header stays at the top while scrolling',async({page})=>{
  const output=process.env.LYNX_UI_REVIEW_DIR;
  await page.setViewportSize({width:1440,height:780});
  const now=Math.floor(Date.now()/5000)*5000;
  const sample=now-2*3600000;
  await page.route('**/web/api/v1/overview',async route=>{
    const response=await route.fetch();
    const json=await response.json();
    const from=now-4*3600000;
    json.data.window={from,to:now,step_seconds:3600,points:[null,null,{
      time:sample,queries:4,qps:1,success_pct:100,timeout_pct:0,cache_pct:50,avg_ms:7,p95_ms:8,blocks:{ad:2,rule:1,leak:1},
    },null]};
    json.data.by_action={...json.data.by_action,cache_hit:1,ad_block:2,rule_block:1,leak_block:1};
    json.data.totals.queries=8;
    await route.fulfill({response,json});
  });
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
  const miniTrend=page.getByRole('img',{name:'分时查询量趋势',exact:true});
  const fullTrend=page.getByRole('img',{name:'查询速率时间趋势',exact:true});
  const blockedTrend=page.getByRole('img',{name:'拦截次数趋势',exact:true});
  await page.getByLabel('时间范围').selectOption('retention');
  for(const [chart,selector] of [[miniTrend,'path.recharts-line-curve'],[fullTrend,'path.recharts-area-curve'],[blockedTrend,'path.recharts-line-curve']] as const){
    const line=chart.locator(selector);
    await expect(line).toHaveAttribute('d',/^M[^M]*L/);
    const path=await line.getAttribute('d');
    const heights=Array.from(path!.matchAll(/[ML][^,]+,([^ML]+)/g),point=>Number(point[1]));
    expect(heights).toHaveLength(4);
    expect(heights[0]).toBe(heights[1]);
    expect(heights[2]).toBeLessThan(heights[0]);
    expect(heights[3]).toBe(heights[0]);
    await expect(chart.locator('circle')).toHaveCount(0);
  }
  for(const name of ['广告拦截趋势','规则拦截趋势','防泄漏拦截趋势']){
    await expect(page.getByRole('img',{name,exact:true})).toBeVisible();
  }
  const blockedCount=page.locator('dt').filter({hasText:/^拦截次数$/}).locator('xpath=following-sibling::dd[1]');
  await expect(blockedCount).toHaveText('4');
  const sampleLabel=new Intl.DateTimeFormat('zh-CN',{year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hourCycle:'h23'}).format(sample);
  for(const chart of [miniTrend,blockedTrend]){
    const svg=chart.locator('svg').first();
    const path=await chart.locator('path.recharts-line-curve').getAttribute('d');
    const sampleX=Number(Array.from(path!.matchAll(/[ML]([^,]+),[^ML]+/g))[2][1]);
    await svg.hover({position:{x:sampleX,y:16}});
    const tooltip=chart.locator('.recharts-tooltip-wrapper');
    await expect(tooltip.getByText(sampleLabel,{exact:true})).toBeVisible();
    await expect(tooltip.getByText('4',{exact:true})).toBeVisible();
  }
  await page.getByLabel('时间范围').selectOption('15m');
  await expect(page.getByRole('img',{name:'查询速率时间趋势'})).toBeVisible();
  await page.getByRole('tab',{name:'P95 延迟',exact:true}).click();
  await expect(page.getByRole('img',{name:'P95 延迟时间趋势'})).toBeVisible();
  await expect(page.getByRole('tab',{name:'P95 延迟',exact:true})).toHaveAttribute('aria-selected','true');
  await page.getByRole('tab',{name:'超时率',exact:true}).click();
  await expect(page.getByRole('img',{name:'超时率时间趋势'})).toBeVisible();
  await page.getByLabel('时间范围').selectOption('1h');
  await page.waitForURL(/range=1h/);
  const emptyTrend=page.getByRole('img',{name:'超时率时间趋势',exact:true}).locator('path.recharts-area-curve');
  await expect.poll(async()=>{
    const path=await emptyTrend.getAttribute('d');
    return new Set(Array.from((path??'').matchAll(/[ML][^,]+,([^ML]+)/g),point=>Number(point[1]))).size;
  }).toBe(1);
  await page.getByRole('tab',{name:'查询速率',exact:true}).click();
  await expect(page.getByRole('img',{name:'查询速率时间趋势'})).toBeVisible();
  await page.getByLabel('时间范围').selectOption('15m');
  await expect(page.getByRole('img',{name:'查询速率时间趋势'})).toBeVisible();
  await dnsQuery('trend-review.acceptance.example');
  await expect(page.getByRole('img',{name:'查询分布环图'})).toBeVisible({timeout:9000});
  const header=page.getByRole('banner');
  const status=page.locator('section').filter({has:page.getByRole('heading',{name:'运行状态',exact:true})});
  const statusLines=status.locator('path.recharts-line-curve');
  const distribution=page.locator('section').filter({has:page.getByRole('heading',{name:'查询分布',exact:true})});
  const miniLine=(label:string)=>status.getByRole('img',{name:label,exact:true}).locator('path.recharts-line-curve');
  const stroke=(path:Element)=>getComputedStyle(path).stroke;
  for(const [width,height,theme] of [[1440,680,'light'],[1440,680,'dark'],[390,760,'dark']] as const){
    await setTheme(page,theme);
    await page.setViewportSize({width,height});
    await expect(page.locator('html')).toHaveAttribute('data-theme',theme);
    await expect(statusLines).toHaveCount(10);
    const colors=await statusLines.evaluateAll(lines=>lines.map(line=>getComputedStyle(line).stroke));
    expect(new Set(colors).size).toBe(10);
    expect(colors).not.toContain('none');
    for(const [title,miniLabel] of [['查询速率','每秒查询量趋势'],['P95 延迟','P95 延迟趋势'],['超时率','超时率趋势']]){
      await page.getByRole('tab',{name:title,exact:true}).click();
      const detail=page.getByRole('img',{name:`${title}时间趋势`,exact:true}).locator('path.recharts-area-curve');
      expect(await detail.evaluate(stroke)).toBe(await miniLine(miniLabel).evaluate(stroke));
    }
    for(const [label,miniLabel] of [['缓存','缓存命中率趋势'],['广告拦截','广告拦截趋势'],['规则拦截','规则拦截趋势'],['防泄漏拦截','防泄漏拦截趋势']]){
      const swatch=distribution.getByRole('listitem').filter({has:page.getByText(label,{exact:true})}).locator('i');
      expect(await miniLine(miniLabel).evaluate(stroke)).toBe(await swatch.evaluate(node=>getComputedStyle(node).backgroundColor));
    }
    await page.getByRole('tab',{name:'查询速率',exact:true}).click();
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
  await expect.poll(()=>page.evaluate(()=>{
    const rail=document.querySelector('[data-slot=sidebar-container]')!;
    const {left,right}=rail.getBoundingClientRect();
    const mainLeft=document.querySelector('#main')!.getBoundingClientRect().left;
    const itemOffsets=Array.from(rail.querySelectorAll('[data-sidebar=menu-button]'),item=>{
      const bounds=item.getBoundingClientRect();
      return Math.abs((bounds.left-left)-(mainLeft-bounds.right));
    });
    return Math.max(Math.abs(right-mainLeft),...itemOffsets);
  })).toBeLessThanOrEqual(1);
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
  await page.setViewportSize({width:390,height:700});
  const list=board.getByRole('list',{name:'查询记录'});
  await expect(list).toBeVisible();
  const mobileOlder=page.waitForResponse(response=>new URL(response.url()).searchParams.has('before')&&response.ok());
  await board.evaluate(el=>{el.scrollTop=el.scrollHeight});
  await mobileOlder;
  await expect(status('查看旧记录')).toBeVisible();
  await expect(list.getByRole('button',{name:'查看 page-fixture-54.acceptance.example 的查询详情'})).toBeInViewport();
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
    const tableRect=table.getBoundingClientRect();
    return {cells,overflow:board.scrollWidth-board.clientWidth,unusedWidth:Math.abs(board.clientWidth-tableRect.width),upstreamStart:(cells[7].left-tableRect.left)/tableRect.width};
  });
  const compact=await dimensions();
  expect(compact.overflow).toBeGreaterThan(0);
  expect(compact.cells[0].visible).toBe(true);
  expect(compact.cells[4].left-compact.cells[3].right).toBeGreaterThan(8);
  expect(compact.cells[6].visible).toBe(true);
  expect(compact.cells[7].left-compact.cells[6].right).toBeGreaterThanOrEqual(24);
  expect(compact.cells[7].visible).toBe(true);
  const upstream=row.getByText('https://dns.example.com/dns-query',{exact:true});
  await board.evaluate(el=>{el.scrollLeft=el.scrollWidth});
  await expect(upstream).toBeInViewport({ratio:1});
  await setTheme(page,'dark');
  for(const width of [1920,2560]){
    await page.setViewportSize({width,height:1000});
    await expect.poll(async()=>(await dimensions()).unusedWidth).toBeLessThanOrEqual(1);
    const wide=await dimensions();
    expect(wide.overflow).toBeLessThanOrEqual(1);
    for(const index of [1,4,7]){
      expect(wide.cells[index].width).toBeGreaterThan(compact.cells[index].width+80);
      expect(wide.cells[index].visible,`column ${index} at ${width}px: ${JSON.stringify(wide.cells[index])}`).toBe(true);
    }
    expect(wide.upstreamStart).toBeGreaterThan(.72);
  }
  await page.setViewportSize({width:390,height:700});
  const details=board.getByRole('button',{name:'查看 api.long-subdomain.acceptance.example 的查询详情'});
  await expect(details).toBeInViewport();
  const reviewDir=process.env.LYNX_UI_REVIEW_DIR;
  if(reviewDir)await page.screenshot({path:join(reviewDir,'query-log-390.png'),animations:'disabled'});
  expect(await board.evaluate(node=>node.scrollWidth-node.clientWidth)).toBe(0);
  const toggle=page.getByRole('button',{name:'筛选',exact:true});
  await expect(page.getByRole('searchbox',{name:'上游地址'})).toBeHidden();
  await toggle.click();
  await expect(page.getByRole('searchbox',{name:'上游地址'})).toBeVisible();
  await toggle.click();
  await details.click();
  const drawer=page.getByRole('dialog',{name:'查询详情'});
  await expect(drawer.getByText('https://dns.example.com/dns-query',{exact:true})).toBeVisible();
  await expect(drawer.getByText('127.0.0.1:54821',{exact:true})).toBeVisible();
  await expect(drawer.getByText('HTTPS:example.com.',{exact:true})).toBeVisible();
  if(reviewDir)await page.screenshot({path:join(reviewDir,'query-details-390.png'),animations:'disabled'});
  await drawer.getByRole('button',{name:'关闭',exact:true}).click();
  await expect(details).toBeFocused();
});

test('query log headers resize and clipped values show their full text',async({page})=>{
  await page.setViewportSize({width:1168,height:840});
  await login(page);
  const domain='relay-dcm.edge-cache.acceptance.example';
  const upstream='https://resolver.with.a.long.hostname.acceptance.example/dns-query';
  const answer='HTTPS:alternative.long.hostname.acceptance.example.';
  await page.route('**/web/api/v1/queries/history*',route=>route.fulfill({json:{code:0,data:{entries:[{
    id:'1',timestamp:'2026-11-30T16:59:25+08:00',domain,type:'HTTPS',client_ip:'192.0.2.45',
    action:'domestic',latency_ms:14.5,server_used:upstream,ips:[answer],
  }]}}}));
  await page.getByRole('link',{name:'运行日志',exact:true}).click();
  const board=page.getByRole('region',{name:'查询记录列表'});
  const row=board.getByRole('row').nth(1);
  const domainValue=row.getByText(domain,{exact:true});
  const tooltipContents=page.locator('[data-slot="tooltip-content"]');
  const tooltip=page.locator('[data-slot="tooltip-content"]:not([data-state="closed"])');
  await domainValue.hover();
  await expect(tooltip).toHaveText(domain);
  await page.keyboard.press('Escape');
  await expect(tooltipContents).toHaveCount(0);
  const answerButton=row.getByRole('button',{name:`查看 ${domain} 的解析结果，1 条`});
  await expect.poll(()=>answerButton.getByText(answer,{exact:true}).evaluate(text=>text.scrollWidth-text.clientWidth)).toBeGreaterThan(0);
  await answerButton.hover();
  await expect(tooltip).toHaveText(answer);
  await page.keyboard.press('Escape');
  await expect(tooltipContents).toHaveCount(0);

  await board.evaluate(el=>{el.scrollLeft=el.scrollWidth});
  const upstreamValue=row.getByText(upstream,{exact:true});
  await expect(upstreamValue).toBeInViewport({ratio:1});
  await upstreamValue.hover();
  await expect(tooltip).toHaveText(upstream);
  await page.keyboard.press('Escape');
  await expect(tooltip).toBeHidden();

  await board.evaluate(el=>{el.scrollLeft=0});
  const header=board.getByRole('columnheader',{name:'域名',exact:true});
  const handle=header.getByRole('separator',{name:'调整域名列宽'});
  const width=async()=>((await header.boundingBox())!).width;
  const original=await width();
  const {x,y,width:handleWidth,height:handleHeight}=(await handle.boundingBox())!;
  const startX=x+handleWidth/2, startY=y+handleHeight/2;
  await page.mouse.move(startX,startY);
  await page.mouse.down();
  await page.mouse.move(startX+220,startY,{steps:6});
  await page.mouse.up();
  await expect.poll(width).toBeCloseTo(original+220,0);
  await expect.poll(()=>domainValue.evaluate(el=>el.scrollWidth-el.clientWidth)).toBeLessThanOrEqual(0);

  const filtered=page.waitForResponse(response=>response.ok()&&response.url().includes('/queries/history')&&new URL(response.url()).searchParams.get('domain')==='relay-dcm');
  await page.getByRole('searchbox',{name:'域名',exact:true}).fill('relay-dcm');
  await filtered;
  await expect.poll(width).toBeCloseTo(original+220,0);
  await handle.focus();
  await page.keyboard.press('ArrowLeft');
  await expect.poll(width).toBeCloseTo(original+212,0);
  await handle.dblclick();
  await expect.poll(width).toBeCloseTo(original,0);
});

const screenshotDir=process.env.LYNX_README_SCREENSHOTS;
test('capture README from the real console using local fixture data',async({page})=>{
 test.skip(!screenshotDir,'Set LYNX_README_SCREENSHOTS to regenerate the documentation preview');
 const output=resolve(screenshotDir!);
 mkdirSync(output,{recursive:true});
 await page.setViewportSize({width:1440,height:900});
 await page.emulateMedia({colorScheme:'light'});
 await login(page);
 await setTheme(page,'light');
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
