import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { basename, join } from "node:path";

import type { McpServerConfig } from "@earendil-works/pi-coding-agent";
import { isRecord } from "./runtime.ts";

const MCP_CONFIG = join(homedir(), ".config", "mcp", "mcp.json");
const STATE_DIR = join(homedir(), ".demarkus");

const JOINED = { memory: "souls", knowledge: "knowledge-systems" } as const;
const KNOWLEDGE_URLS = "knowledge-urls";
export type Surface = keyof typeof JOINED;

const BUILTIN_COMMAND = "mcp";
const ADAPTER_COMMANDS = new Set(["mcp-adapter", "mcp-auth"]);

export type ServerConfig = McpServerConfig & Record<string, unknown>;

export interface McpApi {
  registerMcpServer?(name: string, config: ServerConfig): void;
  unregisterMcpServer?(name: string): void;
  getCommands?(): { name: string }[];
}

export function builtinMcp(pi: McpApi): boolean {
  if (typeof pi.registerMcpServer !== "function" || typeof pi.unregisterMcpServer !== "function") return false;
  const commands = (pi.getCommands?.() ?? []).map((command) => command.name);
  return commands.includes(BUILTIN_COMMAND) && !commands.some((name) => ADAPTER_COMMANDS.has(name));
}

function read(path: string): string {
  try {
    return readFileSync(path, "utf8");
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return "";
    throw error;
  }
}

function rows(path: string): string[][] {
  const records = read(path).split("\n").map((line) => line.trim());
  return records.filter((record) => record && !record.startsWith("#")).map((record) => record.split("\t"));
}

function mcpUrl(broker: string): string {
  return `${broker.replace(/\/+$/, "")}/mcp`;
}

