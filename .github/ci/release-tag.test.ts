import assert from "node:assert/strict";
import { copyFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, test } from "node:test";

import { CHANGELOG, TITLE } from "./changelog.ts";
import { fakeData, fakeGitHub, type FakeData } from "./lib/fake-github.ts";
import { releaseCommits } from "./lib/modules.ts";
import type { Policy } from "./lib/release-policy.ts";
import { tempRepo, type TempRepo } from "./lib/temp-repo.ts";
import { followWithCandidate, tagReleases, type Tagger } from "./release-tag.ts";

const RELEASE = new URL("../release", import.meta.url).pathname;
const REPOSITORY = "example/limes";
const PGSTORE = "pgstore";
// IDENTITY signs the merge, which tempRepo's commit does not make.
const IDENTITY = ["-c", "user.name=test", "-c", "user.email=test@example.invalid"];
// NO_PAUSE: the Go proxy is asked once, with no wait.
const NO_PAUSE = 0;
// MERGE_MESSAGE is the release pull request's merge commit's subject.
const MERGE_MESSAGE = "Merge pull request #1 from example/release/next";
// EVERY_COMMIT_DUE makes a module due on its first pending commit;
// NEVER_DUE, on none.
const EVERY_COMMIT_DUE: Policy = { minorCommits: 1, patchCommits: 1, maxAgeDays: 1, immediateTypes: [] };
const NEVER_DUE: Policy = { minorCommits: 99, patchCommits: 99, maxAgeDays: 99, immediateTypes: [] };

// changelog is a changelog of entries, newest first.
function changelog(...entries: string[]): string {
  return `${TITLE}\n\nIntro.\n\n${entries.join("\n\n")}\n`;
}

