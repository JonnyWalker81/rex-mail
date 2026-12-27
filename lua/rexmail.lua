-- rex-mail in Rex: declares the plugin and adds actions that open the mail
-- block. Put this file next to init.lua and add
--
--   require("rexmail").setup{ bin = "/absolute/path/to/rex-mail" }
--
-- Options of setup:
--   bin      the rex-mail executable, as an absolute path. Required.
--   config   the config file, as an absolute path, when it is not
--            ~/.config/rex-mail/config.toml
--   account  the account to open; the first one in the file when left out
--   keys     keys to bind, such as { open = "alt+m", float = "alt+shift+m" }.
--            The names are open, tab, split, float, account, unread, pause,
--            popout_tab, popout_float, handoff and reply. Nothing is bound that
--            is not named here.
--   mode     a key that enters the key mode "mail", such as "alt+cmd+m". In it,
--            o opens, t opens a tab, s a split, f a floating layer, a asks which
--            account, u lists unread mail, r replies to the focused mail block's
--            message and p pauses the new-mail mark; Escape leaves. No mode is
--            declared when this is left out.

local M = {}

local flavor = "dev.rexmail.inbox"

-- The key of each action in the mode "mail".
local mode_keys = {
  o = "open",
  t = "tab",
  s = "split",
  f = "float",
  a = "account",
  u = "unread",
  p = "pause",
  r = "reply",
}

-- check returns the result of a Rex call, or raises its error.
local function check(result, err)
  if result == nil then
    error(err, 0)
  end
  return result
end

