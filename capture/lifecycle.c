// ARM lifecycle harness. No libmpi, no device nodes. Simulate elapsed time
// from completed frames but send actual A2V1 bytes over an AF_UNIX socket.
#define main unused_hardware_entry
#define open fake_open
#define ioctl fake_ioctl
#define close fake_close
#define poll fake_poll
#define clock_gettime fake_clock
#include "capture.c"
#undef main
#undef open
#undef ioctl
#undef close
#undef poll
#undef clock_gettime
#include <stdarg.h>
extern int close(int), socketpair(int, int, int, int *), shutdown(int, int),
    clock_gettime(int, struct mono_time *),
    poll(struct pollfd *, unsigned, int);

static int step, depth, invalid, fail_at, fail_cleanup, trouble, borrowed,
    configured;
static unsigned completed, gate_clock;
static unsigned headers;
static int pair[2];
static struct mode hdmi;
static unsigned char data[1024 * 1024];

static int acquire(int stage) {
  if (++step == fail_at)
    return -1;
  if (stage && stage != ++depth)
    invalid = 1;
  return 0;
}
static int release(int stage) {
  if (stage != depth-- || borrowed)
    invalid = 1;
  return stage == fail_cleanup ? -1 : 0;
}
int fake_open(const char *path, int flags, ...) {
  if (strcmp(path, "/dev/hi_mipi") || flags != 2 || acquire(0))
    return -1;
  configured = 1;
  return 97;
}
int fake_close(int fd) {
  if (fd != 97 || !configured)
    invalid = 1;
  configured = 0;
  return 0;
}
int fake_ioctl(int fd, unsigned long op, ...) {
  if (fd == 97 && op == HI_MIPI_SET_DEV_ATTR && configured)
    return acquire(0);
  if (fd != 98 || op > 1)
    return -1;
  if (completed == 17 && ((trouble == 10 && !op) || (trouble == 11 && op)))
    return -1;
  va_list a;
  va_start(a, op);
  if (op == 0)
    *va_arg(a, unsigned *) = !((trouble == 1 || trouble == 9) && completed == 17);
  else {
    struct mode *m = va_arg(a, struct mode *);
    *m = hdmi;
    if (trouble == 2 && completed == 17)
      m->fps = 30;
    if (trouble == 12 && completed == 17) {
      m->w = 0;
      m->h = 8191;
    }
  }
  va_end(a);
  return 0;
}
int fake_clock(int id, struct mono_time *t) {
  if (gate_clock)
    return clock_gettime(id, t);
  if (id != 1)
    return -1;
  t->sec = completed / 10;
  t->nsec = (completed % 10) * 100000000;
  return 0;
}
static void drain(void) {
  unsigned char packet[24];
  struct pollfd p = {pair[1], 1, 0};
  if (poll(&p, 1, 10) != 1 || read(pair[1], packet, 24) != 24 ||
      packet[7] != 4 || packet[11] != (unsigned char)(completed - 1))
    invalid = 1;
}
int fake_poll(struct pollfd *fd, unsigned count, int ms) {
  if (adjustable && fd->fd == pair[0] && fd->events == 1 &&
      (completed == 20 || completed == 40)) {
    unsigned char choice = completed == 20 ? 2 : 0;
    if (write(pair[1], &choice, 1) != 1)
      invalid = 1;
  }
  if (fd->fd != 99)
    return poll(fd, count, ms);
  if (completed && trouble != 6)
    drain();
  if (adjustable && (completed == 0 || completed == 20 || completed == 40)) {
    unsigned char header[20];
    struct pollfd p = {pair[1], 1, 0};
    if (poll(&p, 1, 10) != 1 || read(pair[1], header, 20) != 20 ||
        header[0] != 'A' || header[1] != '2' || header[2] != 'Q' ||
        header[3] != '1' || header[4] != quality || header[5] != 2)
      invalid = 1;
    headers++;
  }
  if (ms != 1500 || count != 1 || depth != 11)
    invalid = 1;
  if ((trouble == 3 || trouble == 9) && completed == 17)
    return 0;
  if (trouble == 4 && completed == 17)
    interrupt(15);
  if (trouble == 7 && completed == 17 && shutdown(pair[1], 2))
    invalid = 1;
  fd->revents = trouble == 5 && completed == 17 ? 9 : 1;
  return 1;
}

#define INIT(name, stage, ...)                                                 \
  HI_S32 HI_MPI_##name(__VA_ARGS__) { return acquire(stage); }
#define FREE(name, stage, ...)                                                 \
  HI_S32 HI_MPI_##name(__VA_ARGS__) { return release(stage); }
