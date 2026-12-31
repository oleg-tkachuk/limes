import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { dirname, join, normalize } from "node:path";
import { after, before, describe, test } from "node:test";

import { parse } from "yaml";

import { ALL_GROUPS, candidateRange, changesNotes, changesOutputs, changesSummary, checkedGroups, classify, floorDiffers, Group, INERT, OUTPUT_CHANGELOGS, OUTPUT_CODE, OUTPUT_RELEVANT, OUTPUT_VERIFY_TASKS, PUSH_EVENT, reachedGroups, reachesCode, repeatsPassedRun, READ_BY_TESTS, GENERATED_DOCS, SCRIPTS_TASKS, TASK_FILES, VERIFY_GATE, verifyTasks } from "./changes.ts";
import { withoutWorkflowCommands } from "./lib/actions.ts";
import { PULL_REQUEST_TITLE, RUNNING, fakeData, fakeGitHub, prRun } from "./lib/fake-github.ts";
import type { PullRequestRun } from "./lib/github.ts";
import { globToRegExp } from "./lib/glob.ts";
import { tempRepo, type TempRepo } from "./lib/temp-repo.ts";

// CODEQL is the workflow whose paths-ignore must be INERT and TASK_FILES.
const CODEQL = new URL("../workflows/codeql.yaml", import.meta.url);
// CI is the workflow whose changes job runs this script.
const CI = new URL("../workflows/ci.yaml", import.meta.url);

describe("reachesCode", () => {
  const cases: [string, string[], boolean][] = [
    ["no change", [], false],
    ["the README", ["README.md"], false],
    ["a document", ["docs/diagrams.md"], false],
    // Only documentation's own file types are inert under docs/.
    ["Go source under docs", ["docs/example.go"], true],
    ["the licence", ["LICENSE"], false],
    ["a licence below the root", ["pgstore/LICENSE"], true],
    ["documentation and code", ["README.md", "verifier.go"], true],
    ["Go source", ["verifier.go"], true],
    ["a fixture", ["testdata/golden_token.jwt"], true],
    ["a workflow", [".github/workflows/ci.yaml"], true],
    ["go.mod", ["go.mod"], true],
    ["a file type nobody listed", ["something.new"], true],
    ["an image in a directory", ["docs/img/flow.svg"], false],
  ];
  for (const [name, paths, want] of cases) {
    test(name, () => assert.equal(reachesCode(paths), want));
  }
});

describe("globToRegExp", () => {
  const cases: [string, string, boolean][] = [
    ["**/*.md", "README.md", true],
    ["**/*.md", "a/b/c.md", true],
    ["**/*.md", "a.md.go", false],
    ["*.md", "docs/a.md", false],
    ["LICENSE", "LICENSE", true],
    ["LICENSE", "xLICENSE", false],
    [".gitignore", "agitignore", false],
  ];
  for (const [pattern, path, want] of cases) {
    test(`${pattern} against ${path}`, () => assert.equal(globToRegExp(pattern).test(path), want));
  }
});

test("codeql.yaml ignores exactly the inert paths and the task files", () => {
  const workflow = parse(readFileSync(CODEQL, "utf8"));
  const ignored = [...INERT, ...TASK_FILES].sort();
  assert.deepEqual([...workflow.on.push["paths-ignore"]].sort(), ignored);
  assert.deepEqual([...workflow.on.pull_request["paths-ignore"]].sort(), ignored);
});

// A push run vouches for releases and says whether main is green, so it
// checks everything; a pull request checks what its diff reaches.
describe("checkedGroups", () => {
  test("a push checks every group, even for documentation", () => assert.deepEqual([...checkedGroups(PUSH_EVENT, new Set())].sort(), [...ALL_GROUPS].sort()));
  test("a push of the scripts checks every group", () =>
    assert.deepEqual([...checkedGroups(PUSH_EVENT, new Set([Group.Scripts]))].sort(), [...ALL_GROUPS].sort()));
  test("a pull request checks what it reaches", () => assert.deepEqual([...checkedGroups("pull_request", new Set([Group.Pgstore]))], [Group.Pgstore]));
  test("a pull request of documentation checks nothing", () => assert.equal(checkedGroups("pull_request", new Set()).size, 0));
});

