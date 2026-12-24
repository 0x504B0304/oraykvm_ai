#pragma once
#include <stddef.h>
// ARM32 uClibc 0.9.33.2 declarations used by the SDK inline helpers.
struct timeval {long tv_sec, tv_usec;};
extern int gettimeofday(struct timeval *, void *);
