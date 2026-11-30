import {afterEach,describe,expect,it,vi} from 'vitest';
import {APIError,request} from './api';
afterEach(()=>vi.unstubAllGlobals());
describe('browser API',()=>{
 it('sends write intent in a header and leaves secrets out of the URL',async()=>{
  const fetch=vi.fn(async()=>new Response(JSON.stringify({code:0,message:'success',data:{authenticated:true}})));
  vi.stubGlobal('fetch',fetch);
  await expect(request('/login','POST',{username:'root',password:'fixture-only'})).resolves.toEqual({authenticated:true});
  expect(fetch).toHaveBeenCalledWith('/web/api/v1/login',expect.objectContaining({method:'POST',headers:{'Content-Type':'application/json','X-LynxDNS-Request':'1'}}));
 });
 it('scopes LuCI requests to the mounted console and passes its CSRF token in the body',async()=>{
  const fetch=vi.fn(async()=>new Response(JSON.stringify({code:0,data:null})));
  vi.stubGlobal('fetch',fetch);
  const base='/cgi-bin/luci/admin/services/lynxdns/console';
  vi.stubGlobal('document',{querySelector:(selector:string)=>selector==='base'?{getAttribute:()=>base+'/'}:{content:'fixture-token'}});
  await request('/config','PATCH',{dns:{}});
  expect(fetch).toHaveBeenCalledWith(base+'/web/api/v1/config',expect.objectContaining({
   method:'PATCH',headers:{'Content-Type':'application/json'},body:JSON.stringify({token:'fixture-token',payload:'{"dns":{}}'})
  }));
 });
 it('reports a rejected JSON operation as an error even if HTTP is OK',async()=>{
  vi.stubGlobal('fetch',vi.fn(async()=>new Response(JSON.stringify({code:400,message:'bad input',data:null}))));
  await expect(request('/config','PATCH',{})).rejects.toThrow(APIError);
 });
});
