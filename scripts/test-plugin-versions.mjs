import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { copyFileSync, globSync, mkdirSync, mkdtempSync, readFileSync, rmSync, unlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import test from "node:test";

const repo = join(import.meta.dirname, "..");
const script = join(repo, ".github/scripts/bump-plugin-pins.sh");
const devpins = "tools/devpins/devpins.go";
const listings = [".claude-plugin/marketplace.json", ".cursor-plugin/marketplace.json"];
const manifests = globSync(["plugins/*/plugin.json", "plugins/*/.*-plugin/plugin.json", "plugins/*/package.json"], { cwd: repo });
const pins = globSync("plugins/*/scripts/bootstrap.sh", { cwd: repo });
const locks = globSync("plugins/*/package-lock.json", { cwd: repo });
const footer = readFileSync(join(repo, "tools/.goreleaser.yml"), "utf8").match(/\nrelease:\n {2}footer: \|\n((?: {4}.*\n)+)/)[1].replace(/^ {4}/gm, "");
const releaseNotes = (server, client) => "* fix: x\n\n" + footer.replace("{{ .Env.SERVER_VERSION }}", server).replace("{{ .Env.CLIENT_VERSION }}", client);

function fixture(t) {
  const cwd = mkdtempSync(join(tmpdir(), "plugin release "));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const files = [devpins, ...listings, ...manifests, ...pins, ...locks];
  for (const file of files) {
    mkdirSync(dirname(join(cwd, file)), { recursive: true });
    copyFileSync(join(repo, file), join(cwd, file));
  }
  writeFileSync(join(cwd, "gh"), '#!/bin/sh\nset -eu\nif [ "$1" = release ]; then printf "%s\\n" "$NOTES"; else printf "%s\\n" "$RELEASES"; fi\n', { mode: 0o755 });
  const read = (file) => readFileSync(join(cwd, file), "utf8");
  const json = (file) => JSON.parse(read(file));
  const snapshot = () => files.map(read);
  const run = (args, releases, output, notes = releaseNotes("899.0.0", "900.0.0")) => execFileSync("bash", [script, ...args], {
    cwd, encoding: "utf8", stdio: "pipe",
    env: { PATH: cwd + ":" + process.env.PATH, RELEASES: releases, NOTES: notes, GITHUB_OUTPUT: output },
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
    const { name, version } = json(join(dirname(file), "package.json"));
    assert.equal(json(file).name, name);
    assert.equal(json(file).packages[""].name, name);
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
  for (const file of [devpins, ...pins]) assert.equal(read(file), readFileSync(join(repo, file), "utf8"));
});

test("a broken final manifest leaves every earlier package intact", (t) => {
  const { cwd, run, snapshot } = fixture(t);
  writeFileSync(join(cwd, "plugins/opencode-knowledge/package.json"), '{"version":"unknown"}');
  const before = snapshot();
  assert.throws(() => run(["--versions-only"]), /invalid version/);
  assert.deepEqual(snapshot(), before);
});

test("a failed replacement restores original contents before a retry", (t) => {
  const { cwd, json, run, snapshot } = fixture(t);
  const before = snapshot();
  const mv = join(cwd, "mv");
  writeFileSync(mv, '#!/bin/sh\ncase "$2" in plugins/pi-memory/package.json) exit 41;; esac\nexec /bin/mv "$@"\n', { mode: 0o755 });
  assert.throws(() => run(["--versions-only"]), /pi-memory\/package\.json/);
  assert.deepEqual(snapshot(), before);
  unlinkSync(mv);
  run(["--versions-only"]);
  checkVersions(json, () => true);
});

test("a lockfile from another package leaves the checkout intact", (t) => {
  const { cwd, run, snapshot } = fixture(t);
  copyFileSync(join(cwd, "plugins/pi-knowledge/package-lock.json"), join(cwd, "plugins/pi-memory/package-lock.json"));
  const before = snapshot();
  assert.throws(() => run(["--versions-only"]), /pi-memory\/package-lock\.json/);
  assert.deepEqual(snapshot(), before);
});

test("a second JSON document aborts a version bump", (t) => {
  for (const name of ["package.json", "package-lock.json"]) {
    const { cwd, read, snapshot, run } = fixture(t);
    const file = "plugins/pi-memory/" + name;
    writeFileSync(join(cwd, file), read(file).repeat(2));
    const before = snapshot();
    assert.throws(() => run(["--versions-only"]), /plugins\/pi-memory/);
    assert.deepEqual(snapshot(), before);
  }
});

test("a failed final release output leaves the same update available", (t) => {
  const { cwd, json, run, snapshot } = fixture(t);
  const before = snapshot();
  const mv = join(cwd, "mv");
  writeFileSync(mv, '#!/bin/sh\n/bin/mv "$@" || exit 1\nif [ -f "$GITHUB_OUTPUT" ]; then /bin/mv "$GITHUB_OUTPUT" saved && mkdir "$GITHUB_OUTPUT"; fi\n', { mode: 0o755 });
  const releases = "server/v899.0.0\nclient/v900.0.0\ntools/v900.0.0";
  assert.throws(() => run([], releases, join(cwd, "out")), /out/);
  assert.deepEqual(snapshot(), before);
  unlinkSync(mv);
  assert.match(run([], releases), /changed=true/);
  checkVersions(json, () => true);
});

test("a tools release advances both plugin families once with the versions it installs", (t) => {
  const { read, json, run, snapshot } = fixture(t);
  const releases = "server/v901.0.0\nclient/v901.0.0\ntools/v900.0.0\ntools/v899.0.1\nother-tools/v999.0.0";
  assert.match(run([], releases), /changed=true/);
  checkVersions(json, () => true);
  assert.match(read(devpins), /Server\s*=\s*"899\.0\.0"/);
  assert.match(read(devpins), /Client\s*=\s*"900\.0\.0"/);
  assert.match(read(devpins), /Tools\s*=\s*"900\.0\.0"/);
  for (const file of pins) assert.match(read(file), /^TOOLS_VERSION="900\.0\.0"/m);
  const before = snapshot();
  assert.match(run([], releases), /changed=false/);
  assert.deepEqual(snapshot(), before);
});

test("a server or client release waits for the tools release that installs it", (t) => {
  const { read, run, snapshot } = fixture(t);
  const tools = read(pins[0]).match(/^TOOLS_VERSION="([^"]+)"/m)[1];
  const before = snapshot();
  assert.match(run([], `server/v899.0.0\nclient/v900.0.0\ntools/v${tools}`), /changed=false/);
  assert.deepEqual(snapshot(), before);
});

test("a missing or unlabelled tools release stops the bump", (t) => {
  const { run, snapshot } = fixture(t);
  const before = snapshot();
  assert.throws(() => run([], "server/v899.0.0\nclient/v900.0.0"), /no tools release/);
  assert.throws(() => run([], "tools/v900.0.0", undefined, "* fix: x"), /tools\/v900\.0\.0 does not name the server/);
  assert.throws(() => run([], "tools/v900.0.0", undefined, releaseNotes("899.0.0", "")), /does not name the client/);
  assert.deepEqual(snapshot(), before);
});

test("the release lookup reads every page and skips drafts", (t) => {
  const { cwd } = fixture(t);
  writeFileSync(join(cwd, "gh"), '#!/bin/sh\necho "$@" >&2\necho server/v1.2.10\necho server/v1.2.9\necho server/v2.0.0-rc1\n', { mode: 0o755 });
  const { stdout, stderr } = spawnSync("bash", [join(repo, ".github/scripts/latest-release.sh"), "server"], {
    cwd, encoding: "utf8", env: { PATH: cwd + ":" + process.env.PATH },
  });
  assert.equal(stdout, "server=1.2.10\n");
  assert.match(stderr, /^api --paginate repos\/latebit-io\/demarkus\/releases\?per_page=100 .*select\(\.draft \| not\)/);
});

const release = readFileSync(join(repo, ".github/workflows/release.yml"), "utf8");
const changePaths = (component) => release.split(`tag_prefix: "${component}/v"`)[1].match(/change_path: "([^"]+)"/)[1].split(" ");

