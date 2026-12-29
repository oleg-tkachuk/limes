import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { after, beforeEach, describe, test } from "node:test";

import { parse } from "yaml";

import { fakeData, fakeGitHub, type FakeData } from "./lib/fake-github.ts";
import type { PublishedRelease } from "./lib/github.ts";
import { tempRepo, type TempRepo } from "./lib/temp-repo.ts";
import { BRANCH, MIN_AGE_DAYS, minAgeFor, newestDue, pinnedTag, proposeUpdate, withoutTokens } from "./tasklib-update.ts";

const ROOT = join(import.meta.dirname, "..", "..");
const NOW = new Date("2026-12-28T04:23:00Z");
const LOCK = ".task/remote/lib.yaml";

// taskfile pins the library to tag, as Taskfile.yaml does.
const taskfile = (tag: string): string => `vars:\n  TASKLIB: 'https://github.com/oleg-tkachuk/taskfiles.git//%s?ref=${tag}'\n`;

// released is tag published days before NOW.
const released = (tag: string, days: number, prerelease = false): PublishedRelease => ({
  tag,
  prerelease,
  publishedAt: new Date(NOW.getTime() - days * 24 * 60 * 60 * 1000),
});

describe("pinnedTag", () => {
  test("reads this repository's pin", () => assert.match(pinnedTag(readFileSync(join(ROOT, "Taskfile.yaml"), "utf8")), /^v\d+\.\d+\.\d+$/));
  for (const text of ["vars: {}\n", taskfile("main"), taskfile("v1.2.3-rc.1")]) {
    test(`refuses ${JSON.stringify(text)}`, () => assert.throws(() => pinnedTag(text), /pins no release/));
  }
});

describe("newestDue", () => {
  test("the newest by version, not by date", () => assert.equal(newestDue([released("v9.0.1", 4), released("v10.0.0", 30)], NOW, MIN_AGE_DAYS), "v10.0.0"));
  test("one too young waits, and the one before it is due", () => {
    assert.equal(newestDue([released("v2.0.0", MIN_AGE_DAYS - 0.1), released("v1.9.0", MIN_AGE_DAYS)], NOW, MIN_AGE_DAYS), "v1.9.0");
  });
  test("no prerelease, and no tag of another form", () => {
    assert.equal(newestDue([released("v3.0.0-rc.1", 9), released("v3.0.0", 9, true), released("nightly", 9)], NOW, MIN_AGE_DAYS), undefined);
  });
});

test("only a run by hand does not wait", () => {
  assert.equal(minAgeFor("workflow_dispatch"), 0);
  assert.equal(minAgeFor("schedule"), MIN_AGE_DAYS);
  const { on, jobs } = parse(readFileSync(join(ROOT, ".github/workflows/tasklib.yaml"), "utf8")) as { on: object; jobs: { update: { steps: { env?: Record<string, string> }[] } } };
  assert.deepEqual(Object.keys(on), ["schedule", "workflow_dispatch"]);
  assert.equal(jobs.update.steps.at(-1)?.env?.EVENT, "${{ github.event_name }}");
});

test("the bump's environment holds no token", () => {
  assert.deepEqual(withoutTokens({ PATH: "/bin", GH_TOKEN: "a", GITHUB_TOKEN: "b" }), { PATH: "/bin" });
});

