import { useSyncExternalStore } from 'react';
export type Theme='system'|'light'|'dark';
const key='lynxdns.theme';
const mode=window.matchMedia('(prefers-color-scheme: dark)');
let selected:Theme='system';
try{const value=localStorage.getItem(key);if(value==='dark'||value==='light')selected=value;}catch{/* private storage */}
const subscribers=new Set<()=>void>();
function update(){const resolved=selected==='system'?(mode.matches?'dark':'light'):selected;document.documentElement.classList.toggle('dark',resolved==='dark');document.documentElement.dataset.theme=resolved;subscribers.forEach(fn=>fn());}
mode.addEventListener('change',update);update();
function subscribe(fn:()=>void){subscribers.add(fn);return ()=>subscribers.delete(fn);}
export function useTheme(){const preference=useSyncExternalStore(subscribe,()=>selected);return {preference,setTheme(value:Theme){selected=value;try{localStorage.setItem(key,value)}catch{/* private storage */}update();}}}
