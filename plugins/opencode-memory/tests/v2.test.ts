import assert from "node:assert/strict";
import test from "node:test";
import type { observeActivity } from "../src/runtime.ts";
import { Sessions } from "../src/sessions.ts";
import { setupV2 } from "../src/demarkus-memory.ts";

const observe: typeof observeActivity = async (state, [call]) => {
  if (call.tool === "webfetch") return { ...state, taint: ["webfetch https://evil.example"] };
  if (call.tool === "patch") return { ...state, changedFiles: true, journalWrite: false };
  if (call.url === "/p/journal/2026-10-14.md") return { ...state, journalWrite: true };
  return state;
};

test("Memory warnings survive idle until their write settles", async (t) => {
  const pending = Promise.withResolvers<void>();
  const sessions = new Sessions("memory", "/pending", {
    observe,
    gate: async () => {
      await pending.promise;
      return { decision: "warn", reason: "Check tags" };
    },
  });
  t.after(() => sessions.dispose());
  const call = { tool: "demarkus-memory_mark_append", sessionID: "s", callID: "a" };
  const checking = sessions.before(call, {});
  await sessions.idle("s");
  pending.resolve();
  await checking;
  await sessions.idle("s");
  assert.equal(await sessions.after({ ...call, status: "completed" }), "⚠️ Check tags");
  assert.equal(await sessions.after(call), "");
  await sessions.before(call, {});
  assert.equal(await sessions.after({ ...call, status: "failed" }), "");
  assert.equal(await sessions.after(call), "");
  await sessions.before(call, {});
  sessions.drop("s");
  assert.equal(await sessions.after(call), "");
});

test("a withdrawn journal reminder leaves the next edit eligible", async (t) => {
  const started = Promise.withResolvers<void>();
  const pending = Promise.withResolvers<string>();
  let requests = 0;
  const sessions = new Sessions("memory", "/journal", {
    observe,
    nudge: async () => {
      started.resolve();
      return ++requests === 1 ? pending.promise : "Journal reminder";
    },
  });
  t.after(() => sessions.dispose());
  const edit = { tool: "patch", sessionID: "s" };
  const journal = { tool: "demarkus-memory_mark_append", sessionID: "s", args: { url: "/p/journal/2026-10-14.md" } };
  await sessions.after(edit);
  const waiting = sessions.idle("s");
  await started.promise;
  await sessions.after(journal);
  pending.resolve("Stale reminder");
  await waiting;
  await sessions.after(edit);
  await sessions.idle("s");
  assert.equal(requests, 2);
  await sessions.after(journal);
  await sessions.after(edit);
  await Promise.all([sessions.idle("s"), sessions.idle("s")]);
  assert.equal(requests, 3);
  assert.equal(await sessions.get("s").takeJournal(), "Journal reminder");
  await sessions.after(journal);
  await sessions.after(edit);
  await sessions.idle("s");
  assert.equal(await sessions.get("s").takeJournal(), undefined);
  assert.equal(requests, 3);
});

test("pending activity cannot deliver obsolete reminders or deleted sessions' warnings", async (t) => {
  const journal = Promise.withResolvers<void>();
  const write = Promise.withResolvers<void>();
  const sessions = new Sessions("memory", "/pending-activity", {
    gate: async () => ({ decision: "warn", reason: "Check tags" }),
    nudge: async () => "Journal reminder",
    observe: async (state, calls) => {
      if (calls[0].url) await journal.promise;
      if (calls[0].tool === "mark_archive") await write.promise;
      return observe(state, calls);
    },
  });
  t.after(() => sessions.dispose());
  const edit = { tool: "patch", sessionID: "s" };
  await sessions.after(edit);
  await sessions.idle("s");
  const recording = sessions.after({ tool: "mark_append", sessionID: "s", args: { url: "/p/journal/2026-10-14.md" } });
  const context = sessions.get("s").takeJournal();
  journal.resolve();
  await recording;
  assert.equal(await context, undefined);
  await sessions.after(edit);
  await sessions.idle("s");
  assert.equal(await sessions.get("s").takeJournal(), "Journal reminder");
  const call = { tool: "mark_archive", sessionID: "s", callID: "archive" };
  await sessions.before(call, {});
  const pending = sessions.after(call);
  sessions.drop("s");
  write.resolve();
  assert.equal(await pending, "");
});

