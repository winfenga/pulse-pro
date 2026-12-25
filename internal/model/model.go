// Package model 定义 Pulse Pro 的统一指标模型（SRS 附录 G.2 / E.3）。
// 平台差异只体现在能力清单与 platform 字段，前端与服务端只依赖 metricKey 与统一字段。
package model

// Quality 取值（G.2）：与能力清单的 support 级别是两套维度，不得混用。
const (
	QAvailable        = "available"
	QVerified         = "verified"
	QUnavailable      = "unavailable"
	QPermissionDenied = "permission_denied"
	QError            = "error"
	QNotRequested     = "not_requested"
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
	MetricKey           string     `json:"metricKey"`
	Support             string     `json:"support"`
	RequiredPrivilege   string     `json:"requiredPrivilege,omitempty"`
	DefaultIntervalMs   int        `json:"defaultIntervalMs"`
	ProcessAttributable bool       `json:"processAttributable"`
	Controllable        bool       `json:"controllable"`
	Source              string     `json:"source"`
	Note                string     `json:"note,omitempty"`
	Embed               *EmbedInfo `json:"embed,omitempty"` // I.6：嵌入探测结果（嵌入类组件用）
}

// EmbedInfo 嵌入探测结果（I.6 / H.6 状态机）。
type EmbedInfo struct {
	Status           string   `json:"status"` // embeddable / embeddable_sameorigin / needs_optin / blocked / official_embed / mixed_content / auth_required / unknown
	DetectedHeaders  []string `json:"detectedHeaders,omitempty"`
	SameSite         bool     `json:"sameSite"`
	RequiresAuth     bool     `json:"requiresAuth"`
	OfficialEmbedURL string   `json:"officialEmbedUrl,omitempty"`
	SuggestedMode    string   `json:"suggestedMode"` // iframe / webview / snapshot / link / widget
	ProbedAt         int64    `json:"probedAt,omitempty"`
	Note             string   `json:"note,omitempty"`
}

// CapabilityReport 能力清单（G.3）。
type CapabilityReport struct {
	Platform      string            `json:"platform"`
	NodeID        string            `json:"nodeId"`
	KernelOrBuild string            `json:"kernelOrBuild"`
	GeneratedAt   int64             `json:"generatedAt"`
	Entries       []CapabilityEntry `json:"entries"`
}

// ProcessInfo 进程摘要（2.2 / E.2）。
// M2：多维占用（CPU / RSS / PSS / IO / 线程）供进程表与堆叠归因排序（2.2「多维排序」）。
type ProcessInfo struct {
	PID         int     `json:"pid"`
	Name        string  `json:"name"`
	PPID        int     `json:"ppid"`
	CPUUtilPct  float64 `json:"cpuPercent"`
	MemRSSBytes int64   `json:"memRssBytes"`
	MemPSSBytes int64   `json:"memPssBytes,omitempty"`  // smaps_rollup Pss（无权限则省略，不补 0）
	IOResBytes  int64   `json:"ioReadBytes,omitempty"`  // /proc/pid/io 累计读字节（快照值，非速率）
	IOWrBytes   int64   `json:"ioWriteBytes,omitempty"` // /proc/pid/io 累计写字节
	Threads     int     `json:"threads,omitempty"`
	Cmdline     string  `json:"cmdline,omitempty"`
}

// Alert（2.3 智能诊断与告警 / L.3 alerts）。
// 分级 info/warn/critical；状态 active/cleared；静音与持续时长如实回报，不靠颜色单独承载语义。
type Alert struct {
	ID        string  `json:"id"` // 规则键：metricKey + op + level，去重与静音用
	MetricKey string  `json:"metricKey"`
	Level     string  `json:"level"` // info | warn | critical
	State     string  `json:"state"` // active | cleared
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
	Unit      string  `json:"unit"`
	DurationS int     `json:"durationS"` // 已持续秒数（2.3「持续 N 秒才触发」）
	Muted     bool    `json:"muted"`
	Message   string  `json:"message"`   // 人话解释（2.3）
	StartedAt int64   `json:"startedAt"` // ms epoch
	UpdatedAt int64   `json:"updatedAt"`
	NodeID    string  `json:"nodeId"`
}

// 告警分级常量（2.3）。
const (
	LInfo     = "info"
	LWarn     = "warn"
	LCritical = "critical"
	AActive   = "active"
	ACleared  = "cleared"
)
