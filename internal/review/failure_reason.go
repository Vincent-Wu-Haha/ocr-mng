package review

import (
	"regexp"
	"strings"
)

// CLI stderr, HTTP bodies and git output can contain secrets and untrusted
// PR text. Only send known descriptions and a validated status code to chat.
var httpStatus = regexp.MustCompile(`(?i)\b(?:http(?:/\d(?:\.\d)?)?|status(?:[ _]code)?)[" :=]+([45]\d\d)\b`)

func failureReason(message string) string {
	msg := strings.ToLower(message)
	stage := "审查"
	for _, s := range []struct{ prefix, name string }{
		{"fetch pr:", "读取 PR"}, {"verify pr:", "复查 PR 状态"},
		{"post review:", "发布审查评论"}, {"approve review:", "批准 PR"},
		{"remove label:", "移除审查标签"}, {"mirror clone:", "克隆仓库"},
		{"mirror fetch:", "更新仓库镜像"}, {"worktree add", "检出审查版本"},
		{"resolve base:", "解析目标分支"}, {"ocr review", "OCR 审查"},
		{"incomplete automatic review", "OCR 审查"}, {"llm:", "加载模型配置"},
	} {
		if strings.HasPrefix(msg, s.prefix) {
			stage = s.name
			break
		}
	}

	if match := httpStatus.FindStringSubmatch(msg); match != nil {
		detail := map[string]string{
			"400": "请求参数有误", "401": "身份验证失败", "403": "权限不足",
			"404": "找不到资源", "408": "请求超时", "429": "请求受限或配额不足",
			"502": "网关错误", "503": "服务暂不可用", "504": "网关超时",
		}[match[1]]
		if detail == "" {
			detail = "接口返回错误"
		}
		return stage + "时" + detail + "（HTTP " + match[1] + "）"
	}
	for _, item := range []struct{ key, reason string }{
		{"deadline exceeded", "请求超时"}, {"timed out", "请求超时"}, {"timeout", "请求超时"},
		{"connection refused", "连接被拒绝"}, {"connection reset", "连接被重置"},
		{"no such host", "域名解析失败"}, {"x509:", "证书验证失败"},
		{"no space left", "磁盘空间不足"}, {"permission denied", "权限不足"},
		{"unauthorized", "身份验证失败"}, {"authentication failed", "身份验证失败"},
		{"invalid_api_key", "API 密钥无效"}, {"insufficient_quota", "模型配额不足"},
		{"too many requests", "请求触发限流"}, {"rate limit", "请求触发限流"}, {"context_length_exceeded", "输入超过模型上下文限制"},
		{"budget exceeded", "超出审查预算"}, {"parse ocr output", "无法解析 OCR 输出"},
		{"no such file or directory", "找不到所需文件"}, {"executable file not found", "找不到可执行文件"},
		{"signal: killed", "子进程被终止"}, {"database is locked", "数据库被锁定"},
	} {
		if strings.Contains(msg, item.key) {
			return stage + "时" + item.reason
		}
	}
	switch {
	case strings.HasPrefix(msg, "panic:"):
		return "审查进程发生内部异常"
	case msg == errRepoChanged.Error():
		return "仓库配置已变更或已停用"
	case strings.HasPrefix(msg, "comment posted but auto state save failed"):
		return "评论已发布，但保存审查进度失败"
	case strings.Contains(msg, "llm rotation set is empty"):
		return "尚未配置审查模型"
	case strings.Contains(msg, "no usable llm pair"):
		return "未找到可用的模型和服务商组合"
	case strings.Contains(msg, "has no api key"):
		return "模型服务商未配置 API 密钥"
	case strings.Contains(msg, "raw=0)"):
		return "OCR 未返回审查结果"
	case strings.HasPrefix(msg, "incomplete automatic review"), strings.HasPrefix(msg, "ocr review completed with"):
		return "OCR 未完整审查所有选中文件，已保留运行记录"
	case stage != "审查":
		return stage + "失败，详见运行记录"
	default:
		return "未识别的内部错误，详见运行记录"
	}
}
