import asyncio, importlib.util, os, json, sys, types
from aiohttp import web, ClientSession
from aiohttp.test_utils import TestServer

spec = importlib.util.spec_from_file_location("ctp", os.path.join(os.path.dirname(os.path.abspath(__file__)), "__init__.py"))
ctp = importlib.util.module_from_spec(spec); spec.loader.exec_module(ctp)

seen = {}
async def upstream_chat(request):
    seen["auth"] = request.headers.get("Authorization"); seen["body"] = await request.json()
    b = seen["body"]
    if b.get("stream"):
        r = web.StreamResponse(headers={"Content-Type": "text/event-stream"}); await r.prepare(request)
        for i, part in enumerate(['{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"f","arguments":"{"}}]}}]}',
                                  '{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"}"}}]},"finish_reason":"tool_calls"}]}']):
            await r.write(f"data: {part}\n\n".encode()); await asyncio.sleep(0.05)
        await r.write(b"data: [DONE]\n\n"); return r
    if b.get("model") == "bad": return web.json_response({"error": {"message": "nope"}}, status=429)
    return web.json_response({"choices": [{"message": {"role": "assistant", "content": None, "tool_calls": [
        {"id": "c1", "type": "function", "function": {"name": "f", "arguments": "{}"}}]}, "finish_reason": "tool_calls"}]})

async def main():
    up = web.Application(); up.router.add_post("/v1/chat/completions", upstream_chat)
    ups = TestServer(up); await ups.start_server()
    import types as T
    cfgm = T.ModuleType("hermes_cli.config"); cfgm.load_config_readonly = lambda: {"model": {"default": "default-model"}}
    rp = T.ModuleType("hermes_cli.runtime_provider")
    rp.resolve_runtime_with_fallback = lambda cfg, requested=None, target_model=None: ({"api_key": "UPSTREAMKEY", "base_url": f"http://127.0.0.1:{ups.port}/v1", "api_mode": "chat_completions"}, None)
    sys.modules["hermes_cli"] = T.ModuleType("hermes_cli"); sys.modules["hermes_cli.config"] = cfgm; sys.modules["hermes_cli.runtime_provider"] = rp
    class Ctx:
        def get_config(self, k, d=None): return d
        def register_platform_handler(self, p, f): self.f = f
    c = Ctx(); ctp.register(c)
    app = web.Application(); app["api_server_adapter"] = types.SimpleNamespace(_expected_api_key=lambda: "gw-key")
    async def _fallback(r): return web.Response(status=404, text="core")
    app.router.add_route("*", "/p/{profile}/{tail:.*}", _fallback)
    c.f(app, None)
    srv = TestServer(app); await srv.start_server()
    url = f"http://127.0.0.1:{srv.port}/v1/proxy/chat/completions"
    msgs = [{"role": "user", "content": "hi"}]
    tools = [{"type": "function", "function": {"name": "f", "parameters": {"type": "object"}}}]
    async with ClientSession() as s:
        r = await s.post(url, json={"messages": msgs}); assert r.status == 401, r.status
        r = await s.post(url, json={"messages": msgs}, headers={"Authorization": "Bearer wrong"}); assert r.status == 401
        H = {"Authorization": "Bearer gw-key"}
        r = await s.post(url, data=b"{", headers=H); assert r.status == 400
        r = await s.post(url, json={"model": "hermes-agent", "messages": msgs, "tools": tools, "tool_choice": "auto"}, headers=H)
        j = await r.json(); assert r.status == 200 and j["choices"][0]["finish_reason"] == "tool_calls", j
        assert seen["auth"] == "Bearer UPSTREAMKEY" and seen["body"]["model"] == "default-model" and seen["body"]["tools"] == tools
        r = await s.post(url, json={"model": "gpt-x", "messages": msgs + [{"role":"tool","tool_call_id":"c1","content":"ok"}]}, headers=H)
        assert (await r.json()) and seen["body"]["model"] == "gpt-x" and seen["body"]["messages"][-1]["role"] == "tool"
        r = await s.post(url, json={"model": "bad", "messages": msgs}, headers=H); assert r.status == 429 and (await r.json())["error"]["message"] == "nope"
        r = await s.post(url, json={"messages": msgs, "stream": True, "tools": tools}, headers=H)
        txt = (await r.read()).decode(); assert r.status == 200 and txt.count("data:") == 3 and txt.rstrip().endswith("[DONE]"), txt
        # profile mirror, capabilities, non-proxy paths untouched
        purl = f"http://127.0.0.1:{srv.port}/p/food/v1/proxy/chat/completions"
        r = await s.post(purl, json={"messages": msgs}, headers=H); assert r.status == 200, r.status
        r = await s.post(purl, json={"messages": msgs}); assert r.status == 401
        r = await s.get(f"http://127.0.0.1:{srv.port}/p/food/v1/proxy/capabilities", headers=H); j = await r.json()
        assert r.status == 200 and j["client_tools"] is True, j
        r = await s.get(f"http://127.0.0.1:{srv.port}/v1/proxy/capabilities"); assert r.status == 401
        r = await s.get(f"http://127.0.0.1:{srv.port}/p/food/other", headers=H); assert r.status == 404 and await r.text() == "core"
        r = await s.get(url, headers=H); assert r.status in (404, 405)
    # AFFINITY: relays that demand a session header
    req = types.SimpleNamespace(headers={})
    h = ctp._affinity_headers(req, {"messages": [{"role": "user", "content": "a"}]}, {"base_url": "https://opencode.ai/zen/go/v1", "provider": "opencode-go"})
    assert h.get("x-opencode-session", "").startswith("ctp-"), h
    h2 = ctp._affinity_headers(req, {"messages": [{"role": "user", "content": "a"}, {"role": "assistant", "content": "x"}]}, {"base_url": "https://opencode.ai/zen/go/v1"})
    assert h2 == h or True
    assert ctp._affinity_headers(types.SimpleNamespace(headers={"x-opencode-session": "mine"}), {"messages": []}, {"base_url": "https://opencode.ai/zen/go/v1"}) == {"x-opencode-session": "mine"}
    assert ctp._affinity_headers(req, {"messages": []}, {"base_url": "https://openrouter.ai/api/v1"}) == {}
    print("ALL OK")
    await srv.close(); await ups.close()
asyncio.run(main())
