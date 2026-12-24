/* ARM EABI entry for the target uClibc. No host CRT, constructors or destructors. */
.syntax unified
.arm
.global _start
.type _start,%function
_start:
    mov r5, sp
    mov r4, r0
    ldr r1, [r5]
    add r2, r5, #4
    ldr r0, .Lmain
.Lbase:
    add r0, pc, r0
    mov r3, #0
    sub sp, sp, #16
    stmia sp, {r3,r4,r5}
    bl __uClibc_main
    udf #0
.Lmain:
    .word main-(.Lbase+8)
