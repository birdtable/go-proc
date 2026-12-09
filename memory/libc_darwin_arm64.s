//go:build darwin

#include "textflag.h"

// Each trampoline jumps to the libSystem function libc_darwin.go imports, and its address word is
// what that file hands syscall6, as proc's libc_darwin_$GOARCH.s does.

TEXT libc_mach_host_self_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_mach_host_self(SB)
GLOBL	·hostSelfAddr(SB), RODATA, $8
DATA	·hostSelfAddr(SB)/8, $libc_mach_host_self_trampoline<>(SB)

TEXT libc_host_statistics64_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_host_statistics64(SB)
GLOBL	·hostStatisticsAddr(SB), RODATA, $8
DATA	·hostStatisticsAddr(SB)/8, $libc_host_statistics64_trampoline<>(SB)

TEXT libc_host_page_size_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_host_page_size(SB)
GLOBL	·hostPageSizeAddr(SB), RODATA, $8
DATA	·hostPageSizeAddr(SB)/8, $libc_host_page_size_trampoline<>(SB)
