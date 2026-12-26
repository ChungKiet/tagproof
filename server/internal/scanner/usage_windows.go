package scanner

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// accounting is JOBOBJECT_BASIC_ACCOUNTING_INFORMATION; times are in units of 100 ns.
type accounting struct {
	User, Kernel, PeriodUser, PeriodKernel int64
	Faults, Total, Active, Terminated      uint32
}

// watch puts the process in a job, which Windows then keeps the books of: whatever it starts belongs to it too.
func watch(pid int) func() Usage {
	none := func() Usage { return Usage{} }
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return none
	}
	p, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, p)
		_ = windows.CloseHandle(p)
	}
	if err != nil {
		_ = windows.CloseHandle(job)
		return none
	}
	return func() (u Usage) {
		defer windows.CloseHandle(job)
		var a accounting
		if windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&a)), uint32(unsafe.Sizeof(a)), nil) == nil {
			u.CPU = time.Duration(a.User+a.Kernel) * 100
		}
		var x windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		if windows.QueryInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&x)), uint32(unsafe.Sizeof(x)), nil) == nil {
			u.Memory = int64(x.PeakJobMemoryUsed)
		}
		return u
	}
}
