//go:build !windows

package main

import "time"

const benchmarkClock = "monotonic"

var benchmarkEpoch = time.Now()

func benchmarkNow() time.Duration { return time.Since(benchmarkEpoch) }
