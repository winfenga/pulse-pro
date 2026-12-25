// Package provider 采集层抽象（SRS 附录 E.3 / D.4）。
// 五种实现：linux_native、windows_native、wsl（尽力而为）、mock（合成）、replay（回放，M2 起）。
// 约束：不得用估算值冒充精确读数（estimate 如实标注）；不得把 unavailable 编码为 0；不得吞掉普通错误。
package provider

import (
	"context"
	"fmt"
	"os"
	"runtime"

	"pulsepro/internal/model"
)

type Config struct {
	NodeID      string
	IntervalMs  int
	SessionPath string // replay：会话 NDJSON 文件（M6）
	Debug       bool   // -debug：provider 内部分拍计时日志（M8 N2 开销定位）
}

// Provider 是所有平台实现的统一签名（G.3 的语言无关契约的 Go 表达）。
type Provider interface {
	Name() string // linux / windows / wsl / mock / replay
	Platform() string
	Capabilities() []model.CapabilityEntry
	Start(ctx context.Context) error
	Stop() error
	// Collect 取一次全量快照（subscribe 语义的批量形式）。
	Collect(ctx context.Context) ([]model.Sample, error)
	Processes(ctx context.Context) ([]model.ProcessInfo, error)
	// ProcessSamples 每进程归因样本（M2 / 2.2）：metricKey 固定域 process.* 与 power.process.estimate，
	// 每条必须带 Attribution.ProcessID/ProcessName，供按进程分环与堆叠面积图（§6.11）。
	// 不可得时返回 nil（不补 0）。
	ProcessSamples(ctx context.Context) ([]model.Sample, error)
}

// New 工厂：auto 按平台选（Windows → windows；Linux 且有 /proc → linux；否则 mock）。
func New(name string, cfg Config) (Provider, error) {
	if name == "" || name == "auto" {
		switch {
		case runtime.GOOS == "windows":
			name = "windows"
		default:
			if _, err := os.Stat("/proc/stat"); err == nil {
				name = "linux"
			} else {
				name = "mock"
			}
		}
	}
	switch name {
	case "linux":
		return NewLinuxProvider(cfg), nil
	case "windows":
		return newWindowsProvider(cfg)
	case "mock":
		return NewMockProvider(cfg), nil
	case "replay":
		if cfg.SessionPath == "" {
			return nil, fmt.Errorf("provider replay: 需要会话文件（-session）")
		}
		return NewReplayProvider(cfg, cfg.SessionPath), nil
	default:
		panic("provider: unknown name " + name)
	}
}
