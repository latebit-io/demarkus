import { execFile, type ExecFileException } from "node:child_process";
import { existsSync, lstatSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export const BIN = join(homedir(), ".demarkus", "bin", "demarkus-plugin");
export const ASSETS = fileURLToPath(new URL("../", import.meta.url));
export type Surface = "memory" | "knowledge";
export type Fields = Record<string, unknown>;
export type Guidance = { context: string; status: string };
export type GateDecision = {
  decision: "allow" | "warn" | "block" | "ask";
  reason?: string;
  stamp?: Record<string, string>;
};

const REFERENCES = Symbol.for("io.demarkus.adapter-references");

export function acquireAdapter(adapters: Set<string>, surface: Surface): () => void {
  type Counts = WeakMap<Set<string>, Record<Surface, number>>;
  const root = globalThis as typeof globalThis & { [REFERENCES]?: Counts };
  const groups = root[REFERENCES] ??= new WeakMap();
  const counts = groups.get(adapters) ?? { memory: 0, knowledge: 0 };
  groups.set(adapters, counts);
  counts[surface]++;
  adapters.add(surface);
  return () => {
    if (--counts[surface] === 0) adapters.delete(surface);
    if (!adapters.size) groups.delete(adapters);
  };
}

export function isRecord(value: unknown): value is Fields {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function writeVerb(tool: string): string | undefined {
  return /(?:^|_)mark_(publish|append|archive|curate|promote|graph_publish)$/.exec(tool)?.[1];
}

export function isGatedWrite(tool: string): boolean {
  return writeVerb(tool) !== undefined;
}

export function setupStep(cmd: string, args: string[], timeout: number): Promise<string> {
  return new Promise((resolve) => {
    const child = execFile(cmd, args, { timeout }, (err, _stdout, stderr) => {
      if (!err) return resolve("");
      const detail = stderr.trim().split("\n").slice(-3).join(" ");
      resolve(detail || err.message);
    });
    child.stdin?.end();
  });
}

export async function prepare(surface: Surface): Promise<string> {
  const failure = await setupStep("bash", [join(ASSETS, "scripts", "bootstrap.sh")], 2_500_000);
  const warning = failure ? `demarkus-${surface} bootstrap failed: ${failure}` : "";
  if (surface === "knowledge" || (failure && !existsSync(BIN))) return warning;
  const error = await setupStep(BIN, ["provision"], 600_000);
  if (!error) return warning;
  return [warning, `demarkus-memory provisioning failed: ${error}. Run /soul-init to recover.`].filter(Boolean).join("\n");
}

class LegacyGate extends Error {}

function invoke(bin: string, args: string[], input?: string): Promise<string | null> {
  return new Promise((resolve, reject) => {
    let inputError: Error | undefined;
    const child = execFile(bin, args, { encoding: "utf8", timeout: 5000, killSignal: "SIGKILL" }, (err, stdout, stderr) => {
      if (err?.code === 2 && args[0] === "gate" && args[1] === "--strict" &&
          stderr.startsWith("flag provided but not defined: -strict\n")) {
        reject(new LegacyGate());
      } else if (err || inputError) reject(err || inputError);
      else if (args[0] === "gate" && args.length === 1 && stderr.trim()) reject(new Error("legacy gate failed"));
      else if (args[0] === "guidance" && !stdout.trim() && stderr.trim()) resolve(null);
      else resolve(stdout.trim());
    });
    child.stdin?.on("error", (err) => { inputError = err; });
    child.stdin?.end(input);
  });
}

export async function runBin(args: string[], payload?: unknown, bin = BIN): Promise<Fields | null> {
  try {
    const text = await invoke(bin, args, JSON.stringify(payload));
    if (text === null) {
      console.error("[demarkus] guidance failed: helper reported an error without returning guidance");
      return null;
    }
    if (!text && ["guidance", "nudge", "update-check"].includes(args[0])) return {};
    const result: unknown = JSON.parse(text);
    if (!isRecord(result)) throw new TypeError();
    return result;
  } catch (error) {
    if (error instanceof LegacyGate) throw error;
    const failure = error as ExecFileException | null;
    const signal = failure?.killed && failure.signal === "SIGKILL" ? "timed out" : failure?.signal;
    const code = failure?.code ?? signal ?? "invalid response or input";
    console.error(`[demarkus] ${args[0]} failed: ${code}`);
    return null;
  }
}

function validDecision(result: Fields | null): result is GateDecision {
  if (typeof result?.decision !== "string" || !["allow", "warn", "block", "ask"].includes(result.decision)) return false;
  if (result.reason !== undefined && typeof result.reason !== "string") return false;
  const stamp = result.stamp;
  return stamp === undefined || (result.decision === "ask" && isRecord(stamp) &&
    stamp["source-trust"] === "tainted" && typeof stamp["source-trust-from"] === "string" && Object.keys(stamp).length === 2);
}

export async function callGate(tool: string, input: Fields, cwd: string, taint: string[] = [], bin = BIN): Promise<GateDecision> {
  try {
    if (!lstatSync(bin, { throwIfNoEntry: false })) return { decision: "allow" };
  } catch (error) {
    return { decision: "block", reason: `Cannot inspect ${bin}: ${(error as NodeJS.ErrnoException).code}. Write blocked.` };
  }
  const payload = { tool, input, cwd, taint };
  let result: Fields | null;
  try {
    result = await runBin(["gate", "--strict"], payload, bin);
  } catch (error) {
    if (!(error instanceof LegacyGate)) throw error;
    result = await runBin(["gate"], payload, bin);
    if (writeVerb(tool) === "publish" && taint.length && result?.decision === "ask" && !result.stamp) {
      return { decision: "block", reason: "Update demarkus-plugin to preserve source-trust labels on approved writes." };
    }
  }
  if (validDecision(result)) return result;
  return { decision: "block", reason: `Demarkus gate failed. Write blocked. Retry or reinstall ${bin}.` };
}

export function applyStamp(input: Fields, stamp: GateDecision["stamp"]): void {
  if (stamp) input.metadata = { ...(isRecord(input.metadata) ? input.metadata : {}), ...stamp };
}

export async function callNudge(request: Fields): Promise<string> {
  const result = await runBin(["nudge"], request);
  return typeof result?.nudge === "string" ? result.nudge : "";
}

export async function callGuidance(surface: Surface, directory?: string): Promise<Guidance | null> {
  const args = ["guidance", "--surface", surface, "--guidance-file", join(ASSETS, "context", "session-guidance.md")];
  if (directory && surface === "memory") args.push("--project-dir", directory);
  const result = await runBin(args);
  if (!result) return null;
  return {
    context: typeof result.context === "string" ? result.context : "",
    status: typeof result.status === "string" ? result.status : "",
  };
}

type Activity = { changedFiles: boolean; journalWrite: boolean; taint: string[] };
export type ObservedCall = { tool: string; url?: string; route?: string; command?: string };

export function observedCall(tool: string, input?: Fields): ObservedCall {
  const call: ObservedCall = { tool };
  for (const key of ["url", "route", "command"] as const) {
    if (typeof input?.[key] === "string") call[key] = input[key];
  }
  return call;
}

export async function observeActivity(state: Activity, calls: ObservedCall[], bin = BIN): Promise<Activity> {
  const result = await runBin(["activity"], { ...state, calls }, bin);
  if (result && typeof result.changedFiles === "boolean" && typeof result.journalWrite === "boolean" &&
    Array.isArray(result.taint) && result.taint.length <= 3 && result.taint.every((label) => typeof label === "string")) {
    return { changedFiles: result.changedFiles, journalWrite: result.journalWrite, taint: result.taint };
  }
  console.error("[demarkus] Cannot verify tool activity. Treating the session as untrusted.");
  return offlineActivity(state, calls);
}

function offlineActivity(state: Activity, calls: ObservedCall[]): Activity {
  const next = { ...state, taint: unverified(state.taint) };
  for (const { tool, url, route } of calls) {
    const verb = writeVerb(tool);
    if (/^(edit|write|patch|multiedit|notebookedit)$/i.test(tool) || /_(Edit|Write|NotebookEdit)$/.test(tool)) {
      next.changedFiles = true;
      next.journalWrite = false;
    } else if ((verb === "append" || verb === "publish") && (route === "today" || url?.includes("/journal/"))) {
      next.journalWrite = true;
    }
  }
  return next;
}

function unverified(taint: string[]): string[] {
  return [...new Set([...taint, "unverified tool activity"])].slice(0, 3);
}

export class SessionActivity {
  private current: Promise<Activity> = Promise.resolve({ changedFiles: false, journalWrite: false, taint: [] });
  private readonly observe: typeof observeActivity;

  constructor(observe = observeActivity) {
    this.observe = observe;
  }

  record(tool: string, input?: Fields): Promise<Activity> {
    const call = observedCall(tool, input);
    this.current = this.current.then((state) => this.observe(state, [call]));
    return this.current;
  }

  replay(calls: ObservedCall[], incomplete = false): Promise<Activity> {
    if (calls.length || incomplete) {
      this.current = this.current.then(async (state) => {
        const { taint } = calls.length ? await this.observe(state, calls) : state;
        return { ...state, taint: incomplete ? unverified(taint) : taint };
      });
    }
    return this.current;
  }

  switchBranch(calls: ObservedCall[], incomplete: boolean): Promise<Activity> {
    this.current = this.current.then((state) => ({ ...state, taint: [] }));
    return this.replay(calls, incomplete);
  }

  snapshot(): Promise<Activity> {
    return this.current;
  }
}
