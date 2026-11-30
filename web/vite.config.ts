import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';
import { readFile, writeFile } from 'node:fs/promises';
import { resolve } from 'node:path';

function compressedAssets(): Plugin {
 return {name:'lynxdns-gzip',enforce:'post',async generateBundle(){
  this.emitFile({type:'asset',fileName:'assets/console-ui-notices.txt',source:await readFile(new URL('./THIRD_PARTY_NOTICES.md',import.meta.url),'utf8')});
 },async writeBundle(output,bundle){
  if(!output.dir)return;
  const dir=output.dir;
  await Promise.all(Object.keys(bundle).filter(name=>name.startsWith('assets/') && /\.(js|css)$/.test(name)).map(async name=>{
   // Read after all production transforms, including Vite's preload rewrites.
   const path=resolve(dir,name), bytes=await readFile(path);
   if(bytes.length>=1024)await writeFile(`${path}.gz`,gzipSync(bytes,{level:9}));
  }));
 }};
}
export default defineConfig({base:'./',plugins:[react(),tailwindcss(),compressedAssets()],resolve:{alias:{'@':fileURLToPath(new URL('./src',import.meta.url))}},build:{outDir:'../lynxdns-core/internal/api/webdist',emptyOutDir:true,chunkSizeWarningLimit:600}});
