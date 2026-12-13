import {t} from '../locale';
export const queryActions={
 cache_hit:{label:t("缓存命中"),tone:'ok'},domestic:{label:t("国内解析"),tone:'accent'},remote:{label:t("远程解析"),tone:'accent'},
 ad_block:{label:t("广告拦截"),tone:'warn'},leak_block:{label:t("防泄漏拦截"),tone:'warn'},rule_block:{label:t("规则拦截"),tone:'warn'},
 redirected:{label:t("重定向"),tone:'accent'},default:{label:t("默认解析"),tone:'neutral'},failed:{label:t("失败"),tone:'error'},
} as const;

export const queryTypes=['A','AAAA','CNAME','HTTPS','SVCB','PTR','TXT','MX','NS','SOA','SRV','CAA','NAPTR','DNSKEY','DS','ANY'] as const;

export function queryAction(value:string){
 return Object.hasOwn(queryActions,value)?queryActions[value as keyof typeof queryActions]:{label:value||'—',tone:'neutral' as const};
}
