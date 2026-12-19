import { accessSync, constants, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import type { Plugin } from "@opencode/plugin";
import { openCode } from "./opencode.ts";
import { BIN, type Fields } from "./runtime.ts";

export { callGate, loadCommand } from "./opencode.ts";

type Server = { type: "local"; command: string[] } | { type: "remote"; url: string };

function memoryServers(): Map<string, Server> {
  const servers = new Map<string, Server>([["demarkus-memory", { type: "local", command: [BIN, "mcp-serve"] }]]);
  try {
    for (const line of readFileSync(join(homedir(), ".demarkus", "souls"), "utf8").split("\n")) {
      const [slug, host = ""] = line.split("\t").map((field) => field.trim());
      if (!slug || slug.startsWith("#") || servers.has(slug)) continue;
      servers.set(slug, host.startsWith("https://")
        ? { type: "remote", url: host.replace(/\/+$/, "") + "/mcp" }
        : { type: "local", command: [BIN, "mcp-serve", "--memory", slug] });
    }
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") console.error(`[demarkus-memory] Cannot read souls: ${error}`);
  }
  return servers;
}

function wireMemoryMcp(mcp: Fields) {
  for (const [slug, server] of memoryServers()) mcp[slug] ??= { ...server, enabled: true };
}

function available(path: string, mode: number): boolean {
  try {
    accessSync(path, mode);
    return true;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") console.error(`[demarkus-memory] Cannot access ${path}: ${error}`);
    return false;
  }
}

async function transform(ctx: Plugin.Context, signal: AbortSignal) {
  const pending = memoryServers();
  const home = join(homedir(), ".demarkus");
  const connect = async (provisioned: boolean) => {
    const client = provisioned || (available(BIN, constants.X_OK) && available(join(home, "bin", "demarkus-mcp"), constants.X_OK));
    const local = provisioned || (client && available(join(home, "plugin-memory.conf"), constants.R_OK));
    const entries = [...pending].filter(([name, server]) =>
      server.type === "remote" || (name === "demarkus-memory" ? local : client));
    if (entries.length) {
      await ctx.mcp.transform((editor) => {
        if (signal.aborted) return;
        for (const [name, server] of entries) if (!editor.get(name)) editor.set(name, server);
      });
      for (const [name] of entries) pending.delete(name);
    }
    return !pending.size;
  };
  if (!await connect(false)) return connect;
}

const adapter = openCode("memory", wireMemoryMcp, transform);
export const DemarkusMemoryPlugin = adapter.server;
export const setupV2 = adapter.setupV2;
export default adapter.plugin;
