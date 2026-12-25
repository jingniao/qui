package deployment

import (
	"encoding/json"
	"fmt"
	pb "proxycontrol/pkg/contracts/agentpb"
	"proxycontrol/pkg/contracts/applydiag"
	"strings"
)

// Only panel-owned text may be stored. Agents are a separate trust boundary.
func safeFailureReason(result *pb.ApplyResult) string {
	if result.Success {
		return ""
	}
	if result.FailureReason == "" {
		return ""
	}
	var d applydiag.Detail
	if len(result.FailureReason) > 1024 || json.Unmarshal([]byte(result.FailureReason), &d) != nil {
		return failureDescriptions[result.FailureReason]
	}
	var lines []string
	switch d.Core {
	case "xray", "sing-box", "gost", "nginx":
		lines = append(lines, "核心："+d.Core)
	}
	if stage := stages[d.Stage]; stage != "" {
		lines = append(lines, "阶段："+stage)
	}
	switch d.Network {
	case "tcp", "tcp4", "tcp6", "udp", "udp4", "udp6":
		if d.Port > 0 {
			lines = append(lines, fmt.Sprintf("涉及端口：%s %d", strings.ToUpper(d.Network), d.Port))
		}
	}
	switch d.Section {
	case "inbounds", "outbounds", "endpoints", "services":
		if d.Index >= 0 && d.Index <= 99999 {
			lines = append(lines, fmt.Sprintf("配置项：%s[%d]", d.Section, d.Index))
		}
	}
	if d.Line > 0 && d.Line <= 9999999 && d.Column > 0 && d.Column <= 9999999 {
		lines = append(lines, fmt.Sprintf("配置位置：第 %d 行，第 %d 列", d.Line, d.Column))
	}
	if d.Exit > 0 && d.Exit <= 255 {
		lines = append(lines, fmt.Sprintf("进程退出码：%d", d.Exit))
	}
	if reason := failureDescriptions[d.Reason]; reason != "" {
		lines = append(lines, "原因："+reason)
	} else {
		lines = append(lines, "原因："+failureDescriptions["unknown"])
	}
	if result.Code == "rollback_failed" {
		lines = append(lines, "回滚失败，请核对节点运行状态。")
	} else if result.RolledBack {
		lines = append(lines, "节点已回滚。")
	}
	return strings.Join(lines, "\n")
}

var stages = map[string]string{
	"bind":           "启动核心（绑定监听地址）",
	"compile_failed": "解析下发配置", "render_failed": "生成核心配置", "validation_failed": "核心配置校验",
	"start_failed": "启动核心", "stop_failed": "停止原核心", "health": "启动后健康检查",
	"apply_failed": "应用配置", "rollback_failed": "回滚", "persistence_failed": "保存生效版本",
	"rule_set_prepare_failed": "准备规则集", "rule_set_activate_failed": "激活规则集",
	"revision_store_failed": "写入版本文件", "storage_preflight_failed": "存储预检", "host_network_failed": "应用主机网络配置",
}
var failureDescriptions = map[string]string{
	"unknown_inbound_protocol":  "核心无法识别入站协议，请检查 inbounds 的 protocol 字段和核心版本。",
	"unknown_outbound_protocol": "核心无法识别出站协议，请检查 outbounds 的 protocol 字段和核心版本。",
	"unknown_config_id":         "核心无法识别配置类型（unknown config id）。",
	"files":                     "打开的文件数达到限制（EMFILE）。",
	"not_permitted":             "系统不允许此操作（EPERM）。",
	"executable":                "未找到核心可执行文件，请核对安装位置。",
	"dns":                       "域名解析失败（no such host）。",
	"unreachable":               "网络不可达（ENETUNREACH）。",
	"expired":                   "证书已过期，请核对证书有效期与系统时钟。",
	"authority":                 "证书签发机构不受信任，请检查证书链。",
	"certificate":               "证书加载失败，请检查证书文件和格式。",
	"field":                     "配置含未知字段，请核对核心版本与配置格式。",
	"syntax":                    "解析配置时遇到非法字符。",
	"early_exit":                "核心进程在启动确认前退出，请结合退出码查看节点日志。",
	"port_busy":                 "监听地址或端口已被占用（EADDRINUSE），请检查该版本配置中的监听端口。",
	"bind_address":              "无法绑定指定地址，请核对服务器网卡地址。",
	"permission":                "操作权限不足（EACCES），请检查核心进程的访问权限。",
	"disk_full":                 "设备空间不足，请检查磁盘空间和可用 inode。",
	"missing_file":              "找不到所需文件或目录。",
	"refused":                   "连接被拒绝（ECONNREFUSED），请检查目标服务是否已启动。",
	"timeout":                   "操作超时。",
	"decode":                    "无法解析下发的配置。",
	"rule_set_prepare_failed":   "规则集准备失败。",
	"rule_set_activate_failed":  "规则集激活失败。",
	"render_failed":             "无法生成核心配置。",
	"validation_failed":         "核心配置校验未通过。",
	"start_failed":              "核心启动或启动后的健康检查失败。",
	"stop_failed":               "无法停止原有核心进程。",
	"rollback_failed":           "恢复上一版本失败，请检查当前核心状态。",
	"persistence_failed":        "无法保存生效版本。",
	"unknown":                   "未能识别具体原因，请按版本号查看节点本地 Agent 日志。",
}
