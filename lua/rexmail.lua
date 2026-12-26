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
--            The names are open, tab, split, float and account. Nothing is
--            bound that is not named here.

local M = {}

local flavor = "dev.rexmail.inbox"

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

  local function tab(account)
    check(rex.session.new_window({ layout = layout(account) }))
  end

  local function list_accounts()
    local argv = { bin, "--list-accounts", "--json" }
    if opts.config then
      argv[#argv + 1] = "--config"
      argv[#argv + 1] = opts.config
    end
    local result = check(rex.exec(argv, { timeout = 10 }))
    if not result.ok then
      error(result.stderr, 0)
    end
    return check(rex.json.decode(result.stdout))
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
        local listed = list_accounts()
        if #listed == 1 then
          tab(listed[1].name)
          return
        end
        local items = {}
        for i, account in ipairs(listed) do
          items[i] = { id = account.name, title = account.name, subtitle = account.email }
        end
        local chosen, why, detail = rex.ui.pick({ title = "Mail account", items = items })
        if chosen then
          tab(chosen)
        elseif why ~= "cancelled" then
          error("rexmail: cannot ask which account: " .. (detail or why), 0)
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
end

return M
