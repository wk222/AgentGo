//go:build windows

package browsercontrol

import (
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	lifetimeOnce sync.Once
	lifetimeJob  windows.Handle
	lifetimeErr  error
)

// bindToParentLifetime puts a started browser into a job object that Windows
// closes when this process ends in any way, including being killed, and closing
// the job ends the browser. Without it a killed AgentGo leaves a headless browser
// behind that keeps the profile directory locked. Breakaway stays allowed so the
// browser's own sandbox can still place its children in jobs of their own.
func bindToParentLifetime(cmd *exec.Cmd) error {
	lifetimeOnce.Do(func() {
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			lifetimeErr = err
			return
		}
		var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			_ = windows.CloseHandle(job)
			lifetimeErr = err
			return
		}
		lifetimeJob = job
	})
	if lifetimeErr != nil {
		return lifetimeErr
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proc)
	return windows.AssignProcessToJobObject(lifetimeJob, proc)
}