function M.setup(opts)
  opts = opts or {}
  local bin = opts.bin
  if type(bin) ~= "string" or bin:sub(1, 1) ~= "/" then
    error("rexmail: setup needs bin, the absolute path of rex-mail", 2)
  end

  rex.plugin({
    name = "rexmail",
    command = { bin },
    settings = opts.config and { config = opts.config } or nil,
  })

  local function layout(account)
    account = account or opts.account
    return rex.layout.block({ flavor = flavor, options = account and { account = account } or nil })
  end

  -- mail_blocks lists the mail blocks, those of the action's session first.
  local function mail_blocks(ctx)
    local sessions = { ctx.session_id }
    for _, session in ipairs(check(rex.call("session.list", {})).sessions) do
      if session.session_id ~= ctx.session_id then
        sessions[#sessions + 1] = session.session_id
      end
    end
    local found = {}
    for _, session_id in ipairs(sessions) do
      for _, block in ipairs(check(rex.session.list_blocks({ session_id = session_id })).blocks) do
        if block.flavor == flavor then
          found[#found + 1] = { session_id = session_id, block_id = block.block_id, placement = block.placement }
        end
      end
    end
    return found
  end

  -- call runs a method of a mail block. A block that was opened before rex-mail
  -- gained the method does not have it, and this returns nil and an error.
  local function call(block, method, args)
    return rex.call("dev.rexmail." .. method,
      { session_id = block.session_id, block_id = block.block_id, args = args })
  end

  -- pick asks which of items, and returns nil if the person chose none.
  local function pick(spec)
    local chosen, why, detail = rex.ui.pick(spec)
    if not chosen and why ~= "cancelled" then
      error("rexmail: cannot ask: " .. (detail or why), 0)
    end
    return chosen
  end

  local function tab(account)
    check(rex.session.new_window({ layout = layout(account) }))
  end

  -- ask runs rex-mail with a flag that prints JSON.
  local function ask(flag, timeout, ...)
    local argv = { bin, flag, "--json", ... }
    if opts.config then
      argv[#argv + 1] = "--config"
      argv[#argv + 1] = opts.config
    end
    local result = check(rex.exec(argv, { timeout = timeout }))
    if not result.ok then
      error(result.stderr, 0)
    end
    return check(rex.json.decode(result.stdout))
  end

  -- the_focused is the mail block that the action was run on.
  local function the_focused(ctx)
    for _, block in ipairs(mail_blocks(ctx)) do
      if block.block_id == ctx.block_id then
        return block
      end
    end
    error("rexmail: focus a mail block first", 0)
  end

  -- on_focused runs a method on the mail block that the action was run on.
  local function on_focused(ctx, method, args)
    check(call(the_focused(ctx), method, args))
  end

  local actions = {
    open = {
      title = "Mail: Open",
      description = "Focus the mail block of this session, or open one in a new tab.",
      run = function()
        for _, block in ipairs(check(rex.session.list_blocks({})).blocks) do
          if block.flavor == flavor and block.placement == "placed" then
            check(rex.session.focus_block({ block_id = block.block_id }))
            return
          end
        end
        tab()
      end,
    },
    tab = {
      title = "Mail: Open in New Tab",
      run = function()
        tab()
      end,
    },
    split = {
      title = "Mail: Open in Split",
      run = function(ctx)
        check(rex.session.new_split({
          anchor_id = ctx.block_id,
          direction = "horizontal",
          side = "after",
          focus = true,
          layout = layout(),
        }))
      end,
    },
    float = {
      title = "Mail: Open Floating",
      run = function()
        check(rex.session.new_layer({ bounds = { 0.08, 0.08, 0.84, 0.84 }, focus = true, layout = layout() }))
      end,
    },
    account = {
      title = "Mail: Open Account…",
      description = "Choose an account and open it in a new tab.",
      run = function()
        local listed = ask("--list-accounts", 10)
        if #listed == 1 then
          tab(listed[1].name)
          return
        end
        local items = {}
        for i, account in ipairs(listed) do
          items[i] = { id = account.name, title = account.name, subtitle = account.email }
        end
        local chosen = pick({ title = "Mail account", items = items })
        if chosen then
          tab(chosen)
        end
      end,
    },
    unread = {
      title = "Mail: Unread…",
      description = "Choose from the unread mail of every account's inbox.",
      run = function(ctx)
        local listed = ask("--list-unread", 70)
        local items = {}
        for i, m in ipairs(listed) do
          items[i] = { id = tostring(i), title = m.subject, subtitle = m.account .. " · " .. m.from, detail = m.shown }
        end
        local chosen = pick({
          title = "Unread mail",
          placeholder = #items == 0 and "No unread mail" or "Filter by account, sender or subject",
          items = items,
        })
        if not chosen then
          return
        end
        local m = listed[tonumber(chosen)]
        local message = { account = m.account, folder = m.folder, uidvalidity = m.uidvalidity, uid = m.uid }
        for _, block in ipairs(mail_blocks(ctx)) do
          if block.session_id == ctx.session_id and block.placement == "placed" then
            if call(block, "goto", message) then
              check(rex.session.focus_block({ block_id = block.block_id }))
              return
            end
          end
        end
        check(rex.session.new_window({
          layout = rex.layout.block({ flavor = flavor, options = { message = message, view = "reader" } }),
        }))
      end,
    },
    popout_tab = {
      title = "Mail: Message in New Tab",
      description = "Open the focused mail block's message in a tab of its own.",
      run = function(ctx)
        on_focused(ctx, "popout", {})
      end,
    },
    popout_float = {
      title = "Mail: Message Floating",
      description = "Open the focused mail block's message in a floating layer.",
      run = function(ctx)
        on_focused(ctx, "popout", { float = true })
      end,
    },
    reply = {
      title = "Mail: Quick Reply…",
      description = "Type a short reply to the focused mail block's message, which the block then shows for you to confirm.",
      run = function(ctx)
        local block = the_focused(ctx)
        local at = check(call(block, "current", {}))
        local m = at.output or at
        local shown = ask("--reply-info", 70, "--account", m.account, "--folder", m.folder,
          "--uidvalidity", string.format("%d", m.uidvalidity), "--uid", string.format("%d", m.uid))
        local to = "1 recipient, "
        if shown.recipients ~= 1 then
          to = string.format("%d recipients, first ", shown.recipients)
        end
        local text, why, detail = rex.ui.input({
          title = "Reply to " .. to .. shown.first .. " · the mail block asks before it sends",
        })
        if not text then
          if why ~= "cancelled" then
            error("rexmail: cannot ask: " .. tostring(detail or why), 0)
          end
          return
        end
        if text:match("%S") then
          check(call(block, "quick_reply", { account = m.account, folder = m.folder, uidvalidity = m.uidvalidity,
            uid = m.uid, text = text }))
        end
      end,
    },
    handoff = {
      title = "Mail: Hand Message to Agent",
      description = "Run the [handoff] command of config.toml beside the mail block, on its current message.",
      run = function(ctx)
        on_focused(ctx, "handoff", {})
      end,
    },
    pause = {
      title = "Mail: Pause New-Mail Mark",
      description = "Stop new mail marking a tab for a while, or let it again.",
      run = function(ctx)
        local block = mail_blocks(ctx)[1]
        if not block then
          error("rexmail: open a mail block first; with none, no tab is marked", 0)
        end
        local chosen = pick({
          title = "Pause the new-mail mark",
          items = {
            { id = "30m", title = "30 minutes", icon = "clock" },
            { id = "1h", title = "1 hour", icon = "clock" },
            { id = "tomorrow", title = "Until tomorrow", subtitle = "9:00", icon = "clock" },
            { id = "off", title = "Resume", icon = "star" },
          },
        })
        if chosen then
          check(call(block, "pause", { ["for"] = chosen }))
        end
      end,
    },
  }

  for name, action in pairs(actions) do
    action.name = "rexmail_" .. name
    action.category = "Mail"
    action.keywords = "mail email inbox rexmail"
    rex.action(action)
  end

  for name, key in pairs(opts.keys or {}) do
    -- A mistake here should not stop the rest of init.lua.
    if actions[name] then
      rex.bind(key, "rexmail_" .. name)
    else
      rex.log("warn", "rexmail: keys has no action " .. tostring(name))
    end
  end

  if opts.mode then
    -- Exclusive, so that a mistyped letter does not reach the program in the
    -- focused pane.
    rex.mode("mail", { exclusive = true })
    rex.bind(opts.mode, "client.mode.enter", { name = "mail", once = true })
    for key, name in pairs(mode_keys) do
      rex.bind("mail/" .. key, "rexmail_" .. name)
    end
    rex.bind("mail/escape", "client.mode.exit")
  end
end

return M
