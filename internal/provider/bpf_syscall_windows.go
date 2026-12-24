//go:build windows

package provider

// bpfSyscallPresent：Windows 无 bpf(2)（eBPF 等价下钻走 ETW，见 windows.go 能力清单）。
func bpfSyscallPresent() bool { return false }
