package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"rex-mail/internal/rexplugin"
	"rex-mail/internal/ui"
)

// methods is what a mail block offers to others, such as the Lua module.
func methods() map[string]rexplugin.Method {
	return map[string]rexplugin.Method{
		"goto": {
			Title:        "Go to a message",
			Description:  "Shows a message in the block and marks it read, as choosing it does.",
			InputSchema:  json.RawMessage(`{"type":"object",` + placeProperties + `,"required":["account","folder","uidvalidity","uid"],"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object"}`),
		},
		"handoff": {
			Title:        "Hand the message to a command",
			Description:  "Opens a terminal beside the block that runs the [handoff] command on the current message.",
			InputSchema:  json.RawMessage(`{"type":"object","additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object"}`),
		},
		"popout": {
			Title:        "Open the message in a block of its own",
			Description:  "Opens the block's current message in a tab, or a floating layer.",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"float":{"type":"boolean"}},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object"}`),
		},
		"current": {
			Title:        "Name the current message",
			Description:  "The account, folder and numbers of the message that the block is on.",
			InputSchema:  json.RawMessage(`{"type":"object","additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object"}`),
		},
		"quick_reply": {
			Title:        "Send a quick reply",
			Description:  "Sends text as a reply to a message, after the time in which z takes it back. to and subject are what rex-mail --reply-info gave.",
			InputSchema:  json.RawMessage(`{"type":"object",` + quickProperties + `,"required":["account","folder","uidvalidity","uid","to","text"],"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object"}`),
		},
		"pause": {
			Title:        "Pause the new-mail mark",
			Description:  "Stops new mail marking a tab, for every mail block of this plugin.",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{"for":{"enum":["30m","1h","tomorrow","off"]}},"required":["for"],"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object"}`),
		},
	}
}

// placeProperties names a message as the block option "message" and the method
// "goto" take it.
const placeProperties = `"properties":{"account":{"type":"string"},"folder":{"type":"string"},"uidvalidity":{"type":"integer"},"uid":{"type":"integer"},"view":{"enum":["list","reader","picture","source"]}}`

const quickProperties = `"properties":{"account":{"type":"string"},"folder":{"type":"string"},"uidvalidity":{"type":"integer"},"uid":{"type":"integer"},"to":{"type":"string"},"subject":{"type":"string"},"text":{"type":"string"}}`

// Call carries out a block method. It runs on the app's goroutine.
func (a *app) Call(method string, args json.RawMessage) (any, error) {
	switch method {
	case "goto":
		place := ui.Place{View: ui.ViewReader}
		if err := decode(args, &place); err != nil {
			return nil, err
		}
		a.update(ui.Go{Place: place, Chosen: true})
		return struct{}{}, nil
	case "handoff":
		a.update(ui.HandoffCurrent{})
		return struct{}{}, nil
	case "popout":
		var in struct {
			Float bool `json:"float"`
		}
		if err := decode(args, &in); err != nil {
			return nil, err
		}
		a.update(ui.PopOutCurrent{Float: in.Float})
		return struct{}{}, nil
	case "current":
		place, settled := a.model.Place()
		if !settled || place.UID == 0 {
			return nil, errors.New("there is no message to answer")
		}
		place.View, place.Query = "", ""
		return place, nil
	case "quick_reply":
		var in quickArgs
		if err := decode(args, &in); err != nil {
			return nil, err
		}
		if err := a.mail.quickReply(a.block, in); err != nil {
			return nil, err
		}
		return struct{}{}, nil
	case "pause":
		var in struct {
			For string `json:"for"`
		}
		if err := decode(args, &in); err != nil {
			return nil, err
		}
		until, err := pauseUntil(in.For, time.Now())
		if err != nil {
			return nil, err
		}
		a.mail.pause(until)
		return struct{}{}, nil
	}
	return nil, fmt.Errorf("no method %q", method)
}

// tomorrowHour is the time of day that "until tomorrow" ends at.
const tomorrowHour = 9

// pauseUntil is the end of a pause chosen at now, or zero to end one.
func pauseUntil(choice string, now time.Time) (time.Time, error) {
	switch choice {
	case "30m":
		return now.Add(30 * time.Minute), nil
	case "1h":
		return now.Add(time.Hour), nil
	case "tomorrow":
		year, month, day := now.Date()
		return time.Date(year, month, day+1, tomorrowHour, 0, 0, 0, now.Location()), nil
	case "off":
		return time.Time{}, nil
	}
	return time.Time{}, fmt.Errorf("cannot pause for %q: want 30m, 1h, tomorrow or off", choice)
}