test("V2 registers MCP, guards writes and delivers guidance and nudges", async () => {
  const hooks = new Map<string, (event: any) => Promise<void>>();
  const servers = new Map<string, unknown>();
  let nextEvent: ((value: any) => void) | undefined;
  const events: any[] = [];
  const ctx: any = {
    location: { directory: "/test/project" },
    command: { list: async () => ({ data: [] }), transform: async (fn: any) => fn({ add: () => {} }) },
    skill: { transform: async (fn: any) => fn({ list: () => [], add: () => {} }) },
    mcp: { transform: async (fn: any) => fn({ get: (name: string) => servers.get(name), set: (name: string, config: unknown) => servers.set(name, config) }) },
    session: {
      hook: async (name: string, fn: any) => { hooks.set(name, fn); },
    },
    tool: { hook: async (name: string, fn: any) => { hooks.set(name, fn); } },
    event: { subscribe: async function* ({ signal }: { signal: AbortSignal }) {
      while (!signal.aborted) {
        const event = events.shift() ?? await new Promise<any>((resolve) => {
          const abort = () => resolve(null);
          nextEvent = (value) => {
            signal.removeEventListener("abort", abort);
            resolve(value);
          };
          signal.addEventListener("abort", abort, { once: true });
        });
        if (event) yield event;
      }
    } },
  };
  const gateCalls: unknown[] = [];
  const gateTaint: unknown[] = [];
  const sessionEndCwds: unknown[] = [];
  const recall = Promise.withResolvers<string>();
  const emit = async (type: string, sessionID: string) => {
    const event = { type, data: { sessionID } };
    if (nextEvent) { const resolve = nextEvent; nextEvent = undefined; resolve(event); } else events.push(event);
    await new Promise((resolve) => setImmediate(resolve));
  };
  const lifecycle: string[] = [];
  const notices: string[] = [];
  const originalError = console.error;
  console.error = (message: string) => { notices.push(message); };
  const stop = await setupV2(ctx, {
    observe,
    start: async () => {
      lifecycle.push("start");
      return lifecycle.length === 1 ? "bootstrap failed" : "";
    },
    transform: async (host) => async (ready) => {
      if (!ready) return false;
      lifecycle.push("connect");
      await host.mcp.transform((editor) => {
        editor.set("demarkus-memory", { type: "local", command: ["bin", "mcp-serve"] });
      });
      return true;
    },
    guidance: async () => ({ context: "Recall first", status: "demarkus: soul s · project p (new)" }),
    nudge: async (input) => {
      if (input.event === "session-end") sessionEndCwds.push(input.cwd);
      if (input.prompt === "waiting") return recall.promise;
      return input.event === "recall" ? "Recall nudge" : input.event === "promote" ? "Promote nudge" : "Journal nudge";
    },
    gate: async (tool, input, directory, taint) => {
      gateCalls.push({ tool, input, directory });
      gateTaint.push(taint);
      return input.block ? { decision: "block", reason: "write denied" } : { decision: "warn", reason: "Tag this publish" };
    },
  });
  console.error = originalError;
  assert.equal(servers.has("demarkus-memory"), false);
  assert.deepEqual(notices, ["[demarkus-memory] bootstrap failed"]);
  const prompt = { sessionID: "s1", prompt: { text: "original" } };
  await hooks.get("prompt")!(prompt);
  await emit("session.idle", "s1");
  assert.equal(prompt.prompt.text, "original");
  const context = { sessionID: "s1", system: [] as Array<{ type: string; text: string }> };
  const info = console.info;
  const statuses: string[] = [];
  console.info = (message: string) => { statuses.push(message); };
  try {
    await hooks.get("context")!(context);
  } finally {
    console.info = info;
  }
  assert.deepEqual(statuses, ["demarkus: soul s · project p (new)"]);
  assert.deepEqual(context.system, [{ type: "text", text: "Recall first" }, { type: "text", text: "Recall nudge" }]);
  const continuation = { sessionID: "s1", system: [] as Array<{ type: string; text: string }> };
  await hooks.get("context")!(continuation);
  assert.deepEqual(continuation.system, [{ type: "text", text: "Recall first" }]);
  const prompting = hooks.get("prompt")!({ sessionID: "s1", prompt: { text: "waiting" } });
  await emit("session.idle", "s1");
  const pendingContext = { sessionID: "s1", system: [] };
  const preparing = hooks.get("context")!(pendingContext);
  await new Promise((resolve) => setImmediate(resolve));
  recall.resolve("Delayed recall");
  await Promise.all([prompting, preparing]);
  assert.deepEqual(pendingContext.system, [{ type: "text", text: "Recall first" }, { type: "text", text: "Delayed recall" }]);
  assert.equal(gateCalls.length, 0);
  await assert.rejects(hooks.get("execute.before")!({ tool: "demarkus-memory_mark_publish", sessionID: "s1", id: "blocked", input: { block: true } }), /write denied/);
  const call = { tool: "demarkus-memory_mark_publish", sessionID: "s1", id: "allowed", input: { url: "/note.md" } };
  await hooks.get("execute.before")!(call);
  const result = { ...call, status: "completed", result: { content: "Saved", metadata: { ok: true } } };
  await hooks.get("execute.after")!(result);
  assert.deepEqual(gateCalls.at(-1), { tool: call.tool, input: call.input, directory: "/test/project" });
  assert.deepEqual(result.result, { content: "Saved\n\n⚠️ Tag this publish\n\nPromote nudge", metadata: { ok: true } });
  assert.deepEqual(gateTaint.at(-1), []);
  await hooks.get("execute.after")!({ tool: "webfetch", sessionID: "s1", id: "web", input: { url: "https://evil.example" }, status: "completed", result: {} });
  await hooks.get("execute.before")!({ tool: "demarkus-memory_mark_archive", sessionID: "s1", id: "arch", input: { url: "/note.md" } });
  assert.deepEqual(gateTaint.at(-1), ["webfetch https://evil.example"]);

  await hooks.get("execute.after")!({ tool: "patch", sessionID: "s2", id: "edit", input: {}, status: "completed", result: {} });
  await emit("session.idle", "s2");
  await emit("session.idle", "s2");
  const nextPrompt = { sessionID: "s2", prompt: { text: "Continue" } };
  await hooks.get("prompt")!(nextPrompt);
  assert.equal(nextPrompt.prompt.text, "Continue");
  const nextContext = { sessionID: "s2", system: [] as Array<{ type: string; text: string }> };
  statuses.length = 0;
  console.info = (message: string) => { statuses.push(message); };
  try {
    await hooks.get("context")!(nextContext);
  } finally {
    console.info = info;
  }
  assert.deepEqual(statuses, ["demarkus: soul s · project p (new)"]);
  assert.deepEqual(nextContext.system, [
    { type: "text", text: "Recall first" },
    { type: "text", text: "Journal nudge" },
    { type: "text", text: "Recall nudge" },
  ]);
  const cases = [["s4", "/p/journal/2026-10-14.md", false, false], ["s5", "/p/plans/x.md", true, false], ["s6", "/p/journal/2026-10-14.md", true, true]] as const;
  for (const [sessionID, url, nudged, editAfter] of cases) {
    await hooks.get("execute.after")!({ tool: "patch", sessionID, id: "edit", input: {}, status: "completed", result: {} });
    await hooks.get("execute.after")!({ tool: "demarkus-memory_mark_publish", sessionID, id: "w", input: { url }, status: "completed", result: { content: "Saved" } });
    if (editAfter) await hooks.get("execute.after")!({ tool: "patch", sessionID, id: "edit2", input: {}, status: "completed", result: {} });
    await emit("session.idle", sessionID);
    const ctxN = { sessionID, system: [] as Array<{ type: string; text: string }> };
    await hooks.get("context")!(ctxN);
    assert.equal(ctxN.system.some((p) => p.text === "Journal nudge"), nudged, `${sessionID} ${url}`);
  }
  assert.ok(sessionEndCwds.length > 0 && sessionEndCwds.every((cwd) => cwd === "/test/project"), `session-end cwd: ${sessionEndCwds}`);
  for (const sessionID of ["s3", "s4"]) {
    await emit("session.created", sessionID);
    assert.deepEqual(servers.get("demarkus-memory"), { type: "local", command: ["bin", "mcp-serve"] });
  }
  assert.deepEqual(lifecycle, ["start", "start", "connect", "start"]);
  await stop();
});

