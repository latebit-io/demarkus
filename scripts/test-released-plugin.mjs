import assert from "node:assert/strict";
import { execFileSync, spawn, spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { createInterface } from "node:readline";

if (!process.env.CI) throw new Error("this starts a server on the default port: run it in CI or a container");

const plugins = process.argv.slice(2).map((dir) => resolve(dir));
assert.ok(plugins.length > 0, "usage: test-released-plugin.mjs <plugin-dir>...");
const devpins = readFileSync(join(import.meta.dirname, "../tools/devpins/devpins.go"), "utf8");
const home = mkdtempSync(join(tmpdir(), "released-plugin-"));
const env = { ...process.env, HOME: home };
const bin = (name) => join(home, ".demarkus/bin", name);
const run = (command, ...args) => execFileSync(command, args, { cwd: home, env, encoding: "utf8", stdio: ["ignore", "pipe", "inherit"] });

async function connect(plugin) {
  const child = spawn("bash", [join(plugin, "hooks/run.sh"), "claude", "memory", "mcp-serve"], { cwd: home, env, stdio: ["pipe", "pipe", "inherit"] });
  const exited = new Promise((done) => child.on("exit", done));
  const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
  const send = (message) => child.stdin.write(`${JSON.stringify({ jsonrpc: "2.0", ...message })}\n`);
  let id = 0;
  const request = async (method, params) => {
    send({ id: ++id, method, params });
    for (;;) {
      const { value, done } = await lines.next();
      assert.ok(!done, `connection closed during ${method}`);
      const message = JSON.parse(value);
      if (message.id !== id) continue;
      assert.equal(message.error, undefined, `${method} failed: ${value}`);
      return message.result;
    }
  };
  const { serverInfo } = await request("initialize", { protocolVersion: "2025-06-18", capabilities: {}, clientInfo: { name: "released-plugin-test", version: "1" } });
  send({ method: "notifications/initialized" });
  const call = async (name, args) => {
    const { content, isError } = await request("tools/call", { name, arguments: args });
    const text = content.map((part) => part.text).join("\n");
    assert.ok(!isError, `${name}: ${text}`);
    return text;
  };
  const close = async () => {
    child.stdin.end();
    assert.equal(await exited, 0, "demarkus-mcp exit code");
  };
  return { version: serverInfo.version, call, close };
}

try {
  let client;
  for (const [index, plugin] of plugins.entries()) {
    if (index === 0) {
      run("bash", join(plugin, "scripts/bootstrap.sh"));
      run(bin("demarkus-plugin"), "provision", "init", "default");
    }
    const memory = await connect(plugin);
    await memory.call("mark_publish", { url: `/check-${index}.md`, body: `# Check ${index}\n\nWritten by plugin ${index}.\n`, expected_version: 0, metadata: { tags: "check", importance: "0.1" } });
    for (let written = 0; written <= index; written++) {
      assert.match(await memory.call("mark_fetch", { url: `/check-${written}.md` }), new RegExp(`Written by plugin ${written}\\.`));
    }
    client = memory.version;
    await memory.close();
  }
  const pin = (name) => devpins.match(new RegExp(`\\b${name}\\s*=\\s*"([^"]+)"`))[1];
  const version = (command, flag) => run(command, flag).match(/\d+\.\d+\.\d+/)?.[0];
  const servers = run("pgrep", "-f", bin("demarkus-server")).trim().split("\n");
  assert.equal(servers.length, 1, `servers running: ${servers}`);
  const running = { tools: version(bin("demarkus-plugin"), "version"), server: version(`/proc/${servers[0]}/exe`, "-version"), client };
  assert.deepEqual(running, { tools: pin("Tools"), server: pin("Server"), client: pin("Client") });
  console.log("released plugin works:", running);
} finally {
  spawnSync("pkill", ["-KILL", "-f", bin("demarkus-server")], { stdio: "inherit" });
  rmSync(home, { recursive: true, force: true });
}
