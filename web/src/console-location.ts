export function consoleBasePath(){
 if(typeof document==='undefined')return '';
 return (document.querySelector('base')?.getAttribute('href')||'/').replace(/\/$/,'');
}
export function consoleCSRFToken(){
 if(typeof document==='undefined')return '';
 return document.querySelector<HTMLMetaElement>('meta[name="lynxdns-csrf"]')?.content||'';
}