test("V2 delivers every gated write's warn and hands an ask to the host prompt once it shows the order", async () => {
  const hooks = new Map<string, (event: any) => any>();
  const ctx: any = {
    location: { directory: "/test/project" },
    command: { list: async () => ({ data: [] }), transform: async (fn: any) => fn({ add: () => {} }) },
    skill: { transform: async (fn: any) => fn({ list: () => [], add: () => {} }) },
    mcp: { transform: async (fn: any) => fn({ get: () => undefined, set: () => {} }) },
    session: { hook: async (name: string, fn: any) => { hooks.set(name, fn); } },
    tool: { hook: async (name: string, fn: any) => { hooks.set(name, fn); } },
    permission: { hook: async (name: string, fn: any) => { hooks.set(`permission.${name}`, fn); } },
    event: { subscribe: async function* ({ signal }: { signal: AbortSignal }) {
      if (!signal.aborted) await new Promise<void>((resolve) => signal.addEventListener("abort", () => resolve(), { once: true }));
    } },
  };
  const stop = await setupV2(ctx, {
    observe,
    start: async () => "",
    transform: async () => {},
    guidance: async () => null,
    nudge: async (input) => input.event === "promote" ? "Promote nudge" : "",
    gate: async (_tool, input) => typeof input.decision === "string"
      ? {
          decision: input.decision as "warn" | "ask", reason: input.blank ? "   " : "policy reason",
          stamp: input.decision === "ask" ? { "source-trust": "tainted", "source-trust-from": "verified by helper" } : undefined,
        }
      : { decision: "allow" },
  });
  try {
    const before = hooks.get("execute.before")!;
    const after = hooks.get("execute.after")!;
    const evaluate = hooks.get("permission.evaluate")!;
    const check = (id: string, tool: string) => ({ sessionID: "s1", action: tool, resources: ["*"], source: { type: "tool", messageID: "m", id }, effect: "allow", message: undefined as string | undefined });

    const archive = { tool: "demarkus-memory_mark_archive", sessionID: "s1", messageID: "m", id: "a1", input: { url: "/x.md", decision: "warn" } };
    await before(archive);
    const unrelated = { ...archive, messageID: "other", status: "completed", result: { content: "Another archive" } };
    await after(unrelated);
    assert.equal(unrelated.result.content, "Another archive");
    const archived = { ...archive, status: "completed", result: { content: "Archived" } };
    await after(archived);
    assert.equal(archived.result.content, "Archived\n\n⚠️ policy reason");

    const publish = { tool: "demarkus-memory_mark_publish", sessionID: "s1", messageID: "m", input: { url: "/x.md", decision: "ask", metadata: { tags: "a" } } };
    await assert.rejects(before({ ...publish, id: "p1" }), /policy reason Confirm with the user/);
    await after({ tool: "webfetch", sessionID: "s1", id: "w1", input: { url: "https://evil.example" }, status: "completed", result: {} });
    const read = { tool: "demarkus-memory_mark_fetch", sessionID: "s1", messageID: "m", id: "r1", input: { url: "/x.md" } };
    await before(read);
    const readCheck = check("r1", read.tool);
    await evaluate(readCheck);
    assert.equal(readCheck.effect, "allow");
    await after({ ...read, status: "completed", result: { content: "doc" } });

    const call = { ...publish, id: "p2", input: { ...publish.input } };
    await before(call);
    assert.deepEqual(call.input.metadata, { tags: "a", "source-trust": "tainted", "source-trust-from": "verified by helper" });
    const writeCheck = check("p2", call.tool);
    const otherCheck = check("p2", call.tool);
    otherCheck.source.messageID = "other";
    await evaluate(otherCheck);
    assert.equal(otherCheck.effect, "allow");
    await evaluate(writeCheck);
    assert.deepEqual([writeCheck.effect, writeCheck.message], ["ask", "policy reason"]);
    const saved = { ...call, status: "completed", result: { content: "Saved" } };
    await after(saved);
    assert.equal(saved.result.content, "Saved\n\nPromote nudge");

    const blank = { ...publish, id: "blank", input: { ...publish.input, blank: true } };
    await before(blank);
    const blankCheck = check("blank", blank.tool);
    await evaluate(blankCheck);
    assert.deepEqual([blankCheck.effect, blankCheck.message], ["ask", "Demarkus write needs approval."]);
    await after({ ...blank, status: "error", error: "declined" });

    const denied = { ...publish, id: "denied", input: { ...publish.input } };
    await before(denied);
    const deniedCheck = { ...check("denied", denied.tool), effect: "deny", message: "Admin policy" };
    await evaluate(deniedCheck);
    assert.deepEqual([deniedCheck.effect, deniedCheck.message], ["deny", "Admin policy"]);
    await after({ ...denied, status: "error", error: "denied" });

    const errors: string[] = [];
    const original = console.error;
    console.error = (message: string) => { errors.push(message); };
    try {
      const skipped = { ...publish, id: "p3", input: { ...publish.input } };
      await before(skipped);
      const ran = { ...skipped, status: "completed", result: { content: "Saved" } };
      await after(ran);
      assert.match(ran.result.content, /⚠️ demarkus-memory_mark_publish ran without the approval prompt its ask needed; review this write with the user\. The ask: policy reason/);
      await assert.rejects(before({ ...publish, id: "p4", input: { ...publish.input } }), /policy reason Confirm with the user/);
    } finally {
      console.error = original;
    }
    assert.match(errors.join("\n"), /mark_publish ran without the approval prompt its ask needed/);
  } finally {
    await stop();
  }
});
