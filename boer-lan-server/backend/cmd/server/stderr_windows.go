//go:build windows

package main

import (
	"os"
	"syscall"
)

var procSetStdHandle = syscall.NewLazyDLL("kernel32.dll").NewProc("SetStdHandle")

// redirectStderr 让 Go 运行时的 panic/fatal error 输出写入日志文件。
func redirectStderr(f *os.File) error {
	stdErrorHandle := uint32(0xFFFFFFF4) // STD_ERROR_HANDLE (-12)
	r, _, err := procSetStdHandle.Call(uintptr(stdErrorHandle), f.Fd())
	if r == 0 {
		return err
	}
	os.Stderr = f
	return nil
}
