const $=id=>document.getElementById(id)
const screen=document.querySelector('canvas'), ctx=screen.getContext('2d',{willReadFrequently:true}), pen=$('overlay').getContext('2d')
const full=[0,0,960,540]
let frame, worker, jpeg=false, run, proposal, timer, region=full, tool='', drag, caps, polling=false, cropBlocked=false
function log(text,kind='') {
  const p=document.createElement('p');p.className=kind;p.textContent=text
  $('feed').append(p);p.scrollIntoView({block:'nearest'})
}
async function api(path,body,signal){
  const res=await fetch('/api/'+path,body?{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body),signal,keepalive:path==='stop'}:{signal})
  if(res.status===401){if(!$('login').open)$('login').showModal();throw Error('需要重新配对')}
  if(!res.ok)throw Error(await res.text()||'请求失败')
  return res.json()
}
function present(image,id,epoch,fmt){
  if((caps.review||caps.rehearse)&&frame&&frame.epoch!==epoch)clearPreview()
  if(run?.base&&run.base.epoch!==epoch)stop('视频源已变化，已取消')
  const width=image.displayWidth||image.width,height=image.displayHeight||image.height
  if(width*9!==height*16||width>1920||height>1080){image.close();$('state').textContent='尺寸不支持';return}
  if(screen.width!==width||screen.height!==height){screen.width=width;screen.height=height}
  ctx.drawImage(image,0,0,width,height);image.close()
  if(!frame||frame.epoch!==epoch)showQuality(caps)
  frame={id,epoch,at:performance.now()};$('stream').textContent=`${fmt}  /  ${width} × ${height}  /  #${id}  /  E${epoch}`
  if($('state').textContent!=='● 在线')$('state').textContent='● 在线'
}
const qualityLabels={eco:'省流 · 720p / 10 fps / 1.8 Mbps',balanced:'均衡 · 1080p / 15 fps / 3.5 Mbps',high:'高清 · 1080p / 30 fps / 6 Mbps'}
function showQuality(info){
  $('encoding').hidden=!info.quality
  if(!info.quality)return
  $('quality').replaceChildren(...info.qualities.map(id=>new Option(qualityLabels[id],id,false,id===info.quality)))
  $('qualityNote').textContent='当前：'+qualityLabels[info.quality]+'。切换会影响所有观看者并中断当前问答。'
  $('applyQuality').disabled=false
}
$('encoding').onsubmit=async e=>{
  e.preventDefault()
  if(!current()||$('applyQuality').disabled)return
  const epoch=frame.epoch
  $('applyQuality').disabled=true
  try{
    const changed=await api('quality',{quality:$('quality').value,epoch},AbortSignal.timeout(2500))
    if(frame?.epoch!==epoch)return
    if(!changed)return showQuality(caps)
    $('qualityNote').textContent='正在切换，等待新关键帧…'
    if(run)stop('切换画质，已取消问答')
  }catch(err){
    if(frame?.epoch===epoch){$('qualityNote').textContent=err.message;$('applyQuality').disabled=false}
  }
}
function clearPreview(){
  if(run)stop('视频中断，已取消')
  if(caps?.review||caps?.rehearse){region=full;cropBlocked=true;select('');notice()}
  frame=null;ctx.clearRect(0,0,screen.width,screen.height);$('encoding').hidden=true
  $('stream').textContent='等待视频'
  $('state').textContent='信号暂停'
}
let retry,firstFrame,waiting,backoff=100
function cancelVideo(){
  waiting?.abort();waiting=null
  worker?.terminate();worker=null
  clearTimeout(firstFrame);clearTimeout(retry)
}
function retryVideo(unsupported=false,immediate=false){
  cancelVideo()
  if(caps.source==='simulator')return fallback()
  clearPreview()
  if(document.hidden)return
  if(unsupported){$('state').textContent='浏览器不支持 H.264 解码';return}
  retry=setTimeout(async()=>{
    const request=waiting=new AbortController()
    const timeout=setTimeout(()=>request.abort(),6000)
    try{
      const now=await api(caps.source==='venc'?'caps?wait=1':'caps',null,request.signal)
      if(waiting!==request||document.hidden)return
      if(now.source!==caps.source)return location.reload()
      if(!now.live||!now.codec)return retryVideo(false,caps.source==='venc'&&!now.live)
      startVideo(now)
    }catch{if(waiting===request&&!$('login').open)retryVideo()}
    finally{clearTimeout(timeout);if(waiting===request)waiting=null}
  },immediate?0:backoff)
  if(!immediate)backoff=Math.min(backoff*2,2000)
}
function startVideo(info){
  if(document.hidden)return
  caps=info
  if(!window.Worker)return retryVideo(true)
  if(!info.codec)return retryVideo(false,true)
  const active=worker=new Worker('/decoder.js')
  active.onerror=()=>{if(worker===active)retryVideo()}
  active.onmessage=({data:d})=>{
    if(active!==worker||document.hidden){d.frame?.close();return}
    if(d.fallback)return retryVideo(d.unsupported)
    clearTimeout(firstFrame);backoff=100
    present(d.frame,d.id,d.epoch,'H.264')
  }
  active.postMessage({codec:info.codec,expectedEpoch:info.epoch})
  firstFrame=setTimeout(()=>{if(worker===active)retryVideo()},3500)
}
async function fallback(){
  worker?.terminate();worker=null;jpeg=true
  if(polling)return
  polling=true
  while(!document.hidden && jpeg){
    try{
      const res=await fetch('/api/snapshot?after='+(frame?.id||0),{signal:AbortSignal.timeout(2000)})
      if(res.status===401)return location.reload()
      if(res.status===200){
        const image=await createImageBitmap(await res.blob())
        if(document.hidden)image.close()
        else present(image,+res.headers.get('X-Frame'),+res.headers.get('X-Epoch'),'JPEG')
      }
    }catch{ $('state').textContent='等待重连' }
    await new Promise(r=>setTimeout(r,240))
  }
  polling=false
}
function stats(c){$('stats').textContent=`测试计数 ${c.clicks}　/　上次命中 ${c.active||'—'}`}
async function init(){
  caps=await api('caps');stats(caps)
  if(caps.macTrial){
    const {mount}=await import('./mac.js')
    return mount({$,api,log,screen,ctx,caps})
  }
  if(caps.source!=='simulator'){
    screen.setAttribute('aria-label','外部只读视频')
    clearPreview()
    document.querySelector('.badge').textContent='外部输入 · 只读'
    $('feed').replaceChildren('外部视频预览。没有执行权限，不会上传画面。')
    $('stats').textContent='本地媒体适配器 / '+caps.source
    $('manual').hidden=true
    if(caps.rehearse){
      document.querySelector('.badge').textContent='外部输入 · 演练'
      $('feed').replaceChildren('只演练，不操作电脑。选「手动标点」后点画面，或输入“点击中心”。核对红圈后确认。')
      $('manual').hidden=false
      $('multi').closest('label').hidden=true
      $('mode').options[0].textContent='本地标点'
      $('mode').hidden=$('crop').hidden=$('reset').hidden=!caps.model
      $('approve').textContent='确认演练'
      document.querySelector('footer span:last-child').textContent='单步演练 · 不发送键鼠'
      notice()
    }else if(caps.review){
      $('feed').replaceChildren('只读问答。框选要分析的区域，输入问题，再核对冻结的截图。不会发送键鼠操作。')
      $('multi').closest('label').hidden=$('mode').hidden=true
      $('task').placeholder='例如：哪个按钮被高亮？'
      $('send').textContent='预览截图'
      $('stop').textContent='■　停止问答'
      document.querySelector('footer span:last-child').textContent='单帧问答 · 每张单独确认'
      cropBlocked=true;notice()
    }else for(const id of ['crop','reset','chat','notice','stop'])$(id).hidden=true
  }
  if(caps.model)$('mode').add(new Option(caps.model,'cloud'))
  if(caps.source==='jpeg'||caps.source==='simulator'&&new URLSearchParams(location.search).has('jpeg'))return fallback()
  startVideo(caps)
}
$('auth').onsubmit=async e=>{
  e.preventDefault();try{await api('login',{code:$('code').value});$('code').value='';location.reload()}catch{$('problem').textContent='配对失败，请稍后重试'}
}
function current(){return !document.hidden && frame && performance.now()-frame.at<600}
setInterval(()=>{if(frame&&!current()){
  if(run)stop('画面中断，已暂停')
  if(jpeg)clearPreview();else retryVideo()
}},150)
function draw(area=region){
  pen.clearRect(...full)
  if(area!==full){pen.fillStyle='#050a13aa';pen.fillRect(...full);pen.clearRect(...area);pen.strokeStyle='#12dfa0';pen.lineWidth=3;pen.strokeRect(...area)}
  if(proposal){const {x,y}=proposal;pen.beginPath();pen.arc(x,y,26,0,Math.PI*2);pen.strokeStyle='#ff5a2e';pen.lineWidth=5;pen.stroke();pen.fillStyle='#ff5a2e';pen.fillRect(x-4,y-4,8,8)}
}
function select(t){tool=t;drag=null;draw();for(const id of ['manual','crop'])$(id).setAttribute('aria-pressed',id===tool)}
for(const id of ['manual','crop'])$(id).onclick=()=>{if(!run)select(tool===id?'':id)}
$('reset').onclick=()=>{if(!run&&(!(caps?.review||caps?.rehearse)||current())){region=full;cropBlocked=false;select('');notice()}}
function point(e){const r=$('overlay').getBoundingClientRect();return [Math.floor((e.clientX-r.left)*960/r.width),Math.floor((e.clientY-r.top)*540/r.height)]}
$('overlay').onpointerdown=e=>{
  if(run||!tool||drag||!e.isPrimary||e.button!==0||(caps?.review||caps?.rehearse)&&!current())return
  drag={id:e.pointerId,start:point(e)};$('overlay').setPointerCapture(e.pointerId)
  if(tool==='crop'){cropBlocked=true;notice()}
}
function selection(e){
  const [x,y]=point(e),[a,b]=drag.start
  const l=Math.max(0,Math.min(a,x)),t=Math.max(0,Math.min(b,y))
  return [l,t,Math.min(960,Math.max(a,x))-l,Math.min(540,Math.max(b,y))-t]
}
$('overlay').onpointermove=e=>{if(drag?.id===e.pointerId&&tool==='crop')draw(selection(e))}
$('overlay').onpointerup=e=>{
  if(drag?.id!==e.pointerId||run)return
  if(tool==='manual')begin('手动标点',point(e))
  else {
    const next=selection(e)
    if(next[2]>=32&&next[3]>=32){region=next;cropBlocked=false}
    else log('选区过小，云端发送已暂停。请重新框选或明确选择全画面。','error')
  }
  select('');notice()
}
$('overlay').onpointercancel=$('overlay').onlostpointercapture=e=>{if(drag?.id===e.pointerId){select('');notice()}}
function notice(){
  if(caps?.rehearse){
    const cloud=$('mode').value==='cloud'
    $('task').placeholder=cloud?'例如：定位绿色按钮':'点击中心 或 点击 480,270'
    $('send').textContent=cloud?'预览截图':'预览标点'
    if(!cloud){$('notice').textContent='逻辑坐标 960 × 540。本地演练，不上传、不发送键鼠。';return}
  }
  if(caps?.review||caps?.rehearse){
    $('notice').textContent=cropBlocked?'请先框选，或选择全画面。预览时不会上传。':`预览 ${region[2]} × ${region[3]}，确认后才发送给 ${caps.destination}`+(caps.rehearse?'。本次服务限一张。':'')
    return
  }
  const multi=$('multi').checked
  $('task').placeholder=multi?'例如：依次点击 2、8、5':'例如：点击数字 7'
  if(cropBlocked&&$('mode').value==='cloud'){
    $('notice').textContent='暂停上传，请重新框选至少 32 × 32 像素或选择全画面'
    return
  }
  $('notice').textContent=$('mode').value==='cloud'?`上传亮区 ${region[2]} × ${region[3]} 至配置的模型${multi?'，每步确认后再上传新图，最多 6 张':'，仅 1 张'}`:'本地模式不上传图片'
}
$('multi').onchange=notice
$('mode').onchange=notice
function stop(msg,all=false){
  const old=run;run=null;proposal=null;clearInterval(timer);old?.abort.abort();clearTimeout(old?.expiry)
  if(caps?.review||caps?.rehearse){
    $('review').hidden=true;$('still').removeAttribute('src');$('question').textContent='';$('upload').disabled=true
    if(old)old.image=null
    $('discard').textContent='取消'
    $('manual').disabled=$('crop').disabled=$('reset').disabled=false
    $('notice').hidden=false;notice()
  }
  $('mode').disabled=$('multi').disabled=$('task').disabled=false
  if(all||old?.lease)api('stop',{lease:all?'':old.lease}).catch(()=>log('未收到停止回执，等待租约失效','error'))
  $('status').textContent='只读';$('pending').hidden=true;$('chat').hidden=false;$('send').disabled=false;draw();if(msg)log(msg)
  if(old&&caps?.rehearse&&!document.hidden)$('task').focus({preventScroll:true})
}
$('stop').onclick=()=>stop('已请求紧急停止',true);$('cancel').onclick=()=>stop('已取消')
document.addEventListener('visibilitychange',()=>{
  if(!caps||caps.macTrial)return
  if(document.hidden){
    if(drag){select('');notice()}
    if(run)stop('已暂停')
    cancelVideo();clearPreview()
  }else if(jpeg||caps.source==='jpeg')fallback()
  else if(caps.source==='simulator')startVideo(caps)
  else retryVideo()
})
window.addEventListener('pagehide',()=>{if(run)stop()})
function pixels(){
  const data=ctx.getImageData(0,0,screen.width,screen.height).data
  // Only the synthetic source has a ticking marker in its header.
  if(caps.source==='simulator')for(let y=16;y<48;y++)data.fill(0,(y*960+700)*4,(y*960+784)*4)
  return data
}
function changed(before){
  if(caps.rehearse){
    // Compare the target patch, not a ticking clock elsewhere on the desktop.
    const {x,y}=run.target, scale=screen.width/960
    const l=Math.max(0,Math.floor((x-24)*scale)),t=Math.max(0,Math.floor((y-24)*scale))
    const w=Math.min(screen.width-l,Math.ceil(48*scale)),h=Math.min(screen.height-t,Math.ceil(48*scale))
    const patch=ctx.getImageData(l,t,w,h).data
    let count=0
    for(let j=0;j<h;j++)for(let i=0;i<w;i++){
      const a=4*(j*w+i),b=4*((t+j)*screen.width+l+i)
      if(Math.max(Math.abs(patch[a]-before[b]),Math.abs(patch[a+1]-before[b+1]),Math.abs(patch[a+2]-before[b+2]))>28&&++count>45)return true
    }
    return false
  }
  const now=pixels();let n=0;for(let i=0;i<now.length;i+=4)if(Math.abs(now[i+1]-before[i+1])>28 && ++n>45)return true;return false
}
function snapshot(){
  const [x,y,w,h]=region,c=document.createElement('canvas'),scale=screen.width/960
  c.width=w;c.height=h
  c.getContext('2d').drawImage(screen,x*scale,y*scale,w*scale,h*scale,0,0,w,h)
  return c.toDataURL('image/jpeg',.88)
}
async function begin(task,manual){
  if(run||!task||!caps)return
  if(caps.rehearse){
    if(!manual&&$('mode').value==='cloud')return previewQuestion(task)
    if(!current()||!manual&&drag)return log('请等待稳定画面','error')
    if(!manual){
      const xy=task.match(/^(?:点击|标点)?\s*(\d{1,3})\s*[,，]\s*(\d{1,3})$/)
      manual=task==='点击中心'?[480,270]:xy?.slice(1).map(Number)
    }
    if(!manual||manual[0]<0||manual[0]>=960||manual[1]<0||manual[1]>=540)return log('请输入“点击中心”或“点击 480,270”，范围为 0–959、0–539。','error')
    return manualRehearsal(task,manual)
  }
  if(caps.review)return previewQuestion(task)
  if(caps.source!=='simulator')return
  if(!manual&&$('mode').value==='cloud'&&(tool==='crop'||cropBlocked))return log('请先完成框选或选择全画面','error')
  if(!current()||drag&&!manual)return log('等待稳定画面','error')
  const session=run={abort:new AbortController(),task,manual,steps:0,cloud:!manual&&$('mode').value==='cloud',multi:!manual&&$('multi').checked}
  $('mode').disabled=$('multi').disabled=$('task').disabled=true
  select('');log(task,'user');$('send').disabled=true;$('status').textContent='观察中'
  try {
    const lease=await api('lease',{multi:session.multi,cloud:session.cloud},AbortSignal.timeout(2500))
    if(run!==session){await api('stop',{lease});return}
    session.lease=lease
    heartbeat(session)
    await observe(session)
  }catch(e){if(run===session)stop(e.message)}
}
function heartbeat(session){
  timer=setInterval(()=>api('heartbeat',{lease:session.lease},AbortSignal.timeout(1600)).catch(()=>{if(run===session)stop('会话已失效')}),900)
}
async function previewQuestion(task){
  if(!current()||drag||tool==='crop'||cropBlocked)return log('等待稳定画面，先框选区域或选择全画面。','error')
  const session=run={abort:new AbortController(),task,base:frame,left:region[0],top:region[1],expires:performance.now()+28000}
  try{
    if(caps.rehearse){session.original=pixels();$('manual').disabled=true;select('')}
    session.image=snapshot()
    if(!session.image.startsWith('data:image/jpeg;base64,')||session.image.length>600000)throw Error('截图过大或编码失败，请缩小选区')
    $('chat').hidden=$('notice').hidden=true;$('review').hidden=false
    $('crop').disabled=$('reset').disabled=$('upload').disabled=true
    $('status').textContent='等待确认';$('reviewTitle').textContent=`冻结帧 #${frame.id} · ${region[2]} × ${region[3]}`
    $('question').textContent=task;$('recipient').textContent=`接收方：${caps.destination} / ${caps.model}。请先核对是否包含敏感内容。`
    $('still').src=session.image
    session.expiry=setTimeout(()=>{if(run===session)stop('截图已过期，请重新预览')},28000)
    const lease=await api('lease',{cloud:true,frame:frame.id,epoch:frame.epoch},AbortSignal.timeout(2500))
    if(run!==session){await api('stop',{lease});return}
    session.lease=lease;heartbeat(session)
    await $('still').decode()
    if(run===session)$('upload').disabled=false
  }catch(e){if(run===session)stop(e.message)}
}
$('discard').onclick=()=>stop('已取消问答')
$('upload').onclick=async()=>{
  const session=run
  if(!(caps?.review||caps?.rehearse)||!session?.image||!session.lease||session.sent||$('upload').disabled)return
  const {task,image,lease,base,left,top}=session
  if(!current()||frame.epoch!==base.epoch||performance.now()>=session.expires||$('still').src!==image)return stop('截图已失效，请重新预览')
  session.sent=true;clearTimeout(session.expiry);$('upload').disabled=true;$('status').textContent='分析中'
  $('recipient').textContent=`已请求发送给 ${caps.destination}。停止等待无法撤回已发送的图片。`
  $('discard').textContent='停止等待'
  try{
    const answer=await api('decide',{task,image,lease,frame:base.id,left,top},deadline(session,45000))
    if(run!==session)return
    if(caps.rehearse&&answer.type==='click'){
      const {x,y}=answer
      if(!Number.isInteger(x)||!Number.isInteger(y)||x<0||y<0||x>=region[2]||y>=region[3])return stop('模型目标超出选区')
      log(task,'user')
      return showRehearsal(session,answer.pending,left+x,top+y,answer.note)
    }
    if(!current()||frame.epoch!==base.epoch||!['finish','ask'].includes(answer.type))return stop('无法确认结果，请重新预览')
    log(task,'user');stop(`截图 #${base.id} · ${answer.note}`)
  }catch(e){if(run===session)stop(e.message)}
}
async function manualRehearsal(task,[x,y]){
  const session=run={abort:new AbortController(),base:frame,original:pixels()}
  const {id:based,epoch}=session.base
  $('send').disabled=$('mode').disabled=$('task').disabled=$('manual').disabled=true
  region=full;cropBlocked=true;select('');log(task,'user')
  try{
    const lease=await api('lease',{frame:based,epoch},AbortSignal.timeout(2500))
    if(run!==session){await api('stop',{lease});return}
    session.lease=lease;heartbeat(session)
    const pending=await api('prepare',{lease,based,epoch,x,y},deadline(session,2500))
    if(run===session)showRehearsal(session,pending,x,y,'请检查红圈位置')
  }catch(e){if(run===session)stop(e.message)}
}
function showRehearsal(session,p,x,y,note){
  if(!p?.id||p.seq!==1||p.x!==x||p.y!==y||p.based!==session.base.id||p.epoch!==session.base.epoch)return stop('候选动作不一致')
  session.target={x,y}
  if(!current()||frame.epoch!==p.epoch||changed(session.original))return stop('目标已变化，请重新观察')
  $('review').hidden=$('chat').hidden=$('notice').hidden=true
  $('still').removeAttribute('src');session.image=null
  $('candidate').textContent=`演练左键 (${x}, ${y}) · 不发送键鼠`
  $('status').textContent='等待审批';$('pending').hidden=$('approve').disabled=false
  proposal={...p,expires:performance.now()+30000};draw();log(note)
  $('cancel').focus()
  session.expiry=setTimeout(()=>{if(run===session&&proposal)stop('建议已过期')},30000)
}
async function observe(session){
  const {manual,cloud,task,lease,steps,multi}=session
  try{
    if(run!==session)return
    $('pending').hidden=true
    $('status').textContent='观察中'
    if(cloud&&steps){
      await new Promise(r=>setTimeout(r,1100))
      if(run!==session)return
    }
    if(!current())throw Error('帧已过期')
    session.base=frame;session.original=pixels()
    let answer
    if(manual)answer={type:'click',x:manual[0]-region[0],y:manual[1]-region[1],note:'手动选择'}
    else if(cloud) {
      $('status').textContent='模型分析中'
      answer=await api('decide',{task,image:snapshot(),lease,frame:frame.id,left:region[0],top:region[1]},deadline(session,45000))
    }else{
      const digits=task.match(/^(?:请)?(?:依次)?(?:点击|选择|按下)?\s*(?:数字|按钮)?\s*([1-9](?:\s*[,，、]\s*[1-9]){0,4})$/)?.[1].match(/[1-9]/g)
      if(!digits||!multi&&digits.length>1)throw Error('单步示例：点击数字 7。多步请勾选多步任务，例如：依次点击 2、8、5。')
      const n=digits[steps]
      if(!n)return stop(`已验证全部 ${steps} 步。`)
      answer={type:'click',x:390+(n-1)%3*211-region[0],y:160+Math.floor((n-1)/3)*140-region[1],note:`选择 ${n}`}
    }
    if(run!==session)return
    if(!current()||changed(session.original)||session.base.epoch!==frame.epoch)throw Error('目标已变化，请重试')
    if(answer.type!=='click')return stop((answer.type==='ask'?'需要确认：':'模型报告完成：')+answer.note)
    if(steps>=5)return stop('已到 5 步上限，请核对结果')
    const {x,y}=answer
    if(!Number.isInteger(x)||!Number.isInteger(y)||x<0||y<0||x>=region[2]||y>=region[3])throw Error('超出选区')
    const target={x:x+region[0],y:y+region[1],based:session.base.id,epoch:session.base.epoch}
    const pending=cloud?answer.pending:await api('prepare',{lease,...target},deadline(session,2500))
    if(run!==session)return
    if(!pending?.id||pending.seq!==steps+1||pending.x!==target.x||pending.y!==target.y||pending.based!==target.based||pending.epoch!==target.epoch)throw Error('候选动作不一致')
    if(!current()||changed(session.original)||frame.epoch!==pending.epoch)throw Error('目标已变化，请重试')
    proposal={...pending,expires:performance.now()+30000};draw()
    $('status').textContent=multi?`第 ${steps+1} 步 · 等待审批`:'等待审批';$('pending').hidden=false;$('chat').hidden=true;$('approve').disabled=false
    $('candidate').textContent=`左键 · (${proposal.x}, ${proposal.y})`
    log(answer.note);session.expiry=setTimeout(()=>{if(run===session&&proposal)stop('建议已过期')},30000)
  }catch(e){if(run===session)stop(e.message)}
}
$('chat').onsubmit=e=>{e.preventDefault();begin($('task').value.trim())}
function deadline(session,ms){
  const signal=session.abort.signal
  return AbortSignal.any?AbortSignal.any([signal,AbortSignal.timeout(ms)]):signal
}
async function commitOnce(session,action){
  const identity={lease:session.lease,id:action.id}
  const signal=session.abort.signal
  try{
    return await api('action',{...identity,checked:frame.id},deadline(session,2000))
  }catch(e){
    if(signal.aborted||!(e instanceof TypeError||e.name==='TimeoutError'||e.name==='SyntaxError'))throw e
    // A lost response is ambiguous. Never replay the click.
    log('回执中断，正在查询原动作。')
    return api('receipt',identity,deadline(session,1500))
  }
}
$('approve').onclick=async()=>{
  const session=run,action=proposal
  if(!session||!action)return
  $('approve').disabled=true
  if(performance.now()>action.expires||!current()||changed(session.original)||frame.epoch!==session.base.epoch)return stop('画面或建议已失效')
  clearTimeout(session.expiry);proposal=null;draw();$('status').textContent='复核新帧'
  try{
    const after=Math.max(frame.id,action.issuedAtFrame)
    for(let i=0;i<40&&run===session&&current()&&frame.id<=after;i++)await new Promise(r=>setTimeout(r,25))
    if(run!==session)return
    if(!current()||frame.id<=after||frame.epoch!==action.epoch||performance.now()>action.expires||changed(session.original))return stop('画面或建议已失效')
    $('status').textContent='验证结果'
    const sent=await commitOnce(session,action)
    if(run!==session)return
    if(caps.rehearse&&sent.dry?.reports!==3)return stop('演练回执异常')
    for(let i=0;i<25 && run===session;i++){
      if(current()&&frame.id>sent.after && frame.epoch===session.base.epoch){
        if(caps.rehearse){
          const d=sent.dry
          return stop(`演练完成：复核 #${sent.checked} → 新帧 #${frame.id}。模拟坐标 (${d.x}, ${d.y})，移动、按下、释放共 ${d.reports} 帧 / ${d.bytes} 字节。未发送键鼠。`)
        }
        const n=sent.active-1
        const [r,g]=ctx.getImageData(330+n%3*211,160+Math.floor(n/3)*140,1,1).data
        if(r<80&&g>80){
          stats(sent);session.steps++
          log(`已验证：按钮 ${sent.active}，累计 ${sent.clicks} 次。`)
          if(!session.multi)return stop()
          return observe(session)
        }
      }
      await new Promise(r=>setTimeout(r,100))
    }
    if(run===session)stop('未能验证新画面，请人工核对，不会重试')
  }catch(e){if(run===session)stop(`未确认：${e.message}，请核对后再操作`)}
}
init().catch(e=>log(e.message,'error'))