describe("tagReleases", () => {
  let repo: TempRepo;
  let data: FakeData;
  let release: string;
  const proxied: string[] = [];

  // main with limes v0.1.0 and pgstore/v0.1.0 listed in their changelogs,
  // then a release pull request adding v0.2.0 and pgstore/v0.1.1 merged,
  // then a commit after it.
  beforeEach(async () => {
    repo = await tempRepo();
    mkdirSync(join(repo.dir, ".github/release"), { recursive: true });
    copyFileSync(join(RELEASE, "modules.cjs"), join(repo.dir, ".github/release/modules.cjs"));
    repo.write("go.mod", "module example.com/limes\n");
    repo.write(`${PGSTORE}/go.mod`, "module example.com/limes/pgstore\n");
    repo.write(CHANGELOG, changelog("## [0.1.0](a)"));
    repo.write(`${PGSTORE}/${CHANGELOG}`, changelog("## [0.1.0](b)"));
    await repo.commit("init");
    await repo.run("tag", "v0.1.0");
    await repo.run("tag", `${PGSTORE}/v0.1.0`);
    await repo.run("switch", "--quiet", "-c", "release/next");
    repo.write(CHANGELOG, changelog("## [0.2.0](c)\n\n* two", "## [0.1.0](a)"));
    repo.write(`${PGSTORE}/${CHANGELOG}`, changelog("## [0.1.1](d)\n\n* require limes v0.2.0", "## [0.1.0](b)"));
    await repo.commit("chore(release): v0.2.0, pgstore/v0.1.1");
    await repo.run("switch", "--quiet", "main");
    await repo.run(...IDENTITY, "merge", "--quiet", "--no-ff", "-m", MERGE_MESSAGE, "release/next");
    release = (await repo.run("rev-parse", "HEAD")).trim();
    repo.write("later.go", "package limes\n");
    await repo.commit("feat: later");
    data = fakeData();
    for (const tag of ["v0.1.0", `${PGSTORE}/v0.1.0`]) {
      data.tags.add(tag);
      data.released.add(tag);
    }
    proxied.length = 0;
  });
  afterEach(() => repo.cleanup());

  function tagger(policy: Policy = NEVER_DUE): Tagger {
    return {
      commits: releaseCommits(),
      policy,
      github: fakeGitHub(data),
      repository: REPOSITORY,
      root: repo.dir,
      pauseMs: NO_PAUSE,
      fetchInfo: async (url) => {
        proxied.push(url);
        return { ok: true, status: 200 };
      },
      pushTag: async (tag) => void data.tags.add(tag),
    };
  }

  const tagged = async (tag: string) => (await repo.run("rev-list", "-n", "1", tag)).trim();

  test("tags each module's new entry on the release's merge commit, and publishes the entry", async () => {
    assert.deepEqual(await tagReleases(tagger()), ["v0.2.0", `${PGSTORE}/v0.1.1`]);
    assert.equal(await tagged("v0.2.0"), release);
    assert.equal(await tagged(`${PGSTORE}/v0.1.1`), release);
    assert.deepEqual(
      data.published.map((r) => [r.tag, r.notes, r.latest, r.prerelease]),
      [
        ["v0.2.0", "## [0.2.0](c)\n\n* two", true, false],
        [`${PGSTORE}/v0.1.1`, "## [0.1.1](d)\n\n* require limes v0.2.0", false, false],
      ],
    );
    assert.equal(proxied.length, 2);
  });

  // mergedAfter merges the release pull request again, from main as it was
  // before its merge with each of changes committed first: path and subject.
  async function mergedAfter(...changes: [string, string][]): Promise<void> {
    await repo.run("reset", "--quiet", "--hard", `${release}^1`);
    for (const [path, subject] of changes) {
      repo.write(path, `${subject}\n`);
      await repo.commit(subject);
    }
    await repo.run(...IDENTITY, "merge", "--quiet", "--no-ff", "-m", MERGE_MESSAGE, "release/next");
  }

  const initialTags = ["v0.1.0", `${PGSTORE}/v0.1.0`];

  test("refuses a plan merged after a commit that releases a module of it, and tags nothing", async () => {
    await mergedAfter([`${PGSTORE}/break.go`, `fix(${PGSTORE})!: a break after the plan`]);
    await assert.rejects(tagReleases(tagger()), (err: Error) => {
      assert.match(err.message, /fix\(pgstore\)!: a break after the plan/);
      assert.match(err.message, /pgstore\/v0\.1\.1/);
      assert.match(err.message, /which the plan releases/);
      assert.match(err.message, /Revert the release pull request's merge/);
      return true;
    });
    assert.deepEqual([...data.tags], initialTags, "no tag is pushed");
    assert.equal((await repo.run("tag", "--list", "v0.2.0", `${PGSTORE}/v0.1.1`)).trim(), "", "no tag is made");
    assert.deepEqual(data.published, []);
  });

  test("refuses a plan merged after a commit that makes a module it leaves out due", async () => {
    await mergedAfter(["otelmetric/fix.go", "fix(otelmetric): a fix after the plan"]);
    await assert.rejects(tagReleases(tagger(EVERY_COMMIT_DUE)), /fix\(otelmetric\): a fix after the plan.*leaves out and it makes due/);
    assert.deepEqual([...data.tags], initialTags);
  });

  test("tags a plan merged after commits that release nothing, or leave a module out of it short of due", async () => {
    await mergedAfter(["README.md", "docs: a word"], ["tools/x.txt", "chore: a chore"], ["otelmetric/fix.go", "fix(otelmetric): a fix"]);
    assert.deepEqual(await tagReleases(tagger(NEVER_DUE)), ["v0.2.0", `${PGSTORE}/v0.1.1`]);
  });

  test("tags nothing once every entry is tagged", async () => {
    await tagReleases(tagger());
    data.published.length = 0;
    assert.deepEqual(await tagReleases(tagger()), []);
    assert.deepEqual(data.published, []);
  });

  test("starts the release line of a nested module no tag names yet, on the commit that added its go.mod", async () => {
    repo.write("biscuit/go.mod", "module example.com/limes/biscuit\n");
    const added = await repo.commit("feat(biscuit): a new module");
    await tagReleases(tagger());
    assert.ok(data.tags.has("biscuit/v0.1.0"), [...data.tags].join(", "));
    assert.equal(await tagged("biscuit/v0.1.0"), added);
  });

  test("refuses an entry no newer than the module's last release", async () => {
    await repo.run("tag", "v0.3.0", "HEAD~1");
    await assert.rejects(tagReleases(tagger()), /0\.2\.0 is not past v0\.3\.0/);
  });

  test("a release of limes is followed by a candidate while its next major's line is open", async () => {
    await repo.run("tag", "v1.0.0-rc.1", "HEAD~1");
    assert.equal(await followWithCandidate(await tagReleases(tagger()), repo.dir), true);
  });

  test("no candidate follows with no line of the next major, or once it is released", async () => {
    const tags = await tagReleases(tagger());
    assert.equal(await followWithCandidate(tags, repo.dir), false);
    await repo.run("tag", "v1.0.0-rc.1", "HEAD~1");
    await repo.run("tag", "v1.0.0", "HEAD");
    assert.equal(await followWithCandidate(tags, repo.dir), false);
  });

  test("no candidate follows a release of a nested module alone", async () => {
    await repo.run("tag", "v1.0.0-rc.1", "HEAD~1");
    assert.equal(await followWithCandidate([`${PGSTORE}/v0.1.1`], repo.dir), false);
    assert.equal(await followWithCandidate([], repo.dir), false);
  });
});
