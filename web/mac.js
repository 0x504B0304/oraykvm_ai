// Only goals and domain scope come from the form. Every action comes from vision.
export function mount({$,api,log,screen,ctx,caps}){
  const interactive=caps.browserTasks
  const preset=caps.verifyOnly?'仅核验当前浏览器的域名与页面，可按一次 ⌘L 查看地址。':'在 Mac 上打开 Google Chrome，在新标签访问 https://example.com 并验证页面。找不到 Chrome 时改用 Safari。'
  for(const id of ['crop','reset','mode'])$(id).hidden=true
  $('multi').closest('label').hidden=true
  $('task').readOnly=!interactive;$('task').value=interactive?'':preset
  if(interactive){
    $('browserFields').hidden=$('domain').disabled=false
    $('task').removeAttribute('aria-label')
    $('task').placeholder='例如：用可用的浏览器访问指定网站，告诉我页面标题和用途。'
    $('domain').pattern='([a-zA-Z0-9]([a-zA-Z0-9\\-]*[a-zA-Z0-9])?\\.)+[a-zA-Z]{2,}'
    for(const id of ['task','domain']){
      const el=$(id),hint=el.getAttribute('aria-describedby')||''
      function showError(text){
        $(id+'Error').textContent=text
        el.setAttribute('aria-invalid',String(!!text))
        el.setAttribute('aria-describedby',[hint,text?id+'Error':''].filter(Boolean).join(' '))
      }
      el.oninvalid=()=>showError(id==='task'?'请输入 1–400 字的任务。':'请填写英文域名，例如 example.org，或留空。')
      el.oninput=()=>{el.setCustomValidity('');if(el.validity.valid)showError('')}
      showError('')
    }
  }
  $('feed').replaceChildren('画面已连接，可直接点击、输入文字或使用快捷键。视觉助手用于辅助操作。')
  $('notice').textContent=`每次最多发送 11 张截图至 ${caps.destination}。${interactive?'指定域名将启用真实 Mac 键盘。':'允许本次任务的真实键盘输入。'}`
  $('send').textContent='启动实机 Agent';$('send').setAttribute('aria-describedby','notice')
  $('status').textContent='已连接';$('stats').textContent=caps.model
  $('state').textContent='连接中';$('stream').textContent='等待视频'
  document.querySelector('.badge').textContent='Mac KVM · 真实 HID'
  document.querySelector('footer span:last-child').textContent='点击、键盘和 Agent 共用输入控制 · 页面隐藏即释放'
  screen.width=1280;screen.height=720;screen.setAttribute('aria-label','远程 Mac 画面，可操作')
  const detail=document.createElement('canvas')
  detail.width=1280;detail.height=1200
  const enlarged=detail.getContext('2d')
  let stopRun, captures=0, consoleLease='', consoleBeat, inputPaused=false
  let previewBusy=false, previewTimer, previewCount=0
  $('stop').disabled=true
  $('stop').onclick=()=>stopRun?.('紧急停止')
  document.addEventListener('visibilitychange',()=>{if(document.hidden)stopRun?.('页面已隐藏')})
  window.addEventListener('pagehide',()=>{stopRun?.('已退出');releaseConsole();clearInterval(previewTimer)})

  // MacTrial has no continuous VENC producer. Poll complete random-access
  // frames so the monitor stays live without a browser reload.
  async function refreshPreview(){
    if(document.hidden||previewBusy||stopRun)return
    previewBusy=true
    try{
      const res=await fetch('/api/mac/preview',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}',signal:AbortSignal.timeout(12000)})
      if(!res.ok)throw Error(await res.text()||'preview failed')
      const data=await res.arrayBuffer(),codec=res.headers.get('X-Codec')
      if(!codec)throw Error('missing codec')
      let drawn=false
      const decoder=new VideoDecoder({output:f=>{
        try{
          if(!document.hidden&&f.displayWidth===1920&&f.displayHeight===1080){
            ctx.drawImage(f,0,0,1280,720)
            drawn=true
          }
        }finally{f.close()}
      },error:()=>{}})
      try{
        decoder.configure({codec,optimizeForLatency:true})
        decoder.decode(new EncodedVideoChunk({type:'key',timestamp:0,data}))
        await decoder.flush()
      }finally{if(decoder.state!=='closed')decoder.close()}
      if(!drawn)throw Error('no valid frame')
      previewCount++
      $('stream').textContent=`HDMI 1080p · H.264 · live preview #${previewCount}`
      $('state').textContent='● 在线'
    }catch(err){
      if(!document.hidden&&!stopRun){
        $('state').textContent='等待画面'
        $('stream').textContent='retrying preview'
      }
    }finally{previewBusy=false}
  }
  refreshPreview()
  previewTimer=setInterval(refreshPreview,1800)
  function setInputState(paused){
    inputPaused=paused
    const text=paused?'恢复键鼠控制':'释放输入控制'
    $('manual').textContent=text
    $('consoleStop').textContent=text
    $('manual').setAttribute('aria-pressed',String(paused))
    $('status').textContent=paused?'输入已暂停':consoleLease?'已连接 · 可操作':'等待输入控制'
  }
  async function ensureConsole(){
    if(consoleLease||inputPaused||document.hidden)return consoleLease
    try{
      consoleLease=await api('mac/console-start',{},AbortSignal.timeout(5000))
      clearInterval(consoleBeat)
      consoleBeat=setInterval(()=>api('mac/console-heartbeat',{lease:consoleLease},AbortSignal.timeout(1800)).catch(()=>{consoleLease='';clearInterval(consoleBeat);setInputState(false);log('输入控制权已失效，请重新连接。','error')}),900)
      setInputState(false)
      return consoleLease
    }catch(err){log('键鼠控制未连接：'+err.message,'error');return ''}
  }
  async function releaseConsole(){
    clearInterval(consoleBeat);consoleBeat=null
    const lease=consoleLease;consoleLease=''
    if(lease)await fetch('/api/mac/console-stop',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({lease}),keepalive:true}).catch(()=>{})
    setInputState(true)
  }
  async function toggleConsole(){
    if(inputPaused){inputPaused=false;await ensureConsole();return}
    await releaseConsole()
  }
  async function sendManual(body){
    if(stopRun)return
    const lease=await ensureConsole()
    if(!lease)return
    try{
      await api('mac/manual',{lease,...body},AbortSignal.timeout(12000))
      $('status').textContent='已连接 · 可操作'
    }catch(err){log('输入失败：'+err.message,'error')}
  }
  $('manual').onclick=toggleConsole
  $('consoleStop').onclick=toggleConsole
  $('kvmText').onsubmit=e=>{e.preventDefault();const text=$('kvmTextInput').value;if(text)sendManual({action:'text',text}).then(()=>{$('kvmTextInput').value=''})}
  document.querySelectorAll('#kvmControls [data-key]').forEach(button=>button.onclick=()=>sendManual({action:'key',key:button.dataset.key}))
  $('overlay').onpointerup=e=>{
    if(e.button!==0||stopRun||inputPaused)return
    const r=$('overlay').getBoundingClientRect()
    const x=Math.max(0,Math.min(1279,Math.floor((e.clientX-r.left)*1280/r.width)))
    const y=Math.max(0,Math.min(719,Math.floor((e.clientY-r.top)*720/r.height)))
    sendManual({action:'click',x,y})
  }
  document.addEventListener('keydown',e=>{
    if(stopRun||inputPaused||['INPUT','TEXTAREA','SELECT'].includes(document.activeElement?.tagName))return
    const key=e.key.toLowerCase(), map={enter:'enter',escape:'escape',tab:'tab',backspace:'backspace',' ':'space',arrowright:'right',arrowleft:'left',arrowdown:'down',arrowup:'up',pagedown:'page_down',end:'end'}
    if(e.metaKey&&key===' '){e.preventDefault();sendManual({action:'key',key:'cmd_space'});return}
    if(e.metaKey&&key==='l'){e.preventDefault();sendManual({action:'key',key:'cmd_l'});return}
    if(e.metaKey&&key==='t'){e.preventDefault();sendManual({action:'key',key:'cmd_t'});return}
    if(map[key]){e.preventDefault();sendManual({action:'key',key:map[key]})}
  })
  async function preview(){
    $('status').textContent='采集实机预览'
    try{
      const res=await fetch('/api/mac/preview',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}',signal:AbortSignal.timeout(30000)})
      if(!res.ok)throw Error(await res.text()||'预览采集失败')
      const data=await res.arrayBuffer(),codec=res.headers.get('X-Codec')
      if(!codec)throw Error('缺少编码信息')
      const decoder=new VideoDecoder({output:f=>{
        try{
          if(f.displayWidth===1920&&f.displayHeight===1080){
            ctx.drawImage(f,0,0,1280,720)
            $('stream').textContent='HDMI 1080p · H.264 · 可操作'
            $('state').textContent='● 在线'
          }
        }finally{f.close()}
      },error:()=>{}})
      try{decoder.configure({codec});decoder.decode(new EncodedVideoChunk({type:'key',timestamp:0,data}));await decoder.flush()}
      finally{if(decoder.state!=='closed')decoder.close()}
      $('status').textContent=consoleLease?'已连接 · 可操作':'等待输入控制'
      await ensureConsole()
    }catch(err){
      $('status').textContent='预览失败'
      log('实机预览失败：'+err.message,'error')
    }
  }
  preview()
  $('chat').onsubmit=async e=>{
    e.preventDefault();if(stopRun||document.hidden||$('send').disabled)return
    const goal=$('task').value.trim(),domain=$('domain').value.toLowerCase()
    if(!goal){$('task').setCustomValidity('请输入任务。');$('task').reportValidity();return}
    if(!window.VideoDecoder||!AbortSignal.any||!AbortSignal.timeout)return log('请使用支持 WebCodecs 和请求取消的新版 Edge 或 Chrome。','error')
    let lease='',beat,busy=false
  const abort=new AbortController()
  function end(msg,ok=false){
    if(abort.signal.aborted)return
    abort.abort();clearInterval(beat);$('send').disabled=true
    $('status').textContent=ok==='answer'?'已回答':ok==='partial'?'仅内容已验证':ok?'已验证':'已停止';log(msg,ok?'':'error')
    $('state').textContent='最后一帧';$('stop').disabled=true
    if(lease)fetch('/api/mac/stop',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({lease}),keepalive:true}).catch(()=>{})
  }
  const signal=ms=>AbortSignal.any([abort.signal,AbortSignal.timeout(ms)])
  const post=(op,fields={},ms=45000)=>api('mac/'+op,{lease,...fields},signal(ms))
  async function capture(op,nonce=''){
    $('status').textContent=op==='capture'?'采集画面':'复核焦点'
    const res=await fetch('/api/mac/'+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({lease,nonce}),signal:signal(27000)})
    if(!res.ok)throw Error(await res.text())
    const data=await res.arrayBuffer()
    let drawn=false
    const decoder=new VideoDecoder({output:f=>{
      try{
        if(!abort.signal.aborted&&f.displayWidth===1920&&f.displayHeight===1080){
          ctx.drawImage(f,0,0,1280,720)
          enlarged.drawImage(screen,0,0)
          enlarged.drawImage(f,480,0,960,360,0,720,1280,480)
          drawn=true
        }
      }finally{f.close()}
    },error:()=>{}})
    try{
      decoder.configure({codec:res.headers.get('X-Codec')})
      decoder.decode(new EncodedVideoChunk({type:'key',timestamp:0,data}))
      await decoder.flush()
    }finally{if(decoder.state!=='closed')decoder.close()}
    if(!drawn||!res.headers.get('X-Nonce'))throw Error('无有效画面')
    $('stream').textContent=`HDMI 1080p · H.264 · 快照 #${++captures}`
    return res.headers.get('X-Nonce')
  }
  const pixels=()=>ctx.getImageData(0,0,1280,720).data
  function differences(a,b){
    let diff=0,top=0
    for(let i=0;i<a.length;i+=4){
      if(Math.abs(a[i]-b[i])+Math.abs(a[i+1]-b[i+1])+Math.abs(a[i+2]-b[i+2])>108){
        diff++;if(i<1280*100*4)top++
      }
    }
    return {diff,top}
  }
  function changed(a,b,decision){
    const {diff,top}=differences(a,b)
    log(`复核 · 差异像素 ${diff}，顶部 ${top}`)
    // The lake screen saver moves, unlike the address field or Spotlight.
    const waking=decision.scene==='wallpaper'&&decision.action==='wake'
    return diff>(waking?92160:3600)||top>900
  }
    stopRun=end
    await releaseConsole()
    $('send').disabled=$('task').readOnly=$('domain').readOnly=true
    $('stop').disabled=false;$('stop').focus();$('status').textContent='启动中';$('state').textContent='按步采集'
    log(goal+(interactive?` · ${domain||'当前设备'}`:''),'user')
    try{
      lease=await post('start',interactive?{goal,domain}:{});if(abort.signal.aborted)return
      beat=setInterval(async()=>{
        if(busy)return
        busy=true
        try{await post('heartbeat',{},1800)}catch{end('控制权失效')}finally{busy=false}
      },800)
      let priorPage
      for(let i=1;i<=11;i++){
        const nonce=await capture('capture'),before=pixels()
        if(priorPage){
          const {diff,top}=differences(priorPage,before)
          log(`翻页后 · 正文区域差异像素 ${diff-top}`)
          priorPage=null
          if(diff-top<1800)return end('翻页后没有检测到明显内容变化，未继续操作。')
        }
        $('status').textContent=`观察 ${i} / 11`
        const d=await post('decide',{nonce,image:detail.toDataURL('image/jpeg',.9)})
        log(`${i} · ${d.scene} → ${d.action}：${d.note}`)
        if(d.action==='answer')return end('已从当前画面回答，未发送按键。','answer')
        if(d.action==='finish')return end(`模型已从新画面确认 ${domain||'Example Domain'}。`,true)
        if(d.action==='partial')return end('已核对活动标签和正文，最终地址不可见，未通过完整验收。','partial')
        if(d.action==='stop')return end('模型请求人工接管。')
        if(d.action==='wait')continue
        const checked=await capture('verify',d.nonce)
        const verified=pixels()
        if(document.hidden||changed(before,verified,d))return end('画面已变化，未发送本步。')
        if(d.action==='page_down'||d.action==='page_end')priorPage=verified
        $('status').textContent='执行中'
        const ack=await post('apply',{nonce:checked},12000)
        log(`${d.action} · MCU 确认 ${ack} 帧`)
      }
      end('观察次数已用完')
    }catch(err){end(err.name==='TimeoutError'?'请求超时，已停止，不重发。':err.message)}
    finally{
      stopRun=null
      if(interactive){$('send').disabled=$('task').readOnly=$('domain').readOnly=false;if(!document.hidden)$('task').focus({preventScroll:true})}
      if(!document.hidden){inputPaused=false;await ensureConsole()}
    }
  }
}
