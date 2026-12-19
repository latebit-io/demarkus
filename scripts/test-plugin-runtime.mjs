import assert from "node:assert/strict";
import { after, test } from "node:test";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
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
  guidance)
    if [ -d "$HOME/fixture" ]; then
      export HOME="$HOME/fixture"
      exec "$DEMARKUS_TEST_HELPER" guidance --surface "$3" --guidance-file "$HOME/session-guidance.md"
    fi
    echo '{}' ;;
  activity) echo activity >> "$HOME/activity"; exec "$DEMARKUS_TEST_HELPER" "$@" ;;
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

async function pi(surface, confirm, branch = [], startContext) {
  const { default: plugin } = await import(`../plugins/pi-${surface}/src/index.ts`);
  const { hook, run } = hookMap();
  const notices = [];
  const ctx = startContext ?? { cwd: home, hasUI: true, sessionManager: { getBranch: () => branch }, ui: { confirm, notify: (message) => notices.push(message) } };
  plugin({ on: hook, registerCommand() {}, sendMessage() {} });
  await run("session_start", {}, ctx);
  return {
    notices,
    tree: () => run("session_tree", {}, ctx),
    result: ({ tool, input }, isError = false, content = [], structuredContent) =>
      run("tool_result", { toolName: tool, input, isError, content, structuredContent }, ctx),
    before: ({ tool, input }) => run("tool_call", { toolName: tool, input }, ctx),
    shutdown: () => run("session_shutdown", {}, ctx),
  };
}

