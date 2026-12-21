//go:build !amd64 || (!windows && !linux)

package cpu

import "errors"

type jit struct{}

func (*jit) prepare(*step) {}

func (*CPU) EnableJIT() error {
	return errors.New("当前 JIT 仅支持 Windows 和 Linux 的 amd64 宿主")
}

func (*CPU) CloseJIT()           {}
func (*jit) eligible(*step) bool { return false }
func (*jit) execute(*step) bool  { return false }
