// The pull request that moves the shared task library: its pin and its lock
// in one commit.
//
// Usage: EVENT=<event name> GH_TOKEN=… GITHUB_REPOSITORY=… node tasklib-update.ts
//
// The pin is a tag in Taskfile.yaml; the lock is what that tag held,
// committed under .task/remote. Renovate can move the first and runs no
// command that would write the second, so its pull request loaded nothing and
// failed every job that runs a task. This runs the library's own
// `task tasklib:bump` instead, which moves both.
//
// It proposes the newest stable release that is MIN_AGE_DAYS old, the wait
// renovate.json gives every other dependency. Run by hand it does not wait:
// a person has decided. A release proposed already is left alone, and so is
// a newer one, with whatever a person pushed to its branch. merge-green.ts leaves
// the pull request to a person: it changes what CI runs.
//
// It acts through GH_TOKEN, the app's token in tasklib.yaml: a branch pushed
// with the workflow's own token would start no CI. Without it, it warns and
// does nothing. The bump runs without the token: it fetches a library release
// nobody here has read yet.

import { readFileSync } from "node:fs";
import { join } from "node:path";

import { info, summarize, warning } from "./lib/actions.ts";
import { optionalEnv, requireEnv } from "./lib/env.ts";
import { git } from "./lib/git.ts";
import { gitHubFor, type GitHub, type PublishedRelease } from "./lib/github.ts";
import { compareVersions } from "./lib/go-modules.ts";
import { runMain } from "./lib/main.ts";
import { pushAs } from "./lib/push.ts";
import { runInherited } from "./lib/spawn.ts";
import { BASE_BRANCH } from "./merge-policy.ts";

