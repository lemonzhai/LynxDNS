local json = require "luci.jsonc"

local PANEL_VERSION = "1.0.45"

module("luci.controller.lynxdns", package.seeall)

function index()
 entry({"admin", "services", "lynxdns", "console"}, call("console_proxy")).leaf = true
 entry({"admin", "services", "lynxdns", "api", "platform"}, call("guarded_api", "api_platform")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "version"}, call("guarded_api", "api_version")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "status"}, call("guarded_api", "api_status")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "restart"}, call("guarded_api", "api_restart")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "config"}, call("guarded_api", "api_config")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "config_reload"}, call("guarded_api", "api_config_reload")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "rules"}, call("guarded_api", "api_rules")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "rule"}, call("guarded_api", "api_rule")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "rules_order"}, call("guarded_api", "api_rules_order")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "dns_stats"}, call("guarded_api", "api_dns_stats")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "dns_cache"}, call("guarded_api", "api_dns_cache")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "dns_lookup"}, call("guarded_api", "api_dns_lookup")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "geo_status"}, call("guarded_api", "api_geo_status")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "geo_update"}, call("guarded_api", "api_geo_update")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "geo_sources"}, call("guarded_api", "api_geo_sources")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "geo_progress"}, call("guarded_api", "api_geo_progress")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "geo_history"}, call("guarded_api", "api_geo_history")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "service"}, call("guarded_api", "api_service")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "log_read"}, call("guarded_api", "api_log_read")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "ws_config"}, call("guarded_api", "api_ws_config")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "panel_info"}, call("guarded_api", "api_panel_info")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "log_retention"}, call("guarded_api", "api_log_retention")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "log_clear"}, call("guarded_api", "api_log_clear")).leaf = true
	entry({"admin", "services", "lynxdns", "api", "query_history"}, call("guarded_api", "api_query_history")).leaf = true
end

local allowed_methods = {
 api_platform={GET=true,POST=true},
 api_version={GET=true}, api_status={GET=true}, api_restart={POST=true},
 api_config={GET=true,PATCH=true}, api_config_reload={POST=true},
 api_rules={GET=true,POST=true}, api_rule={PUT=true,DELETE=true}, api_rules_order={POST=true},
 api_dns_stats={GET=true}, api_dns_cache={GET=true,DELETE=true}, api_dns_lookup={POST=true},
 api_geo_status={GET=true}, api_geo_update={POST=true}, api_geo_sources={GET=true},
 api_geo_progress={GET=true}, api_geo_history={GET=true}, api_service={GET=true,POST=true},
 api_log_read={GET=true}, api_ws_config={GET=true}, api_panel_info={GET=true},
 api_log_retention={GET=true,POST=true}, api_log_clear={DELETE=true}, api_query_history={GET=true}
}
local function lynxdns_access(context, writable)
 local session = context and context.authsession
 if not session then return false end
 local access = require("luci.util").ubus("session","access",{
  ubus_rpc_session=session, scope="access-group", object="luci-app-lynxdns", ["function"]=writable and "write" or "read"
 })
 return access and access.access
end

function guarded_api(action)
 local http = require "luci.http"
 local dispatcher = require "luci.dispatcher"
 local context = dispatcher.context
 local method = http.getenv("REQUEST_METHOD") or "GET"
 local function deny(code,message) http.status(code,message); json_response({code=code,message=message}) end
 if not allowed_methods[action] or not allowed_methods[action][method] then deny(405,"Method Not Allowed"); return end
 if not context or not context.authsession then deny(401,"Unauthorized"); return end
 local writable = method ~= "GET"
 if not lynxdns_access(context, writable) then deny(403,"Forbidden"); return end
 if writable then
  local supplied = http.getenv("HTTP_X_CSRF_TOKEN") or http.formvalue("token")
  if not context.authtoken or supplied ~= context.authtoken then deny(403,"Invalid CSRF token"); return end
 end
 return _M[action]()
end
local function encode(value)
 return (tostring(value):gsub("[^%w%-%._~]",function(c) return string.format("%%%02X",string.byte(c)) end))
end

function api_query_history()
	local http = require "luci.http"
	local limit = tonumber(http.formvalue("limit") or "100")
	local resp = core_api_call("GET", "/queries/recent?limit=" .. tostring(limit))
	if resp then
		json_response(resp)
	else
		json_response({ code = 500, message = "failed to fetch query history" })
	end
end

function get_api_config()
	local addr = "127.0.0.1"
	local port = "5335"
	local secret = ""

	local fs = require "nixio.fs"
	local content = fs.readfile("/etc/lynxdns/config.yaml")
	if content then
		local api_section = content:match("\napi:(.-)\n%a")
		if not api_section then
			api_section = content:match("\napi:(.*)")
		end
		if api_section then
			local a = api_section:match("addr:%s*[\"']([^\"']+)[\"']")
			if not a then a = api_section:match("addr:%s*(%S+)") end
			if a then addr = a end

			local p = api_section:match("port:%s*(%d+)")
			if p then port = p end

			secret = api_section:match("secret:%s*[\"']([^\"']*)[\"']")
			if secret == nil then
				secret = api_section:match("secret:%s*(%S+)")
			end
			if not secret then secret = "" end
		end
	end

	return {
		addr = addr,
		port = port,
		secret = secret
	}
