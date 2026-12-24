let decoder, pending = new Map(), socket, last = 0, epoch = 0
function fail(unsupported=false) {
  postMessage({ fallback: true, unsupported:unsupported===true })
  socket?.close()
}
onmessage = async ({data: {codec,expectedEpoch}}) => {
  try {
    const config = {codec, optimizeForLatency: true}
    if (!self.isSecureContext || !self.VideoDecoder || !(await VideoDecoder.isConfigSupported(config)).supported) return fail(true)
    decoder = new VideoDecoder({error: fail, output(frame) {
      const info = pending.get(frame.timestamp)
      pending.delete(frame.timestamp)
      if (!info) return frame.close()
      postMessage({...info,frame},[frame])
    }})
    const url = new URL('/video',location.href)
    url.protocol = location.protocol === 'https:'?'wss:':'ws:'
    url.searchParams.set('epoch',expectedEpoch)
    socket = new WebSocket(url)
    socket.binaryType = 'arraybuffer'
    socket.onclose = fail
    socket.onmessage = ({data}) => {
      try {
        const h = new DataView(data), next = h.getUint32(0), id = h.getUint32(4)
        if(expectedEpoch && next!==expectedEpoch)return fail()
        const timestamp = Number(h.getBigUint64(8)), key = h.getUint8(16) === 1
        if (epoch !== next || last+1 !== id || decoder.decodeQueueSize > 4 || pending.size > 8) {
          decoder.reset();pending.clear();last=0
        }
        if (!last) {
          if (!key) return
          decoder.configure(config)
        }
        last=id;epoch=next;pending.set(timestamp,{id,epoch})
        decoder.decode(new EncodedVideoChunk({type:key?'key':'delta',timestamp,data:new Uint8Array(data,17)}))
      } catch {fail()}
    }
  } catch {fail()}
}
