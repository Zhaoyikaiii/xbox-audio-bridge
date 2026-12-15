package tray

import (
	"fmt"
	"strings"

	"xboxpipe/internal/bridge"
)

const gib = 1 << 30

func consoleSummary(s bridge.State) string {
	if s.StatusChecked.IsZero() {
		return "正在读取主机状态…"
	}
	if s.StatusUnavailable {
		return "暂时无法读取主机状态"
	}
	status := s.ConsoleStatus
	power := "电源未知"
	switch strings.ToLower(status.Power) {
	case "on":
		power = "已开机"
	case "off":
		power = "已关机"
	case "standby", "sleep", "connectedstandby":
		power = "睡眠中"
	}
	if status.Total == 0 {
		return power + " · 空间未知"
	}
	return fmt.Sprintf("%s · %.1f GiB 可用", power, float64(status.Free)/gib)
}

func featureText(enabled *bool) string {
	if enabled == nil {
		return "未知"
	}
	if *enabled {
		return "已开启"
	}
	return "已关闭"
}

func playbackText(state string) string {
	switch strings.ToLower(state) {
	case "playing":
		return "播放中"
	case "paused":
		return "已暂停"
	case "stopped":
		return "已停止"
	case "buffering":
		return "缓冲中"
	}
	return "未知"
}

func (c *canvas) drawDetails(s bridge.State) {
	const yahei = "Microsoft YaHei UI"
	status := s.ConsoleStatus
	c.round(16, 82, 336, 65, 12, 0x25282d)
	c.round(30, 126, 308, 6, 3, 0x474c51)
	space := "空间未知"
	if status.Total > 0 {
		used := status.Total - status.Free
		space = fmt.Sprintf("已用 %.1f / %.1f GiB", float64(used)/gib, float64(status.Total)/gib)
		c.round(30, 126, 308*float64(used)/float64(status.Total), 6, 3, accent)
	}
	c.round(16, 157, 336, 76, 12, 0x25282d)
	c.round(184, 169, 1, 52, 0, 0x3a3e43)
	c.text(30, 88, 107, 30, left, primary, yahei, 13, 500, "默认存储")
	c.text(138, 88, 200, 30, right, secondary, yahei, 12, 400, space)
	pair := func(x, y int32, label, value string) {
		c.text(x, y, 69, 28, left, secondary, yahei, 12, 400, label)
		ink := uint32(primary)
		if value == "已开启" {
			ink = accent
		}
		c.text(x+69, y, 71, 28, right, ink, yahei, 12, 500, value)
	}
	loss := "--"
	if packets := s.AudioPackets + s.Lost; packets > 0 {
		loss = fmt.Sprintf("%.2f%%", 100*float64(s.Lost)/float64(packets))
	}
	pair(30, 165, "远程管理", featureText(status.Remote))
	pair(198, 165, "主机串流", featureText(status.Streaming))
	pair(30, 197, "媒体播放", playbackText(status.Playback))
	pair(198, 197, "音频丢包", loss)
	updated := "正在读取主机状态…"
	if s.StatusUnavailable {
		updated = "主机状态暂不可用，稍后自动重试"
	} else if !s.StatusChecked.IsZero() {
		updated = "主机状态更新于 " + s.StatusChecked.Format("15:04:05")
	}
	c.text(18, 236, 330, 28, center, secondary, yahei, 11, 400, updated)
}
