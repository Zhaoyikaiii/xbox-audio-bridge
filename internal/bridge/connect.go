package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"xboxpipe/internal/config"
	"xboxpipe/internal/transport"
	"xboxpipe/internal/xal"
	"xboxpipe/internal/xhome"
)

type connection struct {
	console    xhome.Console
	service    *xhome.Client
	transfer   func(context.Context) (string, error)
	readStatus func(context.Context) (xal.ConsoleStatus, error)
}

func Consoles(ctx context.Context, auth xal.Client) ([]xhome.Console, error) {
	list, _, err := resolve(ctx, auth, nil, new(sync.Mutex))
	return list, err
}

func resolve(ctx context.Context, auth xal.Client, o *Options, refreshMu *sync.Mutex) ([]xhome.Console, *connection, error) {
	tokens, err := auth.Credentials(ctx, false)
	if err != nil {
		return nil, nil, err
	}
	// Chat SDP can race keepalive. Serialize refreshes and token rotation.
	var tokenMu sync.Mutex
	service := &xhome.Client{HTTP: auth.HTTP, Base: tokens.BaseURI, Bearer: func(ctx context.Context, force bool) (string, error) {
		tokenMu.Lock()
		defer tokenMu.Unlock()
		if force || !tokens.Valid(time.Now()) {
			refreshMu.Lock()
			fresh, err := auth.Credentials(ctx, force)
			refreshMu.Unlock()
			o.diagnostic("credentials refresh after_401=%t result=%q", force, result(err))
			if err != nil {
				return "", err
			}
			tokens = fresh
		}
		return tokens.GS, nil
	}}
	list, err := service.Consoles(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(list) == 0 {
		return nil, nil, errors.New("no consoles found, enable Remote Play and check the account")
	}

	if o == nil {
		return list, nil, nil
	}
	console, err := choose(list, o.Console, tokens.LastConsole)
	if err != nil {
		return nil, nil, err
	}
	if tokens.LastConsole != console.ID {
		tokens.LastConsole = console.ID
		if err = auth.Store.Save(tokens); err != nil {
			return nil, nil, err
		}
	}
	var reader *xal.ConsoleReader
	readStatus := func(ctx context.Context) (xal.ConsoleStatus, error) {
		if reader == nil {
			// Serialize token rotation without delaying keepalives that
			// already have a valid streaming ticket.
			refreshMu.Lock()
			var err error
			reader, err = auth.NewConsoleReader(ctx)
			refreshMu.Unlock()
			if err != nil {
				return xal.ConsoleStatus{}, err
			}
		}
		status, err := reader.Read(ctx, console.ID)
		if transport.IsStatus(err, 401) || transport.IsStatus(err, 403) {
			reader = nil
		}
		return status, err
	}
	return list, &connection{console: console, service: service, readStatus: readStatus, transfer: func(ctx context.Context) (string, error) {
		// A previous status check may have rotated the stored credential.
		refreshMu.Lock()
		current, err := auth.Store.Load()
		refreshMu.Unlock()
		if err != nil {
			return "", err
		}
		return auth.Transfer(ctx, current.Refresh)
	}}, nil
}

func (b *Controller) connect(ctx context.Context) (*connection, error) {
	store, err := config.Default()
	if err != nil {
		return nil, err
	}
	client, err := transport.Client(b.opts.Proxy)
	if err != nil {
		return nil, err
	}
	_, conn, err := resolve(ctx, xal.Client{HTTP: client, Store: store}, &b.opts, &b.refreshMu)
	if err != nil {
		client.CloseIdleConnections()
	}
	return conn, err
}

func choose(list []xhome.Console, name, last string) (xhome.Console, error) {
	if name == "" {
		if len(list) == 1 {
			return list[0], nil
		}
		for _, c := range list {
			if last != "" && c.ID == last {
				return c, nil
			}
		}
		return xhome.Console{}, errors.New("multiple consoles, choose --console ID from consoles")
	}
	for _, c := range list {
		if strings.EqualFold(name, c.ID) {
			return c, nil
		}
	}
	var matches []xhome.Console
	for _, c := range list {
		if strings.EqualFold(name, c.Name) {
			matches = append(matches, c)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	return xhome.Console{}, fmt.Errorf("no unique console %q, specify an ID from consoles", name)
}
