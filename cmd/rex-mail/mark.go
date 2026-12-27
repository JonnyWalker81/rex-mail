package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const markTimeout = 30 * time.Second

// markTab has every Rex app that is connected to the block's server mark the
// tab that holds the block unread, as its "Mark Tabs as Unread" does. That
// shows a dot and makes no sound and no notification.
func markTab(session, block string) error {
	ctx, cancel := context.WithTimeout(context.Background(), markTimeout)
	defer cancel()
	call := func(method string, params, result any) error {
		encoded, err := json.Marshal(params)
		if err != nil {
			return err
		}
		out, err := rexCommand(ctx, nil, "api", "call", method, string(encoded))
		if err != nil || result == nil {
			return err
		}
		return json.Unmarshal(out, result)
	}

	var apps struct {
		Clients []struct {
			ID string `json:"client_id"`
		} `json:"clients"`
	}
	if err := call("client.list", map[string]any{"kinds": []string{"app"}}, &apps); err != nil {
		return fmt.Errorf("list the Rex apps: %w", err)
	}
	var failed []error
	for _, app := range apps.Clients {
		err := call("client.perform", map[string]any{
			"client_id":  app.ID,
			"action":     "client.tab.unread",
			"session_id": session,
			"block_id":   block,
			"args":       map[string]any{"session_id": session, "block_id": block, "unread": true},
		}, nil)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", app.ID, err))
		}
	}
	return errors.Join(failed...)
}
