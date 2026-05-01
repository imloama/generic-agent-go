//go:build !windows

package tools

import "syscall"

type syscallSysProcAttrType = syscall.SysProcAttr
