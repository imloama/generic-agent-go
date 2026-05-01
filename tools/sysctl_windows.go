package tools

import (
	"syscall"
)

type syscallSysProcAttrType = syscall.SysProcAttr

func init() {
	// Override for Windows
}