INIT(VB_SetConf, 0, const VB_CONF_S *cfg)
INIT(VB_Init, 1, void)
INIT(SYS_SetConf, 0, const MPP_SYS_CONF_S *cfg)
INIT(SYS_Init, 2, void)
INIT(VI_SetDevAttr, 0, VI_DEV d, const VI_DEV_ATTR_S *a)
INIT(VI_EnableDev, 3, VI_DEV d)
INIT(VI_SetChnAttr, 0, VI_CHN c, const VI_CHN_ATTR_S *a)
INIT(VI_EnableChn, 4, VI_CHN c)
INIT(VPSS_CreateGrp, 5, VPSS_GRP g, VPSS_GRP_ATTR_S *a)
INIT(VPSS_StartGrp, 6, VPSS_GRP g)
HI_S32 HI_MPI_VI_GetChnLuma(VI_CHN c, VI_CHN_LUM_S *a) { return -1; }
HI_S32 HI_MPI_VI_GetCSCAttr(VI_DEV d, VI_CSC_ATTR_S *a) { return -1; }
HI_S32 HI_MPI_VPSS_SetChnAttr(VPSS_GRP g, VPSS_CHN c, VPSS_CHN_ATTR_S *a) {
  if (g || c != VPSS_LSTR_CHN || a->s32SrcFrameRate != -1 ||
      a->s32DstFrameRate != -1)
    invalid = 1;
  return acquire(0);
}
HI_S32 HI_MPI_VPSS_SetChnMode(VPSS_GRP g, VPSS_CHN c, VPSS_CHN_MODE_S *a) {
  if (g || c != VPSS_LSTR_CHN || a->u32Width != (quality ? 1920 : 1280) ||
      a->u32Height != (quality ? 1080 : 720))
    invalid = 1;
  return acquire(0);
}
HI_S32 HI_MPI_VPSS_EnableChn(VPSS_GRP g, VPSS_CHN c) {
  if (g || c != VPSS_LSTR_CHN)
    invalid = 1;
  return acquire(8);
}
HI_S32 HI_MPI_VENC_CreateChn(VENC_CHN c, const VENC_CHN_ATTR_S *a) {
  VENC_ATTR_H264_CBR_S rate = a->stRcAttr.stAttrH264Cbr;
  VENC_ATTR_H264_S pic = a->stVeAttr.stAttrH264e;
  if (c || rate.u32SrcFrmRate != 60 ||
      rate.fr32DstFrmRate != (quality == 2 ? 30
                              : quality    ? 15
                                           : 10) ||
      rate.u32Gop != (quality ? 15 : 10) ||
      rate.u32BitRate != (quality == 2 ? 6000
                          : quality    ? 3500
                                       : 1800) ||
      pic.u32PicWidth != (quality ? 1920 : 1280) ||
      pic.u32PicHeight != (quality ? 1080 : 720) ||
      pic.u32MaxPicWidth != pic.u32PicWidth ||
      pic.u32MaxPicHeight != pic.u32PicHeight)
    invalid = 1;
  return acquire(9);
}
INIT(VENC_StartRecvPic, 10, VENC_CHN c)
static void check_route(MPP_CHN_S *src, MPP_CHN_S *dst) {
  int vi = src->enModId == HI_ID_VIU;
  if ((!vi && src->enModId != HI_ID_VPSS) ||
      src->s32ChnId != (vi ? 0 : VPSS_LSTR_CHN) ||
      dst->enModId != (vi ? HI_ID_VPSS : HI_ID_VENC) || dst->s32ChnId != 0)
    invalid = 1;
}
HI_S32 HI_MPI_SYS_Bind(MPP_CHN_S *src, MPP_CHN_S *dst) {
  check_route(src, dst);
  return acquire(src->enModId == HI_ID_VIU ? 7 : 11);
}
HI_S32 HI_MPI_SYS_UnBind(MPP_CHN_S *src, MPP_CHN_S *dst) {
  check_route(src, dst);
  return release(src->enModId == HI_ID_VIU ? 7 : 11);
}
FREE(VENC_StopRecvPic, 10, VENC_CHN c)
FREE(VENC_DestroyChn, 9, VENC_CHN c)
HI_S32 HI_MPI_VPSS_DisableChn(VPSS_GRP g, VPSS_CHN c) {
  if (g || c != VPSS_LSTR_CHN)
    invalid = 1;
  return release(8);
}
FREE(VPSS_StopGrp, 6, VPSS_GRP g)
FREE(VPSS_DestroyGrp, 5, VPSS_GRP g)
FREE(VI_DisableChn, 4, VI_CHN c)
FREE(VI_DisableDev, 3, VI_DEV d)
FREE(SYS_Exit, 2, void)
FREE(VB_Exit, 1, void)
HI_S32 HI_MPI_VENC_GetFd(VENC_CHN c) { return acquire(0) ? -1 : 99; }
HI_S32 HI_MPI_VENC_Query(VENC_CHN c, VENC_CHN_STAT_S *stat) {
  stat->u32CurPacks = 1;
  return 0;
}
HI_S32 HI_MPI_VENC_GetStream(VENC_CHN c, VENC_STREAM_S *s, HI_S32 ms) {
  if (borrowed++ || depth != 11)
    invalid = 1;
  s->u32Seq = completed;
  *s->pstPack = (VENC_PACK_S){.pu8Addr = data,
                              .u32Len = trouble == 6 ? sizeof(data) : 4,
                              .u64PTS = (uint64_t)completed * 100000};
  return 0;
}
HI_S32 HI_MPI_VENC_ReleaseStream(VENC_CHN c, VENC_STREAM_S *s) {
  if (--borrowed)
    invalid = 1;
  completed++;
  return 0;
}

