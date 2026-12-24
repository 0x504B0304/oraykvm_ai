// A2 B030 capture helper. Default mode must never initialize global media
// state.
#include "hi_mipi.h"
#include "mpi_sys.h"
#include "mpi_vb.h"
#include "mpi_venc.h"
#include "mpi_vi.h"
#include "mpi_vpss.h"
#include <stddef.h>
#include <stdint.h>

// Only these stable C ABI interfaces are needed from the board's own uClibc.
extern int dprintf(int, const char *, ...);
extern int strcmp(const char *, const char *);
extern int open(const char *, int, ...), close(int), dup(int), dup2(int, int),
    ioctl(int, unsigned long, ...);
extern int write(int, const void *, size_t), read(int, void *, size_t),
    usleep(unsigned);
extern int send(int, const void *, size_t, int);
extern unsigned alarm(unsigned);
struct mono_time {
  long sec, nsec;
};
extern int clock_gettime(int, struct mono_time *);
extern void *memcpy(void *, const void *, size_t);
typedef void (*handler)(int);
extern handler signal(int, handler);
static volatile int stopping;
static void interrupt(int sig) { stopping = sig; }
struct pollfd {
  int fd;
  short events, revents;
};
extern int poll(struct pollfd *, unsigned, int);
#define _IOW(group, n, type)                                                   \
  (0x40000000u | (sizeof(type) << 16) | ((group) << 8) | (n))
_Static_assert(HI_MIPI_SET_DEV_ATTR == 0x41306d01, "MIPI ioctl ABI");
_Static_assert(sizeof(VI_DEV_ATTR_S) == 128 && sizeof(VI_CHN_ATTR_S) == 52,
               "VI ABI");
_Static_assert(sizeof(combo_dev_attr_t) == 0x130, "MIPI ABI");
_Static_assert(sizeof(VENC_PACK_S) == 136 &&
                   offsetof(VENC_PACK_S, u32Offset) == 32,
               "VENC ABI");

struct mode {
  unsigned scan, w, h, fps, audio;
};
// Dedicated exit status for a sampled signal loss. An ioctl error is fatal,
// and any failed SDK release must demote this to an ordinary error.
enum { HDMI_LOST = 75 };
static int detect(int fd, struct mode *m) {
  unsigned cable = 0;
  if (ioctl(fd, 0, &cable) || cable > 1)
    return -1;
  if (!cable)
    return HDMI_LOST;
  if (ioctl(fd, 1, m))
    return -1;
  if (m->scan || m->fps < 23 || m->fps > 61)
    return HDMI_LOST;
  return ((m->w == 1280 && m->h == 720) || (m->w == 1920 && m->h == 1080)) ? 0
                                                                           : HDMI_LOST;
}
static int signal_status(int fd, const struct mode *base) {
  struct mode m = {0};
  int rc = detect(fd, &m);
  if (rc)
    return rc;
  return base->w == m.w && base->h == m.h && base->fps + 1 >= m.fps &&
                 m.fps + 1 >= base->fps && (m.fps >= 30) == (base->fps >= 30)
             ? 0 : HDMI_LOST;
}
static int timed, live;
struct preset {
  unsigned width, height, fps, kbps;
};
static const struct preset profiles[] = {
    {1280, 720, 10, 1800}, {1920, 1080, 15, 3500}, {1920, 1080, 30, 6000}};
