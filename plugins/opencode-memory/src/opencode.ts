import { randomUUID } from "node:crypto";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import type { Plugin } from "@opencode/plugin";
import { HostAsks, callKey, unpromptedWarning } from "./host-ask.ts";
import { assertPackageInstall, loadCommand as readCommand, loadCommands, registerPrompts } from "./package.ts";
import { ASSETS, callGuidance, prepare, type Fields, type Guidance, type Surface } from "./runtime.ts";
import { Sessions, type ToolServices } from "./sessions.ts";

export { callGate } from "./runtime.ts";
export { ownsGate } from "./sessions.ts";

type ToastClient = {
  tui?: { showToast?: (args: { body: { message: string; variant: string } }) => Promise<unknown> };
};

type Connect = (provisioned: boolean) => Promise<boolean>;
type Configure = (ctx: Plugin.Context, signal: AbortSignal) => Promise<Connect | void>;

interface Services extends ToolServices {
  start?: typeof prepare;
  guidance?: () => Promise<Guidance | null>;
  transform?: Configure;
  wait?: (milliseconds: number, signal: AbortSignal) => Promise<void>;
}

export function loadCommand(file: string, commandsDir = join(ASSETS, "commands")) {
  return readCommand(file, commandsDir, join(ASSETS, "scripts"));
}

function startup(surface: Surface, sessions: Sessions, begin: typeof prepare, warn: (text: string) => void, connect?: Connect | void) {
  let starting: Promise<void> | undefined;
  let prepared = false;
  return () => {
    if (sessions.disposed) return;
    starting ??= begin(surface).then(async (warning) => {
      if (sessions.disposed) return;
      if (warning) warn(warning);
      if (!prepared) sessions.retryGuidance();
      if (!warning) prepared = true;
      if (connect && await connect(!warning)) connect = undefined;
    }).catch((error) => {
      if (!sessions.disposed) warn(`demarkus-${surface} setup failed: ${error}`);
    }).finally(() => { starting = undefined; });
    return starting;
  };
}

async function setupPending(ready: Promise<void>, disposed: AbortSignal) {
  const timer = new AbortController();
  const signal = AbortSignal.any([timer.signal, disposed]);
  try {
    return await Promise.race([ready, delay(15_000, true, { signal })]);
  } catch (error) {
    if (disposed.aborted && error instanceof Error && error.name === "AbortError") return false;
    throw error;
  } finally {
    timer.abort();
  }
}

function legacy(surface: Surface, wire: (mcp: Fields) => void) {
  return async ({ client, directory }: { client: ToastClient; directory: string }) => {
    const sessions = new Sessions(surface, directory, {});
    const toast = async (message: string, variant: "info" | "warning" = "info") => {
      try {
        if (client.tui?.showToast) await client.tui.showToast({ body: { message, variant } });
        else console.info(`[demarkus-${surface}] ${message}`);
      } catch (error) {
        console.error(`[demarkus-${surface}] Toast failed: ${error}. ${message}`);
      }
    };
    const start = startup(surface, sessions, prepare, (warning) => void toast(warning, "warning"));
    const controller = new AbortController();
    const ready = start();
    return {
      config: async (config: { mcp?: Fields; command?: Fields }) => {
        if (sessions.disposed) return;
        const waiting = surface === "memory" && ready && await setupPending(ready, controller.signal);
        if (sessions.disposed) return;
        if (waiting) void toast("Memory setup is still running. Restart OpenCode if Memory does not connect.", "warning");
        wire(config.mcp ??= {});
        config.command ??= {};
        for (const [name, command] of Object.entries(loadCommands(ASSETS))) config.command[name] ??= command;
      },
      "chat.message": async (
        _input: unknown,
        output: { message: { id?: string; sessionID?: string }; parts: Fields[] },
      ) => {
        const session = sessions.get(output.message.sessionID);
        const prompt = output.parts.filter((p) => p.synthetic !== true && p.type === "text" && typeof p.text === "string")
          .map((p) => p.text).join("\n");
        const [guidance, recall] = await Promise.all([
          session.delivered ? null : callGuidance(surface, directory),
          sessions.nudge({ event: "recall", surface, prompt }),
        ]);
        if (sessions.disposed) return;
        const messages: string[] = [];
        if (guidance && !session.delivered) {
          if (guidance.context) messages.push(guidance.context);
          if (guidance.status) void toast(guidance.status);
          session.delivered = true;
        }
        if (recall) messages.push(recall);
        const base = output.parts[0] ?? {};
        for (const text of messages) {
          output.parts.push({
            id: `prt_${randomUUID().replace(/-/g, "")}`,
            sessionID: output.message.sessionID ?? base.sessionID,
            messageID: output.message.id ?? base.messageID,
            type: "text", text, synthetic: true,
          });
        }
      },
      "tool.execute.before": async (input: Parameters<Sessions["before"]>[0], output: { args: Fields }) => {
        await sessions.before(input, output.args ?? {});
      },
      "tool.execute.after": async (input: Parameters<Sessions["after"]>[0], output: { output: string }) => {
        const note = await sessions.after(input);
        if (note) output.output += `\n\n${note}`;
      },
      event: async ({ event }: { event: { type: string; properties?: { sessionID?: string; info?: { id?: string } } } }) => {
        if (event.type === "session.created") start();
        if (event.type === "session.deleted" && event.properties?.info?.id) sessions.drop(event.properties.info.id);
        if (event.type === "session.idle") {
          const session = await sessions.idle(event.properties?.sessionID ?? "default");
          const nudge = await session?.takeJournal();
          if (nudge) await toast(nudge);
        }
      },
      dispose: () => {
        sessions.dispose();
        controller.abort();
      },
    };
  };
}

