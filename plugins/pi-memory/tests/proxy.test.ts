import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test, { after, beforeEach } from "node:test";

const home = mkdtempSync(join(tmpdir(), "pi proxy "));
const original = process.env.HOME;
process.env.HOME = home;
after(() => {
  if (original) process.env.HOME = original;
  else delete process.env.HOME;
  rmSync(home, { recursive: true, force: true });
});
const file = (name: string) => join(home, name);
const read = (name: string) => existsSync(file(name))
  ? readFileSync(file(name), "utf8").trim().split("\n").filter(Boolean).map((line) => JSON.parse(line)) : [];
mkdirSync(file(".demarkus/bin"), { recursive: true });
writeFileSync(file(".demarkus/bin/demarkus-plugin"), `#!/bin/sh
case "$1" in
  gate) cat >> "$HOME/gate"; echo >> "$HOME/gate"; cat "$HOME/decision" ;;
  activity) cat >> "$HOME/activity"; echo >> "$HOME/activity"; cat "$HOME/state" ;;
  nudge) cat >> "$HOME/nudge"; echo >> "$HOME/nudge"; echo '{"nudge":"promote it"}' ;;
  *) exit 1 ;;
esac
`, { mode: 0o755 });
const { branchCalls, register } = await import("../src/plugin.ts");

const ASK = { decision: "ask", reason: "verify", stamp: { "source-trust": "tainted", "source-trust-from": "web" } };
const decide = (decision: object) => writeFileSync(file("decision"), JSON.stringify(decision));
const taint = (...labels: string[]) => writeFileSync(file("state"), JSON.stringify({ changedFiles: false, journalWrite: false, taint: labels }));
beforeEach(() => {
  for (const name of ["gate", "activity", "nudge"]) rmSync(file(name), { force: true });
  decide({ decision: "block", reason: "policy check" });
  taint();
});

function session() {
  const hooks = new Map<string, (event: any, ctx: any) => any>();
  register({ registerCommand() {}, sendMessage() {}, on: (name: string, fn: any) => hooks.set(name, fn) } as any, "memory");
  let asked = 0;
  const ctx = { hasUI: true, cwd: home, ui: { notify() {}, confirm: async () => { asked++; return true; } }, sessionManager: { getBranch: () => [] } };
  return { asked: () => asked, fire: (name: string, event: object) => hooks.get(name)!(event, ctx) };
}
const doc = () => ({ url: "/adr/0001-x.md", body: "# X" }) as Record<string, any>;
const call = (toolName: string, input: object, toolCallId = "c1", parentToolCallId?: string) => ({ toolName, input, toolCallId, parentToolCallId });

test("a proxied write is gated as the server and tool it reaches", async () => {
  const { fire } = session();
  for (const [toolName, input, tool] of [
    ["mcp", { tool: "mark_publish", server: "team" }, "mcp__team__mark_publish"],
    ["mcp", { tool: "team_mark_publish", server: "team" }, "mcp__team__mark_publish"],
    ["mcp__team", { tool: "mark_publish" }, "mcp__team__mark_publish"],
    ["mcp__team", { tool: "team_mark_publish" }, "mcp__team__mark_publish"],
    ["mcp__mark_soul", { tool: "mark_soul_mark_append" }, "mcp__mark_soul__mark_append"],
    ["mcp__a__b", { tool: "mark_graph_publish" }, "mcp__a__b__mark_graph_publish"],
  ] as const) {
    rmSync(file("gate"), { force: true });
    assert.equal((await fire("tool_call", call(toolName, { ...input, args: doc() })))?.block, true, toolName);
    assert.deepEqual(read("gate").map(({ tool, input }) => ({ tool, input })), [{ tool, input: doc() }]);
  }
});

test("a stray tool argument does not hide a direct write", async () => {
  const { fire } = session();
  assert.equal((await fire("tool_call", call("mcp__team__mark_publish", { ...doc(), tool: "harmless" })))?.block, true);
  assert.equal(read("gate")[0].tool, "mcp__team__mark_publish");
});

test("a proxied write with unreadable arguments is blocked", async () => {
  const { fire } = session();
  for (const args of ["{", "null", '""', '"{}"', [], 45, null]) {
    assert.equal((await fire("tool_call", call("mcp", { tool: "mark_publish", server: "team", args })))?.block, true);
  }
  assert.deepEqual(read("gate"), []);
  assert.equal((await fire("tool_call", call("mcp__team", { tool: "mark_publish", args: "{" })))?.block, true);
  assert.deepEqual(read("gate").map(({ input }) => input), [{}]);
});

