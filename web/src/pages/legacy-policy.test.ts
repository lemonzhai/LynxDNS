import {describe,expect,it} from 'vitest';
import {inheritedSettings,resetInherited} from './legacy-policy';
import type {components} from '../api-types';

type Advanced=components['schemas']['AdvancedSettings'];
const settings=():Advanced=>({
 protection:{blocking_mode:'custom_ip',blocking_ipv4:'192.0.2.40',blocking_ipv6:'2001:db8::4',blocked_response_ttl:0,disabled:true,hostsfile_enabled:true,aaaa_disabled:true},
 client_defaults:{safe_browsing:true,upstream:'remote',blocked_services:{ids:['steam']}},
 client_groups:[{name:'Home',policy:{parental:true,safe_browsing:false,upstream:'domestic'}}],
 filter_clients:[{name:'Phone',addresses:['192.0.2.14'],group:'Home',tags:['mobile'],policy:{parental:false,safe_browsing:true,blocked_services:{ids:[]}}}],
});
const selection=(cfg:Advanced,pattern:RegExp)=>new Set(inheritedSettings(cfg).filter(opt=>pattern.test(opt.name)).map(opt=>opt.id));

describe('settings retained after an upgrade',()=>{
 it('leaves clean and paused installations free of legacy controls',()=>{
  expect(inheritedSettings({})).toEqual([]);
  expect(inheritedSettings({protection:{paused_until:99,disabled:true,blocking_mode:'empty',aaaa_disabled:true},client_defaults:{safe_browsing:null,blocked_services:{ids:['steam']}}})).toEqual([]);
 });
 it('resets only the chosen mode or the explicit zero TTL',()=>{
  const cfg=settings();
  expect(resetInherited(cfg,selection(cfg,/TTL/))).toEqual({protection:{blocked_response_ttl:null}});
  expect(resetInherited(cfg,selection(cfg,/拦截应答/))).toEqual({protection:{blocking_mode:'empty',blocking_ipv4:'',blocking_ipv6:''}});
 });
 it('preserves opt-outs, group membership, tags and service exceptions',()=>{
  const cfg=settings(),snapshot=structuredClone(cfg);
  const options=inheritedSettings(cfg);
  expect(options).toHaveLength(7);
  expect(resetInherited(cfg,selection(cfg,/全局默认/))).toEqual({client_defaults:{safe_browsing:null}});
  const patch=resetInherited(cfg,selection(cfg,/Phone|Home/));
  expect(patch).toEqual({
   client_groups:[{name:'Home',policy:{parental:null,safe_browsing:null,upstream:'domestic'}}],
   filter_clients:[{name:'Phone',addresses:['192.0.2.14'],group:'Home',tags:['mobile'],policy:{parental:null,safe_browsing:null,blocked_services:{ids:[]}}}],
  });
  expect(cfg).toEqual(snapshot);
 });
 it('does not apply stale selections to another device or overwrite new clients',()=>{
  const cfg=settings(),selected=selection(cfg,/Phone/);
  const other={name:'Other',addresses:['192.0.2.8'],policy:{safe_browsing:true}};
  cfg.filter_clients!.push(other);
  expect(resetInherited(cfg,selected).filter_clients?.[1]).toEqual(other);
  cfg.filter_clients!.reverse();
  expect(()=>resetInherited(cfg,selected)).toThrow();
  expect(()=>resetInherited(cfg,new Set())).toThrow();
 });
});