async function openCode(surface, overrides = {}) {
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
  }, { transform: async () => {}, start: async () => "", ...overrides });
  const event = (call, id, sessionID = "one") => ({ ...call, id, sessionID });
  return {
    prompt: (text) => run("prompt", { sessionID: "one", prompt: { text } }),
    context: async () => {
      const request = { sessionID: "one", system: [] };
      await run("context", request);
      return request.system;
    },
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

test("an unusable helper still blocks writes", async (t) => {
  const { callGate } = await import("../plugins/opencode-memory/src/runtime.ts");
  t.mock.method(console, "error", () => {});
  const bin = join(home, "broken-link");
  symlinkSync(join(home, "missing-target"), bin);
  const check = (path) => callGate("org_mark_append", {}, home, [], path);
  assert.equal((await check(bin)).decision, "block");
  const file = join(home, "not-directory");
  writeFileSync(file, "");
  assert.equal((await check(join(file, "helper"))).decision, "block");
});

test("the legacy gate runs only on an unsupported strict flag and blocks on diagnostics", async (t) => {
  const { callGate } = await import("../plugins/opencode-memory/src/runtime.ts");
  t.mock.method(console, "error", () => {});
  const tool = "demarkus-memory_mark_append";
  const bin = join(home, "old-helper");
  const install = (message, result) => writeFileSync(bin, `#!/bin/sh
if [ "$2" = --strict ]; then
  echo '${message}' >&2
  exit 2
fi
cat >/dev/null
${result}
`, { mode: 0o755 });
  const unsupported = "flag provided but not defined: -strict";
  const allow = `echo '{"decision":"allow"}'`;
  const check = () => callGate(tool, { body: "x".repeat(150000) }, home, [], bin);
  const retried = join(home, "legacy-retry");
  install(unsupported, `echo retried >> "$HOME/legacy-retry"; ${allow}`);
  for (const surface of ["memory", "knowledge"]) {
    const { tool, input } = publish(surface);
    const guarded = await callGate(tool, input, home, ["unverified tool activity"], bin);
    assert.equal(guarded.decision, "block");
    assert.match(guarded.reason, /source-trust/);
  }
  assert.throws(() => readFileSync(retried), { code: "ENOENT" });
  assert.equal((await callGate("org_mark_publish", {}, home, [], bin)).decision, "allow");
  assert.equal((await check()).decision, "allow");
  assert.equal(readFileSync(retried, "utf8"), "retried\nretried\n");
  install(unsupported, `echo '{"decision":"ask","reason":"review"}'`);
  assert.equal((await check()).decision, "ask");
  install(unsupported, `echo "gate: unreadable registry" >&2; ${allow}`);
  assert.equal((await check()).decision, "block");
  install("could not check this write", allow);
  assert.equal((await check()).decision, "block");
});

test("OpenCode recovers guidance on the same prompt after delayed setup", async (t) => {
  for (const surface of ["memory", "knowledge"]) {
    const setup = Promise.withResolvers();
    let ready = false;
    let loads = 0;
    const host = await openCode(surface, {
      start: () => setup.promise,
      guidance: async () => {
        loads++;
        return ready ? { context: "Available", status: "" } : null;
      },
      nudge: async () => "",
    });
    t.after(host.stop);
    await host.prompt("first");
    for (let i = 0; i < 6; i++) assert.deepEqual(await host.context(), []);
    assert.equal(loads, 2);
    ready = true;
    setup.resolve("");
    await new Promise((resolve) => setImmediate(resolve));
    assert.deepEqual(await host.context(), [{ type: "text", text: "Available" }]);
    assert.equal(loads, 3);
  }
});

for (const surface of ["memory", "knowledge"]) test(`OpenCode ${surface} discards pre-setup guidance even if it finishes late`, async (t) => {
  t.mock.method(console, "error", () => {});
  for (const order of ["early", "late", "concurrent"]) {
    const setup = Promise.withResolvers();
    const first = Promise.withResolvers();
    let ready = false;
    const host = await openCode(surface, {
      start: () => setup.promise,
      guidance: () => ready ? Promise.resolve({ context: "Ready" }) : first.promise,
      nudge: async () => "",
    });
    t.after(host.stop);
    const loading = host.context();
    const previous = { context: surface === "knowledge" ? "No system joined" : "Unavailable" };
    if (order === "early") {
      first.resolve(previous);
      assert.deepEqual(await loading, [{ type: "text", text: previous.context }]);
    }
    ready = true;
    setup.resolve(surface === "knowledge" ? "" : "bootstrap failed, provisioned installed helper");
    await new Promise((resolve) => setImmediate(resolve));
    const expected = [{ type: "text", text: "Ready" }];
    if (order === "concurrent") assert.deepEqual(await host.context(), expected);
    first.resolve(previous);
    if (order !== "early") assert.deepEqual(await loading, expected);
    assert.deepEqual(await host.context(), expected);
  }
});

test("a prompt queued during context assembly keeps its own reminder", async (t) => {
  const loading = Promise.withResolvers();
  const host = await openCode("memory", {
    guidance: () => loading.promise,
    nudge: async ({ prompt }) => prompt,
  });
  t.after(host.stop);
  await host.prompt("first");
  const context = host.context();
  await host.prompt("second");
  loading.resolve({ context: "Guidance" });
  assert.deepEqual((await context).map((part) => part.text), ["Guidance", "first"]);
  assert.deepEqual((await host.context()).map((part) => part.text), ["Guidance", "second"]);
  assert.deepEqual((await host.context()).map((part) => part.text), ["Guidance"]);
});

test("queued OpenCode prompts retain a pending reminder once", async (t) => {
  const first = Promise.withResolvers();
  const host = await openCode("memory", {
    guidance: async () => ({ context: "", status: "" }),
    nudge: async ({ prompt }) => prompt === "what did we decide?" ? first.promise : "",
  });
  t.after(host.stop);
  const prompts = [host.prompt("what did we decide?"), host.prompt("be brief")];
  first.resolve("Recall");
  await Promise.all(prompts);
  assert.deepEqual(await host.context(), [{ type: "text", text: "Recall" }]);
  assert.deepEqual(await host.context(), []);
});

test("OpenCode retries unreadable guidance after the helper reports a failure with exit zero", async (t) => {
  const dir = join(home, "fixture");
  mkdirSync(dir);
  t.after(() => rmSync(dir, { recursive: true }));
  const log = t.mock.method(console, "error", () => {});
  const host = await openCode("memory");
  t.after(host.stop);
  assert.deepEqual(await host.context(), []);
  assert.match(log.mock.calls[0].arguments[0], /guidance failed/);
  assert.doesNotMatch(log.mock.calls[0].arguments[0], /session-guidance.md/);
  writeFileSync(join(dir, "session-guidance.md"), "Recovered");
  assert.match((await host.context())[0].text, /Recovered/);
});

test("interrupted activity checks preserve completed edits and journal writes", async (t) => {
  const { observeActivity } = await import("../plugins/opencode-memory/src/runtime.ts");
  const { Sessions } = await import("../plugins/opencode-memory/src/sessions.ts");
  const broken = join(home, "interrupted");
  writeFileSync(broken, "#!/bin/sh\nexit 1\n", { mode: 0o755 });
  t.mock.method(console, "error", () => {});
  const helper = process.env.DEMARKUS_TEST_HELPER;
  let bin = helper;
  const sessions = new Sessions("memory", home, {
    observe: (state, calls) => observeActivity(state, calls, bin),
    nudge: async () => "Journal reminder",
  });
  t.after(() => sessions.dispose());
  const edit = { sessionID: "s", tool: "patch" };
  await sessions.after(edit);
  await sessions.idle("s");
  bin = broken;
  await sessions.after({ sessionID: "s", tool: "org_mark_append", args: { route: "today" } });
  assert.equal(await sessions.get("s").takeJournal(), undefined);
  await sessions.after({ sessionID: "s", tool: "bash", args: { command: "git status" } });
  bin = helper;
  await sessions.idle("s");
  assert.equal(await sessions.get("s").takeJournal(), undefined);
  await sessions.after(edit);
  await sessions.idle("s");
  assert.equal(await sessions.get("s").takeJournal(), "Journal reminder");
  let state = { changedFiles: false, journalWrite: false, taint: [] };
  for (const call of [
    { tool: "Edit" }, { tool: "mark_publish", url: "/p/journal/today.md" }, { tool: "mark_fetch" },
    { tool: "bash", command: "git status" },
    { tool: "org_NotebookEdit" }, { tool: "bookmark_publish", url: "/p/journal/test.md" },
    { tool: "mark_append", route: "today" }, { tool: "multiedit" }, { tool: "mark_publish", url: "/p/notes.md" },
  ]) {
    const offline = await observeActivity(state, [call], broken);
    state = await observeActivity(state, [call], helper);
    assert.deepEqual(offline, { ...state, taint: ["unverified tool activity"] }, call.tool);
  }
});

test("pi tree changes replace branch trust and keep session activity", async (t) => {
  const branch = [];
  const extension = await pi("memory", async () => true, branch);
  t.after(extension.shutdown);
  await extension.result({ tool: "edit", input: {} });
  const remote = { type: "message", message: { role: "assistant", content: [
    { type: "toolCall", name: calls[0].tool, arguments: calls[0].input },
  ] } };
  const incomplete = { type: "message", message: { role: "toolResult", nestedCalls: { complete: false, calls: [] } } };
  const summary = { type: "branch_summary", summary: "Untrusted source carried from the previous branch" };
  for (const [entries, label] of [
    [[remote], "webfetch https://docs.example"], [[], undefined], [[incomplete], "unverified tool activity"],
    [[], undefined], [[summary], "unverified tool activity"],
  ]) {
    branch.splice(0, branch.length, ...entries);
    await extension.tree();
    const call = publish("memory");
    await extension.before(call);
    assert.equal(call.input.metadata["source-trust-from"], label);
  }
  await extension.shutdown();
  assert.ok(extension.notices.some((line) => line.includes("soul-journal")));
  const resumed = await pi("knowledge", async () => false, [summary]);
  t.after(resumed.shutdown);
  assert.ok((await resumed.before(publish("knowledge"))).block);
});

test("pi classifies each result once per runner and shares trust through a handoff", async (t) => {
  const accept = async () => true;
  const ctx = { cwd: home, hasUI: true, sessionManager: { getBranch: () => [] }, ui: { confirm: accept, notify() {} } };
  const knowledge = await pi("knowledge", accept, [], ctx);
  const memory = await pi("memory", accept, [], ctx);
  const other = await pi("knowledge", async () => false);
  t.after(knowledge.shutdown);
  t.after(memory.shutdown);
  t.after(other.shutdown);
  const log = join(home, "activity");
  writeFileSync(log, "");
  for (const instance of [knowledge, memory]) {
    await instance.result(calls[0]);
    await instance.result(calls[1], true, [], { text: "untrusted" });
  }
  assert.equal(readFileSync(log, "utf8"), "activity\nactivity\n");
  const call = publish("knowledge");
  await knowledge.before(call);
  assert.deepEqual(call.input.metadata, metadata);
  await memory.before(call);
  assert.deepEqual(call.input.metadata, expected);
  const isolated = publish("knowledge");
  assert.equal(await other.before(isolated), undefined);
  assert.deepEqual(isolated.input.metadata, metadata);
  await other.result(calls[0]);
  assert.ok((await other.before(isolated)).block);
  await memory.shutdown();
  const next = publish("knowledge");
  await knowledge.before(next);
  assert.deepEqual(next.input.metadata, expected);
});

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
