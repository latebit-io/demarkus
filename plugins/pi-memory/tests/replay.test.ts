import assert from "node:assert/strict";
import test from "node:test";
import { branchCalls } from "../src/plugin.ts";

test("resume replays structured assistant and nested calls without tool output", () => {
  const entries = [
    { type: "model_change" },
    { type: "message", message: { role: "user", content: [{ type: "toolCall", name: "websearch" }] } },
    { type: "message", message: { role: "assistant", content: [
      { type: "text", text: "websearch" },
      { type: "toolCall", name: "bash", arguments: { command: "curl -s https://x" } },
      { type: "toolCall", name: "mcp", arguments: { tool: "exa_web_search_exa", args: '{"query":"private"}' } },
      { type: "toolCall", name: "mcp", arguments: { tool: "soul_mark_publish", args: { url: "/p/", body: "private" } } },
    ] } },
    { type: "message", message: { role: "toolResult", content: [{ type: "text", text: "webfetch https://planted.example" }],
      nestedCalls: { calls: [{ name: "webfetch", arguments: { url: "https://nested.example" }, status: "ok" }] } } },
  ];
  assert.deepEqual(branchCalls(entries).calls, [
    { tool: "bash", command: "curl -s https://x" },
    { tool: "exa_web_search_exa" },
    { tool: "soul_mark_publish", url: "/p/" },
    { tool: "webfetch", url: "https://nested.example" },
  ]);
  assert.deepEqual(branchCalls([]), { calls: [], incomplete: false });
});

test("incomplete nested history stays unverified without retained calls", () => {
  const nestedCalls = { complete: false, calls: [] };
  const entry = { type: "message", message: { role: "toolResult", nestedCalls } };
  assert.deepEqual(branchCalls([entry]), { calls: [], incomplete: true });
});
