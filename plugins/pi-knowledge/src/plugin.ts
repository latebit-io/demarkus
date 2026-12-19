import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { NativeServers, piConfigs } from "./native.ts";
import {
  ASSETS, SessionActivity, applyStamp, callGate, callGuidance, callNudge, isGatedWrite, isRecord, observedCall, prepare,
  type Fields, type Guidance, type ObservedCall, type Surface,
} from "./runtime.ts";

const COMMANDS = join(ASSETS, "commands");
const RUNNERS = Symbol.for("io.demarkus.pi.runners");
type Runner = { activity: SessionActivity; adapters: Map<symbol, Surface>; owner?: symbol };

function joinRunner(ctx: ExtensionContext, surface: Surface) {
  const root = globalThis as typeof globalThis & { [RUNNERS]?: WeakMap<ExtensionContext, Runner> };
  const runners = root[RUNNERS] ??= new WeakMap<ExtensionContext, Runner>();
  let runner = runners.get(ctx);
  if (!runner?.adapters.size) {
    const activity = new SessionActivity();
    const { calls, incomplete } = branchCalls(ctx.sessionManager?.getBranch() ?? []);
    activity.replay(calls, incomplete);
    runner = { activity, adapters: new Map() };
    runners.set(ctx, runner);
  }
  const id = Symbol(surface);
  runner.adapters.set(id, surface);
  return {
    activity: runner.activity,
    share(eventContext: ExtensionContext) {
      runners.set(eventContext, runner);
    },
    ownsGate() {
      runner.owner ??= [...runner.adapters].find(([, name]) => name === "memory")?.[0] ?? id;
      return runner.owner === id;
    },
    release() {
      runner.adapters.delete(id);
      if (runner.owner === id) runner.owner = undefined;
    },
  };
}