test("ci.yaml tells the changes step its event and dispatches on the diff", () => {
  const ci = parse(readFileSync(CI, "utf8")) as {
    jobs: Record<string, { outputs?: Record<string, string>; steps?: { id?: string; env?: Record<string, string> }[]; if?: string }>;
  };
  const step = ci.jobs.changes?.steps?.find((s) => s.id === "filter");
  assert.equal(step?.env?.EVENT, "${{ github.event_name }}");
  assert.ok(ci.jobs.changes?.outputs?.[OUTPUT_CODE] !== undefined);
  assert.ok(ci.jobs.changes?.outputs?.[OUTPUT_CHANGELOGS] !== undefined);
  assert.match(ci.jobs["dispatch-release"]?.if ?? "", new RegExp(`needs\\.changes\\.outputs\\.${OUTPUT_CODE} == 'true' \\|\\| needs\\.changes\\.outputs\\.${OUTPUT_CHANGELOGS} == 'true'`));
});

test("a push that created the branch names no diff", () => {
  assert.equal(candidateRange({ before: "0".repeat(40), after: "abc" }), undefined);
});

describe("changesSummary", () => {
  test("a pull request says which groups it reaches and checks", () => {
    const page = changesSummary("pull_request", new Set([Group.Pgstore]), new Set([Group.Pgstore]));
    assert.match(page, /^### Changed paths\n/);
    assert.match(page, /the jobs of the others report as skipped/);
    assert.match(page, /\| pgstore \| yes \| yes \|/);
    assert.match(page, /\| root \| no \| no \|/);
    assert.equal(page.match(/^\| [a-z]+ \|/gm)?.length, ALL_GROUPS.length);
  });
  test("a push checks what its diff does not reach", () => {
    const page = changesSummary(PUSH_EVENT, new Set(), new Set(ALL_GROUPS));
    assert.match(page, /A push to main checks every group/);
    assert.match(page, /\| root \| no \| yes \|/);
  });
  test("documentation alone checks nothing", () =>
    assert.match(changesSummary("pull_request", new Set(), new Set()), /Documentation only/));
});

describe("classify", () => {
  let repo: TempRepo;
  const sha: Record<string, string> = {};

  before(async () => {
    repo = await tempRepo();
    repo.write("m.go", "package m\n");
    sha.base = await repo.commit("base");
    repo.write("docs/guide.md", "note\n");
    sha.docs = await repo.commit("docs");
    repo.write("m.go", "package m // more\n");
    sha.code = await repo.commit("code");
    repo.write(".github/workflows/ci.yaml", "name: ci\n");
    sha.workflow = await repo.commit("workflow");
    await repo.run("mv", ".github/workflows/ci.yaml", "docs/ci.yaml");
    sha.moved = await repo.commit("moved");
    await repo.run("mv", "m.go", "m.md");
    sha.renamed = await repo.commit("renamed");
    repo.write("pgstore/CHANGELOG.md", "# Changelog\n");
    sha.changelog = await repo.commit("chore(release): pgstore/v0.1.1");
  });
  after(() => repo.cleanup());

  const cases: [string, () => Parameters<typeof classify>[0], boolean][] = [
    ["a pull request with documentation only", () => ({ base: sha.base, head: sha.docs }), false],
    // Renamed into an inert name, the code it was is still a change.
    ["code renamed to documentation", () => ({ base: sha.moved, head: sha.renamed }), true],
    ["a workflow moved into docs", () => ({ base: sha.workflow, head: sha.moved }), true],
    ["a pull request with code", () => ({ base: sha.base, head: sha.code }), true],
    ["a push of documentation only", () => ({ before: sha.base, after: sha.docs }), false],
    ["a push of code", () => ({ before: sha.docs, after: sha.code }), true],
    ["a pull request's ends win over a push's", () => ({ base: sha.base, head: sha.docs, before: sha.docs, after: sha.code }), false],
    ["a push that created the branch", () => ({ before: "0".repeat(40), after: sha.docs }), true],
    ["a base this clone does not have", () => ({ before: "1".repeat(40), after: sha.docs }), true],
    ["a run by hand, with no diff", () => ({ after: sha.docs }), true],
  ];
  for (const [name, env, want] of cases) {
    test(name, async () => assert.equal((await classify(env(), repo.dir)).groups.size > 0, want));
  }
  test("no diff reaches every group", async () => assert.deepEqual([...(await classify({ after: sha.docs }, repo.dir)).groups].sort(), [...ALL_GROUPS].sort()));
  // A release pull request's merge changes a changelog, which reaches no
  // group but releases.
  test("a changelog changed is said so, documentation or not", async () => {
    const merged = await classify({ before: sha.renamed, after: sha.changelog }, repo.dir);
    assert.deepEqual([merged.groups.size, merged.changelogs], [0, true]);
    assert.equal((await classify({ before: sha.base, after: sha.docs }, repo.dir)).changelogs, false);
    assert.equal((await classify({ after: sha.docs }, repo.dir)).changelogs, true, "no diff: anything may have changed");
  });
});

// A file of INERT that a test reads is no documentation to the checks: a
// change to it must run that test.
describe("paths a test reads", () => {
  test("the README reaches the examples, whose test runs its walkthrough", () =>
    assert.deepEqual([...reachedGroups(["README.md"])], [Group.Examples]));
  test("the error reference reaches the root and the exchange, whose tests hold it to the codes", () =>
    assert.deepEqual([...reachedGroups(["docs/errors.md"])].sort(), [Group.Exchange, Group.Root].sort()));
  test("the code table reaches the exchange, whose test generates it", () =>
    assert.deepEqual([...reachedGroups(["docs/errors.json"])], [Group.Exchange]));
  test("the defaults reference reaches the root, whose test holds it to every Config", () =>
    assert.deepEqual([...reachedGroups(["docs/defaults.md"])], [Group.Root]));
  test("the API reference reaches the root, whose test generates it", () =>
    assert.deepEqual([...reachedGroups([`${GENERATED_DOCS}README.md`, `${GENERATED_DOCS}metering.md`])], [Group.Root]));
  test("other documentation still reaches nothing", () => assert.equal(reachedGroups(["docs/guide.md", "pgstore/README.md"]).size, 0));
  test("every inert path a Go test names is listed", () => {
    const root = join(import.meta.dirname, "..", "..");
    const tests = execFileSync("git", ["ls-files", "*_test.go"], { cwd: root, encoding: "utf8" }).split("\n").filter(Boolean);
    const read = new Set<string>();
    for (const file of tests) {
      for (const [, literal] of readFileSync(join(root, file), "utf8").matchAll(/"([^"\s]+\.[A-Za-z0-9]+)"/g)) {
        const path = normalize(join(dirname(file), literal ?? ""));
        if (!path.startsWith("..") && existsSync(join(root, path)) && INERT.some((g) => globToRegExp(g).test(path))) {
          read.add(path);
        }
      }
    }
    assert.ok(read.size > 0, "no Go test reads an inert path: this check found nothing");
    for (const path of read) {
      assert.ok(READ_BY_TESTS[path] !== undefined, `${path} is read by a test and inert to the checks`);
    }
  });
});

