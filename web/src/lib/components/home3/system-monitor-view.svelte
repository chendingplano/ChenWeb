<script lang="ts">
 import { onMount, tick } from 'svelte';
 import { m } from '$lib/paraglide/messages.js';
 import { formatLogText } from './system-monitor-log';
 let { darkMode = true, sourceId = '' }: { darkMode: boolean; sourceId?: string } = $props();
 type Health = { stopped?:boolean; url:string; ok:boolean; model_loaded?:boolean; version?:string; uptime?:number; error?:string; checked_at:string };
 type LogTab = { id:string; label:string; created_at?:string };
 type Log = { id:string; content:string; state:string; truncated:boolean; restartable:boolean; processing_paused?:boolean; health?:Health; tabs?:LogTab[] };
 type WindowState = { id:string; name:()=>string; visible:boolean; paused:boolean; processingPaused:boolean | null; processingBusy:boolean; text:string; state:string; truncated:boolean; restartable:boolean; health:Health|null; tabs:LogTab[]; activeTab:string; tabLoading:boolean; busy:boolean; notice:string; search:string; match:number; from:string; to:string; width:number; height:number; x:number; y:number; z:number };
 const names = [['chenweb','ChenWeb'],['doc-processor','Doc Processor'],['kratos','Kratos'],['nats','NATS'],['doc-service','Doc Service'],['pdf-parser','pdf-parser'],['caddy','Caddy'],['parser-result-converter','parser-result-converter'],['claude-code-gateway','Claude Code'],['codex-gateway','Codex'],['pi-harness-gateway','Pi'],['gemini-gateway','Google Gemini'],['deepseek-harness-gateway','DeepSeek Harness'],['deepseek-watcher','deepseek-watcher'],['mirage','Mirage'],['clickhouse','ClickHouse']];
 let windows = $state<WindowState[]>(names.filter(([id]) => !sourceId || id === sourceId).map(([id,name])=>({id,name:id === 'doc-processor' ? m.nav_doc_processor_dashboard : id === 'gemini-gateway' ? m.sm_gemini_gateway : () => name,visible:id !== 'deepseek-watcher' && id !== 'clickhouse',paused:false,processingPaused:null,processingBusy:false,text:'',state:'',truncated:false,restartable:false,health:null,tabs:[],activeTab:'active',tabLoading:false,busy:false,notice:'',search:'',match:0,from:'',to:'',width:sourceId ? 1600 : 520,height:sourceId ? 450 : 320,x:0,y:0,z:0})));
 let error=$state(false), popup=$state<string|null>(null), popupLeft=$state(0), popupTop=$state(0);
 let drag:{x:number;y:number;left:number;top:number}|null=null, loading=false;
 let bodies = $state<Record<string, HTMLElement>>({});
 let monitorRoot: HTMLDivElement;
 let windowsMenu = $state<HTMLDetailsElement>();
 let topZ=0;
 let deepseekSeen=false;
 let clickhouseSeen=false;
 let clickhouseConfigured=$state(false);
 const availableWindows=$derived(windows.filter(w=>w.id!=='clickhouse'||clickhouseConfigured));
 let interaction: { id:string; type:'move'|'resize'; pointer:number; startX:number; startY:number; x:number; y:number; width:number; height:number } | null = null;
 function dismissMenu(event:PointerEvent) { if(windowsMenu?.open && event.target instanceof Node && !windowsMenu.contains(event.target)) windowsMenu.open=false; }
 function beginWindowInteraction(event:PointerEvent,w:WindowState,type:'move'|'resize') {
  if(event.button!==0)return;
  event.preventDefault(); w.z=++topZ;
  interaction={id:w.id,type,pointer:event.pointerId,startX:event.clientX,startY:event.clientY,x:w.x,y:w.y,width:w.width,height:w.height};
  (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
 }
 function updateWindowInteraction(event:PointerEvent) {
  if(!interaction || interaction.pointer!==event.pointerId)return;
  const w=windows.find(item=>item.id===interaction?.id); if(!w)return;
  const dx=event.clientX-interaction.startX,dy=event.clientY-interaction.startY;
  if(interaction.type==='move'){w.x=interaction.x+dx;w.y=interaction.y+dy}
  else {w.height=Math.max(180,Math.min(1400,interaction.height+dy))}
 }
 function endWindowInteraction(event:PointerEvent){if(interaction?.pointer===event.pointerId)interaction=null}
 function keyboardWindow(event:KeyboardEvent,w:WindowState,type:'move'|'resize') {
  const delta:Record<string,[number,number]>={ArrowLeft:[-10,0],ArrowRight:[10,0],ArrowUp:[0,-10],ArrowDown:[0,10]};
  const d=delta[event.key];if(!d)return;event.preventDefault();w.z=++topZ;
  if(type==='move'){w.x+=d[0];w.y+=d[1]}else{w.height=Math.max(180,Math.min(1400,w.height+d[1]))}
 }

 async function refresh() {
  if(loading || !monitorRoot || monitorRoot.closest('[hidden]'))return; loading=true;
  try { const res=await fetch(sourceId ? `/api/v1/system-admin/system-monitor?source=${encodeURIComponent(sourceId)}` : '/api/v1/system-admin/system-monitor',{credentials:'same-origin'}); if(!res.ok)throw new Error(); const data:{sources:Log[]}=await res.json();
   const follow=new Set(windows.filter(w=>{if(w.activeTab!=='active')return false;const el=bodies[w.id];return el && el.scrollHeight-el.scrollTop-el.clientHeight<32}).map(w=>w.id));
   clickhouseConfigured=data.sources.some(s=>s.id==='clickhouse');
   if(!sourceId){const returnedIds=new Set(data.sources.map(s=>s.id));if(!returnedIds.has('deepseek-watcher'))windows=windows.filter(w=>w.id!=='deepseek-watcher');}
   for(const log of data.sources){const w=windows.find(item=>item.id===log.id);if(w){if(w.id==='clickhouse'&&!clickhouseSeen){clickhouseSeen=true;w.visible=true;}if(w.id==='deepseek-watcher'&&!deepseekSeen){deepseekSeen=true;w.visible=true;}w.restartable=log.restartable;w.health=log.health ?? null;w.processingPaused=log.processing_paused ?? null;w.tabs=log.tabs ?? [];if(w.activeTab!=='active'&&!w.tabs.some(t=>t.id===w.activeTab)){w.activeTab='active'}if(w.activeTab==='active'&&!w.paused){w.text=log.content;w.state=log.state;w.truncated=log.truncated}}}
   error=false;await tick();for(const id of follow){const el=bodies[id];if(el)el.scrollTop=el.scrollHeight}
  }catch{error=true}finally{loading=false}
 }
 onMount(()=>{refresh();const timer=setInterval(refresh,1000);return()=>clearInterval(timer)});
 const canStart = (w:WindowState) => w.id==='gemini-gateway' && w.health?.stopped === true;
 async function restart(w:WindowState){
  const starting=canStart(w);
  if(!w.restartable||w.busy)return;
  if(!confirm(starting ? m.sm_gateway_start_confirm() : m.sm_restart_confirm({name:w.name()})))return;
  w.busy=true;w.notice='';
  try{const res=await fetch(`/api/v1/system-admin/system-monitor/${encodeURIComponent(w.id)}/restart${starting?'?start_only=true':''}`,{method:'POST',credentials:'same-origin'});const body=await res.json().catch(()=>({}));if(!res.ok)throw new Error(body.error_msg||'');w.activeTab='active';w.text='';w.state='ok';w.truncated=false;w.match=0;w.notice=starting ? '' : body.scheduled ? m.sm_restarting() : m.sm_restarted({name:w.name()});void refresh()}
  catch(e){w.notice=(starting ? m.sm_gateway_start_failed() : m.sm_restart_failed({name:w.name()}))+(e instanceof Error&&e.message?`: ${e.message}`:'')}
  finally{w.busy=false}
 }
 async function selectTab(w:WindowState,tabId:string){
  w.activeTab=tabId;w.match=0;
  if(tabId==='active'){w.tabLoading=false;await refresh();return}
  w.tabLoading=true;
  try{const res=await fetch(`/api/v1/system-admin/system-monitor/${encodeURIComponent(w.id)}/logs/${encodeURIComponent(tabId)}`,{credentials:'same-origin'});if(w.activeTab!==tabId)return;if(!res.ok)throw new Error();const data=await res.json();if(w.activeTab!==tabId)return;w.text=data.content??'';w.state=data.state??'ok';w.truncated=!!data.truncated}
  catch{if(w.activeTab===tabId){w.state='error';w.text='';w.truncated=false}}
  finally{if(w.activeTab===tabId)w.tabLoading=false}
 }
 async function toggleProcessing(w:WindowState){
  if(w.processingPaused===null||w.processingBusy)return;
  w.processingBusy=true;w.notice='';
  try{const res=await fetch(`/api/v1/system-admin/system-monitor/${encodeURIComponent(w.id)}/processing-pause`,{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json'},body:JSON.stringify({paused:!w.processingPaused})});if(!res.ok)throw new Error();const data=await res.json();w.processingPaused=data.paused}
  catch{w.notice=m.sm_processing_change_failed()}
  finally{w.processingBusy=false}
 }
 function filtered(w:WindowState){if(!w.from&&!w.to)return w.text;const from=w.from?new Date(w.from).getTime():-Infinity,to=w.to?new Date(w.to).getTime():Infinity;let include=false;return w.text.split('\n').filter(line=>{const match=line.match(/\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)?/);if(match){const t=Date.parse(match[0]);if(!Number.isNaN(t))include=t>=from&&t<=to}return include}).join('\n')}
 function formatted(w:WindowState){return formatLogText(filtered(w))}
 function pieces(w:WindowState){const text=formatted(w);if(!w.search)return [{text,hit:false,index:-1}];const low=text.toLowerCase(),needle=w.search.toLowerCase();let pos=0,i=0;const result:{text:string;hit:boolean;index:number}[]=[];for(;;){const found=low.indexOf(needle,pos);if(found<0)break;result.push({text:text.slice(pos,found),hit:false,index:-1},{text:text.slice(found,found+needle.length),hit:true,index:i++});pos=found+needle.length}result.push({text:text.slice(pos),hit:false,index:-1});return result}
 async function navigate(w:WindowState,direction:number){const count=pieces(w).filter(p=>p.hit).length;if(!count)return;w.match=(w.match+direction+count)%count;await tick();bodies[w.id]?.querySelector<HTMLElement>(`[data-match="${w.match}"]`)?.scrollIntoView({block:'nearest'})}
 function openFilter(e:MouseEvent,id:string){const r=(e.currentTarget as HTMLElement).getBoundingClientRect();popupLeft=Math.max(0,Math.min(r.left,innerWidth-330));popupTop=Math.max(0,Math.min(r.bottom+4,innerHeight-260));popup=id}
 function startDrag(e:PointerEvent){if((e.target as HTMLElement).closest('button'))return;drag={x:e.clientX,y:e.clientY,left:popupLeft,top:popupTop};(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId)}
 function moveDrag(e:PointerEvent){if(drag){popupLeft=Math.max(0,Math.min(innerWidth-100,drag.left+e.clientX-drag.x));popupTop=Math.max(0,Math.min(innerHeight-50,drag.top+e.clientY-drag.y))}}
</script>
<svelte:window onpointerdown={dismissMenu} />
<div data-cid="r-1" bind:this={monitorRoot} class:light={!darkMode} class:embedded={!!sourceId} class="monitor select-text">
 {#if !sourceId}<header data-cid="r-2"><div><h1>{m.sm_title()}</h1><p>{m.sm_description()}</p></div><details data-cid="r-3" bind:this={windowsMenu}><summary>{m.sm_windows()}</summary><div class="choices">{#each availableWindows as w}<label><input type="checkbox" bind:checked={w.visible}/> {w.name()}</label>{/each}</div></details></header>{/if}
 {#if error}<p data-cid="r-4" role="alert">{m.sm_load_error()}</p>{/if}
 <div class="grid">{#each availableWindows as w (w.id)}{#if w.visible}
  <section data-cid="r-5" class="window" style:width="100%"style:height="{w.height}px" style:transform="translate({w.x}px, {w.y}px)" style:z-index={w.z}>
   <div class="bar"><button data-cid="r-6" type="button" class="move-handle" aria-label={m.sm_move_window({name:w.name()})} title={m.sm_move_window({name:w.name()})} onpointerdown={(e)=>beginWindowInteraction(e,w,'move')} onpointermove={updateWindowInteraction} onpointerup={endWindowInteraction} onpointercancel={endWindowInteraction} onkeydown={(e)=>keyboardWindow(e,w,'move')}>⠿</button><strong><span class:paused={w.paused} class:unhealthy={w.health && !w.health.ok} class="dot"></span>{w.name()}</strong><div class="actions"><button data-cid="r-7" type="button" class="restart" disabled={!w.restartable||w.busy} title={canStart(w) && w.restartable ? m.sm_gateway_start() : w.restartable ? m.sm_restart_title({name:w.name()}) : m.sm_restart_unavailable()} onclick={()=>restart(w)}>{canStart(w) ? (w.busy ? m.sm_gateway_starting() : m.sm_gateway_start()) : (w.busy ? m.sm_restarting() : m.sm_restart())}</button>{#if w.id==='doc-processor' || w.id==='pdf-parser'}<button type="button" disabled={w.processingPaused===null||w.processingBusy} onclick={()=>toggleProcessing(w)}>{w.processingPaused ? m.sm_resume_processing_new() : m.sm_pause_processing_new()}</button>{/if}<button data-cid="r-8" type="button" onclick={()=>w.paused=!w.paused}>{w.paused?m.sm_resume():m.sm_pause()}</button><button data-cid="r-9" type="button" onclick={(e)=>openFilter(e,w.id)}>{m.sm_filter()}</button><button data-cid="r-10" type="button" aria-label={sourceId ? m.sm_collapse() : m.sm_close()} title={sourceId ? m.sm_collapse() : m.sm_close()} onclick={()=>{w.visible=false;popup=null}}>×</button></div></div>
   <div class="controls"><input data-cid="r-11" type="search" placeholder={m.sm_search()} aria-label={m.sm_search()} bind:value={w.search} oninput={()=>w.match=0}/><button data-cid="r-12" type="button" aria-label={m.sm_prev()} title={m.sm_prev()} onclick={()=>navigate(w,-1)}>↑</button><button data-cid="r-13" type="button" aria-label={m.sm_next()} title={m.sm_next()} onclick={()=>navigate(w,1)}>↓</button><label>{m.sm_height()} <input data-cid="r-14" type="number" min="180" max="1400" step="20" bind:value={w.height}/></label></div>
   {#if w.id!=='clickhouse'}<div class="tabs" role="tablist" aria-label={m.sm_log_tabs()}><button type="button" role="tab" aria-selected={w.activeTab==='active'} class:active={w.activeTab==='active'} onclick={()=>selectTab(w,'active')}>{m.sm_tab_active()}</button>{#each w.tabs as tab (tab.id)}<button type="button" role="tab" aria-selected={w.activeTab===tab.id} class:active={w.activeTab===tab.id} onclick={()=>selectTab(w,tab.id)}>{tab.label}</button>{/each}</div>{/if}
   {#if w.health}<div class="notice" role="status">{#if w.id==='gemini-gateway'}{w.health.ok ? m.sm_gateway_running() : w.health.stopped ? m.sm_gateway_stopped() : m.sm_gateway_unavailable()}{:else if w.id==='clickhouse'}{w.health.ok ? m.sm_clickhouse_health_ok({url:w.health.url,version:w.health.version ?? '',uptime:String(w.health.uptime ?? 0),time:new Date(w.health.checked_at).toLocaleTimeString()}) : m.sm_clickhouse_health_down({url:w.health.url,error:w.health.error ?? ''})}{:else}{w.health.ok ? (w.health.model_loaded ? m.sm_mirage_health_ok({url:w.health.url,time:new Date(w.health.checked_at).toLocaleTimeString()}) : m.sm_mirage_health_ok_unloaded({url:w.health.url,time:new Date(w.health.checked_at).toLocaleTimeString()})) : m.sm_mirage_health_down({url:w.health.url,error:w.health.error ?? ''})}{/if}</div>{/if}
   {#if w.truncated}<div class="notice">{m.sm_truncated()}</div>{/if}
   {#if w.notice}<div class="notice" role="status">{w.notice}</div>{/if}
   <div data-cid="r-15" class="log" bind:this={bodies[w.id]}>{#if w.id==='clickhouse'}{m.sm_clickhouse_no_log()}{:else if w.state==='missing'}{w.id==='mirage' ? m.sm_mirage_no_log() : m.sm_missing()}{:else if w.state==='error'}{m.sm_error()}{:else if !formatted(w)}{m.sm_empty()}{:else}<pre>{#each pieces(w) as part}{#if part.hit}<mark class:current={part.index===w.match} data-match={part.index}>{part.text}</mark>{:else}{part.text}{/if}{/each}</pre>{/if}</div>
   <button data-cid="r-16" type="button" class="resize-handle" aria-label={m.sm_resize_window({name:w.name()})} title={m.sm_resize_window({name:w.name()})} onpointerdown={(e)=>beginWindowInteraction(e,w,'resize')} onpointermove={updateWindowInteraction} onpointerup={endWindowInteraction} onpointercancel={endWindowInteraction} onkeydown={(e)=>keyboardWindow(e,w,'resize')}>◢</button>
  </section>{:else if sourceId}<button data-cid="r-17" type="button" class="reopen" onclick={()=>w.visible=true}>{m.sm_show_window({name:w.name()})}</button>{/if}{/each}</div>
 {#if popup}{@const w=windows.find(item=>item.id===popup)}{#if w}<div data-cid="r-18" class="filter-dialog" role="dialog" aria-label={m.sm_filter()} style:left="{popupLeft}px" style:top="{popupTop}px">
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="dialog-head" onpointerdown={startDrag} onpointermove={moveDrag} onpointerup={()=>drag=null} onpointercancel={()=>drag=null}><strong>{m.sm_filter()} · {w.name()}</strong><button type="button" aria-label={m.sm_close()} onclick={()=>popup=null}>×</button></div>
  <label>{m.sm_from()}<input type="datetime-local" bind:value={w.from}/></label><label>{m.sm_to()}<input type="datetime-local" bind:value={w.to}/></label><p>{m.sm_filter_info()}</p><button type="button" onclick={()=>{w.from='';w.to=''}}>{m.sm_reset()}</button>
 </div>{/if}{/if}
</div>
<style>
 .monitor.embedded{min-height:0;padding:0;background:transparent}.monitor.embedded .window{width:100% !important}
 .monitor{--bg:#111923;--panel:#1b2632;--line:#364654;--text:#e2e9ed;--muted:#9cb0bc;--accent:#72d5b2;background:var(--bg);color:var(--text);min-height:100%;padding:24px clamp(24px, calc((100vw - 400px) / 2), 150px);font:14px system-ui}.monitor.light{--bg:#eef2f3;--panel:#fff;--line:#cbd5da;--text:#192c34;--muted:#506b76;--accent:#087e61}header,.bar,.controls,.dialog-head{display:flex;align-items:center;justify-content:space-between;gap:8px}h1{font-size:24px;font-weight:700}header p{color:var(--muted);margin:4px 0 18px}button,summary{cursor:pointer}button,summary,input{border:1px solid var(--line);background:var(--panel);color:var(--text);border-radius:5px;padding:5px 8px}details{position:relative}.choices{position:absolute;z-index:5;right:0;background:var(--panel);border:1px solid var(--line);padding:12px;min-width:210px;display:grid;gap:8px}.grid{display:flex;flex-wrap:wrap;align-items:flex-start;gap:14px}.window{position:relative;display:flex;flex-direction:column;min-width:250px;min-height:180px;max-width:100%;border:1px solid var(--line);border-radius:8px;overflow:hidden;background:var(--panel)}.bar{padding:10px 12px;border-bottom:1px solid var(--line)}.bar strong{flex:1;min-width:0}.move-handle{cursor:grab;touch-action:none;user-select:none;padding:3px 6px}.move-handle:active{cursor:grabbing}.resize-handle{position:absolute;right:0;bottom:0;cursor:nwse-resize;touch-action:none;user-select:none;border:0;padding:2px 5px;background:var(--panel);color:var(--muted)}.dot{display:inline-block;width:8px;height:8px;border-radius:50%;background:var(--accent);margin-right:8px}.dot.paused{background:#e9b75c}.dot.unhealthy{background:#ef6b73}.actions{display:flex;gap:4px}.controls{justify-content:flex-start;flex-wrap:wrap;padding:7px;border-bottom:1px solid var(--line)}.tabs{display:flex;align-items:center;gap:4px;padding:5px 8px;border-bottom:1px solid var(--line);overflow-x:auto;flex-shrink:0}.tabs button{font-size:11px;padding:2px 8px;white-space:nowrap}.tabs button.active{border-color:var(--accent);color:var(--accent);font-weight:600}.controls input[type=search]{min-width:70px;flex:1}.controls input[type=number]{width:65px}.controls label{color:var(--muted);font-size:11px}.actions button.restart:disabled{opacity:.5;cursor:not-allowed}.notice{color:var(--muted);padding:4px 10px;font-size:11px}.log{overflow:auto;flex:1;padding:10px;font:12px/1.5 ui-monospace,monospace;white-space:pre-wrap;overflow-wrap:anywhere}pre{white-space:pre-wrap;overflow-wrap:anywhere;margin:0}mark{background:#806a21;color:white}mark.current{background:#f9c84c;color:#111}.filter-dialog{position:fixed;z-index:100;width:320px;min-width:260px;min-height:210px;max-width:95vw;max-height:95vh;overflow:auto;resize:both;background:var(--panel);border:1px solid var(--line);box-shadow:0 14px 40px #0006;border-radius:8px;padding:12px}.dialog-head{cursor:move;border-bottom:1px solid var(--line);padding-bottom:8px}.filter-dialog label{display:grid;gap:4px;margin-top:10px}.filter-dialog p{color:var(--muted);font-size:11px;margin:10px 0}
</style>