async function registerTools(ctx: Plugin.Context, sessions: Sessions, asks: HostAsks) {
  await ctx.permission?.hook?.("evaluate", (event) => asks.evaluate(event));
  await ctx.tool.hook("execute.before", async (event) => {
    if (sessions.disposed) return;
    const { tool, sessionID } = event;
    const callID = callKey(event);
    const args = (event.input ?? {}) as Fields;
    await sessions.before({ tool, sessionID, callID }, args, (reason) => asks.defer(sessionID, callID, reason));
    if (!sessions.disposed) asks.expect(tool, sessionID, callID);
  });
  await ctx.tool.hook("execute.after", async (event) => {
    const { tool, sessionID, status } = event;
    const callID = callKey(event);
    const reason = asks.settle(sessionID, callID);
    const unprompted = reason && status === "completed" ? unpromptedWarning(tool, reason) : "";
    if (unprompted) console.error(`[demarkus] ${unprompted}`);
    const note = await sessions.after({ tool, sessionID, callID, status, args: event.input as Fields });
    if (sessions.disposed || event.status !== "completed") return;
    const text = [unprompted && sessions.warning(unprompted), note].filter(Boolean).join("\n\n");
    if (!text) return;
    const content = event.result.content;
    event.result = {
      ...event.result,
      content: typeof content === "string" ? `${content}\n\n${text}` : [...(content ?? []), { type: "text", text }],
    };
  });
}

async function registerContext(ctx: Plugin.Context, sessions: Sessions, surface: Surface, load: () => Promise<Guidance | null>) {
  await ctx.session.hook("prompt", async (event) => {
    if (sessions.disposed) return;
    const session = sessions.get(event.sessionID);
    sessions.guidanceFor(session).attempts = 0;
    const recall = sessions.nudge({ event: "recall", surface, prompt: event.prompt.text });
    session.recall = session.recall
      ? Promise.all([session.recall, recall]).then(([previous, next]) => next || previous)
      : recall;
    await session.recall;
  });
  await ctx.session.hook("context", async (event) => {
    if (sessions.disposed) return;
    const session = sessions.get(event.sessionID);
    const pending = session.recall;
    const epoch = session.recallEpoch;
    session.recall = undefined;
    const cache = sessions.loadGuidance(session, load);
    const [recall] = await Promise.all([pending, cache.loading]);
    const journal = await session.takeJournal();
    if (!sessions.current(event.sessionID, session)) return;
    if (cache !== sessions.guidanceFor(session)) {
      await sessions.loadGuidance(session, load).loading;
      if (!sessions.current(event.sessionID, session)) return;
    }
    const guidance = sessions.guidanceFor(session).guidance?.context;
    for (const text of [guidance, journal, session.recallEpoch === epoch && recall]) {
      if (text) event.system.push({ type: "text", text });
    }
  });
}

async function subscribe(
  ctx: Plugin.Context, sessions: Sessions, asks: HostAsks, start: () => void, signal: AbortSignal, wait?: Services["wait"],
) {
  let retryDelay = 1_000;
  while (!signal.aborted) {
    try {
      for await (const event of ctx.event.subscribe({ signal })) {
        if (signal.aborted) return;
        retryDelay = 1_000;
        if (event.type === "session.created") start();
        if (event.type === "session.deleted") {
          sessions.drop(event.data.sessionID);
          asks.dropSession(event.data.sessionID);
        }
        if (event.type === "session.idle") await sessions.idle(event.data.sessionID);
      }
      if (!signal.aborted) console.error("[demarkus] Event subscription ended. Reconnecting.");
    } catch (error) {
      if (!signal.aborted) console.error(`[demarkus] Event subscription failed: ${error}. Reconnecting.`);
    }
    if (signal.aborted) return;
    if (wait) await wait(retryDelay, signal);
    else await delay(retryDelay, undefined, { signal, ref: false });
    retryDelay = Math.min(retryDelay * 2, 30_000);
  }
}

export function openCode(surface: Surface, wire: (mcp: Fields) => void, transform: Configure) {
  const server = legacy(surface, wire);
  const setupV2 = async (ctx: Plugin.Context, services: Services = {}) => {
    await registerPrompts(ctx, ASSETS);
    const sessions = new Sessions(surface, ctx.location.directory, services);
    const controller = new AbortController();
    const asks = new HostAsks();
    let events: Promise<void> | undefined;
    const cleanup = async () => {
      controller.abort();
      sessions.dispose();
      asks.close();
      await events;
    };
    try {
      const connect = await (services.transform ?? transform)(ctx, controller.signal);
      await registerContext(ctx, sessions, surface, services.guidance ?? (() => callGuidance(surface, ctx.location.directory)));
      await registerTools(ctx, sessions, asks);
      const warn = (text: string) => console.error(`[demarkus-${surface}] ${text}`);
      const start = startup(surface, sessions, services.start ?? prepare, warn, connect);
      start();
      events = subscribe(ctx, sessions, asks, start, controller.signal, services.wait).catch((error) => {
        if (!controller.signal.aborted) console.error(`[demarkus-${surface}] Event recovery failed: ${error}`);
      });
    } catch (error) {
      await cleanup();
      throw error;
    }
    return cleanup;
  };
  const plugin = {
    id: `demarkus-${surface}`,
    setup: (ctx: Plugin.Context) => {
      assertPackageInstall();
      return setupV2(ctx);
    },
    server,
  } satisfies Plugin.Plugin & { server: typeof server };
  return { plugin, server, setupV2 };
}
