import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { register } from "./plugin.ts";
import { ASSETS, BIN, runBin, setupStep } from "./runtime.ts";

async function checkForUpdate(): Promise<string> {
  let installed: string;
  try {
    installed = JSON.parse(readFileSync(join(ASSETS, "package.json"), "utf8")).version;
  } catch (error) {
    console.error(`[demarkus-memory] Cannot read plugin version: ${error}`);
    return "";
  }
  if (!installed) return "";
  const result = await runBin([
    "update-check", "--plugin", "demarkus-pi-memory", "--installed", installed,
    "--manifest-url", "https://raw.githubusercontent.com/latebit-io/demarkus/main/plugins/pi-memory/package.json",
    "--update-command", "pi update git:github.com/latebit-io/demarkus-pi-memory (or re-run pi install from an updated checkout)",
  ]);
  return typeof result?.message === "string" ? result.message : "";
}

export default function demarkusMemoryExtension(pi: ExtensionAPI): void {
  register(pi, "memory", async (ctx) => {
    const error = await setupStep(BIN, ["registry", "mcp", "add", "demarkus-memory", BIN, "mcp-serve"], 10_000);
    if (error) ctx.ui.notify(`demarkus-memory: MCP registration failed: ${error}`, "warning");
    void checkForUpdate().then((message) => {
      if (message) ctx.ui.notify(message);
    });
  });
}