end

function core_api_call(method, path, data)
	local api = get_api_config()
	local url = string.format("http://%s:%s/api/v1%s", api.addr, api.port, path)

 -- Execute curl with an argv vector. No user-controlled string is parsed by a shell.
 local nixio = require "nixio"
 if not ({ GET=true, POST=true, PATCH=true, PUT=true, DELETE=true })[method] then
  return { code=400, message="invalid method" }
 end
 if not api.addr:match("^[%x%.:]+$") or not tonumber(api.port) then
  return { code=500, message="invalid local API address" }
 end
 local host = api.addr
 if host:find(":", 1, true) then host = "[" .. host .. "]" end
 url = string.format("http://%s:%s/api/v1%s", host, api.port, path)
 local args = { "--silent", "--max-time", "5", "--noproxy", "*", "--request", method }
 if api.secret and api.secret ~= "" then
  args[#args+1] = "--header"; args[#args+1] = "Authorization: Bearer " .. api.secret
 end
 if data then
  local body = json.stringify(data)
  if #body > 65536 then return { code=413, message="request too large" } end
  args[#args+1] = "--header"; args[#args+1] = "Content-Type: application/json"
  args[#args+1] = "--data-binary"; args[#args+1] = body
 end
 args[#args+1] = "--url"; args[#args+1] = url
 local reader, writer = nixio.pipe()
 if not reader then return { code=500, message="pipe failed" } end
 local pid = nixio.fork()
 if pid == 0 then
  reader:close(); nixio.dup(writer, nixio.stdout); writer:close()
  local null = nixio.open("/dev/null", "r+")
  if null then nixio.dup(null,nixio.stdin); nixio.dup(null,nixio.stderr); null:close() end
  local curl = require("nixio.fs").access("/usr/bin/curl") and "/usr/bin/curl" or "/usr/sbin/curl"
  nixio.exec(curl, unpack(args))
  os.exit(127)
 end
 writer:close()
 if not pid then reader:close(); return { code=500, message="fork failed" } end
 local chunks, size = {}, 0
 while true do
  local chunk = reader:read(8192)
  if not chunk or #chunk == 0 then break end
  size = size + #chunk
  if size > 8388608 then nixio.kill(pid,15); break end
  chunks[#chunks+1] = chunk
 end
 reader:close(); nixio.waitpid(pid)
 if size > 8388608 then return { code=502, message="core response too large" } end
 local result = table.concat(chunks)

	if not result or result == "" then
		return { code = 500, message = "failed to connect to LynxDNS core", data = nil }
	end

	local parsed = json.parse(result)
	if not parsed then
		return { code = 500, message = "invalid response from LynxDNS core", data = nil }
	end

	return parsed
end

function json_response(data)
	local http = require "luci.http"
	http.prepare_content("application/json")
	http.write_json(data)
end

function read_request_body()
	local http = require "luci.http"
	local body = http.content()
 if body and #body > 65536 then return nil end
	if body and body ~= "" then
		return json.parse(body)
	end
	return nil
end

function api_version()
	json_response(core_api_call("GET", "/version"))
end

function api_status()
	json_response(core_api_call("GET", "/status"))
end

function api_restart()
	json_response(core_api_call("POST", "/restart"))
end

function api_config()
	local http = require "luci.http"
	local method = http.getenv("REQUEST_METHOD")

	if method == "GET" then
		json_response(core_api_call("GET", "/config"))
	elseif method == "PATCH" then
		local data = read_request_body()
		json_response(core_api_call("PATCH", "/config", data))
	else
		http.status(405, "Method Not Allowed")
		json_response({ code = 405, message = "method not allowed" })
	end
end

function api_config_reload()
	local http = require "luci.http"
	local method = http.getenv("REQUEST_METHOD")

	if method == "POST" then
		json_response(core_api_call("POST", "/config/reload"))
	else
		http.status(405, "Method Not Allowed")
		json_response({ code = 405, message = "method not allowed" })
	end
end

function api_rules()
	local http = require "luci.http"
	local method = http.getenv("REQUEST_METHOD")

	if method == "GET" then
		json_response(core_api_call("GET", "/rules"))
	elseif method == "POST" then
		local data = read_request_body()
		json_response(core_api_call("POST", "/rules", data))
	else
		http.status(405, "Method Not Allowed")
		json_response({ code = 405, message = "method not allowed" })
	end
end

function api_rule()
	local http = require "luci.http"
	local method = http.getenv("REQUEST_METHOD")
	local id = http.formvalue("id")

	if not id or not id:match("^rule_%d+$") then
		json_response({ code = 400, message = "rule id is required" })
		return
	end

	if method == "PUT" then
		local data = read_request_body()
		json_response(core_api_call("PUT", "/rules/" .. encode(id), data))
	elseif method == "DELETE" then
		json_response(core_api_call("DELETE", "/rules/" .. encode(id)))
	else
		http.status(405, "Method Not Allowed")
		json_response({ code = 405, message = "method not allowed" })
	end
end

function api_rules_order()
	local data = read_request_body()
	json_response(core_api_call("POST", "/rules/order", data))
end

function api_dns_stats()
	json_response(core_api_call("GET", "/dns/stats"))
end

function api_dns_cache()
	local http = require "luci.http"
	local method = http.getenv("REQUEST_METHOD")

	if method == "GET" then
		local page = http.formvalue("page") or "1"
		local page_size = http.formvalue("page_size") or "20"
		local domain = http.formvalue("domain") or ""
		local path = string.format("/dns/cache?page=%s&page_size=%s", encode(page), encode(page_size))
		if domain ~= "" then
			path = path .. "&domain=" .. encode(domain)
		end
		json_response(core_api_call("GET", path))
	elseif method == "DELETE" then
		json_response(core_api_call("DELETE", "/dns/cache"))
	else
		http.status(405, "Method Not Allowed")
		json_response({ code = 405, message = "method not allowed" })
	end
end

function api_dns_lookup()
	local data = read_request_body()
	json_response(core_api_call("POST", "/dns/lookup", data))
end

function api_geo_status()
	json_response(core_api_call("GET", "/geo/status"))
end

function api_geo_update()
	local data = read_request_body()
	json_response(core_api_call("POST", "/geo/update", data))
end

function api_geo_sources()
	json_response(core_api_call("GET", "/geo/sources"))
end

function api_geo_progress()
	local http = require "luci.http"
	local target = http.formvalue("target") or ""
	local path = "/geo/progress"
	if target ~= "" then
		path = path .. "?target=" .. encode(target)
	end
	json_response(core_api_call("GET", path))
end

function api_geo_history()
	local http = require "luci.http"
	local limit = http.formvalue("limit") or "20"
	json_response(core_api_call("GET", "/geo/history?limit=" .. encode(limit)))
end

function api_service()
	local http = require "luci.http"
	local sys = require "luci.sys"
	local uci = require("luci.model.uci").cursor()
	local function running() return sys.call("pidof lynxdns >/dev/null 2>&1") == 0 end
	local enabled = (uci:get("lynxdns", "main", "enabled") or "0") == "1"
	if http.getenv("REQUEST_METHOD") == "GET" then
		json_response({ code = 0, data = { running = running(), enabled = enabled } })
		return
	end

	local data = read_request_body()
	local function init(action) return sys.call("/etc/init.d/lynxdns " .. action .. " >/dev/null 2>&1") == 0 end
	local function persist(value)
		return uci:set("lynxdns", "main", "enabled", value and "1" or "0") and uci:commit("lynxdns")
	end
	local function fail(message) json_response({ code = 500, message = message }) end

	if type(data) ~= "table" then
		json_response({ code = 400, message = "无效的服务操作" })
		return
	end
	if data.action == "restart" and data.enabled == nil then
		if not enabled then
			json_response({ code = 409, message = "开机启动已禁用，请先停止再启动服务" })
			return
		end
		if not init("restart") then fail("系统重启命令执行失败"); return end
	elseif data.action == nil and type(data.enabled) == "boolean" then
		if data.enabled then
			if not persist(true) then fail("无法保存开机启动设置"); return end
			if not init("enable") or (not running() and not init("start")) then
				persist(enabled)
				if enabled then init("enable") else init("disable") end
				fail("系统启动命令执行失败，请检查运行日志")
				return
			end
		else
			if running() and not init("stop") then fail("系统停止命令执行失败"); return end
			if not init("disable") or not persist(false) then
				if enabled then init("enable") end
				fail("服务已停止，但无法保存开机启动设置")
				return
			end
		end
	else
		json_response({ code = 400, message = "无效的服务操作" })
		return
	end
	json_response({ code = 0, message = "success" })
end

function get_log_file_path()
 -- Log browsing is restricted to the application's own log file.
 return "/var/log/lynxdns.log"
end

function api_log_read()
	local http = require "luci.http"
	local fs = require "nixio.fs"
	local sys = require "luci.sys"
	local lines = math.max(1,math.min(2000,math.floor(tonumber(http.formvalue("lines")) or 200)))
	local log_file = get_log_file_path()

	local content = fs.readfile(log_file)

	-- Check if logs were recently cleared
	local cleared_marker = "/var/log/lynxdns.cleared"
	local cleared_time = 0
	if fs.access(cleared_marker) then
		local marker_content = fs.readfile(cleared_marker)
		if marker_content and marker_content ~= "" then
			cleared_time = tonumber(marker_content) or 0
		end
	end

	if not content or content == "" then
		-- Only use syslog fallback if no recent clear, or filter by timestamp
		local handle
		if cleared_time > 0 then
			-- Get current syslog, then filter by timestamp (logs newer than cleared_time)
			handle = io.popen("logread -e lynxdns 2>/dev/null")
			if handle then
				local syslog_content = handle:read("*a")
				handle:close()
				-- Filter logs: keep only entries after the cleared timestamp
				local filtered_lines = {}
				for line in syslog_content:gmatch("[^\n]+") do
					-- OpenWrt log format: "Mon Jan 2 15:04:05 2026 daemon.info lynxdns[123]: message"
					-- Try to extract timestamp and compare
					local log_time = parse_logread_timestamp(line)
					if log_time == 0 or log_time > cleared_time then
						filtered_lines[#filtered_lines + 1] = line
					end
				end
				if #filtered_lines > 0 then
					-- Take only the last N lines
					local start_idx = math.max(1, #filtered_lines - lines + 1)
					content = ""
					for i = start_idx, #filtered_lines do
						content = content .. filtered_lines[i] .. "\n"
					end
				else
					content = ""
				end
			end
		else
			handle = io.popen("logread -e lynxdns 2>/dev/null | tail -n " .. tostring(lines))
			if handle then
				content = handle:read("*a")
				handle:close()
			end
		end
	end

	if not content or content == "" then
		local handle
		if cleared_time > 0 then
			handle = io.popen("logread 2>/dev/null")
			if handle then
				local syslog_content = handle:read("*a")
				handle:close()
				local filtered_lines = {}
				for line in syslog_content:gmatch("[^\n]+") do
					if line:lower():find("lynxdns") then
						local log_time = parse_logread_timestamp(line)
						if log_time == 0 or log_time > cleared_time then
							filtered_lines[#filtered_lines + 1] = line
						end
					end
				end
				if #filtered_lines > 0 then
					local start_idx = math.max(1, #filtered_lines - lines + 1)
					content = ""
					for i = start_idx, #filtered_lines do
						content = content .. filtered_lines[i] .. "\n"
					end
				else
					content = ""
				end
			end
		else
			handle = io.popen("logread 2>/dev/null | grep -i lynxdns | tail -n " .. tostring(lines))
			if handle then
				content = handle:read("*a")
				handle:close()
			end
		end
	end

	if not content or content == "" then
		json_response({ code = 0, message = "success", data = { logs = "暂无日志。请确认 LynxDNS 服务正在运行，且日志输出已启用。", lines = 0, total = 0 } })
		return
	end

	local log_lines = {}
	for line in content:gmatch("[^\n]+") do
		log_lines[#log_lines + 1] = line
	end

	local total = #log_lines
	local start_idx = math.max(1, total - lines + 1)
	local result = {}
	for i = start_idx, total do
		result[#result + 1] = log_lines[i]
	end

	json_response({
		code = 0,
		message = "success",
		data = {
			logs = table.concat(result, "\n"),
			lines = #result,
			total = total
		}
	})
end

-- Parse logread timestamp and return Unix timestamp
-- OpenWrt logread format: "Mon Jan 2 15:04:05 2026 daemon.info lynxdns[123]: message"
function parse_logread_timestamp(line)
	-- Match the date/time prefix pattern
	local month_map = {
		Jan = 1, Feb = 2, Mar = 3, Apr = 4, May = 5, Jun = 6,
		Jul = 7, Aug = 8, Sep = 9, Oct = 10, Nov = 11, Dec = 12
	}

	-- Pattern: "Mon Jan  2 15:04:05 2026"
	local weekday, month_str, day, time_str, year = line:match("^(%a%a%a)%s+(%a%a%a)%s+(%d+)%s+(%d%d:%d%d:%d%d)%s+(%d%d%d%d)")
	if not weekday or not month_str then
		return 0
	end

	local month = month_map[month_str]
	if not month then
		return 0
	end

	local hour, min, sec = time_str:match("(%d%d):(%d%d):(%d%d)")
	if not hour then
		return 0
	end

	-- Convert to Unix timestamp (simple approximation, ignoring timezone)
	-- This is good enough for relative comparison (before/after clear)
	local year_num = tonumber(year) or 2026
	local day_num = tonumber(day) or 1
	local hour_num = tonumber(hour) or 0
	local min_num = tonumber(min) or 0
	local sec_num = tonumber(sec) or 0

	-- Simple Unix timestamp calculation
	local days = 0
	for y = 1970, year_num - 1 do
		if (y % 4 == 0 and y % 100 ~= 0) or (y % 400 == 0) then
			days = days + 366
		else
			days = days + 365
		end
	end
	for m = 1, month - 1 do
		if m == 2 then
			if (year_num % 4 == 0 and year_num % 100 ~= 0) or (year_num % 400 == 0) then
				days = days + 29
			else
				days = days + 28
			end
		elseif m == 4 or m == 6 or m == 9 or m == 11 then
			days = days + 30
		else
			days = days + 31
		end
	end
	days = days + day_num - 1

	return days * 86400 + hour_num * 3600 + min_num * 60 + sec_num
end

function api_ws_config()
 json_response({ code=0, message="use authenticated same-origin polling", data={ polling=true } })
end

function api_panel_info()
	json_response({
		code = 0,
		message = "success",
		data = {
			version = PANEL_VERSION
		}
	})
end

function api_log_retention()
	local http = require "luci.http"
	local uci = require("luci.model.uci").cursor()
	local method = http.getenv("REQUEST_METHOD")

	if method == "GET" then
		local seconds = tonumber(uci:get("lynxdns", "log", "retention") or "604800")
		json_response({ code = 0, message = "success", data = { seconds = seconds } })
	elseif method == "POST" then
		local data = read_request_body()
		if data and data.seconds then
			if not uci:get("lynxdns", "log") then
				uci:set("lynxdns", "log", "log")
			end
			uci:set("lynxdns", "log", "retention", tostring(math.floor(tonumber(data.seconds) or 604800)))
			uci:commit("lynxdns")
			json_response({ code = 0, message = "success" })
		else
			json_response({ code = 400, message = "seconds is required" })
		end
	else
		http.status(405, "Method Not Allowed")
		json_response({ code = 405, message = "method not allowed" })
	end
end

function api_log_clear()
	local http = require "luci.http"
	local method = http.getenv("REQUEST_METHOD")

	if method == "DELETE" then
		local log_file = get_log_file_path()
		local fs = require "nixio.fs"

		-- Clear the log file
		if fs.access(log_file) then
			local f = io.open(log_file, "w")
			if f then f:close() end
		end

		-- Write cleared timestamp marker to filter syslog fallback
		local cleared_marker = "/var/log/lynxdns.cleared"
		local current_time = os.time()
		local marker_file = io.open(cleared_marker, "w")
		if marker_file then
			marker_file:write(tostring(current_time))
			marker_file:close()
		end

		json_response({ code = 0, message = "success", data = { cleared = true, cleared_at = current_time } })
	else
		http.status(405, "Method Not Allowed")
		json_response({ code = 405, message = "method not allowed" })
	end
end

local function run_platform_command(path, args, input)
 local nx = require "nixio"
 local reader, writer = nx.pipe()
 local stdin_reader, stdin_writer = nx.pipe()
 if not reader or not stdin_reader then return nil, "无法创建 LynxDNS 命令管道" end
 local pid = nx.fork()
 if pid == 0 then
  reader:close(); stdin_writer:close()
  nx.dup(writer, nx.stdout); nx.dup(writer, nx.stderr); nx.dup(stdin_reader, nx.stdin)
  writer:close(); stdin_reader:close()
  nx.exec(path, unpack(args))
  os.exit(127)
 end
 writer:close(); stdin_reader:close()
 if not pid then reader:close(); stdin_writer:close(); return nil, "无法执行 LynxDNS 命令" end
 if input then stdin_writer:writeall(input) end
 stdin_writer:close()
 local chunks = {}
 local total = 0
 while true do
  local data = reader:read(4096)
  if not data or #data == 0 then break end
  total = total + #data
  if total > 65536 then nx.kill(pid, 15); break end
  chunks[#chunks + 1] = data
 end
 reader:close()
 local _, status, code = nx.waitpid(pid)
 local output = table.concat(chunks)
 if status ~= "exited" or code ~= 0 or total > 65536 then return nil, output ~= "" and output or "LynxDNS 命令执行失败" end
 return output
end

local function platform_exec(flag, arg, input)
 return run_platform_command("/etc/lynxdns/lynxdns", {"-config", "/etc/lynxdns/config.yaml", flag, arg}, input)
end

local console_socket = "/var/run/lynxdns-console/console.sock"
local console_methods = {GET=true, POST=true, PATCH=true, PUT=true, DELETE=true}
local console_login_paths = {["/web/api/v1/login"]=true, ["/web/api/v1/logout"]=true, ["/web/api/v1/reauth"]=true}

local function console_upstream(path, method, cookie, body, gzip, secure)
 local nx = require "nixio"
 local fs = require "nixio.fs"
 if fs.stat(console_socket, "type") ~= "sock" then return nil end
 -- Credentials and request bodies go through stdin, not the process arguments.
 local options = {"--disable", "--silent", "--max-time", "12", "--noproxy", "*", "--globoff", "--path-as-is",
  "--unix-socket", console_socket, "--include", "--max-filesize", "8388608", "--config", "-"}
 local function config_arg(key, value)
  return key .. ' = "' .. value:gsub('\\', '\\\\'):gsub('"', '\\"'):gsub('\r','\\r'):gsub('\n','\\n'):gsub('\t','\\t'):gsub('\v','\\v') .. '"\n'
 end
 local request = config_arg("url", "http://localhost" .. path) .. config_arg("request", method)
 if gzip then request = request .. config_arg("header", "Accept-Encoding: gzip") end
 if secure then request = request .. config_arg("header", "X-LynxDNS-LuCI-HTTPS: 1") end
 if cookie then request = request .. config_arg("header", "Cookie: lynxdns_console=" .. cookie) end
 if method ~= "GET" then
  request = request .. config_arg("header", "Origin: http://localhost") .. config_arg("header", "X-LynxDNS-Request: 1")
 end
 if body then
  request = request .. config_arg("header", "Content-Type: application/json") .. config_arg("header", "Expect:") .. config_arg("data-binary", body)
 end
 local reader, writer = nx.pipe()
 if not reader then return nil end
 local stdin_reader, stdin_writer = nx.pipe()
 if not stdin_reader then reader:close(); writer:close(); return nil end
 local pid = nx.fork()
 if pid == 0 then
  reader:close(); stdin_writer:close()
  nx.dup(writer, nx.stdout); nx.dup(stdin_reader, nx.stdin)
  writer:close(); stdin_reader:close()
  local curl = fs.access("/usr/bin/curl") and "/usr/bin/curl" or "/usr/sbin/curl"
  nx.exec(curl, unpack(options))
  os.exit(127)
 end
 writer:close(); stdin_reader:close()
 if not pid then reader:close(); stdin_writer:close(); return nil end
 stdin_writer:writeall(request); stdin_writer:close()
 local chunks, size = {}, 0
 while true do
  local data = reader:read(8192)
  if not data or #data == 0 then break end
  size = size + #data
  if size > 8396800 then nx.kill(pid,15); break end
  chunks[#chunks+1] = data
 end
 reader:close()
 local _, status, code = nx.waitpid(pid)
 if status ~= "exited" or code ~= 0 or size > 8396800 then return nil end
 return table.concat(chunks)
end

-- LuCI's default raw-body buffer is limited to 100 KiB. The raw file
-- callback receives application/json in chunks on both Lua and ucode LuCI.
local function read_migration_body(http, length, limit)
 local chunks, size = {}, 0
 http.setfilehandler(function(_, chunk)
  if chunk then
   size = size + #chunk
   if size > limit or (length and size > length) then
    chunks = nil
   elseif chunks then
    chunks[#chunks+1] = chunk
   end
  end
  return true
 end)
 local cached = http.content()
 -- A request parsed by earlier middleware may already have a small buffer.
 if size == 0 and type(cached) == "string" then
  size = #cached
  chunks = {cached}
 end
 if size > limit then return nil, 413 end
 if not chunks or (length and size ~= length) then return nil, 400 end
 return table.concat(chunks)
end

function console_proxy(...)
 local http = require "luci.http"
 local dispatcher = require "luci.dispatcher"
 local context = dispatcher.context
 local method = http.getenv("REQUEST_METHOD") or "GET"
 local function deny(code, message)
  http.status(code)
  http.header("Cache-Control", "no-store")
  json_response({code=code, message=message})
 end
 if not context or not context.authsession then deny(401,"请先登录 LuCI"); return end
 if not console_methods[method] then deny(405,"不支持的请求方法"); return end
 local args = {...}
 if #args > 10 then deny(404,"页面不存在"); return end
 for _, part in ipairs(args) do
  if not part:match("^[%w_.-]+$") or part == "." or part == ".." or #part > 180 then deny(404,"页面不存在"); return end
 end
 local api = args[1] == "web" and args[2] == "api" and args[3] == "v1" and #args >= 4
 local asset = args[1] == "assets" and #args == 2
 local path = (api or asset) and "/" .. table.concat(args,"/") or "/"
 local migration = method == "POST" and path == "/web/api/v1/migration/adguard/preview"
 -- The private authorization path is reachable only through guarded_api.
 if api and args[4] == "setup-grant" then deny(404,"页面不存在"); return end
 local mutating = method ~= "GET"
 if mutating and not api then deny(405,"不支持的请求方法"); return end
 if not lynxdns_access(context, mutating and not console_login_paths[path]) then deny(403,"没有控制台操作权限"); return end
 local token = context.authtoken
 local root = dispatcher.build_url("admin","services","lynxdns","console")
 if not token or not token:match("^[%w_-]+$") or not root:match("^/[%w_./-]+$") then deny(500,"无法建立 LuCI 控制台会话"); return end
 if api then
  local query = http.getenv("QUERY_STRING") or ""
  if #query > 4096 or query:find("[%c%s#]") then deny(400,"无效的查询参数"); return end
  if #query > 0 then path = path .. "?" .. query end
 end
 local body
 if mutating then
  local declared = http.getenv("CONTENT_LENGTH")
  local length = tonumber(declared)
  if migration and declared and not tostring(declared):match("^%d+$") then deny(400,"无效的请求长度"); return end
  -- The migration preview wraps the YAML in JSON twice on the LuCI bridge.
  local max_body = migration and (8 * 1024 * 1024 + 8192) or 102400
  if length and length > max_body then deny(413,"请求内容过大"); return end
  if (http.getenv("CONTENT_TYPE") or ""):lower():match("^%s*([^;%s]+)") ~= "application/json" then deny(415,"请求必须使用 JSON"); return end
  local raw, read_error
  if migration then
   raw, read_error = read_migration_body(http, length, max_body)
   if read_error then deny(read_error,read_error == 413 and "请求内容过大" or "请求长度不匹配"); return end
  else
   raw = http.content()
   if type(raw) ~= "string" or #raw ~= (length or 0) then raw = nil end
  end
  local request = type(raw) == "string" and json.parse(raw)
  if type(request) ~= "table" or request.token ~= token then deny(403,"请求校验失败，请重新打开控制台"); return end
  body = request.payload
  if body ~= nil and (type(body) ~= "string" or not body:match("^%s*[{%[]") or body:find("[%z\1-\8\11\12\14-\31\127]")) then
   deny(400,"无效的 JSON 请求"); return
  end
 end
 local cookie = api and http.getcookie("lynxdns_luci_console") or nil
 if not cookie or #cookie ~= 64 or not cookie:match("^[a-f0-9]+$") then cookie = nil end
 local gzip = asset and (http.getenv("HTTP_ACCEPT_ENCODING") or ""):lower():match("%f[%w]gzip%f[%W]")
 local https = http.getenv("HTTPS")
 local secure = https == "on" or https == "1"
 local response = console_upstream(path,method,cookie,body,gzip,secure)
 if not response then deny(502,"控制台未就绪，请检查 LynxDNS 服务状态"); return end
 local header, payload = response:match("^(.-)\r\n\r\n(.*)$")
 local code = header and tonumber(header:match("^HTTP/1%.[01] (%d%d%d)"))
 if not code or code < 200 or code > 599 then deny(502,"控制台响应无效"); return end
 local headers = {}
 for line in header:gmatch("[^\r\n]+") do
  local key, value = line:match("^([%w-]+):[ \t]*(.*)$")
  if key then headers[key:lower()] = value end
 end
 if not api and not asset and code == 200 then
  local replaced
  payload, replaced = payload:gsub('<base href="/">', '<base href="' .. root .. '/"><meta name="lynxdns-csrf" content="' .. token .. '">', 1)
  if replaced ~= 1 then deny(502,"控制台资源与 LuCI 入口版本不匹配"); return end
 end
 http.status(code)
 http.header("Cache-Control", asset and code == 200 and "private, max-age=31536000, immutable" or "no-store")
 for _, name in ipairs({"Content-Encoding","Content-Security-Policy","X-Content-Type-Options","X-Frame-Options","Referrer-Policy","Vary"}) do
  local value = headers[name:lower()]
  if value then http.header(name,value) end
 end
 local upstream_cookie = api and headers["set-cookie"]
 if upstream_cookie then
  local id = upstream_cookie:match("^lynxdns_console=([a-f0-9]*);")
  if id and (#id == 64 or #id == 0) then
   local value = upstream_cookie:gsub("^lynxdns_console=", "lynxdns_luci_console="):gsub("; Path=/;", "; Path=" .. root .. ";", 1)
   if secure then value = value .. "; Secure" end
   http.header("Set-Cookie", value)
  end
 end
 http.prepare_content(headers["content-type"] or "text/plain; charset=utf-8")
 http.write(payload)
end

function api_platform()
 local http = require "luci.http"
 local sys = require "luci.sys"
 local uci = require("luci.model.uci").cursor()
 local function fail(code, message) json_response({code=code, message=message}) end
 local function init(action) return sys.call("/etc/init.d/lynxdns " .. action .. " >/dev/null 2>&1") == 0 end
 local running = init("running")
 local configured = uci:get("lynxdns", "main", "enabled")
 local active = configured == "1" or configured == "on" or configured == "true" or configured == "yes" or configured == "enabled"
 if http.getenv("REQUEST_METHOD") == "GET" then
  local core = running and core_api_call("GET", "/status") or nil
  local status = {running=running, boot=active and init("enabled"),
   dns_ready=core and core.data and core.data.dns_ready or false,
   web_ready=core and core.data and core.data.web_ready or false,
   web_listen_ip=core and core.data and core.data.web_listen_ip or ""}
  local fs = require "nixio.fs"
  local access_run = "/var/run/lynxdns-dns-access/"
  status.dns_access = {
   mode=uci:get("lynxdns", "main", "dns_access") or "off",
   active=(fs.readfile(access_run .. "active") or "off"):match("^%S+"),
   error=fs.readfile(access_run .. "error")
  }
  if core and core.data and core.data.web_bridge_ready then status.web_bridge_ready = true end
  if http.formvalue("status_only") ~= "1" then
   local output, err = platform_exec("-platform-settings", "get")
   local update = platform_exec("-update-status")
   status.settings = output and json.parse(output) or nil
   status.settings_error = err
   status.update = update and json.parse(update) or nil
  end
  http.header("Cache-Control", "no-store")
  json_response({code=0, data=status})
  return
 end
 local req = read_request_body()
 if type(req) ~= "table" then fail(400,"无效请求"); return end
 if req.action == "console_setup" then
  local https = http.getenv("HTTPS")
  local secure = https == "on" or https == "1"
  http.header("Cache-Control", "no-store")
  local response = running and console_upstream("/web/api/v1/setup-grant", "POST", nil, "{}", false, secure)
  local body = response and response:match("^.-\r\n\r\n(.*)$")
  local result = body and json.parse(body)
  if type(result) ~= "table" or type(result.code) ~= "number" then fail(502,"控制台未就绪，请检查 LynxDNS 服务状态"); return end
  json_response(result)
  return
 end
 local update = platform_exec("-update-status")
 local job = update and json.parse(update) or nil
 local phases = {queued=true,downloading=true,validating=true,backing_up=true,switching=true,checking=true,restoring=true}
 if job and phases[job.phase] then fail(409,"内核正在更新，请等任务完成"); return end
 if req.action == "dns_access" then
  if req.mode ~= "off" and req.mode ~= "dnsmasq" and req.mode ~= "redirect" then
   fail(400,"无效的 DNS 接入方式"); return
  end
  local output, err = run_platform_command("/bin/sh", {"/usr/libexec/lynxdns-dns-access", "set", req.mode})
  if not output then fail(409,err); return end
 elseif req.action == "save" then
  if running then fail(409,"请先停止 LynxDNS 再保存监听设置"); return end
  if type(req.settings) ~= "table" then fail(400,"无效的监听设置"); return end
  local web_port = req.settings.web_port
  -- A LuCI page opened before upgrading may still send the old full listener object.
  if web_port == nil and type(req.settings.web) == "table" then web_port = req.settings.web.port end
  if type(req.settings.server) ~= "table" or type(web_port) ~= "number" then fail(400,"无效的监听设置"); return end
  local raw = json.stringify({server=req.settings.server, web_port=web_port})
  if not raw or #raw > 3072 then fail(400,"无效的监听设置"); return end
  local result, err = platform_exec("-platform-settings", "set", raw)
  if not result then fail(400,err); return end
 elseif req.action == "start" or req.action == "stop" then
  local starting = req.action == "start"
  local value = starting and "1" or "0"
  local old_boot = init("enabled")
  local changed = configured ~= value
  local function restore(restore_boot)
   local settings_ok, boot_ok = true, true
   if changed then
    if configured == nil then settings_ok = uci:delete("lynxdns", "main", "enabled")
    else settings_ok = uci:set("lynxdns", "main", "enabled", configured) end
    settings_ok = settings_ok and uci:commit("lynxdns")
   end
   if restore_boot then
    boot_ok = init(old_boot and "enable" or "disable") and init("enabled") == old_boot
   end
   return settings_ok and boot_ok
  end
  local function reject(message, restore_boot)
   if not restore(restore_boot) then message = message .. "；未能恢复原有开机启动设置，请检查系统配置" end
   fail(500,message)
  end
  if changed then
   if not uci:set("lynxdns", "main", "enabled", value) then fail(500,"无法保存开机启动设置"); return end
   if not uci:commit("lynxdns") then reject("无法保存开机启动设置", false); return end
  end
  if not init(starting and "enable" or "disable") or init("enabled") ~= starting then
   reject("无法切换开机启动", true); return
  end
  if running ~= starting and not init(req.action) then
   reject(starting and "启动失败，请检查配置或运行日志" or "停止失败，请检查运行日志", true); return
  end
 elseif req.action == "restart" then
  if not active then fail(409,"服务配置已禁用，请先停止再启动服务"); return end
  if not init("restart") then fail(500,"重启失败，请检查配置或运行日志"); return end
 elseif req.action == "enable" or req.action == "disable" then
  if not init(req.action) then fail(500,"服务操作失败"); return end
 elseif req.action == "password" then
  if type(req.password) ~= "string" or #req.password == 0 or #req.password > 128 or req.password:find("[\r\n%z]") then fail(400,"密码不能为空，最多 128 字节，且不能含换行或 NUL 字符"); return end
  local result, err = platform_exec("-console-set-password", nil, req.password .. "\n")
  if not result then fail(400,err); return end
  if running and not init("restart") then fail(500,"密码已保存，但重启失败，请手动重启"); return end
 elseif req.action == "rollback" then
  local result, err = platform_exec("-update-rollback")
  if not result then fail(409,err); return end
 else
  fail(400,"无效的服务操作"); return
 end
 json_response({code=0, message="success"})
end
