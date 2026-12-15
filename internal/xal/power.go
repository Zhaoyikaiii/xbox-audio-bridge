package xal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"xboxpipe/internal/transport"
)

const managementURL = "https://xccs.xboxlive.com"

var (
	ErrRemoteDisabled = errors.New("Xbox remote management disabled")
	ErrPowerRejected  = errors.New("Xbox rejected the power command")
	ErrPowerUnknown   = errors.New("Xbox power command not confirmed")
)

// XCCS uses an Xbox Live ticket, not the xHome streaming bearer. Keep it
// in memory for just this operation.
func (c Client) managementAuth(ctx context.Context) (string, error) {
	t, err := c.Store.Load()
	if err != nil {
		return "", err
	}
	access, err := c.refreshAccess(ctx, &t)
	if err != nil {
		return "", err
	}
	prefix := "t="
	if t.AuthMode == msalAuthMode {
		prefix = "d="
	}
	ticket, err := c.exchangeXSTS(ctx, prefix+access, "http://xboxlive.com")
	if err != nil {
		return "", err
	}
	users := ticket.DisplayClaims.XUI
	if len(users) != 1 || users[0].UHS == "" {
		return "", errors.New("missing Xbox user claim")
	}
	return "XBL3.0 x=" + users[0].UHS + ";" + ticket.Token, nil
}

type commandStatus struct{ ErrorCode string }

func (s commandStatus) check() error {
	switch s.ErrorCode {
	case "OK":
		return nil
	case "RemoteManagementDisabled", "XboxNotPaired":
		return ErrRemoteDisabled
	case "":
		return ErrPowerUnknown
	default:
		return ErrPowerRejected
	}
}

// ConsolePower sends one normal power command. The Xbox power settings
// decide whether TurnOff enters Sleep or energy-saving shutdown.
func (c Client) ConsolePower(ctx context.Context, id string, wake bool) error {
	if strings.TrimSpace(id) == "" {
		return ErrPowerRejected
	}
	auth, err := c.managementAuth(ctx)
	if err != nil {
		return err
	}
	command := "TurnOff"
	if wake {
		command = "WakeUp"
	}
	body, err := json.Marshal(object{
		"destination": "Xbox", "type": "Power", "command": command,
		"sessionId": uuid.NewString(), "sourceId": "com.microsoft.smartglass",
		"parameters": []object{{}}, "linkedXboxId": id,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, managementURL+"/commands", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-xbl-contract-version", "4")
	req.Header.Set("skillplatform", "RemoteManagement")
	req.Header.Set("MS-CV", randomString(12)+".1")
	var reply struct {
		Status commandStatus
		OpID   string
	}
	if _, err := transport.Do(c.HTTP, req, &reply); err != nil {
		return err
	}
	if err := reply.Status.check(); err != nil {
		return err
	}
	if reply.OpID == "" {
		return ErrPowerUnknown
	}
	return c.waitPower(ctx, auth, id, reply.OpID)
}

// HTTP acceptance alone doesn't establish that the console responded.
// Only poll the operation ID, never retry a power command automatically.
func (c Client) waitPower(ctx context.Context, auth, id, op string) error {
	for attempt := 0; attempt < 10; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, managementURL+"/opStatus", nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", auth)
		req.Header.Set("x-xbl-contract-version", "3")
		req.Header.Set("x-xbl-opId", op)
		req.Header.Set("x-xbl-deviceId", id)
		req.Header.Set("MS-CV", randomString(12)+".1")
		var reply struct {
			Status       commandStatus
			OpStatusList []struct {
				OpID, OperationStatus string
			}
		}
		if _, err := transport.Do(c.HTTP, req, &reply); err != nil {
			return errors.Join(ErrPowerUnknown, err)
		}
		if err := reply.Status.check(); err != nil {
			return err
		}
		for _, item := range reply.OpStatusList {
			if !strings.EqualFold(item.OpID, op) {
				continue
			}
			switch item.OperationStatus {
			case "Succeeded":
				return nil
			case "Error", "OffConsoleError":
				return ErrPowerRejected
			case "TimedOut":
				return ErrPowerUnknown
			}
		}
	}
	return ErrPowerUnknown
}
