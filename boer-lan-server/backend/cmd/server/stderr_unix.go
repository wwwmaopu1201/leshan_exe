//go:build !windows

package main

import (
	"os"
	"syscall"
)

// redirectStderr 让 Go 运行时的 panic/fatal error 输出写入日志文件。
func redirectStderr(f *os.File) error {
	if err := syscall.Dup2(int(f.Fd()), int(os.Stderr.Fd())); err != nil {
		return err
	}
	return nil
}