static int run(int init, int cleanup, int event, int frames) {
  if (socketpair(1, 1, 0, pair))
    return 1;
  invalid = step = depth = completed = borrowed = configured = stopping = 0;
  fail_at = init;
  fail_cleanup = cleanup;
  trouble = event;
  timed = live = 1;
  adjustable = quality = headers = 0;
  if (event == 8) {
    adjustable = quality = 1;
    live = 0;
  }
  hdmi = (struct mode){.w = 1920, .h = 1080, .fps = 61};
  struct mono_time before, after;
  if (clock_gettime(1, &before))
    return 1;
  int rc = capture(98, pair[0], hdmi, 60000);
  if (clock_gettime(1, &after))
    return 1;
  if (event == 6) {
    long elapsed =
        (after.sec - before.sec) * 1000 + (after.nsec - before.nsec) / 1000000;
    dprintf(1, "blocked receiver: %ld ms\n", elapsed);
    if (elapsed < 450 || elapsed > 1500)
      invalid = 1;
  }
  if (completed == 600 || (event == 8 && completed == 100))
    drain();
  close(pair[0]);
  close(pair[1]);
  int loss = event == 1 || event == 2 || event == 9 || event == 12;
  int expected = loss && !cleanup ? 75 : !!(init || cleanup || (event && event != 8));
  if (depth || invalid || borrowed || configured || rc != expected ||
      (int)completed != frames ||
      (event == 8 && (headers != 3 || quality != 0 || step != 34)) ||
      (init && step != init)) {
    dprintf(2,
            "mismatch init=%d cleanup=%d event=%d depth=%d step=%d frames=%u "
            "invalid=%d rc=%d\n",
            init, cleanup, event, depth, step, completed, invalid, rc);
    return 1;
  }
  return 0;
}
int main(int argc, char **argv) {
  // Supervisor integration only: use the actual gate parser and Linux clock,
  // then the fake SDK. Return a test receipt, never media or hardware data.
  if (argc == 2 && !strcmp(argv[1], "--live-until")) {
    int64_t end = 0;
    unsigned seconds = 0;
    gate_clock = 1;
    if (read_gate(argc, argv, 1, &seconds, &end) || !seconds)
      return 2;
    gate_clock = 0;
    unsigned profile = quality;
    if (write(1, &end, 8) != 8 || write(1, &profile, 4) != 4)
      return 1;
    if (profile == 2)
      return run(0, 0, 1, 17) ? 1 : HDMI_LOST;
    return run(0, 0, 0, 600);
  }
  if (argc != 1)
    return 2;
  if (run(0, 0, 0, 600))
    return 1;
  int steps = step;
  for (int i = 1; i <= steps; i++)
    if (run(i, 0, 0, 0))
      return 2;
  for (int i = 1; i <= 11; i++)
    if (run(0, i, 0, 600) || run(0, i, 1, 17))
      return 3;
  for (int i = 9; i <= 12; i++)
    if (run(0, 0, i, 17))
      return 7;
  for (int i = 1; i <= 5; i++)
    if (run(0, 0, i, 17))
      return 4;
  if (run(0, 0, 6, 1) || run(0, 0, 7, 18))
    return 5;
  if (max_quality((struct mode){.w = 1280, .h = 720, .fps = 60}) != 0 ||
      max_quality((struct mode){.w = 1920, .h = 1080, .fps = 25}) != 1 ||
      run(0, 0, 8, 100))
    return 6;
  dprintf(1,
          "PASS ARM lifecycle: 600 frames (virtual clock), %d startup faults, "
          "11 cleanup faults both normally and after unplug, cable, mode, "
          "invalid timing, stalled unplug, ioctl errors, stall, TERM, poll error, socket "
          "backpressure, peer closed, 100-frame balanced/high/eco switch\n",
          steps);
  return 0;
}
