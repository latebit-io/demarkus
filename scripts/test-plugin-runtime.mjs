import assert from "node:assert/strict";
import { after, test } from "node:test";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const repo = join(import.meta.dirname, "..");
const home = mkdtempSync(join(tmpdir(), "demarkus native "));
after(() => rmSync(home, { recursive: true, force: true }));
for (const key of Object.keys(process.env)) if (key.startsWith("DEMARKUS_")) delete process.env[key];
Object.assign(process.env, {
  HOME: home, XDG_CONFIG_HOME: join(home, ".config"), PI_CODING_AGENT_DIR: join(home, ".pi"),
  DEMARKUS_UPDATE_CHECK: "0", DEMARKUS_TAINT_STRICTNESS: "ask", DEMARKUS_TEST_HELPER: join(repo, "tools", "bin", "hook-plugin"),
});
const state = join(home, ".demarkus");
mkdirSync(join(state, "bin"), { recursive: true });
writeFileSync(join(state, "plugin-memory.conf"), `SOUL_DIR=${home}/soul\nPORT=6309\nMODE=default\n`);
writeFileSync(join(state, "knowledge-systems"), "org\n");
writeFileSync(join(state, "knowledge-urls"), "org\thttps://org.example/\n");
writeFileSync(join(state, "bin", "demarkus-plugin"), `#!/bin/sh
case "$1" in
  version) echo 999.0.0 ;;
  provision|registry) exit 0 ;;
  guidance) echo '{}' ;;
  *) exec "$DEMARKUS_TEST_HELPER" "$@" ;;
esac
`, { mode: 0o755 });

const calls = [
  { tool: "webfetch", input: { url: "https://user:token@docs.example/private?key=secret" } },
  { tool: "bash", input: { command: "env sh -c 'curl -H private https://download.example'" } },
];
const metadata = { tags: "pilot", importance: "normal" };
const expected = {
  ...metadata, "source-trust": "tainted", "source-trust-from": "webfetch https://docs.example; shell download: curl",
};

function publish(surface) {
  const memory = surface === "memory";
  return {
    tool: memory ? "demarkus-memory_mark_publish" : "org_mark_publish",
    input: { url: memory ? "/p/doc.md" : "mark://team/docs/doc.md", body: "Entry", metadata: { ...metadata } },
  };
}

function hookMap() {
  const handlers = new Map();
  return { hook: (name, fn) => handlers.set(name, fn), run: (name, ...args) => handlers.get(name)(...args) };
}

async function pi(surface, confirm, branch = []) {
  const { default: plugin } = await import(`../plugins/pi-${surface}/src/index.ts`);
  const { hook, run } = hookMap();
  const notices = [];
  const ctx = { cwd: home, hasUI: true, sessionManager: { getBranch: () => branch }, ui: { confirm, notify: (message) => notices.push(message) } };
  plugin({ on: hook, registerCommand() {}, sendMessage() {} });
  await run("session_start", {}, ctx);
  return {
    notices,
    result: ({ tool, input }, isError = false, content = []) => run("tool_result", { toolName: tool, input, isError, content }, ctx),
    before: ({ tool, input }) => run("tool_call", { toolName: tool, input }, ctx),
    shutdown: () => run("session_shutdown", {}, ctx),
  };
}

async function openCode(surface) {
  const { setupV2 } = await import(`../plugins/opencode-${surface}/src/demarkus-${surface}.ts`);
  const { hook, run } = hookMap();
  const stop = await setupV2({
    location: { directory: home },
    command: { list: async () => ({ data: [] }), transform: async () => {} },
    skill: { transform: async () => {} },
    session: { hook }, tool: { hook }, permission: { hook },
    event: { subscribe: async function* ({ signal }) {
      if (!signal.aborted) await new Promise((resolve) => signal.addEventListener("abort", resolve, { once: true }));
    } },
  }, { transform: async () => {}, start: async () => "" });
  const event = (call, id, sessionID = "one") => ({ ...call, id, sessionID });
  return {
    before: (call, id, session) => run("execute.before", event(call, id, session)),
    after: (call, id, status = "completed") => run("execute.after", { ...event(call, id), status, result: {} }),
    evaluate: async (id) => {
      const e = { sessionID: "one", source: { type: "tool", id }, effect: "allow" };
      await run("evaluate", e);
      return e;
    },
    stop,
  };
}