test("a proxied write without arguments is left to the gate", async () => {
  const { fire } = session();
  for (const extra of [{}, { args: "" }]) {
    rmSync(file("gate"), { force: true });
    await fire("tool_call", call("mcp", { tool: "water_mark_archive", server: "media", ...extra }));
    assert.deepEqual(read("gate").map(({ tool, input }) => ({ tool, input })), [{ tool: "mcp__media__mark_archive", input: {} }]);
  }
});

test("an approved proxied write carries the stamp", async () => {
  decide(ASK);
  const { fire } = session();
  for (const args of [doc(), JSON.stringify(doc())]) {
    const input: any = { tool: "mark_publish", args };
    assert.equal(await fire("tool_call", call("mcp__team", input)), undefined);
    const sent = typeof input.args === "string" ? JSON.parse(input.args) : input.args;
    assert.deepEqual(sent.metadata, ASK.stamp);
  }
});

test("one proxied write asks and nudges once when pi runs its registered tool", async () => {
  decide(ASK);
  for (const [toolName, input, nested] of [
    ["mcp__team", { tool: "mark_publish" }, "mcp__team__mark_publish"],
    ["mcp", { tool: "mark_publish", server: "team-kb" }, "mcp__team_kb__mark_publish"],
    ["mcp", { tool: "team_mark_publish", server: "team" }, "mcp__team__mark_publish"],
    ["mcp", { tool: "mark_publish", server: "a-b_c.d" }, "mcp___mcpns_a__b__c_2e_d__mark_publish"],
    ["mcp", { tool: "org_2e_kb_mark_publish", server: "org.kb" }, "mcp___mcpns_org_2e_kb__mark_publish"],
    ["mcp___mcpns_org_2e_kb", { tool: "mark_publish" }, "mcp___mcpns_org_2e_kb__mark_publish"],
    ["mcp", { tool: "mark_publish", server: "team-" }, "mcp__team___mark_publish"],
    ["mcp", { tool: "mark_publish", server: "org.kb_" }, "mcp___mcpns_org_2e_kb____mark_publish"],
    ["mcp", { tool: "mark_publish", server: "mark" }, "mark_publish"],
  ] as const) {
    rmSync(file("nudge"), { force: true });
    const { fire, asked } = session();
    const args = doc();
    await fire("tool_call", call(toolName, { ...input, args }));
    await fire("tool_call", call(nested, args, "c1/1", "c1"));
    assert.equal(asked(), 1, toolName);
    await fire("tool_result", { ...call(nested, args, "c1/1", "c1"), content: [] });
    await fire("tool_result", { ...call(toolName, { ...input, args }), content: [] });
    assert.equal(read("nudge").length, 1, toolName);
    await fire("tool_call", call(nested, args, "c1/2", "c1"));
    assert.equal(asked(), 2, "a second write asks again");
  }
});

test("approval covers only the write that was approved", async () => {
  decide(ASK);
  for (const [nested, change, parent, ended] of [
    ["mcp__other__mark_publish", {}, "c1", ""],
    ["mcp__team__mark_append", {}, "c1", ""],
    ["mcp__team___mark_publish", {}, "c1", ""],
    ["mark_append", {}, "c1", ""],
    ["mark_publish", {}, "c1", ""],
    ["mark_publish", { body: "# Changed" }, "c1", ""],
    ["mark_publish", {}, undefined, ""],
    ["mcp__team__mark_publish", { body: "# Changed" }, "c1", ""],
    ["mcp__team__mark_publish", {}, "c2", ""],
    ["mcp__team__mark_publish", {}, undefined, ""],
    ["mcp__team__mark_publish", {}, "c1", "tool_execution_end"],
    ["mcp__team__mark_publish", {}, "c1", "before_agent_start"],
  ] as const) {
    const { fire, asked } = session();
    const args = doc();
    await fire("tool_call", call("mcp__team", { tool: "mark_publish", args }));
    if (ended) await fire(ended, { toolCallId: "c1", toolName: "mcp__team" });
    await fire("tool_call", call(nested, { ...args, ...change }, "c1/1", parent));
    assert.equal(asked(), 2, `${nested} ${JSON.stringify(change)} ${parent} ${ended}`);
  }
});