describe("reachedGroups", () => {
  const cases: [string, string[], Group[]][] = [
    ["documentation", ["docs/guide.md", "pgstore/README.md"], []],
    ["the root module's code", ["verifier.go"], [Group.Root]],
    ["a root fixture", ["testdata/golden_token.jwt"], [Group.Root]],
    ["pgstore", ["pgstore/charge.go"], [Group.Pgstore]],
    ["redisreplay", ["redisreplay/seen.lua"], [Group.Redisreplay]],
    ["otelmetric", ["otelmetric/store.go"], [Group.Otelmetric]],
    ["exchange", ["exchange/handler.go"], [Group.Exchange]],
    ["biscuit", ["biscuit/biscuit.go"], [Group.Biscuit]],
    ["an example", ["examples/quickstart/main.go"], [Group.Examples]],
    ["a CI script", [".github/ci/changes.ts"], [Group.Scripts]],
    ["the release tooling", [".github/release/modules.cjs"], [Group.Scripts]],
    ["two modules", ["pgstore/a.go", "otelmetric/b.go"], [Group.Otelmetric, Group.Pgstore]],
    ["the Taskfile", ["Taskfile.yaml"], [Group.Tasks]],
    ["Task's settings", [".taskrc.yml"], [Group.Tasks]],
    ["a bump of the task library", ["Taskfile.yaml", ".task/remote/git.github.com.go.0.yaml", ".task/remote/git.github.com.go.0.checksum"], [Group.Tasks]],
    ["the Taskfile and a module", ["Taskfile.yaml", "pgstore/a.go"], [Group.Pgstore, Group.Tasks]],
    // What else decides what CI runs reaches every check.
    ["a workflow", [".github/workflows/ci.yaml"], [...ALL_GROUPS]],
    ["the setup action", [".github/actions/setup-ci/action.yml"], [...ALL_GROUPS]],
    ["the cache action", [".github/actions/go-cache/action.yml"], [...ALL_GROUPS]],
    ["a Taskfile Task prefers", ["Taskfile.yml"], [...ALL_GROUPS]],
    ["a pinned tool", ["tools/go.mod"], [...ALL_GROUPS]],
    ["the root go.mod", ["go.mod"], [...ALL_GROUPS]],
    ["the linter's configuration", [".golangci.yml"], [...ALL_GROUPS]],
    ["a file type nobody listed", ["something.new"], [Group.Root]],
  ];
  for (const [name, paths, want] of cases) {
    test(name, () => assert.deepEqual([...reachedGroups(paths)].sort(), [...want].sort()));
  }
});

