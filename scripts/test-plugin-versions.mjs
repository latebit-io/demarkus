import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { copyFileSync, globSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";

const repo = join(import.meta.dirname, "..");
const script = join(repo, ".github/scripts/bump-plugin-pins.sh");
const provision = "tools/demarkus-plugin/internal/provision/release/release.go";
const listings = [".claude-plugin/marketplace.json", ".cursor-plugin/marketplace.json"];
const manifests = globSync(["plugins/*/plugin.json", "plugins/*/.*-plugin/plugin.json", "plugins/*/package.json"], { cwd: repo });
const pins = globSync("plugins/*/scripts/bootstrap.sh", { cwd: repo });
const locks = globSync("plugins/*/package-lock.json", { cwd: repo });

function fixture(t) {
  const cwd = mkdtempSync(join(tmpdir(), "plugin release "));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const files = [provision, ...listings, ...manifests, ...pins, ...locks];
  for (const file of files) {
    mkdirSync(dirname(join(cwd, file)), { recursive: true });
    copyFileSync(join(repo, file), join(cwd, file));
  }
  writeFileSync(join(cwd, "gh"), '#!/bin/sh\nset -eu\nprintf "%s\\n" "$RELEASES"\n', { mode: 0o755 });
  const read = (file) => readFileSync(join(cwd, file), "utf8");
  const json = (file) => JSON.parse(read(file));
  const snapshot = () => files.map(read);
  const run = (args, releases) => execFileSync("bash", [script, ...args], {
    cwd, encoding: "utf8", stdio: "pipe",
    env: { PATH: cwd + ":" + process.env.PATH, RELEASES: releases },
  });
  return { cwd, read, json, run, snapshot };
}

function checkVersions(json, changed) {
  for (const file of manifests) {
    const original = JSON.parse(readFileSync(join(repo, file), "utf8")).version;
    const next = original.replace(/\d+$/, (n) => String(Number(n) + Number(changed(file))));
    assert.equal(json(file).version, next, file);
  }
  for (const file of locks.filter(changed)) {
    const version = json(join(dirname(file), "package.json")).version;
    assert.equal(json(file).version, version);
    assert.equal(json(file).packages[""].version, version);
  }
  for (const file of listings) {
    for (const plugin of json(file).plugins) {
      assert.equal(plugin.version, json(join(plugin.source, dirname(file), "plugin.json")).version);
    }
  }
}

test("an offline adapter release advances every package without changing binary pins", (t) => {
  const { read, json, run } = fixture(t);
  assert.equal(manifests.length, 12);
  assert.equal(pins.length, manifests.length);
  run(["--versions-only"]);
  checkVersions(json, () => true);
  for (const file of [provision, ...pins]) assert.equal(read(file), readFileSync(join(repo, file), "utf8"));
});

test("a broken final manifest leaves every earlier package intact", (t) => {
  const { cwd, run, snapshot } = fixture(t);
  writeFileSync(join(cwd, "plugins/opencode-knowledge/package.json"), '{"version":"unknown"}');
  const before = snapshot();
  assert.throws(() => run(["--versions-only"]), /invalid version/);
  assert.deepEqual(snapshot(), before);
});

test("tools releases advance both plugin families exactly once without another Go release", (t) => {
  const { read, json, run, snapshot } = fixture(t);
  const go = read(provision);
  const server = go.match(/ServerVersion\s*=\s*"([^"]+)"/)[1];
  const client = go.match(/ClientVersion\s*=\s*"([^"]+)"/)[1];
  const releases = `server/v${server}\nclient/v${client}\ntools/v900.0.0\ntools/v899.0.1`;
  assert.match(run([], releases), /changed=true/);
  checkVersions(json, () => true);
  assert.equal(read(provision), go);
  for (const file of pins) assert.match(read(file), /^TOOLS_VERSION="900\.0\.0"/m);
  const before = snapshot();
  assert.match(run([], releases), /changed=false/);
  assert.deepEqual(snapshot(), before);
});

test("companion updates only advance memory", (t) => {
  const { read, json, run } = fixture(t);
  const tools = read(pins[0]).match(/^TOOLS_VERSION="([^"]+)"/m)[1];
  run([], `server/v899.0.0\nclient/v900.0.0\ntools/v${tools}`);
  checkVersions(json, (file) => !file.includes("knowledge"));
  assert.match(read(provision), /ServerVersion\s*=\s*"899\.0\.0"/);
  assert.match(read(provision), /ClientVersion\s*=\s*"900\.0\.0"/);
});