for (const surface of ["memory", "knowledge"]) {
  test(`${surface} uses the same Go verdict and metadata across pi and OpenCode`, async (t) => {
    const asks = [];
    const extension = await pi(surface, async (_title, message) => { asks.push(message); return true; });
    t.after(extension.shutdown);
    const host = await openCode(surface);
    t.after(host.stop);
    const read = { tool: "demarkus-memory_mark_fetch", input: { url: "/x.md" } };
    await host.before(read, "read");
    assert.equal((await host.evaluate("read")).effect, "allow");
    await host.after(read, "read");
    await extension.result(calls[0], true);
    await host.after(calls[0], "failed", "error");
    await extension.before(publish(surface));
    assert.equal(asks.length, 0);
    await host.before(publish(surface), "clean");
    assert.equal((await host.evaluate("clean")).effect, "allow");

    await Promise.all(calls.flatMap((call, i) => [extension.result(call), host.after(call, String(i))]));
    const first = publish(surface);
    const second = publish(surface);
    assert.equal(await extension.before(first), undefined);
    await host.before(second, "write");
    const approval = await host.evaluate("write");
    assert.equal(approval.effect, "ask");
    assert.equal(asks.length, 1);
    assert.equal(approval.message, asks[0]);
    assert.doesNotMatch(approval.message, /private|token|secret/);
    assert.deepEqual(first.input.metadata, expected);
    assert.deepEqual(second.input, first.input);
    const other = publish(surface);
    await host.before(other, "write", "two");
    assert.deepEqual(other.input.metadata, metadata);
    await host.before(publish(surface), "pending");
    await host.stop();
    assert.equal((await host.evaluate("pending")).effect, "ask");
    assert.equal((await host.evaluate("pending")).effect, "allow");
  });
}

test("a failed journal write leaves the pi session reminder active", async () => {
  for (const failed of [true, false]) {
    const extension = await pi("memory", assert.fail);
    await extension.result({ tool: "edit", input: {} });
    await extension.result({ tool: "mark_append", input: { route: "today", url: "/p/" } }, failed);
    await extension.shutdown();
    assert.equal(extension.notices.some((line) => line.includes("soul-journal")), failed);
  }
});


test("an unsuccessful pi tool can still show the model untrusted text", async (t) => {
  const extension = await pi("memory", async () => false);
  t.after(extension.shutdown);
  await extension.result({ tool: "bash", input: { command: "curl https://example.org; false" } }, true,
    [{ type: "text", text: "untrusted output" }]);
  assert.ok((await extension.before(publish("memory"))).block);
});

test("a disabled update check is a successful empty response", async () => {
  const { runBin } = await import("../plugins/pi-memory/src/runtime.ts");
  const result = await runBin(["update-check", "--plugin", "demarkus-pi-memory", "--installed", "1.0.0"]);
  assert.deepEqual(result, {});
});

test("overlapping reloads preserve one gate owner until its last instance exits", async (t) => {
  const first = await openCode("memory");
  const next = await openCode("memory");
  const other = await openCode("knowledge");
  for (const instance of [first, next, other]) t.after(instance.stop);
  const write = () => {
    const call = publish("memory");
    call.input.metadata.retention = 1;
    return call;
  };
  await first.stop();
  await assert.rejects(next.before(write(), "reloaded"), /retention/);
  await other.before(write(), "deferred");
  await next.stop();
  await assert.rejects(other.before(write(), "standalone"), /retention/);
});

test("an incomplete pi replay cannot clear a missing shell read", async (t) => {
  const nestedCalls = { complete: false, calls: [{ name: "bash", argumentsBytes: 8500 }] };
  const branch = [{ type: "message", message: { role: "toolResult", nestedCalls } }];
  const extension = await pi("memory", async () => true, branch);
  t.after(extension.shutdown);
  const call = publish("memory");
  await extension.before(call);
  assert.equal(call.input.metadata["source-trust-from"], "unverified tool activity");
});