describe("verifyTasks", () => {
  test("the scripts alone run the scripts' part", () => assert.equal(verifyTasks(new Set([Group.Scripts])), SCRIPTS_TASKS));
  test("anything more runs the whole gate", () => assert.equal(verifyTasks(new Set([Group.Scripts, Group.Root])), VERIFY_GATE));
  test("the Taskfile alone runs the whole gate", () => assert.equal(verifyTasks(new Set([Group.Tasks])), VERIFY_GATE));
  test("a nested module runs the whole gate", () => assert.equal(verifyTasks(new Set([Group.Pgstore])), VERIFY_GATE));
  // The Verify job splits the value into task names: it is only ever one of
  // the two fixed strings.
  test("only ever one of the two fixed task lists", () => {
    const all = [new Set<Group>(), ...ALL_GROUPS.map((g) => new Set([g])), new Set(ALL_GROUPS)];
    for (const groups of all) {
      assert.ok([SCRIPTS_TASKS, VERIFY_GATE].includes(verifyTasks(groups)));
    }
  });
});

// An edit repeats a run only when the one before it passed for the same head,
// title and base: a skipped check must never stand in for a red one.
describe("repeatsPassedRun", () => {
  const HEAD = "0123456789abcdef0123456789abcdef01234567";
  const NUMBER = 7;
  const THIS_RUN = 30;
  const own = (conclusion = "success", title = PULL_REQUEST_TITLE, id = 20, base = "main") => prRun(NUMBER, conclusion, base, title, id);
  const current = own(RUNNING, PULL_REQUEST_TITLE, THIS_RUN);
  const cases: [string, boolean, PullRequestRun[]][] = [
    ["the run before passed", true, [current, own()]],
    ["the run before passed, an older one failed", true, [current, own(), own("failure", PULL_REQUEST_TITLE, 10)]],
    ["the run before failed, an older one passed", false, [current, own("failure"), own("success", PULL_REQUEST_TITLE, 10)]],
    ["the run before was cancelled", false, [current, own("cancelled")]],
    ["the run before is still going", false, [current, own(RUNNING)]],
    ["the run before checked another title", false, [current, own("success", "fix: another title")]],
    ["the run before was into another base", false, [current, own("success", PULL_REQUEST_TITLE, 20, "release/v1")]],
    ["only another pull request's run passed", false, [current, prRun(NUMBER + 1, "success", "main", PULL_REQUEST_TITLE, 20)]],
    ["only a newer run passed", false, [own("success", PULL_REQUEST_TITLE, 40), current]],
    ["no run before", false, [current]],
    ["this run is not listed", false, [own()]],
  ];
  for (const [name, want, runs] of cases) {
    test(name, async () => {
      const data = fakeData();
      data.prRuns[HEAD] = runs;
      assert.equal(await repeatsPassedRun(fakeGitHub(data), { runId: THIS_RUN, number: NUMBER, headSha: HEAD, title: PULL_REQUEST_TITLE }), want);
    });
  }
  test("an API that does not answer has everything checked", async () => {
    const github = Object.assign(fakeGitHub(fakeData()), { pullRequestRuns: async () => Promise.reject(new Error("502")) });
    assert.equal(await withoutWorkflowCommands(() => repeatsPassedRun(github, { runId: THIS_RUN, number: NUMBER, headSha: HEAD, title: PULL_REQUEST_TITLE })), false);
  });
});