static unsigned quality, adjustable;
static unsigned max_quality(struct mode m) {
  return m.w != 1920 || m.h != 1080 ? 0 : m.fps < 30 ? 1 : 2;
}
// Linux ARM uClibc uses 32-bit time_t. Measure one budget for the entire AU,
// not 500 ms per chunk; a congested gateway must not build up old video.
static int64_t millis(void) {
  struct mono_time t;
  if (clock_gettime(1, &t))
    return -1; // CLOCK_MONOTONIC
  return (int64_t)t.sec * 1000 + t.nsec / 1000000;
}
static unsigned char buf[2 * 1024 * 1024 + 20];
static int picture(int out, unsigned index, uint64_t *pts) {
  VENC_CHN_STAT_S stat = {0};
  VENC_PACK_S packs[64];
  if (HI_MPI_VENC_Query(0, &stat) || !stat.u32CurPacks || stat.u32CurPacks > 64)
    return -1;
  VENC_STREAM_S stream = {.pstPack = packs, .u32PackCount = stat.u32CurPacks};
  if (HI_MPI_VENC_GetStream(0, &stream, 200))
    return -1;
  unsigned prefix = timed ? 20 : 4, size = prefix;
  int ok = stream.u32PackCount > 0 && stream.u32PackCount <= stat.u32CurPacks;
  for (unsigned i = 0; ok && i < stream.u32PackCount; i++) {
    const VENC_PACK_S *p = &packs[i];
    unsigned len = p->u32Len - p->u32Offset;
    if (!p->pu8Addr || p->u32Offset > p->u32Len ||
        len > 2 * 1024 * 1024 + prefix - size) {
      ok = 0;
      break;
    }
    memcpy(buf + size, p->pu8Addr + p->u32Offset, len);
    size += len;
  }
  uint64_t next = ok ? packs[stream.u32PackCount - 1].u64PTS : 0;
  unsigned seq = stream.u32Seq;
  if (HI_MPI_VENC_ReleaseStream(0, &stream) || !ok || size == prefix ||
      (index && next <= *pts))
    return -1;
  *pts = next;
  uint32_t header = __builtin_bswap32(size - prefix);
  memcpy(buf + (timed ? 4 : 0), &header, 4);
  if (timed) {
    uint32_t number = __builtin_bswap32(seq);
    uint64_t stamp = __builtin_bswap64(next);
    memcpy(buf, "A2V1", 4);
    memcpy(buf + 8, &number, 4);
    memcpy(buf + 12, &stamp, 8);
  }
  if (!live || !index || (index + 1) % 100 == 0)
    dprintf(2, "frame=%u seq=%u pts=%llu bytes=%u\n", index + 1, seq,
            (unsigned long long)next, size - prefix);
  int64_t start = millis();
  if (start < 0)
    return -1;
  for (unsigned pos = 0; pos < size;) {
    struct pollfd fd = {out, 4, 0};
    int64_t now = millis();
    if (now < start || now - start >= 500 || stopping ||
        poll(&fd, 1, 500 - (int)(now - start)) != 1 || stopping ||
        fd.revents != 4)
      return -1;
    // In live mode stdout is always an AF_UNIX socket. MSG_DONTWAIT avoids
    // blocking even if the socket stopped accepting data just after poll.
    int n = live ? send(out, buf + pos, size - pos, 0x40)
                 : write(out, buf + pos, size - pos > 4096 ? 4096 : size - pos);
    if (n <= 0)
      return -1;
    pos += n;
  }
  return 0;
}

