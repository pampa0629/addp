import { identity } from './monitoring-targets.fixture'
const executionID = '10000000-0000-4000-8000-000000000001'
export function task(id=7) { return { id, name: `Orders CDC ${id}`, task_type:'sync', status:'running', desired_state:'running', last_execution_id: executionID, config:{runtime:{boundary:'continuous'},load:{change_detection:{type:'cdc'}},source:{locator:`addp://engine/2/path/public/orders_${id}?type=table`},target:{parent_locator:'addp://engine/3/path/sales?type=schema',name:`orders_copy_${id}`}},capture:{generation:1,status:'running',buffer_observation:null,source_type:'postgresql',postgresql_observation:null,delay_observation:null,connector_status:'RUNNING',source_status:'ONLINE',last_observed_at:'2026-11-12T02:00:00Z'} } }
export async function cdcTaskBackend(page,{locale='zh-cn',permissions=['transfer.task.read','monitor.execution.read'],alerts=[],rules=[],targets=[]}={}) {
 let mode='',held=null,release,historyFaultStart
 const calls=[]
 await page.addInitScript(lang=>localStorage.setItem('addp-lang',lang),locale)
 await page.route('**/module-health/**',r=>r.fulfill({json:{status:'ready'}}))
 await page.route('**/api/v1/**',async route=>{
  const url=new URL(route.request().url()),path=url.pathname
  let body,status=200
  if(path.endsWith('/system/refresh'))body={access_token:'fixture-token',expires_in:3600}
  else if(path.endsWith('/system/users/me'))body={id:9,username:'fixture-user'}
  else if(path.endsWith('/system/auth/context'))body=identity(permissions,{type:'tenant',tenant_id:'1',tenant_membership_id:'1'})
  else {
   calls.push({path,params:Object.fromEntries(url.searchParams),method:route.request().method(),body:route.request().postDataJSON()})
   if(mode==='denied'){status=403;body={error_code:'permission_denied'}}
   else if(path.endsWith('/monitor/alert-rule-targets')) body=targets
   else if(path.endsWith('/monitor/alert-rules')) {if(route.request().method()==='POST'){body={...route.request().postDataJSON(),id:1};rules.push(body);status=201}else body=rules}
   else if(path.endsWith('/monitor/webhook-destinations') || path.endsWith('/monitor/email-destinations')) body=[]
   else if(path.endsWith('/monitor/alerts')) body={data:alerts,total:alerts.length,page:1,page_size:20}
   else if(path.endsWith('/transfer/task-definitions')) body={items:mode==='empty'?[]:[task(7),task(8)],total:mode==='empty'?0:2,page:Number(url.searchParams.get('page')),page_size:20}
   else if(path.endsWith('/cdc-metric-history')) {
    if(mode==='history-failed'){status=503;body={error_code:'cdc_metric_history_unavailable'}}
    else if(mode==='history-denied'){status=403;body={error_code:'permission_denied'}}
    else {
     const start=Date.parse(url.searchParams.get('start')),end=Date.parse(url.searchParams.get('end')),step=Math.ceil((end-start)/60000/1000)*60
     const points=Array.from({length:Math.ceil((end-start)/1000/step)},(_,i)=>({timestamp:new Date(start+i*step*1000).toISOString(),recorded_at:null,consumption_state:'',buffer_observation:null,postgresql_observation:null,delay_observation:null}))
     if(mode==='history-values'||mode==='history-large') {
      const at=new Date(start+5000).toISOString(),expires=new Date(start+35000).toISOString()
      Object.assign(points[0],{recorded_at:at,consumption_state:'paused',buffer_observation:{status:'available',sampled_at:at,expires_at:expires,earliest_offset:'0',latest_offset:mode==='history-large'?'9007199254740993':'10',committed_offset:'0',lag_offsets:mode==='history-large'?'9007199254740993':'10',recovery_state:'available'}})
     }
     if(mode==='history-fault') {
      // A refresh can move the window by a minute. Keep the recorded events at their original times.
      historyFaultStart ??= start
      for (const [minute, lag] of [[5,'300'],[6,null],[7,'0']]) {
       const timestamp=historyFaultStart+minute*60000
       const index=(timestamp-start)/(step*1000)
       if(!points[index])continue
       const at=new Date(timestamp+5000).toISOString(),expires=new Date(timestamp+35000).toISOString()
       Object.assign(points[index],{recorded_at:at,consumption_state:'running',buffer_observation:lag===null?null:{status:'available',sampled_at:at,expires_at:expires,earliest_offset:'0',latest_offset:lag,committed_offset:'0',lag_offsets:lag,recovery_state:'available'}})
      }
     }
     body={task_id:Number(path.split('/').at(-2)),generation:Number(url.searchParams.get('generation')),start:new Date(start).toISOString(),end:new Date(end).toISOString(),queried_at:new Date().toISOString(),step_seconds:step,points}
    }
   }
   else if(path.includes('/transfer/task-definitions/')){body=task(Number(path.split('/').at(-1)));if(mode.startsWith('source-')){
 const at=new Date().toISOString(),expires=new Date(Date.now()+30000).toISOString()
 const status=({'source-missing':'missing','source-identity':'identity_mismatch','source-failed':'unavailable'})[mode]||'available'
 const risk=['source-extended','source-unreserved','source-lost'].includes(mode)?mode.slice(7):'reserved'
 body.capture.postgresql_observation={status,sampled_at:at,expires_at:expires,slot_active:status==='available'?true:null,wal_status:status==='available'?risk:null,retained_wal_bytes:status==='available'?(body.id===7?'1073741824':'2147483648'):null,unacknowledged_wal_bytes:status==='available'?'1024':null,safe_wal_size_bytes:null,wal_keep_unlimited:status==='available'?true:null,risk_state:status==='available'?risk:'unknown'}
 body.capture.delay_observation={status:mode==='source-delay-failed'?'unavailable':'available',sampled_at:at,expires_at:expires,connected:mode==='source-delay-failed'?null:true,delay_seconds:mode==='source-delay-failed'?null:mode==='source-negative'?-.002:.125}
 };if(mode.startsWith('buffer-')){const sampled=new Date().toISOString();body.desired_state='paused';body.status='paused';body.capture.buffer_observation={status:mode==='buffer-failed'?'unavailable':'available',sampled_at:sampled,expires_at:new Date(Date.now()+30000).toISOString(),earliest_offset:mode==='buffer-failed'?null:mode==='buffer-lost'?'11':'0',latest_offset:mode==='buffer-failed'?null:mode==='buffer-growth'?'110':'10',committed_offset:mode==='buffer-failed'?null:'10',lag_offsets:mode==='buffer-failed'?null:mode==='buffer-growth'?'100':'0',recovery_state:mode==='buffer-failed'?'unknown':mode==='buffer-lost'?'lost':'available'};if(mode==='buffer-lost'){body.capture.buffer_observation.latest_offset='110';body.capture.buffer_observation.lag_offsets='100'}};if(mode==='not-started'){delete body.capture;delete body.last_execution_id;body.status='idle';body.desired_state='stopped'}}
   else if(mode==='execution-denied' && path.includes('/monitor/executions/')){status=403;body={error_code:'permission_denied'}}
   else if(path.includes('/monitor/executions/by-execution-id/'))body={execution_id:executionID,module:'transfer',task_type:'sync',source_task_id:mode==='foreign'?'8':'7',execution_boundary:'continuous',status:'running',metadata:{continuous:{capture:{generation:1},partitions:{0:{type:'kafka_offset',version:'v1',values:{next_offset:'9'}}},diagnostics:{sampled_at:'2026-11-12T02:00:00Z',partitions:{0:{next_offset:9,latest_offset:12,lag_records:mode==='missing'?null:3}}}}}}
   else throw new Error(`Unexpected task-chain API ${path}`)
   if(held)await held
  }
  await route.fulfill({status,json:body})
 })
 return {calls,setMode:v=>mode=v,hold:()=>{held=new Promise(done=>release=done)},release:()=>{release?.();held=null}}
}
