//go:build darwin

package main

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const rusageInfoFlavorV4 = 4

// rusageInfoV4 mirrors struct rusage_info_v4 from <sys/resource.h>. Only the
// fields up to ri_phys_footprint are used, but the full size is kept because
// proc_pid_rusage fills the whole structure for the requested flavor.
type rusageInfoV4 struct {
	UUID                    [16]byte
	UserTime                uint64
	SystemTime              uint64
	PkgIdleWkups            uint64
	InterruptWkups          uint64
	Pageins                 uint64
	WiredSize               uint64
	ResidentSize            uint64
	PhysFootprint           uint64
	ProcStartAbstime        uint64
	ProcExitAbstime         uint64
	ChildUserTime           uint64
	ChildSystemTime         uint64
	ChildPkgIdleWkups       uint64
	ChildInterruptWkups     uint64
	ChildPageins            uint64
	ChildElapsedAbstime     uint64
	DiskIOBytesRead         uint64
	DiskIOBytesWritten      uint64
	CPUTimeQosDefault       uint64
	CPUTimeQosMaintenance   uint64
	CPUTimeQosBackground    uint64
	CPUTimeQosUtility       uint64
	CPUTimeQosLegacy        uint64
	CPUTimeQosUserInitiated uint64
	CPUTimeQosUserInteract  uint64
	BilledSystemTime        uint64
	ServicedSystemTime      uint64
	LogicalWrites           uint64
	LifetimeMaxPhys         uint64
	Instructions            uint64
	Cycles                  uint64
	BilledEnergy            uint64
	ServicedEnergy          uint64
	IntervalMaxPhys         uint64
	RunnableTime            uint64
}

var (
	procPidRusageOnce sync.Once
	procPidRusageFn   func(int32, int32, unsafe.Pointer) int32
	procPidRusageErr  error
)

func loadProcPidRusage() error {
	procPidRusageOnce.Do(func() {
		lib, err := purego.Dlopen("/usr/lib/libproc.dylib", purego.RTLD_NOW)
		if err != nil {
			procPidRusageErr = err
			return
		}
		purego.RegisterLibFunc(&procPidRusageFn, lib, "proc_pid_rusage")
	})
	return procPidRusageErr
}

func physicalFootprintBytes(pid int) (int64, error) {
	if pid <= 0 {
		return 0, fmt.Errorf("invalid pid %d", pid)
	}
	if err := loadProcPidRusage(); err != nil {
		return 0, err
	}
	var info rusageInfoV4
	ret := procPidRusageFn(int32(pid), rusageInfoFlavorV4, unsafe.Pointer(&info))
	if ret != 0 {
		return 0, fmt.Errorf("proc_pid_rusage(%d) failed", pid)
	}
	return int64(info.PhysFootprint), nil
}
