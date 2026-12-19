type ToolCall = { readonly messageID: string; readonly id: string };

export function callKey(call: ToolCall): string {
  return JSON.stringify([call.messageID, call.id]);
}

export interface Evaluation {
  readonly sessionID: string;
  readonly source?: ToolCall & { readonly type: string };
  effect: "allow" | "deny" | "ask";
  message?: string;
}

export class HostAsks {
  private ordered = false;
  private readonly pending = new Map<string, string>();

  expect(tool: string, sessionID: string, callID: string): void {
    const key = `${sessionID}:${callID}`;
    if (/(?:^|_)mark_[a-z_]+$/.test(tool) && !this.pending.has(key)) this.pending.set(key, "");
  }

  defer(sessionID: string, callID: string, reason: string): boolean {
    if (!this.ordered) return false;
    this.pending.set(`${sessionID}:${callID}`, reason);
    return true;
  }

  evaluate(event: Evaluation): void {
    if (event.source?.type !== "tool") return;
    const key = `${event.sessionID}:${callKey(event.source)}`;
    const reason = this.pending.get(key);
    if (reason === undefined) return;
    this.pending.delete(key);
    this.ordered = true;
    if (!reason || event.effect === "deny") return;
    event.effect = "ask";
    event.message = reason;
  }

  settle(sessionID: string, callID: string): string {
    const key = `${sessionID}:${callID}`;
    const reason = this.pending.get(key) ?? "";
    this.pending.delete(key);
    if (reason) this.ordered = false;
    return reason;
  }

  close(): void {
    for (const [key, reason] of this.pending) if (!reason) this.pending.delete(key);
    this.ordered = false;
  }

  dropSession(sessionID: string): void {
    for (const key of this.pending.keys()) if (key.startsWith(`${sessionID}:`)) this.pending.delete(key);
  }
}

export function unpromptedWarning(tool: string, reason: string): string {
  return `${tool} ran without the approval prompt its ask needed; review this write with the user. The ask: ${reason}`;
}
