// Package model 定义 Pulse Pro 的统一指标模型（SRS 附录 G.2 / E.3）。
// 平台差异只体现在能力清单与 platform 字段，前端与服务端只依赖 metricKey 与统一字段。
package model

// Quality 取值（G.2）：与能力清单的 support 级别是两套维度，不得混用。
const (
	QAvailable         = "available"
	QVerified          = "verified"
	QUnavailable       = "unavailable"
	QPermissionDenied  = "permission_denied"
	QError             = "error"
	QNotRequested      = "not_requested"
)

// Support 能力级别（G.3 CapabilityEntry）。
const (
	Supported                = "supported"
	Partial                  = "partial"
	Unsupported              = "unsupported"
	RequiresNativeValidation = "requires_native_validation"
)

// Attribution 进程/设备归因（G.2）。
type Attribution struct {
	ProcessID   int    `json:"processId"`
	ProcessName string `json:"processName,omitempty"`
	GPUIndex    *int   `json:"gpuIndex,omitempty"`
	Device      string `json:"device,omitempty"`
	CoreID      *int   `json:"coreId,omitempty"`
}

// Sample 统一采样结构（G.2）。缺失值 Value=nil（JSON null / CSV nan），真实 0 保留。
type Sample struct {
	TS          int64        `json:"ts"` // UTC 毫秒
	Platform    string       `json:"platform"`
	NodeID      string       `json:"nodeId"`
	MetricKey   string       `json:"metricKey"`
	Value       *float64     `json:"value"`
	Unit        string       `json:"unit"`
	Quality     string       `json:"quality"`
	Source      string       `json:"source"`
	Estimate    bool         `json:"estimate,omitempty"`
	Attribution *Attribution `json:"attribution,omitempty"`
	Seq         uint64       `json:"seq"`
}

// Val 便捷取值。
func (s Sample) Val() float64 {
	if s.Value == nil {
		return 0
	}
	return *s.Value
}

// Null 构造缺失值样本。
func Null(key string, unit, quality, source string, ts int64, platform, nodeID string) Sample {
	return Sample{TS: ts, Platform: platform, NodeID: nodeID, MetricKey: key,
		Value: nil, Unit: unit, Quality: quality, Source: source}
}

// F 构造可用值样本。
func F(key string, v float64, unit, source string, ts int64, platform, nodeID string) Sample {
	return Sample{TS: ts, Platform: platform, NodeID: nodeID, MetricKey: key,
		Value: &v, Unit: unit, Quality: QAvailable, Source: source}
}

// CapabilityEntry 单个 metricKey 的能力登记（G.3）。
type CapabilityEntry struct {
	MetricKey           string `json:"metricKey"`
	Support             string `json:"support"`
	RequiredPrivilege   string `json:"requiredPrivilege,omitempty"`
	DefaultIntervalMs   int    `json:"defaultIntervalMs"`
	ProcessAttributable bool   `json:"processAttributable"`
	Controllable        bool   `json:"controllable"`
	Source              string `json:"source"`
	Note                string `json:"note,omitempty"`
}

// CapabilityReport 能力清单（G.3）。
type CapabilityReport struct {
	Platform      string              `json:"platform"`
	NodeID        string              `json:"nodeId"`
	KernelOrBuild string              `json:"kernelOrBuild"`
	GeneratedAt   int64               `json:"generatedAt"`
	Entries       []CapabilityEntry   `json:"entries"`
}

// ProcessInfo 进程摘要（2.2 / E.2）。
type ProcessInfo struct {
	PID         int     `json:"pid"`
	Name        string  `json:"name"`
	PPID        int     `json:"ppid"`
	CPUUtilPct  float64 `json:"cpuPercent"`
	MemRSSBytes int64   `json:"memRssBytes"`
	Cmdline     string  `json:"cmdline,omitempty"`
}