test("a pin bump never triggers another tools release", () => {
  const tools = changePaths("tools");
  for (const file of [devpins, ...listings, ...manifests, ...pins, ...locks]) {
    assert.ok(!tools.some((path) => file.startsWith(path)), file);
  }
});

test("a server or client release always comes with a tools release", () => {
  const tools = changePaths("tools");
  for (const path of [...changePaths("server"), ...changePaths("client")]) assert.ok(tools.includes(path), path);
  const filter = release.match(/\n {12}tools:\n((?: {14}.*\n)+)/)[1].match(/'([^']+)'/g).map((glob) => glob.slice(1, -1).replace("**", ""));
  for (const path of tools) assert.ok(filter.some((prefix) => path.startsWith(prefix)), path);
});

test("the tools release waits for the versions it pins, one run at a time", () => {
  const job = release.match(/\n {2}release-tools:\n((?: {4}.*\n|\n)+)/)[1];
  const needs = job.match(/needs: \[(.+)\]/)[1].split(", ");
  for (const component of ["server", "client"]) {
    for (const step of ["test", "semver", "release"]) assert.ok(needs.includes(`${step}-${component}`), `${step}-${component}`);
    const value = job.match(new RegExp(`${component.toUpperCase()}_VERSION: (.+)`))[1];
    assert.ok(value.includes(`needs.semver-${component}.outputs.new_version || steps.pins.outputs.${component}`), value);
  }
  assert.match(job, /if: \$\{\{ !cancelled\(\) && !contains\(needs\.\*\.result, 'failure'\) && !contains\(needs\.\*\.result, 'cancelled'\)/);
  assert.ok(job.indexOf("id: pins") < job.indexOf("Create module tag"));
  assert.match(release, /\nconcurrency:\n {2}group: release\n {2}queue: max\n/);
});

test("a companion release or an unfinished tools release cuts a tools patch", (t) => {
  const cwd = mkdtempSync(join(tmpdir(), "tools version "));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const git = (...args) => execFileSync("git", ["-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", ...args], { cwd, stdio: "pipe" });
  git("init", "--quiet");
  git("commit", "--quiet", "--allow-empty", "--message", "first");
  for (const tag of ["tools/v0.9.0", "tools/v0.10.9", "tools/v0.11.0-rc.1", "server/v1.0.0"]) git("tag", tag);
  writeFileSync(join(cwd, "gh"), '#!/bin/sh\n[ -n "$PUBLISHED" ] && echo "tools/v$PUBLISHED"\n', { mode: 0o755 });
  const versionAfter = (published, ...args) => execFileSync("bash", [join(repo, ".github/scripts/tools-version.sh"), ...args], {
    cwd, encoding: "utf8", stdio: "pipe", env: { PATH: cwd + ":" + process.env.PATH, PUBLISHED: published },
  });
  const version = (...args) => versionAfter("0.10.9", ...args);
  assert.equal(version("0.11.0", "false"), "version=0.11.0\nshould_release=true\n");
  assert.equal(version("0.11.0", "true"), "version=0.11.0\nshould_release=true\n");
  assert.equal(version("0.10.9", "false"), "version=0.10.9\nshould_release=false\n");
  assert.equal(version("0.10.9", "true"), "version=0.10.10\nshould_release=true\n");
  assert.equal(versionAfter("0.9.0", "0.10.9", "false"), "version=0.10.10\nshould_release=true\n");
  assert.throws(() => versionAfter("", "0.10.9", "false"));
});

test("a manual release run on main checks every component", () => {
  const outputs = release.match(/\n {4}outputs:\n((?: {6}.*\n)+)/)[1].trim().split("\n");
  assert.equal(outputs.length, 6);
  for (const output of outputs) assert.ok(output.endsWith("== 'true' || github.event_name == 'workflow_dispatch' }}"), output);
  assert.match(release, /\n {2}detect-changes:\n {4}if: github\.ref == 'refs\/heads\/main'\n/);
  const semver = release.match(/\n {2}semver-tools:\n((?: {4}.*\n|\n)+)/)[1];
  assert.match(semver, /needs: \[test-tools, semver-server, semver-client\]\n {4}if: \$\{\{ !cancelled\(\) && needs\.test-tools\.result == 'success' \}\}\n/);
  assert.match(semver, /new_version: \$\{\{ steps\.check\.outputs\.version \}\}\n {6}should_release: \$\{\{ steps\.check\.outputs\.should_release \}\}/);
  assert.match(semver, /id: check\n[^]*run: bash \.github\/scripts\/tools-version\.sh "\$VERSION" "\$COMPANION_RELEASED" \| tee -a "\$GITHUB_OUTPUT"/);
  for (const component of ["server", "client"]) assert.ok(semver.includes(`needs.semver-${component}.outputs.should_release == 'true'`));
});

function merge(t, states, { mergeFailures = 0 } = {}) {
  const cwd = mkdtempSync(join(tmpdir(), "merge when green "));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  states.forEach((state, index) => writeFileSync(join(cwd, `state-${index}`), state));
  writeFileSync(join(cwd, "gh"), `#!/bin/sh
set -eu
count() { n=$(cat "$DIR/$1" 2>/dev/null || echo 0); echo $((n + 1)) >"$DIR/$1"; }
echo "$GH_TOKEN $*" >>"$DIR/calls"
case "$1 $2" in
  "run list") count polls; if [ -e "$DIR/state-$n" ]; then cat "$DIR/state-$n"; else cat "$DIR/state-${states.length - 1}"; fi ;;
  "pr merge") count merges; [ "$n" -ge ${mergeFailures} ] ;;
esac
`, { mode: 0o755 });
  const { status, stderr } = spawnSync("bash", [join(repo, ".github/scripts/merge-when-green.sh"), "the-pr", "the-sha"], {
    encoding: "utf8", env: { PATH: `${cwd}:${process.env.PATH}`, DIR: cwd, GH_TOKEN: "builtin", MERGE_TOKEN: "app", POLL_SECONDS: "0" },
  });
  const calls = readFileSync(join(cwd, "calls"), "utf8").split("\n");
  return { status, stderr, polls: calls.filter((call) => call.includes(" run list ")), writes: calls.filter((call) => call.includes(" pr ")) };
}

const approve = "builtin pr review the-pr --approve";
const squash = "app pr merge the-pr --squash --match-head-commit the-sha --body ";

test("a pin bump never picks up a pull request from a fork", () => {
  const bump = readFileSync(join(repo, ".github/workflows/plugin-pin-bump.yml"), "utf8");
  assert.match(bump, /pr=\$\(gh api "repos\/\$GITHUB_REPOSITORY\/pulls\?state=open&base=main&head=\$GITHUB_REPOSITORY_OWNER:\$branch"/);
  assert.doesNotMatch(bump, /gh pr list/);
});

test("a pin bump merges once CI for its commit passes", (t) => {
  const { status, polls, writes } = merge(t, ["", "queued ", "in_progress ", "completed success"]);
  assert.equal(status, 0);
  assert.equal(polls.length, 4);
  for (const poll of polls) assert.match(poll, /--workflow ci\.yml --event pull_request --commit the-sha /);
  assert.deepEqual(writes, [approve, squash]);
});

test("a pin bump is neither approved nor merged without green CI", (t) => {
  for (const state of ["completed failure", "completed cancelled", "completed action_required", "in_progress ", ""]) {
    const { status, stderr, writes } = merge(t, [state]);
    assert.equal(status, 1, state);
    assert.match(stderr, /::error::CI for the-sha: /);
    assert.deepEqual(writes, []);
  }
});

test("a pin bump retries a refused merge and then gives up", (t) => {
  assert.deepEqual(merge(t, ["completed success"], { mergeFailures: 2 }).writes, [approve, squash, squash, squash]);
  const refused = merge(t, ["completed success"], { mergeFailures: 9 });
  assert.equal(refused.status, 1);
  assert.equal(refused.writes.length, 6);
});
