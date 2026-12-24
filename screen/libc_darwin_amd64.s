//go:build darwin

#include "textflag.h"

// Each trampoline jumps to the libSystem function libc_darwin.go imports, and its address word is
// what that file hands syscall6, as proc's libc_darwin_$GOARCH.s does.

TEXT libc_dlopen_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_dlopen(SB)
GLOBL	·dlopenAddr(SB), RODATA, $8
DATA	·dlopenAddr(SB)/8, $libc_dlopen_trampoline<>(SB)

TEXT libc_dlsym_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_dlsym(SB)
GLOBL	·dlsymAddr(SB), RODATA, $8
DATA	·dlsymAddr(SB)/8, $libc_dlsym_trampoline<>(SB)
