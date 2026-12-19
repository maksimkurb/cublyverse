import asyncio, importlib.util, os, json, sys, types
from types import SimpleNamespace as NS
from aiohttp import web, ClientSession
from aiohttp.test_utils import TestServer

spec = importlib.util.spec_from_file_location("ctp", os.path.join(os.path.dirname(os.path.abspath(__file__)), "__init__.py"))
ctp = importlib.util.module_from_spec(spec); spec.loader.exec_module(ctp)

calls = []
def result(tc=True):
    msg = NS(content=None if tc else "hello", tool_calls=[NS(id="t1", function=NS(name="f", arguments='{"a":1}'))] if tc else None)
    return NS(choices=[NS(message=msg, finish_reason="stop")], usage=NS(prompt_tokens=3, completion_tokens=4, total_tokens=7))

class ChatClient:  # anthropic path
    def __init__(self): self.chat = NS(completions=NS(create=self.create))
    def create(self, **kw): calls.append(("anthropic", kw)); return result(tc="tools" in kw and kw["tools"])
    def close(self): pass
class Base:
    def __init__(self, client, model): pass
    def _build_responses_kwargs(self, kw): return ({"_wire_aliases": {"wire_f": "f"}}, kw["model"], 5)
    def create(self, **kw):
        payload, *_ = self._build_responses_kwargs(kw); calls.append(("codex", kw, payload)); return result()
class Raw:
    def close(self): pass

def fake_resolve(provider, model, raw_codex=False, api_mode=None, **kw):
    return (Raw() if raw_codex else ChatClient()), model

am = types.ModuleType("agent.auxiliary_client"); am.resolve_provider_client = fake_resolve; am._CodexCompletionsAdapter = Base
sys.modules["agent"] = types.ModuleType("agent"); sys.modules["agent.auxiliary_client"] = am
state = {"mode": "anthropic_messages"}
cfgm = types.ModuleType("hermes_cli.config"); cfgm.load_config_readonly = lambda: {"model": {"default": "dm"}}
rp = types.ModuleType("hermes_cli.runtime_provider")
def resolve(cfg, requested=None, target_model=None):
    calls.append(("resolve", requested, target_model))
    return {"api_key": "K", "base_url": "http://x/v1", "api_mode": state["mode"], "provider": "opencode-go"}, None
rp.resolve_runtime_with_fallback = resolve
sys.modules["hermes_cli"] = types.ModuleType("hermes_cli"); sys.modules["hermes_cli.config"] = cfgm; sys.modules["hermes_cli.runtime_provider"] = rp

async def main():
    class Ctx:
        def get_config(self, k, d=None): return "opencode-go" if k == "provider" else d
        def register_platform_handler(self, p, f): self.f = f
    c = Ctx(); ctp.register(c)
    app = web.Application(); app["api_server_adapter"] = NS(_expected_api_key=lambda: "gw")
    async def _fallback(r): return web.Response(status=404, text="core")
    app.router.add_route("*", "/p/{profile}/{tail:.*}", _fallback); c.f(app, None)
    srv = TestServer(app); await srv.start_server()
    url = f"http://127.0.0.1:{srv.port}/v1/proxy/chat/completions"; H = {"Authorization": "Bearer gw"}
    msgs = [{"role": "user", "content": "hi"}]
    tools = [{"type": "function", "function": {"name": "f", "parameters": {"type": "object"}}}]
    async with ClientSession() as s:
        r = await s.post(url, json={"model": "claude-x", "messages": msgs, "tools": tools, "tool_choice": {"type": "function", "function": {"name": "f"}}}, headers=H)
        j = await r.json(); ch = j["choices"][0]
        assert r.status == 200 and ch["finish_reason"] == "tool_calls" and ch["message"]["tool_calls"][0]["function"]["name"] == "f" and j["usage"]["total_tokens"] == 7, j
        assert calls[0] == ("resolve", "opencode-go", "claude-x")
        kw = [c for c in calls if c[0] == "anthropic"][0][1]; assert kw["model"] == "claude-x" and kw["tool_choice"]["function"]["name"] == "f"
        r = await s.post(url, json={"messages": msgs, "stream": True, "stream_options": {"include_usage": True}}, headers=H)
        txt = (await r.read()).decode(); assert r.status == 200 and '"content":"hello"' in txt and txt.rstrip().endswith("[DONE]") and '"total_tokens":7' in txt, txt
        state["mode"] = "codex_responses"
        r = await s.post(url, json={"model": "gpt-5", "messages": msgs, "tools": tools, "tool_choice": {"type": "function", "function": {"name": "f"}}, "parallel_tool_calls": False}, headers=H)
        assert r.status == 200, await r.text()
        cx = [c for c in calls if c[0] == "codex"][0]; assert cx[2]["tool_choice"] == {"type": "function", "name": "wire_f"} and cx[2]["parallel_tool_calls"] is False, cx
        state["mode"] = "bedrock"
        r = await s.post(url, json={"messages": msgs}, headers=H); assert r.status == 501
    print("ADAPTERS OK"); await srv.close()
asyncio.run(main())
