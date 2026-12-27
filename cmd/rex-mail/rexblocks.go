package main

import (
	"context"
	"encoding/json"

	"rex-mail/internal/ui"
)

// A plugin cannot ask for blocks over its control pipe, so these run "rex do"
// with REX_BLOCK set to the mail block, which puts what they make in the
// session that holds it now.

const popOutScript = `local layout = rex.layout.block({ flavor = "dev.rexmail.inbox", options = rex.args.options })
local made, err
if rex.args.float then
  made, err = rex.session.new_layer({ bounds = { 0.15, 0.075, 0.7, 0.85 }, focus = true, layout = layout })
else
  made, err = rex.session.new_window({ layout = layout })
end
if not made then error(err, 0) end`

// popOut opens a block of only one message, in a tab or a floating layer.
func popOut(block string, cmd ui.PopOut) error {
	place := cmd.Place
	view := place.View
	place.View, place.Query = "", ""
	return rexDo(block, popOutScript, map[string]any{
		"float":   cmd.Float,
		"options": map[string]any{"message": place, "view": view, "only": true},
	})
}

// rex.session_id is of the session that holds REX_BLOCK now.
const closeScript = `local ok, err = rex.call("block.close", { session_id = rex.session_id, block_id = rex.args.block })
if not ok then error(err, 0) end`

// closeBlock closes the block, and with it a tab or layer that held no other.
func closeBlock(block string) error {
	return rexDo(block, closeScript, map[string]any{"block": block})
}

// rexDo runs a Lua script on the block's server, with args as rex.args.
func rexDo(block, script string, args any) error {
	encoded, err := json.Marshal(args)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), openTimeout)
	defer cancel()
	_, err = rexCommand(ctx, []string{"REX_BLOCK=" + block}, "do", "-e", script, "--args", string(encoded))
	return err
}
