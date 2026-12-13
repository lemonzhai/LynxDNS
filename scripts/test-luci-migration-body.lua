-- Run from the repository root with Lua 5.1.
-- Emulate the LuCI default raw buffer and its setfilehandler/content contract.
local http, req, streamed, forwarded, status
local token = "fixture"
package.loaded["luci.util"] = {ubus = function() return {access=true} end}
package.loaded["luci.dispatcher"] = {
 context = {authsession="fixture-session", authtoken=token},
 build_url = function() return "/admin/services/lynxdns/console" end
}
package.loaded["luci.jsonc"] = {parse=function(raw)
 assert(raw == req.raw, "body changed while reading chunks")
 return {token=req.token, payload=req.payload}
end}
package.loaded["nixio.fs"] = {stat=function() return "sock" end}
package.loaded["nixio"] = {
 fork=function() return 1 end,
 waitpid=function() return 1, "exited", 0 end,
 pipe=function()
  local sent = false
  local function close() end
  return {close=close, read=function()
   if sent then return nil end
   sent=true; return "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n{}"
  end}, {close=close, writeall=function(_,data) forwarded=data end}
 end
}

http = {
 getenv=function(key) return req.env[key] end,
 getcookie=function() return nil end,
 setfilehandler=function(fn) streamed=fn end,
 content=function()
  if not streamed or req.cached then
   assert(#req.raw <= 102400,"LuCI default input buffer exceeded")
   return req.raw
  end
  for i=1,#req.raw,4096 do assert(streamed({name="raw"},req.raw:sub(i,i+4095),false)) end
  assert(streamed({name="raw"},nil,true))
  return nil
 end,
 status=function(code) status=code end,
 header=function() end, prepare_content=function() end,write=function() end, write_json=function() end
}
package.loaded["luci.http"] = http
dofile("luci-app-lynxdns/luasrc/controller/lynxdns.lua")
local proxy = luci.controller.lynxdns.console_proxy
local function check(size, declared, route, expected, authorized, cached)
 local yaml = string.rep("a",size)
 local payload = '{"yaml":"'..yaml..'"}'
 local raw = '{"token":"fixture","payload":"{\\"yaml\\":\\"'..yaml..'\\"}"}'
 req = {raw=raw, payload=payload, token=authorized==false and "bad" or token, cached=cached, env={
  REQUEST_METHOD="POST", CONTENT_TYPE="application/json", QUERY_STRING="",
  CONTENT_LENGTH=declared=="match" and tostring(#raw) or declared
 }}
 status, streamed, forwarded = nil,nil,nil
 proxy("web","api","v1",unpack(route))
 assert(status == expected,("wanted %d, got %s"):format(expected,tostring(status)))
 assert((forwarded~=nil) == (expected==200))
 if forwarded then assert(forwarded:find(yaml,1,true),"payload did not reach upstream") end
end
local migration = {"migration","adguard","preview"}
check(2*1024*1024,"match",migration,200)
check(128*1024,"match",migration,403,false)
check(128*1024,20,migration,400)
check(128*1024,200000,migration,400)
check(1,9000000,migration,413)
check(8*1024*1024+8192,nil,migration,413)
check(32,"match",migration,200,true,true)
check(128*1024,"match",{"lookup"},413)
check(32,"match",{"lookup"},200)
print("LuCI proxy migration size, chunks, CSRF and ordinary routes passed")
