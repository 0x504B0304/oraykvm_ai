# Linux/WSL. No SDK source or target runtime is distributed in this directory.
LLVM ?= /usr/lib/llvm-23/bin
SDK ?= $(BUILD)/hi_sdk_50
LIB = $(BUILD)/sysroot/lib
FW ?= ../../11TW_C/2025-4-27.bin
CC = $(LLVM)/clang --target=arm-linux-gnueabi -mcpu=cortex-a7 -mfloat-abi=softfp
CFLAGS = -Os -ffreestanding -fno-short-enums -Wall -Wextra -Werror -Iabi -isystem $(SDK)/include
LDFLAGS = -nostdlib --ld-path=$(LLVM)/ld.lld -Wl,--gc-sections,--hash-style=both,-z,noexecstack,--dynamic-linker=/lib/ld-uClibc.so.0

all: ../capture-arm

# No libmpi or device access; the test defines only the three VENC calls used
# by picture(). Link-time garbage collection drops the production entry point.
$(BUILD)/mock-arm: start.S mock.c capture.c $(LIB)/libuClibc-0.9.33.2.so
	$(CC) $(CFLAGS) -ffunction-sections $(LDFLAGS) start.S mock.c $(LIB)/libuClibc-*.so $(LIB)/libgcc_s.so.1 -o $@

$(BUILD)/lifecycle-arm: start.S lifecycle.c capture.c $(LIB)/libuClibc-0.9.33.2.so
	$(CC) $(CFLAGS) -Wno-unused-parameter -ffunction-sections $(LDFLAGS) start.S lifecycle.c $(LIB)/libuClibc-*.so $(LIB)/libgcc_s.so.1 -o $@

.PHONY: mock board-mock
mock: $(BUILD)/mock-arm $(BUILD)/lifecycle-arm

board-mock: mock
	cp $(BUILD)/lifecycle-arm $(BUILD)/mock-arm ../

$(LIB)/libuClibc-0.9.33.2.so:
	test -n "$(BUILD)"
	unsquashfs -o 4194304 -d "$(BUILD)/sysroot" "$(FW)" lib/libuClibc-0.9.33.2.so lib/libpthread-0.9.33.2.so lib/libdl-0.9.33.2.so lib/libm-0.9.33.2.so lib/libgcc_s.so.1 lib/librt-0.9.33.2.so

../capture-arm: start.S capture.c $(LIB)/libuClibc-0.9.33.2.so $(SDK)/lib/libmpi.a
	test "$$(sha256sum $(SDK)/lib/libmpi.a | cut -d' ' -f1)" = 2f3ff8034b5b17f3b661c6e70c8da604db0f5e63afc992e5c148aaf97037fabd
	$(CC) $(CFLAGS) $(LDFLAGS) start.S capture.c -L$(SDK)/lib -lmpi -ldnvqe -lupvqe -lVoiceEngine $(LIB)/libpthread-*.so $(LIB)/libdl-*.so $(LIB)/libm-*.so $(LIB)/librt-*.so $(LIB)/libuClibc-*.so $(LIB)/libgcc_s.so.1 -o $@
