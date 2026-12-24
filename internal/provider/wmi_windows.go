//go:build windows

package provider

// Windows 适配层（SRS E.1 / E.8 认可的互操作路径）：
//   - WMI / CIM：系统、CPU、电池、磁盘型号、网卡、显卡（powershell Get-CimInstance，30s 缓存）
//   - powercfg /batteryreport：设计/满充容量 → 电池健康度（estimate=true）
//   - logman query providers：ETW 内核提供者探测（Windows 侧 eBPF 的等价角色，SRS E.6）
// 语义：WMI 是「外部程序读数」，source 一律标 wmi / powercfg / etw，不与 PDH 原生读数混同。

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type wmiOS struct {
	Caption              string `json:"Caption"`
	Version              string `json:"Version"`
	LastBootUpTime       string `json:"LastBootUpTime"`
	TotalVisibleMemoryKB uint64 `json:"TotalVisibleMemorySize"`
	FreePhysicalMemoryKB uint64 `json:"FreePhysicalMemory"`
}

type wmiCPU struct {
	Name        string `json:"Name"`
	MaxClockMHz uint32 `json:"MaxClockSpeed"`
	Cores       uint32 `json:"NumberOfCores"`
	Logical     uint32 `json:"NumberOfLogicalProcessors"`
}

type wmiBattery struct {
	Name             string `json:"Name"`
	DesignVoltageMV  uint32 `json:"DesignVoltage"`
	EstChargePercent uint32 `json:"EstimatedChargeRemaining"`
	BatteryStatus    int    `json:"BatteryStatus"`
	Status           string `json:"Status"`
}

type wmiDisk struct {
	Index         int    `json:"Index"`
	Model         string `json:"Model"`
	InterfaceType string `json:"InterfaceType"`
	Size          uint64 `json:"Size"`
}

type wmiNet struct {
	Name        string `json:"Name"`
	Description string `json:"InterfaceDescription"`
	Status      string `json:"Status"`
	LinkSpeed   string `json:"LinkSpeed"`
}

type wmiGPU struct {
	Name          string `json:"Name"`
	AdapterRAM    uint64 `json:"AdapterRAM"`
	DriverVersion string `json:"DriverVersion"`
}

type wmiInfo struct {
	OS   []wmiOS
	CPU  []wmiCPU
	Batt []wmiBattery
	Disk []wmiDisk
	Net  []wmiNet
	GPU  []wmiGPU
}

type batteryReport struct {
	DesignCapacityMWh     float64
	FullChargeCapacityMWh float64
	CycleCount            int
	OK                    bool
}

type wmiLayer struct {
	mu        sync.Mutex
	info      wmiInfo
	batt      batteryReport
	etw       map[string]bool
	fetchedAt time.Time
}

const wmiScript = `$ErrorActionPreference='SilentlyContinue'
[Console]::OutputEncoding=[System.Text.Encoding]::UTF8
$o=[pscustomobject]@{
 os=@(Get-CimInstance Win32_OperatingSystem | Select-Object Caption,Version,LastBootUpTime,TotalVisibleMemorySize,FreePhysicalMemory)
 cpu=@(Get-CimInstance Win32_Processor | Select-Object Name,MaxClockSpeed,NumberOfCores,NumberOfLogicalProcessors)
 batt=@(Get-CimInstance Win32_Battery | Select-Object Name,DesignVoltage,EstimatedChargeRemaining,BatteryStatus,Status)
 disk=@(Get-CimInstance Win32_DiskDrive | Select-Object Index,Model,InterfaceType,Size)
 net=@(Get-NetAdapter | Select-Object Name,InterfaceDescription,Status,LinkSpeed)
 gpu=@(Get-CimInstance Win32_VideoController | Select-Object Name,AdapterRAM,DriverVersion)
}
$o | ConvertTo-Json -Compress -Depth 4`

func runPS(script string) (string, bool) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-Command", script)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return "", false
	}
	return string(out), true
}

// refreshWMI 同步刷新一次（Start 与后台协程共用）。
func refreshWMI(w *wmiLayer) {
	raw, ok := runPS(wmiScript)
	if !ok {
		return
	}
	var info wmiInfo
	if err := json.Unmarshal([]byte(raw), &info); err != nil {
		return
	}
	w.mu.Lock()
	w.info = info
	w.fetchedAt = time.Now()
	w.mu.Unlock()

	// 电池报告（powercfg，XML）：健康度 = 满充 / 设计（estimate）
	tmp := filepath.Join(os.TempDir(), "pulse-battery-report.xml")
	if _, ok := runPS("$null = powercfg /batteryreport /xml /output '" + strings.ReplaceAll(tmp, "'", "") + "'"); ok {
		if b, err := os.ReadFile(tmp); err == nil {
			var rep struct {
				XMLName   xml.Name `xml:"BatteryReport"`
				Batteries struct {
					Battery []struct {
						DesignCapacity     float64 `xml:"DesignCapacity"`
						FullChargeCapacity float64 `xml:"FullChargeCapacity"`
						CycleCount         int     `xml:"CycleCount"`
						Energy             float64 `xml:"Energy"`
					} `xml:"Battery"`
				} `xml:"Batteries"`
			}
			if xml.Unmarshal(b, &rep) == nil && len(rep.Batteries.Battery) > 0 {
				br := rep.Batteries.Battery[0]
				w.mu.Lock()
				w.batt = batteryReport{DesignCapacityMWh: br.DesignCapacity,
					FullChargeCapacityMWh: br.FullChargeCapacity, CycleCount: br.CycleCount,
					OK: br.DesignCapacity > 0 && br.FullChargeCapacity > 0}
				w.mu.Unlock()
			}
		}
		os.Remove(tmp)
	}

	// ETW 内核提供者探测（logman）：Windows 侧承担 eBPF 等价角色（SRS E.6）
	if out, ok := runPS("logman query providers"); ok {
		etw := map[string]bool{}
		for _, p := range []string{"Microsoft-Windows-Kernel-Process",
			"Microsoft-Windows-Kernel-Disk", "Microsoft-Windows-Kernel-Network",
			"Microsoft-Windows-Kernel-File"} {
			etw[p] = strings.Contains(out, p)
		}
		w.mu.Lock()
		w.etw = etw
		w.mu.Unlock()
	}
}

// snapshot 返回最近一次 WMI 快照（未刷新过则 nil）。
func (w *wmiLayer) snapshot() (wmiInfo, batteryReport, map[string]bool, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.fetchedAt.IsZero() {
		return wmiInfo{}, batteryReport{}, nil, false
	}
	return w.info, w.batt, w.etw, true
}

// startWMIRefresher 后台每 30s 刷新（首次同步刷一次，避免启动即空）。
func startWMIRefresher(w *wmiLayer) {
	refreshWMI(w)
	go func() {
		for range time.Tick(30 * time.Second) {
			refreshWMI(w)
		}
	}()
}
