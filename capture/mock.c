// ARM-only fixture producer. Never link this into the board executable.
#define main unused_board_main
#include "capture.c"
#undef main

static unsigned char input[2 * 1024 * 1024 + 1];
static unsigned length, seq, acquired, released, fault;

HI_S32 HI_MPI_VENC_Query(VENC_CHN ch, VENC_CHN_STAT_S *stat) {
  stat->u32CurPacks = fault == 1 ? 65 : 2;
  return ch;
}

HI_S32 HI_MPI_VENC_GetStream(VENC_CHN ch, VENC_STREAM_S *s, HI_S32 ms) {
  if (ch || ms != 200 || s->u32PackCount != 2 || fault == 2)
    return -1;
  acquired++;
  s->u32Seq = seq;
  unsigned mid = length / 2;
  s->pstPack[0] =
      (VENC_PACK_S){.pu8Addr = input, .u32Offset = 1, .u32Len = 1 + mid};
  s->pstPack[1] = (VENC_PACK_S){.pu8Addr = input + mid,
                                .u32Offset = 1,
                                .u32Len = 1 + length - mid,
                                .u64PTS = 0x100000000ULL + 100000ULL * seq};
  switch (fault) {
  case 3:
    s->pstPack[1].u32Offset = length + 2;
    break;
  case 4:
    s->pstPack[1].pu8Addr = 0;
    break;
  case 5:
    s->pstPack[1].u32Len = 0xffffffff;
    break;
  case 6:
    s->u32PackCount = 0;
    break;
  case 7:
    s->u32PackCount = 3;
    break;
  case 8:
    s->pstPack[1].u64PTS = 1;
    break;
  }
  return 0;
}

HI_S32 HI_MPI_VENC_ReleaseStream(VENC_CHN ch, VENC_STREAM_S *s) {
  released++;
  input[1] = 0xab; // A borrowed buffer is no longer usable after release.
  return ch || !s || fault == 9;
}

static int receive(void *dst, unsigned size) {
  unsigned char *p = dst;
  while (size) {
    int n = read(0, p, size);
    if (n <= 0)
      return -1;
    p += n;
    size -= n;
  }
  return 0;
}

// Test only: the local fixture is length-prefixed Annex B, not A2V1. The
// production packer must generate the entire A2V1 header and socket stream.
extern int socket(int, int, int), connect(int, const void *, unsigned);
static int socket_fixture(void) {
  const struct {
    unsigned short family;
    char path[108];
  } address = {1, "video.sock"};
  int fd = socket(1, 1, 0);
  if (fd < 0 || connect(fd, &address, sizeof(address)))
    return 7;
  signal(13, interrupt);
  timed = live = 1;
  uint64_t pts = 0;
  int64_t start = millis();
  if (start < 0)
    return 8;
  for (seq = 0; seq < 50; seq++) {
    uint32_t header;
    if (receive(&header, 4))
      return 9;
    length = __builtin_bswap32(header);
    if (length < 2 || length > 256 * 1024 || receive(input + 1, length))
      return 10;
    int64_t now = millis();
    int64_t delay = start + seq * 100 - now;
    if (now < start || delay < -500 || (delay > 0 && usleep(delay * 1000)))
      return 11;
    if (picture(fd, seq, &pts) || released != seq + 1 || acquired != released)
      return 12;
  }
  if (usleep(100000) || close(fd))
    return 13;
  dprintf(2, "PASS C packer: %u frames, %u releases\n", seq, released);
  return 0;
}

int main(int argc, char **argv) {
  if (argc == 2 && !strcmp(argv[1], "--socket-fixture"))
    return socket_fixture();
  timed = argc == 2 && !strcmp(argv[1], "--timed");
  uint64_t pts = 1;
  length = 32;
  for (fault = 1; fault <= 9; fault++) {
    if (picture(1, 1, &pts) != -1 || acquired != released || pts != 1)
      return 1;
  }
  if (released != 7)
    return 2;
  fault = 0;
  for (seq = 0; seq < 100; seq++) {
    uint32_t header;
    if (receive(&header, 4))
      return 3;
    length = __builtin_bswap32(header);
    if (length < 2 || length >= sizeof(input) || receive(input + 1, length))
      return 4;
    if (picture(1, seq, &pts) || acquired != released)
      return 5;
  }
  return released == 107 ? 0 : 6;
}