#define TRY(call)                                                              \
  do {                                                                         \
    if (stopping)                                                              \
      goto done;                                                               \
    int rc = (call);                                                           \
    if (rc) {                                                                  \
      dprintf(2, "%s failed: %#x\n", #call, rc);                               \
      goto done;                                                               \
    }                                                                          \
  } while (0)
#define RELEASE(call)                                                          \
  do {                                                                         \
    int rc = (call);                                                           \
    if (rc) {                                                                  \
      dprintf(2, "cleanup %s failed: %#x\n", #call, rc);                       \
      result = 1;                                                              \
    }                                                                          \
  } while (0)
static int capture(int adv, int out, struct mode m, int64_t deadline) {
  const unsigned w = m.w, h = m.h;
  if (quality > max_quality(m))
    return 1;
  const unsigned src = m.fps == 61 ? 60 : m.fps;
  unsigned sent = 0, next = quality;
  int stage = 0, result = 1;
  uint64_t pts = 0;
  const PIXEL_FORMAT_E format = PIXEL_FORMAT_YUV_SEMIPLANAR_420;
  VB_CONF_S vb = {.u32MaxPoolCnt = 128};
  vb.astCommPool[0].u32BlkSize = w * ((h + 63) & ~63u) * 2;
  vb.astCommPool[0].u32BlkCnt = 12;
  MPP_SYS_CONF_S sys = {.u32AlignWidth = 64};
  combo_dev_attr_t combo = {.input_mode = INPUT_MODE_BT1120};
  VI_DEV_ATTR_S dev = {
      .enIntfMode = VI_MODE_BT1120_STANDARD,
      .enWorkMode = VI_WORK_MODE_1Multiplex,
      .au32CompMask = {0xff000000, 0xff0000},
      .enScanMode = VI_SCAN_PROGRESSIVE,
      .s32AdChnId = {-1, -1, -1, -1},
      .enDataSeq = VI_INPUT_DATA_UVUV,
      .stSynCfg = {VI_VSYNC_PULSE,
                   VI_VSYNC_NEG_HIGH,
                   VI_HSYNC_VALID_SINGNAL,
                   VI_HSYNC_NEG_HIGH,
                   VI_VSYNC_NORM_PULSE,
                   VI_VSYNC_VALID_NEG_HIGH,
                   {0, w == 1280 ? w : 0, 0, 0, h == 720 ? h : 0, 0, 0, 0, 0}},
      .enDataPath = VI_PATH_BYPASS,
      .enInputDataType = VI_DATA_TYPE_YUV,
      .stDevRect = {0, 0, w, h}};
  VI_CHN_ATTR_S video = {.stCapRect = {0, 0, w, h},
                         .stDestSize = {w, h},
                         .enCapSel = VI_CAPSEL_BOTH,
                         .enPixFormat = format,
                         .enCompressMode = COMPRESS_MODE_NONE,
                         .s32SrcFrameRate = -1,
                         .s32DstFrameRate = -1};
  VPSS_GRP_ATTR_S group = {.u32MaxW = w,
                           .u32MaxH = h,
                           .enPixFmt = format,
                           .enDieMode = VPSS_DIE_MODE_NODIE};
  // Keep the VI/VPSS pair at input cadence; let VENC select output frames.
  VPSS_CHN_ATTR_S channel = {.s32SrcFrameRate = -1, .s32DstFrameRate = -1};
  MPP_CHN_S vi = {HI_ID_VIU, 0, 0}, vp = {HI_ID_VPSS, 0, 0},
            scaled = {HI_ID_VPSS, 0, VPSS_LSTR_CHN}, ve = {HI_ID_VENC, 0, 0};
  TRY(HI_MPI_VB_SetConf(&vb));
  TRY(HI_MPI_VB_Init());
  stage = 1;
  TRY(HI_MPI_SYS_SetConf(&sys));
  TRY(HI_MPI_SYS_Init());
  stage = 2;
  int fd = open("/dev/hi_mipi", 2);
  if (fd < 0)
    goto done;
  int status = ioctl(fd, HI_MIPI_SET_DEV_ATTR, &combo);
  close(fd);
  TRY(status);
  TRY(HI_MPI_VI_SetDevAttr(0, &dev));
  TRY(HI_MPI_VI_EnableDev(0));
  stage = 3;
  TRY(HI_MPI_VI_SetChnAttr(0, &video));
  TRY(HI_MPI_VI_EnableChn(0));
  stage = 4;
  if (!live) {
    VI_CSC_ATTR_S csc = {0};
    int rc = HI_MPI_VI_GetCSCAttr(0, &csc);
    dprintf(2,
            "VI CSC rc=%#x type=%d brightness=%u contrast=%u hue=%u "
            "saturation=%u\n",
            rc, csc.enViCscType, csc.u32LumaVal, csc.u32ContrVal, csc.u32HueVal,
            csc.u32SatuVal);
  }
  TRY(HI_MPI_VPSS_CreateGrp(0, &group));
  stage = 5;
  TRY(HI_MPI_VPSS_StartGrp(0));
  stage = 6;
  TRY(HI_MPI_SYS_Bind(&vi, &vp));
  stage = 7;
configure:;
  const struct preset q = profiles[quality];
  dprintf(2, "VENC %ux%u %u fps target %u kbps\n", q.width, q.height, q.fps,
          q.kbps);
  VPSS_CHN_MODE_S mode = {.enChnMode = VPSS_CHN_MODE_USER,
                          .u32Width = q.width,
                          .u32Height = q.height,
                          .enPixelFormat = format,
                          .enCompressMode = COMPRESS_MODE_NONE};
  VENC_CHN_ATTR_S enc = {0};
  enc.stVeAttr.enType = PT_H264;
  enc.stVeAttr.stAttrH264e =
      (VENC_ATTR_H264_S){.u32MaxPicWidth = q.width,
                         .u32MaxPicHeight = q.height,
                         .u32PicWidth = q.width,
                         .u32PicHeight = q.height,
                         .u32BufSize = q.width * q.height * 2,
                         .bByFrame = HI_TRUE};
  enc.stRcAttr.enRcMode = VENC_RC_MODE_H264CBR;
  enc.stRcAttr.stAttrH264Cbr =
      (VENC_ATTR_H264_CBR_S){.u32Gop = q.fps > 15 ? 15 : q.fps,
                             .u32StatTime = 1,
                             .u32SrcFrmRate = src,
                             .fr32DstFrmRate = q.fps,
                             .u32BitRate = q.kbps};
  TRY(HI_MPI_VPSS_SetChnAttr(0, scaled.s32ChnId, &channel));
  TRY(HI_MPI_VPSS_SetChnMode(0, scaled.s32ChnId, &mode));
  TRY(HI_MPI_VPSS_EnableChn(0, scaled.s32ChnId));
  stage = 8;
  TRY(HI_MPI_VENC_CreateChn(0, &enc));
  stage = 9;
  TRY(HI_MPI_VENC_StartRecvPic(0));
  stage = 10;
  TRY(HI_MPI_SYS_Bind(&scaled, &ve));
  stage = 11;
  struct pollfd ready = {HI_MPI_VENC_GetFd(0), 1, 0};
  if (ready.fd < 0)
    goto done;
  if (adjustable) {
    unsigned char msg[20] = {'A', '2', 'Q', '1', quality, max_quality(m)};
    if (send(out, msg, sizeof(msg), 0x40) != sizeof(msg))
      goto done;
  }
  for (unsigned i = 0; live || sent < 100; i++) {
    if (live) {
      int64_t now = millis();
      if (stopping || now < 0)
        goto done;
      if (now >= deadline) {
        result = i ? 0 : 1;
        goto done;
      }
    }
    int polled = stopping ? -1 : poll(&ready, 1, 1500);
    if (stopping || polled != 1 || !(ready.revents & 1) ||
        (ready.revents & (8 | 16 | 32))) {
      dprintf(2, "VENC wait: poll=%d events=%d stop=%d\n", polled,
              ready.revents, stopping);
      if (!polled && live && !stopping && signal_status(adv, &m) == HDMI_LOST)
        result = HDMI_LOST;
      goto done;
    }
    int input = signal_status(adv, &m);
    if (input) {
      dprintf(2, "HDMI check=%d (75: lost or changed)\n", input);
      if (live && input == HDMI_LOST)
        result = HDMI_LOST;
      goto done;
    }
    TRY(picture(out, i, &pts));
    sent++;
    if (!live && (sent == 10 || sent == 100)) {
      VI_CHN_LUM_S luma = {0};
      int rc = HI_MPI_VI_GetChnLuma(0, &luma);
      dprintf(2, "VI luma rc=%#x sum=%u pixels=%u pts=%llu\n", rc, luma.u32Lum,
              w * h, (unsigned long long)luma.u64Pts);
    }
    if (adjustable && (live || sent < 100)) {
      struct pollfd control = {out, 1, 0};
      int n = poll(&control, 1, 0);
      if (n < 0 || stopping)
        goto done;
      if (n) {
        unsigned char requested;
        if (control.revents != 1 || read(out, &requested, 1) != 1 ||
            requested > max_quality(m) || requested == quality)
          goto done;
        next = requested;
        break;
      }
    }
  }
  result = 0;
done:
  if (stage >= 11)
    RELEASE(HI_MPI_SYS_UnBind(&scaled, &ve));
  if (stage >= 10)
    RELEASE(HI_MPI_VENC_StopRecvPic(0));
  if (stage >= 9)
    RELEASE(HI_MPI_VENC_DestroyChn(0));
  if (stage >= 8)
    RELEASE(HI_MPI_VPSS_DisableChn(0, scaled.s32ChnId));
  // Keep the original deadline, total trial count, VI and VPSS input binding.
  if (!result && next != quality) {
    result = 1;
    stage = 7;
    int input = stopping ? -1 : signal_status(adv, &m);
    if (!input) {
      quality = next;
      goto configure;
    }
    if (live && input == HDMI_LOST)
      result = HDMI_LOST;
  }
  if (stage >= 7)
    RELEASE(HI_MPI_SYS_UnBind(&vi, &vp));
  if (stage >= 6)
    RELEASE(HI_MPI_VPSS_StopGrp(0));
  if (stage >= 5)
    RELEASE(HI_MPI_VPSS_DestroyGrp(0));
  if (stage >= 4)
    RELEASE(HI_MPI_VI_DisableChn(0));
  if (stage >= 3)
    RELEASE(HI_MPI_VI_DisableDev(0));
  if (stage >= 2)
    RELEASE(HI_MPI_SYS_Exit());
  if (stage >= 1)
    RELEASE(HI_MPI_VB_Exit());
  if (stopping)
    result = 1;
  dprintf(2, "capture stage=%d result=%d\n", stage, result);
  return result;
}

// Observe another owner's existing VI channel without initializing SYS/VB,
// changing attributes, acquiring a frame, or consuming the owner's stream.
static int observe_vi(void) {
  VI_CHN_STAT_S st = {0};
  int rc = HI_MPI_VI_Query(0, &st);
  dprintf(1,
          "VI query rc=%#x enabled=%d size=%ux%u irq=%u fps=%u lost=%u "
          "vb_fail=%u\n",
          rc, st.bEnable, st.u32PicWidth, st.u32PicHeight, st.u32IntCnt,
          st.u32FrmRate, st.u32LostInt, st.u32VbFail);
  if (rc || !st.bEnable)
    return rc != 0;
  VI_CSC_ATTR_S c = {0};
  rc = HI_MPI_VI_GetCSCAttr(0, &c);
  dprintf(
      1,
      "VI CSC rc=%#x type=%d brightness=%u contrast=%u hue=%u saturation=%u\n",
      rc, c.enViCscType, c.u32LumaVal, c.u32ContrVal, c.u32HueVal,
      c.u32SatuVal);
  VI_CHN_LUM_S l = {0};
  rc = HI_MPI_VI_GetChnLuma(0, &l);
  dprintf(1, "VI luma rc=%#x sum=%u pixels=%u pts=%llu\n", rc, l.u32Lum,
          st.u32PicWidth * st.u32PicHeight, (unsigned long long)l.u64Pts);
  return rc != 0;
}

static int read_gate(int argc, char **argv, int relock, unsigned *seconds,
                     int64_t *deadline) {
  // Only the maintenance supervisor supplies this preflight marker on fd 3.
  char gate[9] = {0};
  live = relock || (argc == 2 && !strcmp(argv[1], "--live-timed"));
  timed = live || (argc == 2 && !strcmp(argv[1], "--capture100-timed"));
  if (argc != 2 || (!timed && strcmp(argv[1], "--capture100")) ||
      read(3, gate, 8) != 8 ||
      strcmp(gate, relock ? "A2B030RL" : live ? "A2B030LV" : "A2B030OK"))
    return 2;
  if (relock && read(3, deadline, 8) != 8)
    return 2;
  if (live && !relock && (read(3, seconds, 4) != 4 || *seconds < 60 || *seconds > 3600))
    return 2;
  if (read(3, &quality, 4) != 4 || quality > 2)
    return 2;
  if (read(3, &adjustable, 4) != 4 || adjustable > 1 || (adjustable && !timed))
    return 2;
  if (relock) {
    int64_t now = millis();
    if (!adjustable || now < 0 || *deadline < now + 500 || *deadline > now + 3600000)
      return 2;
    *seconds = ((unsigned)(*deadline - now) + 999) / 1000;
  }
  return 0;
}

int main(int argc, char **argv) {
  MPP_VERSION_S v = {0};
  if (HI_MPI_SYS_GetVersion(&v))
    return 1;
  dprintf(2, "linked=%s VI=%u MIPI=%u PACK=%u\n", v.aVersion,
          sizeof(VI_DEV_ATTR_S), sizeof(combo_dev_attr_t), sizeof(VENC_PACK_S));
  if (strcmp(v.aVersion, "HI_VERSION=Hi3516A_MPP_V1.0.5.0 B030 Release"))
    return 1;
  if (argc == 2 && !strcmp(argv[1], "--check"))
    return millis() < 0;
  if (argc == 2 && !strcmp(argv[1], "--observe-vi"))
    return observe_vi();
  int relock = argc == 2 && !strcmp(argv[1], "--live-until");
  unsigned seconds = 0;
  int64_t deadline = 0;
  if (read_gate(argc, argv, relock, &seconds, &deadline))
    return 2;
  close(3);
  int out = dup(1);
  if (out < 0 || dup2(2, 1) < 0)
    return 1; // SDK messages must not corrupt the binary stream
  signal(2, interrupt);
  signal(15, interrupt);
  signal(13, interrupt);
  signal(1, interrupt);
  if (live) {
    int64_t start = millis();
    if (start < 0)
      return 1;
    if (!relock)
      deadline = start + seconds * 1000;
    signal(14, interrupt);
    alarm(seconds + 1); // fallback only; finish normally between complete AUs
  }
  int adv = open("/dev/adv7611", 0);
  struct mode m = {0};
  int input = adv < 0 ? -1 : detect(adv, &m);
  if (!input)
    input = usleep(200000) || stopping ? -1 : signal_status(adv, &m);
  if (input || stopping) {
    dprintf(2, "unsupported or unstable HDMI %ux%u\n", m.w, m.h);
    return relock && !stopping && input == HDMI_LOST ? HDMI_LOST : 1;
  }
  if (relock) {
    int64_t now = millis();
    if (now < 0 || now >= deadline)
      return 1;
  }
  int result = capture(adv, out, m, deadline);
  int closed = close(adv);
  if (close(out) || closed || stopping || (!relock && result == HDMI_LOST))
    return 1;
  return result;
}