describe("floorDiffers", () => {
  const GO_MOD = "module example.com/limes\n\ngo 1.27.0\n\ntoolchain go1.27.5\n";
  test("the toolchain every job runs", () => assert.equal(floorDiffers("1.27.5", GO_MOD), false));
  test("an older line", () => assert.equal(floorDiffers("1.26.9", GO_MOD), true));
  test("no toolchain line", () => assert.equal(floorDiffers("1.27.5", "go 1.27.5\n"), true));
  test("no floor named", () => assert.equal(floorDiffers(undefined, GO_MOD), true));
});

describe("changesNotes", () => {
  test("a push checks everything", () => {
    assert.deepEqual(changesNotes(PUSH_EVENT, new Set(ALL_GROUPS)), ["a push to main checks everything, whatever its diff reaches", `reaches: ${ALL_GROUPS.join(", ")}`]);
  });
  test("documentation alone reaches none", () => {
    assert.deepEqual(changesNotes("pull_request", new Set()), ["documentation only — the checks below will report as skipped"]);
  });
});

describe("changesOutputs", () => {
  test("names each group checked, and whether anything is", () => {
    const [first] = ALL_GROUPS;
    const groups = new Set(first === undefined ? [] : [first]);
    const outputs = changesOutputs(groups, groups, true);
    assert.equal(outputs[OUTPUT_RELEVANT], "true");
    assert.equal(outputs[OUTPUT_CODE], "true");
    assert.equal(outputs[OUTPUT_CHANGELOGS], "true");
    for (const g of ALL_GROUPS) {
      assert.equal(outputs[g], String(g === first));
    }
    assert.equal(typeof outputs[OUTPUT_VERIFY_TASKS], "string");
  });
  test("nothing reached, nothing checked", () => {
    const outputs = changesOutputs(new Set(), new Set(), false);
    assert.equal(outputs[OUTPUT_RELEVANT], "false");
    assert.equal(outputs[OUTPUT_CODE], "false");
  });
});