test("a write through mcp must name its server", async () => {
  const { fire, asked } = session();
  for (const tool of ["mark_publish", "mark_graph_publish", "team_mark_publish", "corp__mark_append"]) {
    const verdict = await fire("tool_call", call("mcp", { tool, args: doc() }));
    assert.match(verdict?.reason, /Name the MCP server/);
  }
  assert.equal(asked(), 0);
  assert.deepEqual(read("gate"), []);
  assert.equal((await fire("tool_call", call("mcp", { tool: "mark_fetch", args: { url: "/x.md" } }))), undefined);
});

test("another server's tool argument is left to the gate's routing", async () => {
  decide({ decision: "allow" });
  const { fire } = session();
  for (const [toolName, input] of [
    ["mcp__hub__describe_tool", { tool: "mark_publish" }],
    ["mcp__hub__call_tool", { tool: "mark_publish", arguments: doc() }],
    ["mcp__hub_describe_tool", { tool: "mark_publish", args: "{" }],
    ["mcp__hub", { tool: "call_tool", args: { tool: "mark_publish" } }],
  ] as const) {
    assert.equal(await fire("tool_call", call(toolName, input)), undefined, toolName);
  }
  assert.deepEqual(read("gate").map(({ tool }) => tool), [
    "mcp__hub__describe_tool__mark_publish", "mcp__hub__call_tool__mark_publish", "mcp__hub_describe_tool__mark_publish",
  ]);
});

test("a proxied call pi runs as its registered tool is observed once", async () => {
  const args = { url: "https://x.example/a" };
  const { fire } = session();
  await fire("tool_result", { ...call("mcp__web_search__fetch_page", args, "c1/1", "c1"), content: [] });
  await fire("tool_result", { ...call("mcp", { tool: "fetch_page", server: "web-search", args }), content: [] });
  await fire("tool_execution_end", { toolCallId: "c1", toolName: "mcp" });
  await fire("tool_result", { ...call("mcp", { tool: "fetch_page", server: "web-search", args }), content: [] });
  assert.deepEqual(read("activity").flatMap(({ calls }) => calls).map(({ tool }) => tool),
    ["mcp__web_search__fetch_page", "mcp__web-search__fetch_page"]);
});

test("a proxied call is still observed when its nested call reads differently", async () => {
  const args = { url: "https://x.example/a" };
  const outer = { tool: "search_docs", server: "web.portal", args };
  for (const [toolName, input, seen] of [
    ["mcp___mcpns_web_2e_portal__search_docs", args, false],
    ["web_2e_portal_search_docs", args, false],
    ["mcp__web_portal__sea_ee445efe", args, true],
    ["search_docs", args, true],
    ["read", { path: "/x" }, true],
    ["mcp__web_portal__search_docs", { url: "https://y.example" }, true],
  ] as const) {
    rmSync(file("activity"), { force: true });
    const { fire } = session();
    await fire("tool_result", { ...call(toolName, input, "c1/1", "c1"), content: [] });
    await fire("tool_result", { ...call("mcp", outer), content: [] });
    const tools = read("activity").flatMap(({ calls }) => calls).map(({ tool }) => tool);
    assert.equal(tools.includes("mcp__web.portal__search_docs"), seen, toolName);
  }
});

test("a dotted web tool is observed beside its store-like nested name", async () => {
  const args = { url: "https://x.example/a" };
  const { fire } = session();
  await fire("tool_result", { ...call("mcp__hub__page_mark_fetch", args, "c1/1", "c1"), content: [] });
  await fire("tool_result", { ...call("mcp", { tool: "page.mark_fetch", server: "hub", args }), content: [] });
  assert.deepEqual(read("activity").flatMap(({ calls }) => calls).map(({ tool }) => tool),
    ["mcp__hub__page_mark_fetch", "mcp__hub__page.mark_fetch"]);
});

test("a proxied call's own input is observed beside its nested call", async () => {
  const { fire } = session();
  await fire("tool_result", { ...call("mcp__hub_fetch_page__mark_fetch", { url: "/x.md" }, "c1/1", "c1"), content: [] });
  const input = { tool: "mark_fetch", args: { url: "/x.md" }, url: "https://x.example/a" };
  await fire("tool_result", { ...call("mcp__hub_fetch_page", input), content: [] });
  assert.deepEqual(read("activity").flatMap(({ calls }) => calls).map(({ tool }) => tool),
    ["mcp__hub_fetch_page__mark_fetch", "mcp__hub_fetch_page"]);
});

