package guild

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const resourceScope = "CPU and memory use cgroup v2 limits (visible CPUs and system RAM if unlimited), disk is the data filesystem. CPU needs two samples."

type resourceSampler struct {
	last  time.Time
	usage float64
}

func number(text string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(text), 64)
	return v
}
func resourceFile(path string) string { b, _ := os.ReadFile(path); return string(b) }
func (s *resourceSampler) sample(path string) (cpu, memory, disk any) {
	const group = "/sys/fs/cgroup/"
	now := time.Now()
	cores := float64(runtime.NumCPU())
	if fields := strings.Fields(resourceFile(group + "cpu.max")); len(fields) == 2 && number(fields[0]) > 0 && number(fields[1]) > 0 {
		cores = min(cores, number(fields[0])/number(fields[1]))
	}
	for _, line := range strings.Split(resourceFile(group+"cpu.stat"), "\n") {
		if v, ok := strings.CutPrefix(line, "usage_usec "); ok {
			usage := number(v)
			if !s.last.IsZero() && usage >= s.usage {
				cpu = min(100., 100*(usage-s.usage)/1e6/now.Sub(s.last).Seconds()/cores)
			}
			s.last, s.usage = now, usage
		}
	}
	total := number(resourceFile(group + "memory.max"))
	if total == 0 {
		if fields := strings.Fields(resourceFile("/proc/meminfo")); len(fields) > 1 && fields[0] == "MemTotal:" {
			total = number(fields[1]) * 1024
		}
	}
	if used := number(resourceFile(group + "memory.current")); total > 0 && used > 0 {
		memory = 100 * used / total
	}
	var stat syscall.Statfs_t
	if syscall.Statfs(path, &stat) == nil && stat.Blocks > 0 {
		disk = 100 * float64(stat.Blocks-stat.Bfree) / float64(stat.Blocks)
	}
	return
}
