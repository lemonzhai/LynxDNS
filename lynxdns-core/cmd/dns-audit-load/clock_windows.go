//go:build windows

package main

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const benchmarkClock = "QueryPerformanceCounter"

var (
	benchmarkKernel    = windows.NewLazySystemDLL("kernel32.dll")
	performanceCounter = benchmarkKernel.NewProc("QueryPerformanceCounter")
	benchmarkFrequency = windowsCounter(benchmarkKernel.NewProc("QueryPerformanceFrequency"))
	benchmarkEpoch     = windowsCounter(performanceCounter)
)

func windowsCounter(proc *windows.LazyProc) int64 {
	var value int64
	if ok, _, err := proc.Call(uintptr(unsafe.Pointer(&value))); ok == 0 {
		panic(err)
	}
	return value
}

func benchmarkNow() time.Duration {
	ticks := windowsCounter(performanceCounter) - benchmarkEpoch
	seconds, rest := ticks/benchmarkFrequency, ticks%benchmarkFrequency
	return time.Duration(seconds)*time.Second + time.Duration(rest*int64(time.Second)/benchmarkFrequency)
}
