// agent.go：pulsed agent snapshot / query / audit（M13 SRS L.2：agent 不开桌面，
// CLI 直取 v2 信封快照；audit 子命令直读 /api/v1/audit 尾）。
// 鉴权：-token > 环境变量 PULSE_TOKEN > 无（401 时提示）。地址默认 127.0.0.1:8420。
// 参数扫描自写（坑：flag.FlagSet.Parse 不跳程序名、且遇首个位置参数即停 →
// 「子命令在前、flag 在后」的口径全落 default；手扫三者任意序）。
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type agentFlags struct {
	addr, token, scope, fields string
	sinceSeq, cursor, maxItems int64
	pretty                     bool
}

// parseAgentArgs：手扫 flag（-x v / -x=v / 布尔开关）与位置参数（子命令、query scope、audit limit）。
func parseAgentArgs(argv []string) (agentFlags, []string) {
	f := agentFlags{addr: "127.0.0.1:8420", maxItems: 20, pretty: true}
	strs := map[string]*string{"addr": &f.addr, "token": &f.token, "scope": &f.scope, "fields": &f.fields}
	i64s := map[string]*int64{"sinceSeq": &f.sinceSeq, "cursor": &f.cursor, "maxItems": &f.maxItems}
	bools := map[string]*bool{"pretty": &f.pretty}
	var pos []string
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		if !strings.HasPrefix(a, "-") || len(a) <= 1 {
			pos = append(pos, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		val, hasVal := "", false
		if j := strings.Index(name, "="); j >= 0 {
			val, hasVal, name = name[j+1:], true, name[:j]
		}
		next := func() string {
			if hasVal {
				return val
			}
			if i+1 < len(argv) {
				i++
				return argv[i]
			}
			return ""
		}
		switch {
		case strs[name] != nil:
			*strs[name] = next()
		case i64s[name] != nil:
			if v, err := strconv.ParseInt(next(), 10, 64); err == nil {
				*i64s[name] = v
			}
		case bools[name] != nil:
			if hasVal {
				*bools[name] = val != "false" && val != "0"
			} else {
				*bools[name] = true
			}
		default:
			pos = append(pos, a) // 未知 flag 容错回位置参数
		}
	}
	return f, pos
}

func cliAgent(argv []string) {
	f, pos := parseAgentArgs(argv)
	sub := "snapshot"
	if len(pos) > 0 {
		sub = pos[0]
	}
	// query <scope> / audit <limit>：位置参数覆盖对应 flag
	if sub == "query" && len(pos) > 1 {
		f.scope = pos[1]
	}
	if os.Getenv("PULSE_CLI_DEBUG") != "" {
		fmt.Fprintf(os.Stderr, "dbg sub=%q pos=%q flags=%+v\n", sub, pos, f)
	}
	token := f.token
	if token == "" {
		token = os.Getenv("PULSE_TOKEN")
	}

	get := func(path string, params url.Values) {
		if token != "" {
			params.Set("token", token)
		}
		u := "http://" + f.addr + path
		if len(params) > 0 {
			u += "?" + params.Encode()
		}
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Get(u)
		if err != nil {
			fmt.Fprintf(os.Stderr, "agent: %v（pulsed 在跑吗？-addr 对吗？）\n", err)
			os.Exit(1)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == 401 {
			fmt.Fprintln(os.Stderr, "agent: 401 unauthorized（-token 或 PULSE_TOKEN）")
			os.Exit(1)
		}
		var out any
		if json.Unmarshal(b, &out) == nil && f.pretty {
			pb, _ := json.MarshalIndent(out, "", " ")
			fmt.Println(string(pb))
			return
		}
		fmt.Println(string(b))
	}

	switch sub {
	case "audit":
		limit := "40"
		if len(pos) > 1 {
			limit = pos[1]
		}
		get("/api/v1/audit", url.Values{"limit": {limit}})
	case "snapshot", "query":
		params := url.Values{}
		if f.scope != "" {
			params.Set("scope", f.scope)
		}
		if strings.TrimSpace(f.fields) != "" {
			params.Set("fields", strings.TrimSpace(f.fields))
		}
		if f.sinceSeq > 0 {
			params.Set("sinceSeq", strconv.FormatInt(f.sinceSeq, 10))
		}
		if f.cursor > 0 {
			params.Set("cursor", strconv.FormatInt(f.cursor, 10))
		}
		if f.maxItems != 20 {
			params.Set("maxItems", strconv.FormatInt(f.maxItems, 10))
		}
		get("/api/v1/agent/snapshot", params)
	default:
		fmt.Fprintf(os.Stderr, "用法：pulsed agent snapshot|query [scope] [-addr -token -scope -fields -sinceSeq -cursor -maxItems -pretty]\n"+
			"      pulsed agent audit [limit]\n")
		os.Exit(2)
	}
}
