//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	createSuspended                     = 0x0004
	processSetQuota                     = 0x0100
	threadSuspendResume                 = 0x0002
	snapshotThreads                     = 0x0004
	jobObjectBasicAccountingInformation = 1
	jobObjectExtendedLimitInformation   = 9
	jobObjectLimitKillOnJobClose        = 0x2000
)

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	createJobObject     = kernel32.NewProc("CreateJobObjectW")
	setJobInformation   = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJob  = kernel32.NewProc("AssignProcessToJobObject")
	terminateJobObject  = kernel32.NewProc("TerminateJobObject")
	queryJobInformation = kernel32.NewProc("QueryInformationJobObject")
	thread32First       = kernel32.NewProc("Thread32First")
	thread32Next        = kernel32.NewProc("Thread32Next")
	openThread          = kernel32.NewProc("OpenThread")
	resumeThread        = kernel32.NewProc("ResumeThread")
)

type jobBasicLimits struct {
	perProcessUserTimeLimit int64
	perJobUserTimeLimit     int64
	limitFlags              uint32
	minimumWorkingSetSize   uintptr
	maximumWorkingSetSize   uintptr
	activeProcessLimit      uint32
	affinity                uintptr
	priorityClass           uint32
	schedulingClass         uint32
}

type jobExtendedLimits struct {
	basic                 jobBasicLimits
	_                     [8 - unsafe.Sizeof(uintptr(0))]byte
	ioCounters            [6]uint64
	processMemoryLimit    uintptr
	jobMemoryLimit        uintptr
	peakProcessMemoryUsed uintptr
	peakJobMemoryUsed     uintptr
}

type jobAccounting struct {
	totalUserTime             int64
	totalKernelTime           int64
	thisPeriodTotalUserTime   int64
	thisPeriodTotalKernelTime int64
	totalPageFaultCount       uint32
	totalProcesses            uint32
	activeProcesses           uint32
	totalTerminatedProcesses  uint32
}

type threadEntry struct {
	size           uint32
	usage          uint32
	threadID       uint32
	ownerProcessID uint32
	basePriority   int32
	deltaPriority  int32
	flags          uint32
}

func runSubprocess(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	job, _, callErr := createJobObject.Call(0, 0)
	if job == 0 {
		return fmt.Errorf("CreateJobObjectW: %w", callErr)
	}
	closeJob := sync.OnceValue(func() error { return syscall.CloseHandle(syscall.Handle(job)) })
	defer closeJob()

	limits := jobExtendedLimits{basic: jobBasicLimits{limitFlags: jobObjectLimitKillOnJobClose}}
	ok, _, callErr := setJobInformation.Call(job, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits))
	if ok == 0 {
		return fmt.Errorf("SetInformationJobObject: %w", callErr)
	}

	// Assign the process before it can create children. exec closes the
	// primary thread handle, so resume it via a thread snapshot.
	var attrs syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attrs = *cmd.SysProcAttr
	}
	attrs.CreationFlags |= createSuspended
	cmd.SysProcAttr = &attrs
	cmd.Cancel = nil // The job owns cancellation, including descendant processes.
	// Bound exec's pipe drain when a caller supplies a non-file writer.
	if cmd.WaitDelay <= 0 {
		cmd.WaitDelay = time.Second
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	pid := uint32(cmd.Process.Pid)
	if err := assignJobProcess(job, pid); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	if err := ctx.Err(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	if err := resumeJobProcess(pid); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}

	finished := make(chan struct{})
	jobDone := make(chan error, 1)
	go func() {
		select {
		case <-ctx.Done():
		case <-finished:
		}
		stopErr := stopJob(ctx, job)
		// Closing also kills the tree if explicit termination failed.
		jobDone <- errors.Join(stopErr, closeJob())
	}()
	waitErr := cmd.Wait()
	close(finished)
	jobErr := <-jobDone
	return errors.Join(waitErr, jobErr, ctx.Err())
}

func assignJobProcess(job uintptr, pid uint32) error {
	process, err := syscall.OpenProcess(processSetQuota|syscall.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("OpenProcess: %w", err)
	}
	defer syscall.CloseHandle(process)

	if ok, _, err := assignProcessToJob.Call(job, uintptr(process)); ok == 0 {
		return fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	return nil
}

func resumeJobProcess(pid uint32) error {
	snapshot, err := syscall.CreateToolhelp32Snapshot(snapshotThreads, 0)
	if err != nil {
		return fmt.Errorf("CreateToolhelp32Snapshot: %w", err)
	}
	defer syscall.CloseHandle(snapshot)

	var entry threadEntry
	for next := thread32First; ; next = thread32Next {
		entry.size = uint32(unsafe.Sizeof(entry))
		ok, _, err := next.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			return fmt.Errorf("find suspended thread for process %d: %w", pid, err)
		}
		if entry.ownerProcessID == pid {
			break
		}
	}

	thread, _, callErr := openThread.Call(threadSuspendResume, 0, uintptr(entry.threadID))
	if thread == 0 {
		return fmt.Errorf("OpenThread: %w", callErr)
	}
	defer syscall.CloseHandle(syscall.Handle(thread))
	if previous, _, err := resumeThread.Call(thread); uint32(previous) == ^uint32(0) {
		return fmt.Errorf("ResumeThread: %w", err)
	}
	return nil
}

func stopJob(ctx context.Context, job uintptr) error {
	if ok, _, err := terminateJobObject.Call(job, 1); ok == 0 {
		return fmt.Errorf("TerminateJobObject: %w", err)
	}
	// Wait for descendant exit before the caller removes the staging directory.
	deadline, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		var accounting jobAccounting
		ok, _, err := queryJobInformation.Call(job, jobObjectBasicAccountingInformation,
			uintptr(unsafe.Pointer(&accounting)), unsafe.Sizeof(accounting), 0)
		if ok == 0 {
			return fmt.Errorf("QueryInformationJobObject: %w", err)
		}
		if accounting.activeProcesses == 0 {
			return nil
		}
		select {
		case <-deadline.Done():
			return fmt.Errorf("wait for generator job processes to terminate: %w", deadline.Err())
		case <-poll.C:
		}
	}
}