function endpoints(surface: Surface, stateDir: string): Map<string, string | undefined> {
  const joined = rows(join(stateDir, JOINED[surface]));
  if (surface === "memory") {
    return new Map(joined.map(([slug, host = ""]) => [slug, /^https?:\/\//i.test(host) ? mcpUrl(host) : ""]));
  }
  const urls = new Map(rows(join(stateDir, KNOWLEDGE_URLS)).map(([slug, url]) => [slug, url ? mcpUrl(url) : undefined]));
  return new Map(joined.map(([slug]) => [slug, urls.get(slug)]));
}

function sameUrl(a: string, b: string): boolean {
  const normal = (url: string) => new URL(url).href.replace(/\/+$/, "");
  try {
    return normal(a) === normal(b);
  } catch {
    return false;
  }
}

export interface Owned {
  servers: Map<string, ServerConfig>;
  refused: Map<string, string>;
}

const CARRIED = { command: ["args", "env", "cwd", "enabled"], url: ["headers", "enabled"] } as const;

function asPi(entry: Record<string, unknown>, kind: keyof typeof CARRIED): ServerConfig {
  const target = entry[kind];
  if (typeof target !== "string") throw new TypeError(`MCP server requires a ${kind}`);
  const config: Record<string, unknown> = {};
  for (const key of CARRIED[kind]) if (entry[key] !== undefined) config[key] = entry[key];
  return kind === "command" ? { ...config, command: target, exposure: "direct" } : { ...config, url: target, exposure: "direct" };
}

function mcpServers(path: string): Record<string, unknown> {
  const parsed: unknown = JSON.parse(read(path).trim() || "{}");
  return isRecord(parsed) && isRecord(parsed.mcpServers) ? parsed.mcpServers : {};
}

export function piConfigs(cwd: string, trusted: boolean): string[] {
  const agent = process.env.PI_CODING_AGENT_DIR?.replace(/^~(?=$|\/)/, homedir()) || join(homedir(), ".pi", "agent");
  return trusted ? [join(agent, "mcp.json"), join(cwd, ".pi", "mcp.json")] : [join(agent, "mcp.json")];
}

export const fold = (name: string) => name.replaceAll("-", "_");

function launch(server: Record<string, unknown>): string {
  const env = isRecord(server.env) ? Object.entries(server.env).sort() : [];
  return JSON.stringify([server.command, server.args ?? [], env, server.cwd ?? ""]);
}

function sameServer(entry: Record<string, unknown>, config: ServerConfig): boolean {
  if (typeof config.url === "string") return typeof entry.url === "string" && sameUrl(entry.url, config.url);
  return launch(entry) === launch(config);
}

function overriding(name: string, config: ServerConfig, piFiles: string[]): string {
  for (const path of piFiles) {
    let defined: Record<string, unknown>;
    try {
      defined = mcpServers(path);
    } catch (error) {
      console.error(`[demarkus] Cannot check overrides in ${path}: ${message(error)}`);
      continue;
    }
    for (const [other, entry] of Object.entries(defined)) {
      if (fold(other) !== fold(name) || !isRecord(entry) || (entry.command === undefined && entry.url === undefined)) continue;
      if (!sameServer(entry, config)) return path;
    }
  }
  return "";
}

export function ownedServers(surface: Surface, configPath = MCP_CONFIG, stateDir = STATE_DIR, piFiles: string[] = []): Owned {
  const owned: Owned = { servers: new Map(), refused: new Map() };
  const remote = endpoints(surface, stateDir);
  for (const [name, entry] of Object.entries(mcpServers(configPath))) {
    if (!isRecord(entry)) continue;
    let config: ServerConfig;
    if (typeof entry.command === "string") {
      if (surface !== "memory" || !basename(entry.command).startsWith("demarkus-")) continue;
      config = asPi(entry, "command");
    } else if (typeof entry.url === "string" && remote.has(name)) {
      const recorded = remote.get(name);
      if (recorded !== undefined && !sameUrl(entry.url, recorded)) {
        owned.refused.set(name, `its URL in ${configPath} is not the store joined as ${name}`);
        continue;
      }
      config = asPi(entry, "url");
    } else {
      continue;
    }
    const path = overriding(name, config, piFiles);
    if (path) owned.refused.set(name, `${path} defines it at another endpoint; pi connects that one, not the store joined as ${name}`);
    else owned.servers.set(name, config);
  }
  return owned;
}

export class NativeServers {
  private live = new Map<string, string>();
  private reported = new Set<string>();
  private active = false;
  private readonly surface: Surface;
  private readonly configPath: string;
  private readonly stateDir: string;

  constructor(surface: Surface, configPath = MCP_CONFIG, stateDir = STATE_DIR) {
    this.surface = surface;
    this.configPath = configPath;
    this.stateDir = stateDir;
  }

  start(pi: McpApi, piFiles: string[] = []): string[] {
    this.live.clear();
    this.reported.clear();
    this.active = builtinMcp(pi);
    return this.sync(pi, piFiles);
  }

  sync(pi: McpApi, piFiles: string[] = []): string[] {
    if (!this.active) return [];
    const failures: string[] = [];
    try {
      const { servers, refused } = ownedServers(this.surface, this.configPath, this.stateDir, piFiles);
      for (const [name, why] of refused) failures.push(`${name}: ${why}`);
      this.apply(pi, servers, failures);
    } catch (error) {
      failures.push(`${this.configPath}: ${message(error)}`);
    }
    const fresh = failures.filter((failure) => !this.reported.has(failure));
    this.reported = new Set(failures);
    return fresh;
  }

  private apply(pi: McpApi, servers: Map<string, ServerConfig>, failures: string[]): void {
    for (const [name, config] of servers) {
      const key = JSON.stringify(config);
      if (this.live.get(name) === key) continue;
      try {
        pi.registerMcpServer?.(name, config);
        this.live.set(name, key);
      } catch (error) {
        failures.push(`${name}: ${message(error)}`);
      }
    }
    for (const name of [...this.live.keys()]) {
      if (servers.has(name)) continue;
      try {
        pi.unregisterMcpServer?.(name);
        this.live.delete(name);
      } catch (error) {
        failures.push(`${name}: ${message(error)}`);
      }
    }
  }
}

function message(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}
