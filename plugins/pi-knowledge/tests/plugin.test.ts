import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

test("standalone Knowledge checks the helper and gates proxy writes without provisioning", async (t) => {
  const original = process.env.HOME;
  const home = mkdtempSync(join(tmpdir(), "pi knowledge "));
  process.env.HOME = home;
  t.after(() => {
    if (original) process.env.HOME = original;
    else delete process.env.HOME;
    rmSync(home, { recursive: true, force: true });
  });
  const bin = join(home, ".demarkus", "bin");
  mkdirSync(bin, { recursive: true });
  writeFileSync(join(bin, "demarkus-plugin"), `#!/bin/sh
echo "$*" >> "$HOME/calls"
case "$1" in
  version) echo 999.0.0 ;;
  guidance)
    if [ -f "$HOME/.demarkus/knowledge-systems" ]; then echo '{"context":"Knowledge"}'
    else echo '{"context":"Join a system"}'; fi ;;
  nudge) cat >/dev/null; echo '{}' ;;
  gate) cat >/dev/null; echo '{"decision":"ask","reason":"verify","stamp":{"source-trust":"tainted","source-trust-from":"helper"}}' ;;
  *) exit 3 ;;
esac
`, { mode: 0o755 });
  const extension = (await import("../src/index.ts")).default;
  const hooks = new Map<string, (input: any, ctx: any) => Promise<any>>();
  const commands = new Map();
  const messages: any[] = [];
  extension({
    registerCommand: (name, spec) => commands.set(name, spec),
    on: (name: string, fn: any) => hooks.set(name, fn),
    sendMessage: (message) => messages.push(message),
  } as any);
  const ctx = { hasUI: true, cwd: home, ui: { notify: assert.fail, confirm: async () => true } };
  await hooks.get("session_start")!({}, ctx);
  await hooks.get("session_shutdown")!({}, ctx);
  await hooks.get("session_start")!({}, ctx);
  assert.doesNotMatch(readFileSync(join(home, "calls"), "utf8"), /^guidance /m);
  writeFileSync(join(home, ".demarkus", "knowledge-systems"), "org\n");
  const prompt = hooks.get("before_agent_start")!;
  assert.equal((await prompt({ prompt: "test" }, ctx)).message.content, "Knowledge");
  assert.equal(await prompt({ messageType: "custom" }, ctx), undefined);
  await commands.get("knowledge-join").handler("https://example.org/$&", ctx);
  assert.match(messages[0].content, /https:\/\/example\.org\/\$&/);
  const call = hooks.get("tool_call")!;
  const args = { url: "mark://team/doc", metadata: { tags: "topic" } };
  const proxy = (raw: unknown) => ({ toolName: "mcp", input: { tool: "org_mark_publish", server: "org", args: raw } });
  for (const malformed of ["{", "null", [], 45]) assert.ok((await call(proxy(malformed), ctx)).block);
  assert.ok((await call(proxy(args), { ...ctx, hasUI: false })).block);
  assert.ok((await call(proxy(args), { ...ctx, ui: { confirm: async () => false } })).block);
  assert.deepEqual(args.metadata, { tags: "topic" });
  for (const input of [proxy(JSON.stringify(args)), proxy(structuredClone(args))]) {
    assert.equal(await call(input, ctx), undefined);
    const sent = typeof input.input.args === "string" ? JSON.parse(input.input.args) : input.input.args;
    assert.deepEqual(sent.metadata, { tags: "topic", "source-trust": "tainted", "source-trust-from": "helper" });
  }
  await hooks.get("session_shutdown")!({}, ctx);
  const calls = readFileSync(join(home, "calls"), "utf8");
  assert.match(calls, /^version$/m);
  assert.match(calls, /^gate --strict$/m);
  assert.doesNotMatch(calls, /provision|registry|update-check/);
});
