import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";

test("pi SDK guards writes before binding and after reopening a session", async (t) => {
  const cwd = mkdtempSync(join(tmpdir(), "pi sdk "));
  const agentDir = join(cwd, ".pi");
  const bin = join(cwd, ".demarkus", "bin");
  mkdirSync(bin, { recursive: true });
  writeFileSync(join(bin, "demarkus-plugin"), `#!/bin/sh
case "$1" in
  version) echo 999.0.0 ;;
  provision|guidance) exit 0 ;;
  gate) cat >/dev/null; echo '{"decision":"block","reason":"policy check"}' ;;
  activity) cat >/dev/null; echo activity >> "$HOME/log"; echo '{"changedFiles":false,"journalWrite":false,"taint":[]}' ;;
  *) exit 1 ;;
esac
`, { mode: 0o755 });
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  process.env.HOME = cwd;
  process.env.PI_CODING_AGENT_DIR = agentDir;
  const { createAgentSession, DefaultResourceLoader, SessionManager } = await import("@earendil-works/pi-coding-agent");
  const { register } = await import("../src/plugin.ts");
  const sessionManager = SessionManager.inMemory(cwd);
  const log = join(cwd, "log");
  for (const first of ["knowledge", "memory"] as const) {
    const resourceLoader = new DefaultResourceLoader({
      cwd, agentDir, noSkills: true, noPromptTemplates: true, noThemes: true, noContextFiles: true,
      extensionFactories: [(pi) => register(pi, first), (pi) => register(pi, first === "memory" ? "knowledge" : "memory")],
    });
    await resourceLoader.reload();
    const { session } = await createAgentSession({ cwd, agentDir, sessionManager, resourceLoader });
    try {
      const write = () => session.agent.beforeToolCall!({
        toolCall: { name: "mark_publish", id: "w1" }, args: { url: "/doc.md" },
      } as any);
      writeFileSync(log, "");
      if (first === "memory") {
        sessionManager.appendMessage({ role: "assistant", content: [{ type: "toolCall", name: "webfetch", arguments: {} }] } as any);
        await session.extensionRunner.emit({ type: "session_tree" } as any);
      } else {
        assert.equal((await write())?.block, true);
        await session.agent.afterToolCall!({
          toolCall: { name: "webfetch", id: "r1" }, args: {}, result: { content: [] }, isError: false,
        } as any);
      }
      assert.equal(readFileSync(log, "utf8"), "activity\n");
      assert.equal((await write())?.block, true);
      await session.bindExtensions({});
      assert.equal((await write())?.block, true);
    } finally {
      session.dispose();
    }
  }
});
