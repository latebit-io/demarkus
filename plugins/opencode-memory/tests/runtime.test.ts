import assert from "node:assert/strict";
import { chmodSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { SessionActivity, applyStamp, callGate, isGatedWrite, observeActivity } from "../src/runtime.ts";

test("write checks match the complete tool name", () => {
  for (const verb of ["publish", "append", "archive", "curate", "promote", "graph_publish"]) {
    for (const name of ["mark_", "demarkus-memory_mark_", "mcp__org__mark_"]) assert.ok(isGatedWrite(name + verb));
  }
  for (const name of ["mark_fetch", "bookmark_publish", "mark_append_preview"]) assert.ok(!isGatedWrite(name));
});

test("parallel events stay in order and carry only activity fields", async () => {
  let finish!: () => void;
  const pause = new Promise<void>((resolve) => { finish = resolve; });
  const seen: unknown[] = [];
  const activity = new SessionActivity(async (previous, calls) => {
    seen.push(calls);
    if (calls[0].tool === "one") await pause;
    return { ...previous, taint: [...previous.taint, calls[0].tool] };
  });
  const first = activity.record("one", { body: "private", metadata: { tags: "topic" }, command: "echo hello" });
  const second = activity.record("two", { route: "today", url: "/p/", result: "private" });
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(seen, [[{ tool: "one", command: "echo hello" }]]);
  finish();
  assert.deepEqual((await first).taint, ["one"]);
  assert.deepEqual((await second).taint, ["one", "two"]);
  assert.deepEqual(seen[1], [{ tool: "two", route: "today", url: "/p/" }]);
  assert.deepEqual((await activity.snapshot()).taint, ["one", "two"]);
});

test("branch replay carries only trust state into a new session", async () => {
  const resumed = new SessionActivity(async () => ({ changedFiles: true, journalWrite: true, taint: ["webfetch"] }));
  assert.deepEqual(await resumed.replay([{ tool: "webfetch" }]), { changedFiles: false, journalWrite: false, taint: ["webfetch"] });
  assert.deepEqual((await new SessionActivity().snapshot()).taint, []);
});

test("a broken helper cannot forge a verdict or clear untrusted reads", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "helper "));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const bin = join(root, "broken");
  for (const value of [
    '{"decision":"maybe"}',
    '{"decision":"allow","reason":123}',
    '{"decision":"ask","stamp":{"tags":"replaced"}}',
    '{"decision":"ask","stamp":{"source-trust":"tainted","source-trust-from":"x","tags":"injected"}}',
  ]) {
    writeFileSync(bin, `#!/bin/sh\ncat >/dev/null\necho '${value}'\n`);
    chmodSync(bin, 0o755);
    assert.equal((await callGate("mark_publish", {}, root, [], bin)).decision, "block");
  }
  writeFileSync(bin, "#!/bin/sh\nexit 1\n");
  const signal = await observeActivity({ changedFiles: true, journalWrite: true, taint: ["remote"] },
    [{ tool: "bash", command: "x".repeat(1024 * 1024) }], bin);
  assert.deepEqual(signal, { changedFiles: true, journalWrite: true, taint: ["remote", "unverified tool activity"] });
  const edited = await observeActivity(signal, [{ tool: "patch" }], bin);
  assert.deepEqual(edited, { ...signal, journalWrite: false });
});

test("a helper ignoring termination cannot hold a write open", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "stalled helper "));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const bin = join(root, "stalled");
  writeFileSync(bin, "#!/bin/sh\ntrap '' TERM\necho '{\"decision\":\"allow\"}'\nexec sleep 15\n", { mode: 0o755 });
  const log = t.mock.method(console, "error", () => {});
  const start = performance.now();
  assert.equal((await callGate("mark_publish", {}, root, [], bin)).decision, "block");
  assert.ok(performance.now() - start < 10_000);
  assert.match(log.mock.calls[0].arguments[0], /timed out/);
});

test("a host approval applies only the metadata supplied by the gate", () => {
  const input = { metadata: { tags: "pilot", "source-trust": "trusted" } };
  applyStamp(input, undefined);
  assert.equal(input.metadata["source-trust"], "trusted");
  const stamp = { "source-trust": "tainted", "source-trust-from": "websearch" };
  applyStamp(input, stamp);
  assert.deepEqual(input.metadata, { tags: "pilot", ...stamp });
});