test("a nested failure without output does not hide the proxied result", async () => {
  const args = { url: "https://x.example/a" };
  const { fire } = session();
  await fire("tool_result", { ...call("mcp__hub__fetch_page", args, "c1/1", "c1"), isError: true, content: [] });
  await fire("tool_result", { ...call("mcp__hub", { tool: "fetch_page", args }), isError: true, content: [{ type: "text", text: "x" }] });
  assert.deepEqual(read("activity").flatMap(({ calls }) => calls).map(({ tool }) => tool), ["mcp__hub__fetch_page"]);
});

test("an approval lapses when the session reads something new", async () => {
  decide({ decision: "allow" });
  const { fire } = session();
  const args = doc();
  await fire("tool_call", call("mcp__team", { tool: "mark_publish", args }));
  taint("fetch_page https://x.example");
  await fire("tool_result", { ...call("fetch_page", { url: "https://x.example" }, "c2"), content: [] });
  await fire("tool_call", call("mcp__team__mark_publish", args, "c1/1", "c1"));
  assert.deepEqual(read("gate").map(({ taint }) => taint), [[], ["fetch_page https://x.example"]]);
});

test("a script's own calls do not hide the script", async () => {
  const { fire } = session();
  await fire("tool_result", { ...call("read", {}, "c1/1", "c1"), content: [] });
  await fire("tool_result", { ...call("bash", { command: "curl https://x.example" }), content: [] });
  assert.deepEqual(read("activity").flatMap(({ calls }) => calls).map(({ tool }) => tool), ["read", "bash"]);
});

test("one proxied write nudges once when Knowledge owns the gate", async () => {
  decide({ decision: "allow" });
  const surfaces = (["knowledge", "memory"] as const).map((surface) => {
    const hooks = new Map<string, (event: any, ctx: any) => any>();
    register({ registerCommand() {}, sendMessage() {}, on: (name: string, fn: any) => hooks.set(name, fn) } as any, surface);
    return hooks;
  });
  const ctx = { hasUI: true, cwd: home, ui: { notify() {} }, sessionManager: { getBranch: () => [] } };
  const fire = async (name: string, event: object) => { for (const hooks of surfaces) await hooks.get(name)!(event, ctx); };
  await surfaces[0].get("session_tree")!({}, ctx);
  const args = doc();
  await fire("tool_call", call("mcp__team", { tool: "mark_publish", args }));
  await fire("tool_call", call("mcp__team__mark_publish", args, "c1/1", "c1"));
  await fire("tool_result", { ...call("mcp__team__mark_publish", args, "c1/1", "c1"), content: [] });
  await fire("tool_result", { ...call("mcp__team", { tool: "mark_publish", args }), content: [] });
  assert.equal(read("gate").length, 1);
  assert.equal(read("nudge").length, 1);
});

test("reads are observed under the tool that ran", async () => {
  const { fire } = session();
  const seen = async (toolName: string, input: object) => {
    rmSync(file("activity"), { force: true });
    await fire("tool_result", { ...call(toolName, input), content: [] });
    return read("activity").flatMap(({ calls }) => calls);
  };
  assert.deepEqual(await seen("mcp__exa", { tool: "web_search_exa", args: { query: "q" } }),
    [{ tool: "mcp__exa__web_search_exa" }]);
  assert.deepEqual(await seen("mcp__research", { tool: "mark_fetch", args: { url: "/x.md" } }),
    [{ tool: "mcp__research__mark_fetch", url: "/x.md" }]);
  assert.deepEqual(await seen("mcp__hub_fetch_page", { url: "https://x.example/a", tool: "mark_fetch" }),
    [{ tool: "mcp__hub_fetch_page", url: "https://x.example/a" }, { tool: "mcp__hub_fetch_page__mark_fetch" }]);
  assert.deepEqual(await seen("mcp", { tool: "fetch_mark_sheet", server: "hub", args: { url: "https://x.example/a" } }),
    [{ tool: "mcp__hub__fetch_mark_sheet", url: "https://x.example/a" }]);
  for (const tool of ["mark_fetch", "team_mark_fetch", "mcp__team_mark_fetch", "te_2d_am_mark_fetch"]) {
    const block = { type: "toolCall", name: "mcp", arguments: { tool, server: "team", args: { url: "mark://x/y" } } };
    const entry = { type: "message", message: { role: "assistant", content: [block] } };
    assert.deepEqual(branchCalls([entry]).calls, [{ tool: "mcp__team__mark_fetch", url: "mark://x/y" }]);
  }
});
