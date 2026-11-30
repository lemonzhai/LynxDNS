export const queryActions={
 cache_hit:{label:'缓存命中',tone:'ok'},domestic:{label:'国内解析',tone:'accent'},remote:{label:'远程解析',tone:'accent'},
 ad_block:{label:'广告拦截',tone:'warn'},leak_block:{label:'防泄漏拦截',tone:'warn'},rule_block:{label:'规则拦截',tone:'warn'},
 redirected:{label:'重定向',tone:'accent'},default:{label:'默认解析',tone:'neutral'},failed:{label:'失败',tone:'error'},
} as const;

export const queryTypes=['A','AAAA','CNAME','HTTPS','SVCB','PTR','TXT','MX','NS','SOA','SRV','CAA','NAPTR','DNSKEY','DS','ANY'] as const;

export function queryAction(value:string){
 return Object.hasOwn(queryActions,value)?queryActions[value as keyof typeof queryActions]:{label:value||'—',tone:'neutral' as const};
}
