"""Build a deterministic synthetic HDMI keypad. No desktop capture."""
import struct
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont
import av

out = Path(__file__).parent/'fixture'
out.mkdir(exist_ok=True)
def font(px):
    return ImageFont.truetype('consola.ttf' if Path('C:/Windows/Fonts/consola.ttf').exists() else 'DejaVuSansMono.ttf',px)

for active in range(10):
    im=Image.new('RGB',(960,540),'#e9eee9')
    draw=ImageDraw.Draw(im)
    draw.rectangle((0,0,959,62),'#1c3935')
    draw.text((36,18),'INPUT LAB    /    HID CALIBRATION',fill='white',font=font(22))
    draw.text((920,18),'A2   01',fill='#94e3ba',anchor='ra',font=font(22))
    draw.text((46,131),'KEYPAD',fill='#2e4c46',font=font(24))
    draw.text((42,185),str(active).zfill(2) if active else '--',fill='#157456',font=font(114))
    draw.text((46,324),'LAST INPUT',fill='#46685f',font=font(19))
    draw.line((46,404,249,404),fill='#94b2a6',width=2)
    draw.text((46,427),'USB  /  SIMULATED',fill='#46685f',font=font(17))
    for i in range(1,10):
        x,y=390+(i-1)%3*211,160+(i-1)//3*140
        draw.rounded_rectangle((x-95,y-61,x+95,y+61),radius=13,fill='#137756' if active==i else '#ffffff',outline='#cbd6d0',width=2)
        draw.text((x,y),str(i),anchor='mm',fill='white' if active==i else '#16382e',font=font(54))
    im.save(out/f'{active}.jpg', quality=88)
    codec=av.CodecContext.create('libx264','w')
    codec.width,codec.height,codec.pix_fmt=960,540,'yuv420p'
    codec.options={'preset':'veryfast','tune':'zerolatency','profile':'baseline','x264-params':'keyint=10:scenecut=0:repeat-headers=1'}
    with (out/f'{active}.au').open('wb') as f:
        for tick in range(10):
            draw.rectangle((713,27,713+tick*6+2,32),fill='#94e3ba')
            frame=av.VideoFrame.from_image(im)
            frame.pts=tick
            packet,=codec.encode(frame)
            assert packet.is_keyframe == (tick==0)
            f.write(struct.pack('>I',packet.size)+bytes(packet))
