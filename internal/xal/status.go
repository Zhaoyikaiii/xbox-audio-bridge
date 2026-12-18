package xal

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"xboxpipe/internal/transport"
)

// ConsoleStatus contains only the values shown in the tray. Absent feature
// flags and missing drive sizes must not be shown as "disabled" or "full".
type ConsoleStatus struct {
	Power, Playback   string
	Remote, Streaming *bool
	Free, Total       uint64
}

type ConsoleReader struct {
	http *http.Client
	auth string
}

// NewConsoleReader obtains one read session. Keep its ticket in memory only
// for the lifetime of the streaming connection.
func (c Client) NewConsoleReader(ctx context.Context) (*ConsoleReader, error) {
	ticket, err := c.managementAuth(ctx)
	if err != nil {
		return nil, err
	}
	return &ConsoleReader{http: c.HTTP, auth: ticket}, nil
}

func (r *ConsoleReader) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, managementURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", r.auth)
	req.Header.Set("x-xbl-contract-version", "4")
	req.Header.Set("skillplatform", "RemoteManagement")
	req.Header.Set("MS-CV", randomString(12)+".1")
	_, err = transport.Do(r.http, req, out)
	return err
}

var errConsoleMissing = errors.New("selected console missing from status response")

func (r *ConsoleReader) readDevice(ctx context.Context, id string) (ConsoleStatus, error) {
	if strings.TrimSpace(id) == "" || id == "." || id == ".." {
		return ConsoleStatus{}, errConsoleMissing
	}
	var list struct {
		Status commandStatus
		Result []struct {
			ID, PowerState                                   string
			RemoteManagementEnabled, ConsoleStreamingEnabled *bool
			StorageDevices                                   []struct {
				IsDefault bool
				// XCCS encodes byte counts as JSON doubles, including a .0 suffix.
				FreeSpaceBytes, TotalSpaceBytes *float64
			}
		}
	}
	if err := r.get(ctx, "/lists/devices?queryCurrentDevice=false&includeStorageDevices=true", &list); err != nil {
		return ConsoleStatus{}, err
	}
	if err := list.Status.check(); err != nil {
		return ConsoleStatus{}, err
	}
	for _, d := range list.Result {
		if !strings.EqualFold(d.ID, id) {
			continue
		}
		s := ConsoleStatus{Power: d.PowerState, Remote: d.RemoteManagementEnabled, Streaming: d.ConsoleStreamingEnabled}
		for _, drive := range d.StorageDevices {
			if !drive.IsDefault || drive.FreeSpaceBytes == nil || drive.TotalSpaceBytes == nil {
				continue
			}
			free, total := *drive.FreeSpaceBytes, *drive.TotalSpaceBytes
			if free >= 0 && free <= total && total > 0 && total <= 1<<53 {
				s.Free, s.Total = uint64(free), uint64(total)
				break
			}
		}
		return s, nil
	}
	return ConsoleStatus{}, errConsoleMissing
}

func (r *ConsoleReader) Read(ctx context.Context, id string) (ConsoleStatus, error) {
	s, err := r.readDevice(ctx, id)
	if err != nil {
		return ConsoleStatus{}, err
	}
	// Media metadata is optional and may be unavailable while gaming.
	var detail struct {
		Status            commandStatus
		ID, PlaybackState string
	}
	if err := r.get(ctx, "/consoles/"+url.PathEscape(id), &detail); err == nil && detail.Status.check() == nil && strings.EqualFold(detail.ID, id) {
		s.Playback = detail.PlaybackState
	}
	return s, nil
}