// LIBRARY is the task library's repository.
export const LIBRARY = "oleg-tkachuk/taskfiles";
// BRANCH is the branch the update is proposed from.
export const BRANCH = "build/taskfiles";
// TASKFILE holds the pin; LOCK_DIR, what it fetched.
const TASKFILE = "Taskfile.yaml";
const LOCK_DIR = ".task/remote";
// MIN_AGE_DAYS is how old a release is before it is proposed: a compromised
// or broken one is usually pulled sooner.
export const MIN_AGE_DAYS = 3;
const DAY_MS = 24 * 60 * 60 * 1000;
// STABLE_TAG is a release's tag, and no prerelease's.
const STABLE_TAG = /^v\d+\.\d+\.\d+$/;
// PIN is the library's pin in a Taskfile.
const PIN = /taskfiles\.git\/\/[^?\s'"]*\?ref=(v\d+\.\d+\.\d+)(?=['"\s]|$)/m;
// BUMP_TIMEOUT_MS bounds the bump, which clones the library.
const BUMP_TIMEOUT_MS = 5 * 60 * 1000;
// TOKEN_VARIABLES are what the bump's environment goes without.
const TOKEN_VARIABLES: readonly string[] = ["GH_TOKEN", "GITHUB_TOKEN"];

// pinnedTag is the tag a Taskfile pins the library to.
export function pinnedTag(taskfile: string): string {
  const tag = PIN.exec(taskfile)?.[1];
  if (tag === undefined) {
    throw new Error(`${TASKFILE} pins no release of ${LIBRARY}`);
  }
  return tag;
}

// minAgeFor is how many days old a release must be in a run event started.
export function minAgeFor(event: string): number {
  return event === "workflow_dispatch" ? 0 : MIN_AGE_DAYS;
}

// newestDue is the newest stable release at least minAgeDays old at now, if
// any.
export function newestDue(releases: readonly PublishedRelease[], now: Date, minAgeDays: number): string | undefined {
  return releases
    .filter((r) => !r.prerelease && STABLE_TAG.test(r.tag) && now.getTime() - r.publishedAt.getTime() >= minAgeDays * DAY_MS)
    .map((r) => r.tag)
    .sort(compareVersions)
    .at(-1);
}

// withoutTokens is env with no token in it.
export function withoutTokens(env: NodeJS.ProcessEnv): NodeJS.ProcessEnv {
  return Object.fromEntries(Object.entries(env).filter(([name]) => !TOKEN_VARIABLES.includes(name)));
}

// Updater is what proposing an update needs, GitHub and the commands
// injected so a test can stand in for them.
export interface Updater {
  root: string;
  now: Date;
  // minAgeDays is how old a release must be to be proposed.
  minAgeDays: number;
  github: GitHub;
  // library is the task library's repository.
  library: GitHub;
  // bump moves the pin and the lock in the checkout to tag.
  bump(tag: string): Promise<void>;
  // push pushes branch to the remote, as the token's owner.
  push(branch: string): Promise<void>;
}

// proposeUpdate commits the library's newest due release on BRANCH and opens
// or updates its pull request, whose number it is; undefined when there is
// nothing to propose.
export async function proposeUpdate(u: Updater): Promise<number | undefined> {
  const current = pinnedTag(readFileSync(join(u.root, TASKFILE), "utf8"));
  const due = newestDue(await u.library.releases(), u.now, u.minAgeDays);
  if (due === undefined || compareVersions(due, current) <= 0) {
    info(`${LIBRARY} is pinned to ${current}; no newer release${u.minAgeDays > 0 ? ` is ${u.minAgeDays} days old` : ""}`);
    return undefined;
  }
  const open = await u.github.sameRepoPullRequest(BRANCH, BASE_BRANCH);
  if (open !== undefined) {
    const proposed = await u.github.fileAt(TASKFILE, BRANCH);
    const tag = proposed === undefined ? undefined : pinnedTag(proposed);
    if (tag !== undefined && compareVersions(tag, due) >= 0) {
      info(`#${open} proposes ${tag} already`);
      return open;
    }
  }
  await git(["switch", "--quiet", "-C", BRANCH], u.root);
  await u.bump(due);
  const title = `build(tasks): bump taskfiles ${current} → ${due}`;
  await git(["add", "--all", "--", TASKFILE, LOCK_DIR], u.root);
  await git(["commit", "--quiet", "-m", title], u.root);
  await u.push(BRANCH);
  const text = {
    title,
    body: `Moves the shared task library's pin and its lock under \`${LOCK_DIR}\` together, with \`task tasklib:bump\` (.github/ci/tasklib-update.ts).\n\nhttps://github.com/${LIBRARY}/compare/${current}...${due}`,
  };
  if (open !== undefined) {
    await u.github.editPullRequest(open, text);
    info(`updated #${open}: ${title}`);
    return open;
  }
  const number = await u.github.createPullRequest(BRANCH, BASE_BRANCH, text);
  info(`opened #${number}: ${title}`);
  return number;
}

async function main(): Promise<void> {
  const token = optionalEnv("GH_TOKEN");
  if (token === undefined) {
    warning("neither the GitHub App nor AUTOMERGE_TOKEN is set up; no update of the task library is proposed (see tasklib.yaml)");
    return;
  }
  const repository = requireEnv("GITHUB_REPOSITORY");
  const root = (await git(["rev-parse", "--show-toplevel"])).trim();
  const number = await proposeUpdate({
    root,
    now: new Date(),
    minAgeDays: minAgeFor(requireEnv("EVENT")),
    github: gitHubFor(token, repository),
    library: gitHubFor(token, LIBRARY),
    bump: (tag) => runInherited("task", ["tasklib:bump", `TASKLIB_VERSION=${tag}`], { cwd: root, env: withoutTokens(process.env), timeoutMs: BUMP_TIMEOUT_MS }),
    push: pushAs(token, repository, root),
  });
  summarize(`### Task library\n\n${number === undefined ? "Nothing to propose." : `Proposed in #${number}.`}`);
}

if (import.meta.main) {
  await runMain(main);
}
