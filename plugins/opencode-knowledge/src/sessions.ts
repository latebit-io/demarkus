import {
  SessionActivity, acquireAdapter, applyStamp, callGate, callNudge, isGatedWrite, observeActivity,
  type Fields, type Guidance, type Surface,
} from "./runtime.ts";

const ADAPTERS = Symbol.for("io.demarkus.opencode.gate-adapters");

function registry(): Map<string, Set<string>> {
  const root = globalThis as typeof globalThis & { [key: symbol]: Map<string, Set<string>> | undefined };
  return root[ADAPTERS] ??= new Map();
}

export function ownsGate(surface: Surface, adapters: Set<string>): boolean {
  return adapters.has("memory") ? surface === "memory" : surface === "knowledge";
}

export interface ToolServices {
  gate?: typeof callGate;
  observe?: typeof observeActivity;
  nudge?: typeof callNudge;
}

type Call = { tool: string; sessionID?: string; callID?: string; args?: Fields; status?: string };

export class Session {
  readonly activity: SessionActivity;
  readonly warnings = new Map<string, { reason?: string }>();
  guidance?: Guidance;
  loading?: Promise<void>;
  attempts = 0;
  delivered = false;
  idleNudged = false;
  recall?: { text?: string };
  journal?: string;

  constructor(observe?: typeof observeActivity) {
    this.activity = new SessionActivity(observe);
  }

  clearPending(): void {
    this.warnings.clear();
    this.recall = undefined;
  }
}

export class Sessions {
  private readonly active = new Map<string, Session>();
  private readonly adapters: Set<string>;
  private readonly release: () => void;
  private readonly surface: Surface;
  private readonly directory: string;
  private readonly gate: typeof callGate;
  private readonly observe: typeof observeActivity;
  readonly nudge: typeof callNudge;
  disposed = false;

  constructor(surface: Surface, directory: string, services: ToolServices) {
    this.surface = surface;
    this.directory = directory;
    this.gate = services.gate ?? callGate;
    this.observe = services.observe ?? observeActivity;
    this.nudge = services.nudge ?? callNudge;
    const adapters = registry().get(directory) ?? new Set<string>();
    this.release = acquireAdapter(adapters, surface);
    registry().set(directory, adapters);
    this.adapters = adapters;
  }

  get(id = "default"): Session {
    let session = this.active.get(id);
    if (!session) {
      session = new Session(this.observe);
      if (!this.disposed) this.active.set(id, session);
    }
    return session;
  }

  drop(id: string): void {
    this.active.get(id)?.clearPending();
    this.active.delete(id);
  }

  resetPending(): void {
    for (const session of this.active.values()) session.clearPending();
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.resetPending();
    this.active.clear();
    this.release();
    if (!this.adapters.size) registry().delete(this.directory);
  }

  async before(call: Call, args: Fields, defer?: (reason: string) => boolean): Promise<void> {
    if (this.disposed || !isGatedWrite(call.tool) || !ownsGate(this.surface, this.adapters)) return;
    const session = this.get(call.sessionID);
    const pending: { reason?: string } = {};
    if (call.callID) session.warnings.set(call.callID, pending);
    try {
      const { taint } = await session.activity.snapshot();
      const result = await this.gate(call.tool, args, this.directory, taint);
      if (result.decision === "block") throw new Error(result.reason ?? "Demarkus blocked this write.");
      if (result.decision === "ask") {
        const reason = result.reason?.trim() || "Demarkus write needs approval.";
        if (this.disposed || !defer?.(reason)) throw new Error(`${reason} Confirm with the user before retrying this write.`);
        applyStamp(args, result.stamp);
      }
      if (result.decision === "warn") pending.reason = result.reason;
    } finally {
      if (call.callID && !pending.reason && session.warnings.get(call.callID) === pending) session.warnings.delete(call.callID);
    }
  }

  warning(text: string): string {
    return this.surface === "memory" ? `⚠️ ${text}` : `Warning: ${text}`;
  }

  async after(call: Call): Promise<string> {
    if (this.disposed) return "";
    const session = this.get(call.sessionID);
    const reason = call.callID ? session.warnings.get(call.callID)?.reason : undefined;
    if (call.callID) session.warnings.delete(call.callID);
    if (call.status !== undefined && call.status !== "completed") return "";
    const { journalWrite } = await session.activity.record(call.tool, call.args);
    if (journalWrite) session.journal = undefined;
    const messages: string[] = [];
    if (reason && ownsGate(this.surface, this.adapters)) messages.push(this.warning(reason));
    if (this.surface === "memory" && call.tool.endsWith("mark_publish")) {
      const nudge = await this.nudge({ event: "promote", tool: call.tool, input: call.args ?? {} });
      if (nudge) messages.push(nudge);
    }
    return this.disposed ? "" : messages.join("\n\n");
  }

  async idle(id: string): Promise<string> {
    const session = this.active.get(id);
    if (!session) return "";
    session.clearPending();
    if (this.surface !== "memory") return "";
    const { changedFiles, journalWrite } = await session.activity.snapshot();
    if (!changedFiles || journalWrite || session.idleNudged) return "";
    session.idleNudged = true;
    const reminder = await this.nudge({ event: "session-end", cwd: this.directory, changedFiles, journalWrite });
    if (this.active.get(id) !== session || (await session.activity.snapshot()).journalWrite) return "";
    return reminder;
  }
}