function registerCommands(pi: ExtensionAPI, name: string): void {
  for (const file of readdirSync(COMMANDS).filter((f) => f.endsWith(".md")).sort()) {
    const raw = readFileSync(join(COMMANDS, file), "utf8");
    const frontmatter = raw.match(/^---\r?\n([\s\S]*?)\r?\n---\r?\n/);
    const description = frontmatter?.[1].match(/^description:\s*(.+)$/m)?.[1]?.trim().replace(/^(["'])(.*)\1$/, "$2");
    if (!description || !frontmatter) throw new Error(`command '${file}' has no frontmatter description`);
    const command = file.slice(0, -3);
    const body = raw.slice(frontmatter[0].length).replaceAll("${DEMARKUS_SCRIPTS}", () => join(ASSETS, "scripts")).trim();
    pi.registerCommand(command, {
      description,
      handler: async (args) => {
        const value = args.trim();
        const content = body.includes("$ARGUMENTS") ? body.replaceAll("$ARGUMENTS", () => value)
          : value ? `${body}\n\nUser arguments: ${value}` : body;
        pi.sendMessage({ customType: `${name}-${command}`, content, display: false }, { triggerTurn: true });
      },
    });
  }
}

function normalize(name: string, input: Fields): { tool: string; args?: Fields } {
  if (name !== "mcp" || typeof input.tool !== "string") return { tool: name, args: input };
  let args = input.args;
  if (typeof args === "string") {
    try {
      args = JSON.parse(args);
    } catch {
      return { tool: input.tool };
    }
  }
  return { tool: input.tool, args: isRecord(args) ? args : undefined };
}

export function branchCalls(entries: readonly unknown[]) {
  let incomplete = false;
  const calls: ObservedCall[] = [];
  const replay = (call: unknown) => {
    if (!isRecord(call) || typeof call.name !== "string") return;
    const { tool, args } = normalize(call.name, isRecord(call.arguments) ? call.arguments : {});
    calls.push(observedCall(tool, args));
  };
  for (const entry of entries) {
    if (!isRecord(entry)) continue;
    if (entry.type === "branch_summary" && entry.summary) incomplete = true;
    if (entry.type !== "message" || !isRecord(entry.message)) continue;
    const { role, content, nestedCalls } = entry.message;
    if (role === "assistant" && Array.isArray(content)) {
      for (const block of content) if (isRecord(block) && block.type === "toolCall") replay(block);
    } else if (role === "toolResult" && isRecord(nestedCalls)) {
      if (nestedCalls.complete === false) incomplete = true;
      if (Array.isArray(nestedCalls.calls)) nestedCalls.calls.forEach(replay);
    }
  }
  return { calls, incomplete };
}

export function register(pi: ExtensionAPI, surface: Surface, onReady?: (ctx: ExtensionContext) => Promise<void>): void {
  const name = `demarkus-${surface}`;
  const native = new NativeServers(surface);
  const files = (ctx: ExtensionContext) => piConfigs(ctx.cwd, ctx.isProjectTrusted?.() ?? false);
  const report = (ctx: ExtensionContext, errors: string[]) => {
    for (const error of errors) ctx.ui.notify(`${name}: MCP server not connected: ${error}`, "warning");
  };
  const remind = (content: string) => pi.sendMessage({ customType: name, content, display: false }, { triggerTurn: false });

  let runner: ReturnType<typeof joinRunner> | undefined;
  let closed = false;
  const active = (ctx: ExtensionContext) => {
    if (closed) return;
    if (runner) runner.share(ctx);
    else runner = joinRunner(ctx, surface);
    return runner;
  };
  let guidance: Guidance | null = null;
  let delivered = false;
  const loadGuidance = async (ctx: ExtensionContext) => {
    guidance = await callGuidance(surface, ctx.cwd);
    if (guidance?.status) ctx.ui.notify(guidance.status, "info");
  };

  registerCommands(pi, name);
  pi.on("session_start", async (_event, ctx) => {
    runner?.release();
    runner = undefined;
    closed = false;
    delivered = false;
    guidance = null;
    const warning = await prepare(surface);
    if (warning) ctx.ui.notify(warning, "warning");
    if (onReady) await onReady(ctx);
    report(ctx, native.start(pi, files(ctx)));
    await Promise.all([surface === "memory" && loadGuidance(ctx), active(ctx)?.activity.snapshot()]);
  });

  pi.on("session_tree", async (_event, ctx) => {
    const opening = !runner;
    const current = active(ctx);
    if (!current?.ownsGate()) return;
    if (opening) {
      await current.activity.snapshot();
      return;
    }
    const { calls, incomplete } = branchCalls(ctx.sessionManager.getBranch());
    await current.activity.switchBranch(calls, incomplete);
  });

  pi.on("before_agent_start", async (event, ctx) => {
    await active(ctx)?.activity.snapshot();
    report(ctx, native.sync(pi, files(ctx)));
    const parts: string[] = [];
    if (!delivered) {
      if (!guidance) await loadGuidance(ctx);
      if (guidance?.context) parts.push(guidance.context);
      delivered = guidance !== null;
    }
    const recall = await callNudge({ event: "recall", surface, prompt: "prompt" in event ? event.prompt : "" });
    if (recall) parts.push(recall);
    if (parts.length) return { message: { customType: name, content: parts.join("\n\n"), display: false } };
  });

  pi.on("tool_call", async (event, ctx) => {
    const current = active(ctx);
    if (!current?.ownsGate()) return;
    const input: Fields = event.input;
    const { tool, args } = normalize(event.toolName, input);
    if (!isGatedWrite(tool)) return;
    if (!args) return { block: true, reason: "Demarkus could not read the write arguments." };
    const decision = await callGate(tool, args, ctx.cwd, (await current.activity.snapshot()).taint);
    switch (decision.decision) {
      case "block":
        return { block: true, reason: decision.reason ?? "Demarkus blocked this write." };
      case "ask": {
        const reason = decision.reason?.trim() || "Demarkus write needs approval.";
        if (!ctx.hasUI || !ctx.ui.confirm) return { block: true, reason: `${reason} Confirm with the user before proceeding.` };
        if (!(await ctx.ui.confirm("Approve this demarkus write?", reason))) {
          return { block: true, reason: "The user declined this demarkus write. Do not retry it unchanged." };
        }
        applyStamp(args, decision.stamp);
        if (decision.stamp && event.toolName === "mcp" && typeof input.args === "string") input.args = JSON.stringify(args);
        return;
      }
      case "warn":
        if (decision.reason) remind(`⚠️ ${decision.reason}`);
    }
  });

  pi.on("tool_result", async (event, ctx) => {
    const current = active(ctx);
    if (!current) return;
    const { tool, args } = normalize(event.toolName, event.input);
    if (current.ownsGate()) {
      if (!event.isError) await current.activity.record(tool, args);
      else if (event.content?.length || event.structuredContent !== undefined) await current.activity.replay([observedCall(tool, args)]);
    }
    if (event.isError || surface !== "memory" || !tool.endsWith("mark_publish")) return;
    const nudge = await callNudge({ event: "promote", tool, input: args });
    if (nudge) remind(nudge);
  });

  pi.on("session_shutdown", async (_event, ctx) => {
    closed = true;
    if (!runner) return;
    const { activity } = runner;
    runner.release();
    runner = undefined;
    if (surface !== "memory") return;
    const { changedFiles, journalWrite } = await activity.snapshot();
    const nudge = await callNudge({ event: "session-end", cwd: ctx.cwd, changedFiles, journalWrite });
    if (nudge) ctx.ui.notify(nudge, "info");
  });
}
