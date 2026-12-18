import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import type { Plugin } from "@opencode/plugin";
import { openCode } from "./opencode.ts";

export { callGate, loadCommand, ownsGate } from "./opencode.ts";

const HOME = homedir();
const KNOWLEDGE_SYSTEMS = join(HOME, ".demarkus", "knowledge-systems");
const MCP_CATALOG = join(HOME, ".config", "mcp", "mcp.json");

interface RegistryPaths {
  knowledgeSystems: string;
  mcpCatalog: string;
}

function nonCommentLines(path: string): string[] {
  return readFileSync(path, "utf8")
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line && !line.startsWith("#"));
}

function catalogServers(path: string): Record<string, unknown> {
  const parsed = JSON.parse(readFileSync(path, "utf8")) as unknown;
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error(`${path} is not a JSON object`);
  }
  const servers = (parsed as { mcpServers?: unknown }).mcpServers;
  if (!servers || typeof servers !== "object" || Array.isArray(servers)) {
    throw new Error(`${path}: mcpServers is not a JSON object`);
  }
  return servers as Record<string, unknown>;
}

function isReservedKnowledgeSlug(slug: string): boolean {
  const normalized = slug.toLowerCase().replaceAll("-", "_");
  return normalized === "demarkus_memory" || normalized.endsWith("_demarkus_memory");
}

function knowledgeMcpWiring(
  paths: RegistryPaths = { knowledgeSystems: KNOWLEDGE_SYSTEMS, mcpCatalog: MCP_CATALOG },
  report: (message: string) => void = (message) => console.error(`[demarkus-knowledge] ${message}`),
) {
  let slugs: string[];
  try {
    slugs = nonCommentLines(paths.knowledgeSystems);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") report(`knowledge registry unreadable: ${error}`);
    return { servers: {}, reserved: [], missing: [] };
  }

  let servers: Record<string, unknown> = {};
  try {
    servers = catalogServers(paths.mcpCatalog);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") report(`MCP endpoint catalog unreadable: ${error}`);
  }

  const joined: Record<string, { type: "remote"; url: string }> = {};
  const reserved: string[] = [];
  const missing: string[] = [];
  for (const slug of slugs) {
    if (isReservedKnowledgeSlug(slug)) {
      reserved.push(slug);
      report(`knowledge slug '${slug}' is reserved by local-memory tool normalization and was disabled; unregister it`);
      continue;
    }
    const entry = servers[slug];
    const url = entry && typeof entry === "object" && !Array.isArray(entry) ? (entry as { url?: unknown }).url : undefined;
    if (typeof url !== "string" || !url) {
      missing.push(slug);
      continue;
    }
    joined[slug] = { type: "remote", url };
  }
  return { servers: joined, reserved, missing };
}

function missingEndpoint(slug: string): string {
  return `joined system '${slug}' has no MCP endpoint; rerun /knowledge-join in OpenCode`;
}

export function wireKnowledgeMcp(
  mcp: Record<string, unknown>,
  paths?: RegistryPaths,
  report: (message: string) => void = (message) => console.error(`[demarkus-knowledge] ${message}`),
): void {
  const wiring = knowledgeMcpWiring(paths, report);
  for (const slug of wiring.missing) {
    if (mcp[slug] === undefined) report(missingEndpoint(slug));
  }
  for (const slug of wiring.reserved) {
    const entry = mcp[slug];
    if (entry && typeof entry === "object" && !Array.isArray(entry)) {
      mcp[slug] = { ...entry, enabled: false };
    } else {
      delete mcp[slug];
    }
  }
  for (const [slug, server] of Object.entries(wiring.servers)) {
    mcp[slug] ??= { ...server, enabled: true };
  }
}

async function transform(ctx: Plugin.Context) {
  const wiring = knowledgeMcpWiring();
  await ctx.mcp.transform((editor) => {
    for (const name of wiring.missing) {
      if (editor.get(name) === undefined) console.error(`[demarkus-knowledge] ${missingEndpoint(name)}`);
    }
    for (const name of wiring.reserved) editor.update(name, (server) => { server.disabled = true; });
    for (const [name, server] of Object.entries(wiring.servers)) {
      if (editor.get(name) === undefined) editor.set(name, server);
    }
  });
}

const adapter = openCode("knowledge", wireKnowledgeMcp, transform);
export const DemarkusKnowledgePlugin = adapter.server;
export const setupV2 = adapter.setupV2;
export default adapter.plugin;
