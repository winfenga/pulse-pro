//go:build !windows

package provider

// 非 Windows 平台：windows provider 的工厂桩（PDH/D3DKMT/WMI 绑定只在 Windows 编译）。
// auto 在 Windows 上选 windows provider；其它平台选 windows 时如实报错，不静默回落。

import "fmt"

func newWindowsProvider(cfg Config) (Provider, error) {
	return nil, fmt.Errorf("provider windows：需在 Windows 上构建/运行（GOOS=windows）")
}
