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
	ErrStillOn        = errors.New("Xbox still reports power on")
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

// PowerError identifies the failing step without exposing console IDs or server messages.
type PowerError struct {
	Stage string
	Err   error
}

func (e *PowerError) Error() string { return "console power: " + e.Stage + " failed" }
func (e *PowerError) Unwrap() error { return e.Err }

func serverFailure(err error) bool {
	var status *transport.StatusError
	return errors.As(err, &status) && status.Code >= 500 && status.Code < 600
}

// ConsolePower sends one normal power command. The Xbox power settings
// decide whether TurnOff enters Sleep or energy-saving shutdown.
func (c Client) ConsolePower(ctx context.Context, id string, wake bool) error {
	if strings.TrimSpace(id) == "" {
		return ErrPowerRejected
	}
	r, err := c.NewConsoleReader(ctx)
	if err != nil {
		return &PowerError{"auth", err}
	}
	return r.Power(ctx, id, wake)
}

// Power uses the same management ticket for submission and verification.
func (r *ConsoleReader) Power(ctx context.Context, id string, wake bool) error {
	if strings.TrimSpace(id) == "" {
		return ErrPowerRejected
	}
	op, err := r.submitPower(ctx, id, wake)
	stage := "command"
	if err == nil {
		stage = "operation"
		err = r.waitPower(ctx, id, op)
	}
	if err != nil {
		// A 5xx response or missing acknowledgement can arrive after the
		// command reached the console. Only read back state, never POST again.
		if !wake && ctx.Err() == nil && (serverFailure(err) || errors.Is(err, ErrPowerUnknown)) {
			stateErr := r.confirmPowerOff(ctx, id)
			if stateErr == nil {
				return nil
			}
			err = errors.Join(err, stateErr)
		}
		return &PowerError{stage, err}
	}
	if !wake {
		if err := r.confirmPowerOff(ctx, id); err != nil {
			return &PowerError{"state", err}
		}
	}
	return nil
}

func (r *ConsoleReader) submitPower(ctx context.Context, id string, wake bool) (string, error) {
	command := "TurnOff"
	// TurnOff has no arguments. Encode [] explicitly, not null or a
	// placeholder argument. Keep the existing WakeUp wire format.
	params := []object{}
	if wake {
		command = "WakeUp"
		params = []object{{}}
	}
	body, err := json.Marshal(object{
		"destination": "Xbox", "type": "Power", "command": command,
		"sessionId": uuid.NewString(), "sourceId": "com.microsoft.smartglass",
		"parameters": params, "linkedXboxId": id,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, managementURL+"/commands", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", r.auth)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("x-xbl-contract-version", "4")
	req.Header.Set("skillplatform", "RemoteManagement")
	req.Header.Set("MS-CV", randomString(12)+".1")
	var reply struct {
		Status commandStatus
		OpID   string
	}
	if _, err := transport.Do(r.http, req, &reply); err != nil {
		return "", err
	}
	if err := reply.Status.check(); err != nil {
		return "", err
	}
	if reply.OpID == "" {
		return "", ErrPowerUnknown
	}
	return reply.OpID, nil
}

// A successful command can precede a power state change. These reads
// never resubmit the power command.
func (r *ConsoleReader) confirmPowerOff(ctx context.Context, id string) error {
	return r.checkStandby(ctx, id, []int{0, 2, 4, 6, 8})
}

// WaitForStandby tolerates a stale On value after the console itself
// disconnects. Poll less often during the second minute. This is a
// read-only check and must not start a new streaming session.
func (r *ConsoleReader) WaitForStandby(ctx context.Context, id string) error {
	check, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	return r.checkStandby(check, id, []int{0, 3, 7, 12, 20, 30, 45, 60, 75, 90, 105, 115})
}

func (r *ConsoleReader) checkStandby(ctx context.Context, id string, seconds []int) error {
	var state string
	start := time.Now()
	for i, offset := range seconds {
		if delay := time.Until(start.Add(time.Duration(offset) * time.Second)); delay > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(delay):
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s, err := r.readDevice(ctx, id)
		if err != nil {
			if serverFailure(err) && i+1 < len(seconds) {
				continue
			}
			return errors.Join(ErrPowerUnknown, err)
		}
		state = strings.ToLower(s.Power)
		switch state {
		case "standby", "sleep", "connectedstandby", "off":
			return nil
		}
	}
	if state == "on" {
		return ErrStillOn
	}
	return ErrPowerUnknown
}

// HTTP acceptance alone doesn't establish that the console responded.
// Only poll the operation ID, never retry a power command automatically.
func (r *ConsoleReader) waitPower(ctx context.Context, id, op string) error {
	failures := 0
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
		req.Header.Set("Authorization", r.auth)
		req.Header.Set("x-xbl-contract-version", "3")
		req.Header.Set("x-xbl-opId", op)
		req.Header.Set("x-xbl-deviceId", id)
		req.Header.Set("MS-CV", randomString(12)+".1")
		var reply struct {
			Status       commandStatus
			OpStatusList []struct {
				OpID, OperationStatus string
				Succeeded             *bool
			}
		}
		if _, err := transport.Do(r.http, req, &reply); err != nil {
			failures++
			if serverFailure(err) && failures < 3 && attempt < 9 {
				continue
			}
			return errors.Join(ErrPowerUnknown, err)
		}
		failures = 0
		if err := reply.Status.check(); err != nil {
			return err
		}
		for _, item := range reply.OpStatusList {
			if !strings.EqualFold(item.OpID, op) {
				continue
			}
			switch item.OperationStatus {
			case "Succeeded":
				if item.Succeeded != nil && !*item.Succeeded {
					return ErrPowerRejected
				}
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
