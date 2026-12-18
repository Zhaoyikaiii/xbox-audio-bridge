package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"

	"xboxpipe/internal/rtc"
	"xboxpipe/internal/transport"
	"xboxpipe/internal/xal"
	"xboxpipe/internal/xhome"
)

// Keep the file separate from verbose output. Raw errors, device names, ICE
// candidates and server messages can all contain private data.
func (o *Options) diagnostic(format string, args ...any) {
	if o != nil && o.Diagnostics != nil {
		o.Diagnostics.Printf(format, args...)
	}
}

func result(err error) string {
	var status *transport.StatusError
	var dns *net.DNSError
	var network net.Error
	var syntax *json.SyntaxError
	var value *json.UnmarshalTypeError
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, errProvisionStalled):
		return "provision_stalled"
	case errors.Is(err, xhome.ErrProvisionFailed):
		return "provision_failed"
	case errors.Is(err, errStreamUnavailable):
		return "stream_unavailable"
	case errors.Is(err, xhome.ErrSessionEnded):
		return "session_ended"
	case errors.Is(err, rtc.ErrConsoleDisconnected):
		return "console_disconnected"
	case errors.As(err, &status):
		return fmt.Sprintf("HTTP %d", status.Code)
	case errors.Is(err, xal.ErrRemoteDisabled):
		return "remote_management_disabled"
	case errors.Is(err, xal.ErrPowerRejected):
		return "power_rejected"
	case errors.Is(err, xal.ErrPowerUnknown):
		return "power_unconfirmed"
	case errors.Is(err, xal.ErrStillOn):
		return "console_still_on"
	case errors.As(err, &dns):
		return "dns"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.As(err, &network):
		if network.Timeout() {
			return "timeout"
		}
		return "network"
	case errors.As(err, &syntax), errors.As(err, &value):
		return "invalid_json"
	default:
		return "failed"
	}
}

func trayError(err error) string {
	var keep *keepaliveError
	var status *transport.StatusError
	isKeepalive := errors.As(err, &keep)
	login := strings.Contains(err.Error(), "run login")
	if errors.As(err, &status) {
		summary := result(err) + " · "
		switch {
		case rejected(err) && (login || errors.Is(err, xhome.ErrCredentials)):
			return summary + "请重新登录"
		case isKeepalive:
			switch status.Code {
			case 400:
				return summary + "保活请求无效"
			case 401:
				return summary + "保活认证失败"
			case 403:
				return summary + "保活被拒绝"
			}
			return summary + "保活失败"
		default:
			return summary + "连接失败"
		}
	}
	if login && result(err) == "failed" {
		return "请重新登录"
	}
	if isKeepalive {
		switch result(err) {
		case "timeout":
			return "保活超时"
		case "dns":
			return "保活失败 · 域名解析异常"
		case "network":
			return "保活失败 · 网络异常"
		case "invalid_json":
			return "保活失败 · 响应格式异常"
		}
		return "保活失败"
	}
	return err.Error()
}
