import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { register } from "./plugin.ts";

export default function demarkusKnowledgeExtension(pi: ExtensionAPI): void {
  register(pi, "knowledge");
}
