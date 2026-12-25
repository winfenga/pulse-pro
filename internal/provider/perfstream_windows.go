//go:build windows

package provider

// WMI 性能计数器流（SRS E.2）：PDH 的通配实例数组在本机（Win11 26H2）返回 PDH_NO_DATA，
// 改用「一个常驻 powershell 循环 + Win32_PerfFormattedData_*」按 ~1s 推 JSON 行。
// 每实例数据（每核 CPU / 每进程 / GPU Engine / GPU 显存 / 磁盘 / 网卡）一次查询全拿，
// FormattedData 的速率由 WMI 自刷新，语义如实（source=wmi-perf，不冒充 PDH 原生）。

import (
	"bufio"
	"encoding/json"
	"io"
	"os/exec"
	"sync"
	"time"
)

type perfCoreRow struct {
	Name                 string  `json:"Name"`
	PercentProcessorTime float64 `json:"PercentProcessorTime"`
}

type perfProcRow struct {
	Name                 string  `json:"Name"`
	IDProcess            uint32  `json:"IDProcess"`
	PercentProcessorTime float64 `json:"PercentProcessorTime"`
	WorkingSet           uint64  `json:"WorkingSet"`
	PrivateBytes         uint64  `json:"PrivateBytes"`
	IOReadBytesPersec    float64 `json:"IOReadBytesPersec"`
	IOWriteBytesPersec   float64 `json:"IOWriteBytesPersec"`
	ThreadCount          uint32  `json:"ThreadCount"`
}

type perfGPUEngRow struct {
	Name                  string  `json:"Name"`
	UtilizationPercentage float64 `json:"UtilizationPercentage"`
}

type perfGPUMemRow struct {
	Name           string `json:"Name"`
	DedicatedUsage uint64 `json:"DedicatedUsage"`
	TotalCommitted uint64 `json:"TotalCommitted"`
}

type perfGPUProcRow struct {
	Name           string `json:"Name"`
	DedicatedUsage uint64 `json:"DedicatedUsage"`
}

type perfDiskRow struct {
	Name                 string  `json:"Name"`
	DiskReadBytesPersec  float64 `json:"DiskReadBytesPersec"`
	DiskWriteBytesPersec float64 `json:"DiskWriteBytesPersec"`
	DiskReadsPersec      float64 `json:"DiskReadsPersec"`
	DiskWritesPersec     float64 `json:"DiskWritesPersec"`
}

type perfNetRow struct {
	Name                string  `json:"Name"`
	BytesReceivedPersec float64 `json:"BytesReceivedPersec"`
	BytesSentPersec     float64 `json:"BytesSentPersec"`
}

type perfSnap struct {
	Cores    []perfCoreRow
	Procs    []perfProcRow
	GPUEng   []perfGPUEngRow
	GPUMem   []perfGPUMemRow
	GPUProc  []perfGPUProcRow
	Disk     []perfDiskRow
	Net      []perfNetRow
	At       int64
	HaveData bool
}

const perfStreamScript = `$ErrorActionPreference='SilentlyContinue'
[Console]::OutputEncoding=[System.Text.Encoding]::UTF8
while($true){
 try {
  $o=[pscustomobject]@{
   cores=@(Get-CimInstance Win32_PerfFormattedData_PerfOS_Processor | Select-Object Name,PercentProcessorTime)
   procs=@(Get-CimInstance Win32_PerfFormattedData_PerfProc_Process | Select-Object Name,IDProcess,PercentProcessorTime,WorkingSet,PrivateBytes,IOReadBytesPersec,IOWriteBytesPersec,ThreadCount)
   gpueng=@(Get-CimInstance Win32_PerfFormattedData_GPUPerformanceCounters_GPUEngine | Select-Object Name,UtilizationPercentage)
   gpumem=@(Get-CimInstance Win32_PerfFormattedData_GPUPerformanceCounters_GPUAdapterMemory | Select-Object Name,DedicatedUsage,TotalCommitted)
   gpubymem=@(Get-CimInstance Win32_PerfFormattedData_GPUPerformanceCounters_GPUProcessMemory | Select-Object Name,DedicatedUsage)
   disk=@(Get-CimInstance Win32_PerfFormattedData_PerfDisk_PhysicalDisk | Select-Object Name,DiskReadBytesPersec,DiskWriteBytesPersec,DiskReadsPersec,DiskWritesPersec)
   net=@(Get-CimInstance Win32_PerfFormattedData_Tcpip_NetworkInterface | Select-Object Name,BytesReceivedPersec,BytesSentPersec)
  }
 } catch { Start-Sleep -Seconds 2; continue }
 # M8 N2：管道断开（Go 侧退出）→ 写出抛错即退，不再空转成孤儿 powershell
 try { $o | ConvertTo-Json -Compress -Depth 4 } catch { exit 0 }
 Start-Sleep -Milliseconds 700
}`

type perfLayer struct {
	mu     sync.Mutex
	latest perfSnap
	cmd    *exec.Cmd // M8 N2：常驻进程句柄，Stop 回收（断管后不再空转）
}

func (l *perfLayer) start() {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-Command", perfStreamScript)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	l.mu.Lock()
	l.cmd = cmd
	l.mu.Unlock()
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 || line[0] != '{' {
				continue
			}
			var s perfSnap
			if json.Unmarshal(line, &s) != nil {
				continue
			}
			s.At = time.Now().UnixMilli()
			s.HaveData = true
			l.mu.Lock()
			l.latest = s
			l.mu.Unlock()
		}
		_ = io.EOF
	}()
}

func (l *perfLayer) snapshot() perfSnap {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.latest
}

// stop M8 N2：回收常驻 powershell（Go 侧退出即 Kill，防孤儿累积——旧实现断管后脚本空转）。
func (l *perfLayer) stop() {
	l.mu.Lock()
	cmd := l.cmd
	l.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