describe("proposeUpdate", () => {
  let repo: TempRepo;
  let data: FakeData;
  let library: FakeData;
  let bumped: string[];
  let pushed: string[];
  const repos: TempRepo[] = [];

  beforeEach(async () => {
    repo = await tempRepo();
    repos.push(repo);
    await repo.run("config", "user.name", "test");
    await repo.run("config", "user.email", "test@example.invalid");
    repo.write("Taskfile.yaml", taskfile("v1.0.0"));
    repo.write(LOCK, "v1.0.0\n");
    await repo.commit("feat: start");
    data = fakeData();
    library = fakeData();
    library.listed = [released("v1.1.0", 5), released("v1.0.0", 50)];
    bumped = [];
    pushed = [];
  });
  after(() => repos.forEach((r) => r.cleanup()));

  const propose = (minAgeDays = MIN_AGE_DAYS) =>
    proposeUpdate({
      root: repo.dir,
      now: NOW,
      minAgeDays,
      github: fakeGitHub(data),
      library: fakeGitHub(library),
      bump: async (tag) => {
        bumped.push(tag);
        repo.write("Taskfile.yaml", taskfile(tag));
        repo.write(LOCK, `${tag}\n`);
      },
      push: async (branch) => {
        pushed.push(branch);
      },
    });

  test("moves the pin and the lock in one commit and opens the pull request", async () => {
    repo.write("stray.txt", "not the library's");
    const number = await propose();
    assert.deepEqual(pushed, [BRANCH]);
    assert.equal((await repo.run("show", "--name-only", "--format=%s", "HEAD")).trim(), `build(tasks): bump taskfiles v1.0.0 → v1.1.0\n\n${LOCK}\nTaskfile.yaml`);
    assert.equal((await repo.run("rev-list", "--count", "main..HEAD")).trim(), "1");
    assert.equal(data.createdPulls.length, 1);
    assert.equal(data.createdPulls[0]?.head, BRANCH);
    assert.equal(data.pullsFrom.get(BRANCH), number);
  });

  test("does nothing when the pin is the newest due", async () => {
    library.listed = [released("v1.1.0", 1), released("v1.0.0", 50)];
    assert.equal(await propose(), undefined);
    assert.deepEqual([bumped, pushed, data.createdPulls], [[], [], []]);
  });

  test("proposes a release published today when it need not wait", async () => {
    library.listed = [released("v1.2.0", 0), released("v1.1.0", 5)];
    await propose(0);
    assert.deepEqual(bumped, ["v1.2.0"]);
  });

  test("leaves a pull request that proposes a newer release alone", async () => {
    data.pullsFrom.set(BRANCH, 7);
    data.contents[`${BRANCH}:Taskfile.yaml`] = taskfile("v1.2.0");
    assert.equal(await propose(), 7);
    assert.deepEqual([bumped, pushed, data.editedPulls], [[], [], []]);
  });

  test("leaves a pull request that proposes it already alone", async () => {
    data.pullsFrom.set(BRANCH, 7);
    data.contents[`${BRANCH}:Taskfile.yaml`] = taskfile("v1.1.0");
    assert.equal(await propose(), 7);
    assert.deepEqual([bumped, pushed, data.editedPulls], [[], [], []]);
  });

  test("moves an open pull request to a newer release", async () => {
    data.pullsFrom.set(BRANCH, 7);
    data.contents[`${BRANCH}:Taskfile.yaml`] = taskfile("v1.0.5");
    assert.equal(await propose(), 7);
    assert.deepEqual([bumped, pushed], [["v1.1.0"], [BRANCH]]);
    assert.equal(data.editedPulls[0]?.text.title, "build(tasks): bump taskfiles v1.0.0 → v1.1.0");
    assert.equal(data.createdPulls.length, 0);
  });
});

// Renovate finds the pin of Task by these two lines, in each workflow that
// installs it.
test("every workflow that pins Task pins the same one, as Renovate reads it", () => {
  const workflow = (name: string) => readFileSync(join(ROOT, ".github/workflows", name), "utf8");
  const env = (name: string) => {
    const { TASK_VERSION, TASK_SHA256 } = (parse(workflow(name)) as { env: Record<string, string> }).env;
    return { TASK_VERSION, TASK_SHA256 };
  };
  assert.deepEqual(env("tasklib.yaml"), env("ci.yaml"));
  const { customManagers } = JSON.parse(readFileSync(join(ROOT, "renovate.json"), "utf8")) as { customManagers: { depNameTemplate?: string; matchStrings: string[] }[] };
  const pattern = customManagers.find((m) => m.depNameTemplate === "go-task/task")?.matchStrings[0];
  assert.ok(pattern, "renovate.json has no manager for Task");
  for (const name of ["ci.yaml", "tasklib.yaml"]) {
    const groups: Record<string, string> | undefined = new RegExp(pattern).exec(workflow(name))?.groups;
    assert.deepEqual({ TASK_VERSION: groups?.currentValue, TASK_SHA256: groups?.currentDigest }, env(name), name);
  }
});
