//go:build benchprofile

package main

import (
	"fmt"
	"os"
	"runtime"
	"runtime/pprof"
)

func init() {
	cpu, heap := os.Getenv("SHINSOKU_CPUPROFILE"), os.Getenv("SHINSOKU_MEMPROFILE")
	var f *os.File
	if cpu != "" {
		var err error
		if f, err = os.Create(cpu); err != nil {
			fmt.Fprintln(os.Stderr, "shinsoku: cpu profile:", err)
		} else if err := pprof.StartCPUProfile(f); err != nil {
			fmt.Fprintln(os.Stderr, "shinsoku: cpu profile:", err)
		}
	}
	stopProfiles = func() {
		if f != nil {
			pprof.StopCPUProfile()
			_ = f.Close()
		}
		if heap == "" {
			return
		}
		h, err := os.Create(heap)
		if err != nil {
			fmt.Fprintln(os.Stderr, "shinsoku: alloc profile:", err)
			return
		}
		runtime.GC()
		if err := pprof.Lookup("allocs").WriteTo(h, 0); err != nil {
			fmt.Fprintln(os.Stderr, "shinsoku: alloc profile:", err)
		}
		_ = h.Close()
	}
}
