import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import type { ExtensionAPI, ExtensionContext } from "@earendil-works/pi-coding-agent";
import { NativeServers, fold, piConfigs } from "./native.ts";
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

const NAMESPACE = "mcp__";
const STORE_TOOL = /(?:^|_)(mark_(?:append|archive|backlinks|curate|discover|doctor|explore|fetch|graph|graph_export|graph_publish|host|host_setup|list|lookup|lookup_all|presence|promote|publish|versions|worlds))$/;

function storeName(server: string): string {
  const decoded = server.startsWith("_mcpns_")
    ? server.slice("_mcpns_".length).replace(/__|_2e_/g, (code) => code === "__" ? "_" : ".")
    : server.replaceAll("_2e_", ".");
  return fold(decoded);
}

function splitTool(tool: string): { server: string; verb: string } {
  const verb = STORE_TOOL.exec(tool)?.[1] ?? tool;
  const prefix = tool.slice(0, tool.length - verb.length);
  const server = prefix.startsWith(NAMESPACE) ? prefix.slice(NAMESPACE.length).replace(/__?$/, "") : prefix.replace(/_$/, "");
  return { server: storeName(server), verb };
}

type Call = { tool: string; args?: Fields; proxied: boolean };

const isNamespace = (name: string, input: Fields) =>
  name.startsWith(NAMESPACE) && !isGatedWrite(name) && typeof input.tool === "string" && input.tool !== "";

function proxyArgs(raw: unknown): Fields | undefined {
  if (raw === undefined || raw === "") return {};
  let args = raw;
  if (typeof raw === "string") {
    try {
      args = JSON.parse(raw);
    } catch {
      return;
    }
  }
  return isRecord(args) ? args : undefined;
}

function normalize(name: string, input: Fields): Call {
  const namespace = isNamespace(name, input);
  if (typeof input.tool !== "string" || !input.tool || (name !== "mcp" && !namespace)) return { tool: name, args: input, proxied: false };
  const server = namespace ? name.slice(NAMESPACE.length) : input.server;
  const tool = typeof server === "string" && server ? `${NAMESPACE}${server}__${splitTool(input.tool).verb}` : input.tool;
  return { tool, args: proxyArgs(input.args) ?? (namespace ? {} : undefined), proxied: true };
}

function observed(name: string, input: Fields): ObservedCall[] {
  const { tool, args } = normalize(name, input);
  const call = observedCall(tool, args);
  const direct = isNamespace(name, input) && Object.keys(input).some((key) => key !== "tool" && key !== "args");
  return direct ? [observedCall(name, input), call] : [call];
}

const spelling = (tool: string) =>
  tool.replace(/^mcp__/, "").replace("_mcpns_", "").replaceAll("_2e_", "_").replace(/[^A-Za-z0-9]+/g, "_");
const readKey = (tool: string, url?: string) => JSON.stringify([spelling(tool), STORE_TOOL.test(tool), url]);

class ProxyCalls {
  private readonly approved = new Map<string, { server: string; write: string; named: boolean; taint: string }>();
  private readonly nested = new Map<string, Set<string>>();

  approve(id: string, proxy: string, tool: string, args: Fields, taint: string[]): void {
    const { server, verb } = splitTool(tool);
    this.approved.set(id, { server, write: JSON.stringify([verb, args]), named: proxy === "mcp", taint: JSON.stringify(taint) });
  }

  consume(id: string, tool: string, args: Fields, taint: string[]): boolean {
    const { server, verb } = splitTool(tool);
    const approval = this.approved.get(id);
    if (approval?.write !== JSON.stringify([verb, args]) || approval.taint !== JSON.stringify(taint)) return false;
    if (server !== approval.server && (server || !approval.named)) return false;
    return this.approved.delete(id);
  }

  report(id: string, calls: ObservedCall[]): void {
    const keys = this.nested.get(id) ?? new Set();
    for (const { tool, url } of calls) keys.add(readKey(tool, url));
    this.nested.set(id, keys);
  }

  reported(id: string, { tool, url }: ObservedCall): boolean {
    const keys = this.nested.get(id);
    if (!keys) return false;
    const { server, verb } = splitTool(tool);
    return keys.has(readKey(tool, url)) || (server !== "" && keys.has(readKey(verb, url)));
  }

  end(id: string): void {
    this.approved.delete(id);
    this.nested.delete(id);
  }

  clear(): void {
    this.approved.clear();
    this.nested.clear();
  }
}

export function branchCalls(entries: readonly unknown[]) {
  let incomplete = false;
  const calls: ObservedCall[] = [];
  const replay = (call: unknown) => {
    if (!isRecord(call) || typeof call.name !== "string") return;
    calls.push(...observed(call.name, isRecord(call.arguments) ? call.arguments : {}));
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

  const proxies = new ProxyCalls();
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
    proxies.clear();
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
    const { tool, args, proxied } = normalize(event.toolName, input);
    if (!isGatedWrite(tool)) return;
    if (!args) return { block: true, reason: "Demarkus could not read the write arguments." };
    if (event.toolName === "mcp" && (typeof input.server !== "string" || !input.server)) {
      return { block: true, reason: `Name the MCP server this write goes to: mcp({ tool: "${tool}", server: "<server>", args }).` };
    }
    const { taint } = await current.activity.snapshot();
    if (event.parentToolCallId && proxies.consume(event.parentToolCallId, tool, args, taint)) return;
    const decision = await callGate(tool, args, ctx.cwd, taint);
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
        if (decision.stamp && proxied && typeof input.args === "string") input.args = JSON.stringify(args);
        break;
      }
      case "warn":
        if (decision.reason) remind(`⚠️ ${decision.reason}`);
    }
    if (proxied) proxies.approve(event.toolCallId, event.toolName, tool, args, taint);
  });

  pi.on("tool_execution_end", (event) => {
    proxies.end(event.toolCallId);
  });

  pi.on("tool_result", async (event, ctx) => {
    const current = active(ctx);
    if (!current) return;
    const { tool, args, proxied } = normalize(event.toolName, event.input);
    const known = (call: ObservedCall) => proxied && proxies.reported(event.toolCallId, call);
    const seen = observed(event.toolName, event.input);
    const calls = seen.filter((call) => !known(call));
    const evidence = !event.isError || Boolean(event.content?.length) || event.structuredContent !== undefined;
    if (event.parentToolCallId && evidence) proxies.report(event.parentToolCallId, seen);
    if (current.ownsGate()) {
      if (!event.isError) for (const call of calls) await current.activity.record(call.tool, call);
      else if (evidence) await current.activity.replay(calls);
    }
    if (known(observedCall(tool, args)) || event.isError || surface !== "memory" || !tool.endsWith("mark_publish")) return;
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
