// The release pull request: every module due a release, released from one
// commit (docs/adr/0016-one-release-commit.md).
//
// Usage: GH_TOKEN=… GITHUB_REPOSITORY=… RUNNER_TEMP=… [MANUAL=true] [MODULE=all|<name>] node release-plan.ts
//
// planReleases finds, on the checked-out commit, each module the policy
// finds due — or, by hand, each one asked for — and its next version and
// notes from a semantic-release dry run, which must run on main, so the plan
// is made before any branch is cut. When limes is in the plan, each nested
// module that requires an older limes and whose files changed since its last
// release is raised to it and released with it: with its own notes, when it
// has commits that release, or as a patch whose notes are the requirement
// alone. One unchanged since is left as it is: its last release is the code
// CI has just built against this limes, so it needs none to work with it,
// and a consumer's build selects the newer limes anyway. A nested module in
// the plan that does not build on the limes it requires — built as a
// consumer builds it, its replace of limes dropped — uses what only the
// limes of this commit has: limes is released with it, whatever the policy
// says or the run asked for, and its requirement raised; with nothing of
// limes to release, the plan fails. When limes reaches
// v1.0.0, every
// nested module still on 0.x reaches its v1.0.0 with it, its own notes, if
// any, under that version: one stable line for the whole repository
// (docs/compatibility.md). Each planned release's notes are its changelog
// entry.
//
// proposeRelease writes the plan on BRANCH, cut from the checked-out
// commit — each raised requirement, the followers tidied, each entry first
// in its module's changelog — in one commit, and opens or updates its pull
// request. The commit is a chore, which releases nothing itself; tagging its
// merge is release-tag.ts's. A plan that cuts a major is opened, or made, a
// draft, which merge-green.ts leaves for the maintainer. Any other is opened,
// or made, ready for review: release-stale.ts makes the pull request a draft
// while main is past its plan, and this plan is the one that counts main.
// Unless main has moved again by the time it is proposed: it is fetched, and
// a plan already stale against it (lib/stale-plan.ts) stays a draft for the
// next run to make again. The draft is the plan's to set: one a person made
// a draft by hand is made ready by the next plan of no major.
//
// It acts through GH_TOKEN, AUTOMERGE_TOKEN in release.yaml: a branch pushed
// with the workflow's own token would start no CI. Without it, it warns and
// does nothing. semantic-release's dry runs read the same token.

import { existsSync, rmSync } from "node:fs";
import { join } from "node:path";

import { CHANGELOGS, addEntry, entryFrom, entryVersion, namingTags } from "./changelog.ts";
import { info, summarize, warning } from "./lib/actions.ts";
import { codeChanges, withCodeChanges } from "./lib/codes.ts";
import { contractChanges, withContractChanges } from "./lib/contract.ts";
import { defaultChanges, withDefaultChanges } from "./lib/defaults.ts";
import { optionalEnv, requireEnv } from "./lib/env.ts";
import { changedPaths, git } from "./lib/git.ts";
import { gitHubFor, type GitHub, type PullRequestText } from "./lib/github.ts";
import { runMain } from "./lib/main.ts";
import { pushAs } from "./lib/push.ts";
import { DRY_RUN_ARG, semanticRelease } from "./lib/semantic-release.ts";
import { FOLLOWERS, buildsOnRequired, compareVersions, raise, requiredLimes, tidyFollowers, type Build } from "./lib/go-modules.ts";
import { ROOT_MODULE, releaseCommits, releasedModules, selectModule, type Module, type ReleaseCommits } from "./lib/modules.ts";
import { STABLE_MAJOR, nextVersion, parseVersion } from "./lib/prerelease.ts";
import { notesFrom } from "./lib/releases.ts";
import { Level, isDue, lastStableTag, loadPolicy, pendingCommits, type Policy } from "./lib/release-policy.ts";
import { RELEASE_BRANCH, planBaseOf, short, staleLines, staleModules, type Staled } from "./lib/stale-plan.ts";
import { BASE_BRANCH } from "./merge-policy.ts";

// BRANCH is the branch the release pull request is proposed from.
export const BRANCH = RELEASE_BRANCH;
// REMOTE is where main is fetched from to judge a plan just made.
const REMOTE = "origin";
// RELEASE_SCOPE scopes the release commit and its pull request's title.
const RELEASE_SCOPE = "release";
// DEPENDENCIES_HEADING opens the section of an entry that names the limes a
// nested module now requires, as semantic-release's notes title it.
export const DEPENDENCIES_HEADING = "### Dependencies";
const GO_MOD = "go.mod";
const GO_SUM = "go.sum";

// Planned is one module's release in a plan.
export interface Planned {
  module: Module;
  // tag is the release's tag, its module's prefix first.
  tag: string;
  // entry is its changelog entry and its release's notes, heading first.
  entry: string;
  // raise: its requirement of limes is raised to the limes in the plan.
  raise: boolean;
  // major: it starts a major past the module's last release.
  major: boolean;
}

// Planner is what a plan is made from, the dry run injected so a test can
// stand in for semantic-release.
export interface Planner {
  root: string;
  repository: string;
  policy: Policy;
  commits: ReleaseCommits;
  // manual: asked for by hand, so the policy's thresholds do not apply.
  manual: boolean;
  // only names the one module asked for; undefined for every one.
  only: string | undefined;
  // today dates the notes a plan writes itself, YYYY-MM-DD, and is what the
  // policy counts a commit's wait to.
  today: string;
  // dryRun is the notes module's next release would have, heading first,
  // or undefined when no commit since its last release releases anything.
  dryRun(module: Module): Promise<string | undefined>;
  // buildsOnRequired is whether nested module builds as a consumer builds
  // its release, on the limes it requires (lib/go-modules.ts), injected so
  // a test need not fetch one.
  buildsOnRequired(module: Module): Promise<Build>;
}

// planReleases is every release the checked-out commit is due, in the
// module table's order.
export async function planReleases(p: Planner): Promise<Planned[]> {
  const names = releasedModules(p.root);
  if (p.only !== undefined && !names.includes(p.only)) {
    throw new Error(`no module ${p.only}; known: ${names.join(", ")}`);
  }
  const plan: Planned[] = [];
  for (const name of names.filter((n) => p.only === undefined || n === p.only)) {
    const module = selectModule(p.root, name);
    if (!p.manual) {
      const due = isDue(await pendingCommits(module, "HEAD", p.commits, p.root), p.policy, p.today);
      info(`${name}: ${due.reason}`);
      if (!due.due) {
        continue;
      }
    }
    const notes = await p.dryRun(module);
    if (notes === undefined) {
      info(`${name}: no commit since its last release releases anything`);
      continue;
    }
    plan.push(await planned(p, module, notes, false));
  }
  await pullInLimes(p, plan);
  const limes = plan.find((m) => m.module.name === ROOT_MODULE);
  if (limes !== undefined) {
    const last = await lastStableTag(limes.module, "HEAD", p.root);
    if (last !== undefined) {
      const changes = await codeChanges(p.root, last, "HEAD");
      info(`${ROOT_MODULE}: codes since ${last}: added ${changes.added.length}, removed ${changes.removed.length}, answered otherwise ${changes.changed.length}`);
      limes.entry = withCodeChanges(limes.entry, changes);
      const contract = await contractChanges(p.root, last, "HEAD");
      info(`${ROOT_MODULE}: changes to the compatibility policy since ${last}: ${contract.length}`);
      limes.entry = withContractChanges(limes.entry, contract);
    }
    if (limes.major) {
      await followToStable(p, plan, names);
    }
    await raiseNested(p, plan, names, limes.tag);
  }
  const order = (m: Planned) => names.indexOf(m.module.name);
  return plan.sort((a, b) => order(a) - order(b));
}

// pullInLimes adds limes to plan, when it is not in it, for a nested module
// of plan that does not build on the limes it requires: its code uses what
// only the limes of this commit has, so its release alone would not compile
// for a consumer. limes is released with it, whatever the policy says or the
// run asked for, and raiseNested raises the module's requirement to it. One
// whose limes has nothing to release fails the plan: no release of either
// can give it what it needs.
async function pullInLimes(p: Planner, plan: Planned[]): Promise<void> {
  if (plan.some((m) => m.module.name === ROOT_MODULE)) {
    return;
  }
  for (const m of plan) {
    const build = await p.buildsOnRequired(m.module);
    if (build.builds) {
      info(`${m.module.name}: builds on the limes it requires`);
      continue;
    }
    info(`${m.module.name}: does not build on the limes it requires, so limes is released with it: ${build.output}`);
    const limes = selectModule(p.root, ROOT_MODULE);
    const notes = await p.dryRun(limes);
    if (notes === undefined) {
      throw new Error(`${m.module.name} does not build on the limes it requires, and limes has no commit to release: ${build.output}`);
    }
    plan.push(await planned(p, limes, notes, false));
    return;
  }
}

// followToStable plans every nested module of names whose last release is
// below STABLE_MAJOR at STABLE_MAJOR.0.0, with the notes its own commits
// have, or none; one with no release yet is left to have its line seeded.
async function followToStable(p: Planner, plan: Planned[], names: readonly string[]): Promise<void> {
  for (const name of names.filter((n) => n !== ROOT_MODULE)) {
    const module = selectModule(p.root, name);
    const last = await lastStableTag(module, "HEAD", p.root);
    if (last === undefined || parseVersion(last, module.prefix).major >= STABLE_MAJOR) {
      continue;
    }
    const own = await p.dryRun(module);
    const notes = withHeading(heading(p, module, last, nextVersion(parseVersion(last, module.prefix), Level.Major)), own);
    const stable = await planned(p, module, notes, false);
    info(`${name}: follows limes to ${stable.tag}`);
    const at = plan.findIndex((m) => m.module.name === name);
    if (at < 0) {
      plan.push(stable);
    } else {
      plan[at] = stable;
    }
  }
}

// withHeading is notes under head in place of their own heading; head alone
// when there are none.
function withHeading(head: string, notes: string | undefined): string {
  if (notes === undefined) {
    return head;
  }
  const body = notes.trimStart().split("\n").slice(1).join("\n").trim();
  return body === "" ? head : `${head}\n${body}\n`;
}

// raiseNested adds to plan every nested module of names that requires a
// limes older than tag and changed since its last release, its requirement
// raised to it.
async function raiseNested(p: Planner, plan: Planned[], names: readonly string[], tag: string): Promise<void> {
  for (const name of names.filter((n) => n !== ROOT_MODULE)) {
    const module = selectModule(p.root, name);
    const required = await requiredLimesOf(p.root, module);
    if (required === undefined || compareVersions(required, tag) >= 0) {
      continue;
    }
    const line = `* require limes ${tag}`;
    const known = plan.find((m) => m.module.name === name);
    if (known !== undefined) {
      known.entry = withDependency(known.entry, line);
      known.raise = true;
      continue;
    }
    if (!(await changedSinceRelease(p, module))) {
      info(`${name}: requires limes ${required}, and nothing of it changed since its last release: not raised`);
      continue;
    }
    const notes = (await p.dryRun(module)) ?? (await patchNotes(p, module));
    const entry = await planned(p, module, notes, true);
    entry.entry = withDependency(entry.entry, line);
    plan.push(entry);
  }
}

// changedSinceRelease reports whether any file of module differs between
// its last release and the checked-out commit; true for a module with no
// release yet, or one the module table gives no scope.
async function changedSinceRelease(p: Planner, module: Module): Promise<boolean> {
  const last = await lastStableTag(module, "HEAD", p.root);
  const scope = module.table?.configFor(module.name)?.scope;
  if (last === undefined || scope === undefined) {
    return true;
  }
  return p.commits.touches(await changedPaths(last, "HEAD", p.root), scope);
}

// requiredLimesOf is the limes module requires, undefined when it requires
// none or has no go.mod in the checkout. A go.mod go cannot read fails the
// plan: read as requiring nothing, its module would be left behind.
async function requiredLimesOf(root: string, module: Module): Promise<string | undefined> {
  const dir = join(root, module.dir);
  if (!existsSync(join(dir, GO_MOD))) {
    info(`${module.name}: no ${GO_MOD} in the checkout`);
    return undefined;
  }
  return requiredLimes(dir);
}

// planned is module's release with notes, which name every default of it
// changed since its last release.
async function planned(p: Planner, module: Module, notes: string, raise: boolean): Promise<Planned> {
  let entry = entryFrom(notes, "", "");
  const version = entryVersion(entry);
  if (version === undefined) {
    throw new Error(`${module.name}: the dry run's notes name no version: ${JSON.stringify(notes.split("\n")[0])}`);
  }
  const tag = `${module.prefix}v${version}`;
  const last = await lastStableTag(module, "HEAD", p.root);
  const major = last !== undefined && parseVersion(last, module.prefix).major < parseVersion(tag, module.prefix).major;
  if (last !== undefined) {
    const changes = await defaultChanges(p.root, module.name, last, "HEAD");
    info(`${module.name}: defaults since ${last}: removed ${changes.removed.length}, changed ${changes.changed.length}`);
    entry = withDefaultChanges(entry, changes);
  }
  return { module, tag, entry, raise, major };
}

// patchNotes is the notes of a patch of module that holds nothing but its
// requirement of limes: a heading in semantic-release's form.
async function patchNotes(p: Planner, module: Module): Promise<string> {
  const last = await lastStableTag(module, "HEAD", p.root);
  if (last === undefined) {
    throw new Error(`${module.name} has no release to cut a patch of`);
  }
  return heading(p, module, last, nextVersion(parseVersion(last, module.prefix), Level.Patch));
}

// heading is the heading of module's release of version past last, in
// semantic-release's form.
function heading(p: Planner, module: Module, last: string, version: string): string {
  const compare = `https://github.com/${p.repository}/compare/${encodeURIComponent(last)}...${encodeURIComponent(`${module.prefix}v${version}`)}`;
  return `## [${version}](${compare}) (${p.today})\n`;
}

// withDependency is entry with line under its DEPENDENCIES_HEADING, the
// section added last when it has none.
export function withDependency(entry: string, line: string): string {
  const body = entry.trimEnd();
  const at = body.indexOf(`${DEPENDENCIES_HEADING}\n\n`);
  if (at < 0) {
    return `${body}\n\n${DEPENDENCIES_HEADING}\n\n${line}\n`;
  }
  const start = at + DEPENDENCIES_HEADING.length + 2;
  return `${body.slice(0, start)}${line}\n${body.slice(start)}\n`;
}

// releaseTitle is the subject of the release commit, and the title of its
// pull request, naming tags.
export function releaseTitle(tags: readonly string[]): string {
  return `chore(${RELEASE_SCOPE}): ${namingTags(tags)}`;
}

// writePlan writes plan in the checkout at root: each raised requirement,
// the followers tidied, each entry first in its changelog.
async function writePlan(root: string, plan: readonly Planned[]): Promise<void> {
  const limes = plan.find((m) => m.module.name === ROOT_MODULE);
  const raised = plan.filter((m) => m.raise);
  if (limes !== undefined && raised.length > 0) {
    for (const m of raised) {
      await raise(root, m.module.dir, limes.tag);
    }
    await tidyFollowers(root);
  }
  for (const m of plan) {
    addEntry(root, m.module, m.entry);
  }
}

// Proposer is what proposing a release needs beside its plan.
export interface Proposer extends Planner {
  github: GitHub;
  // push pushes branch to the remote, as the token's owner.
  push(branch: string): Promise<void>;
}

// Proposed is the release pull request a run opened or updated, whether it
// cuts a major, which waits for the maintainer's merge, and whether main
// moved past it while it was made, which leaves it a draft.
export interface Proposed {
  pullRequest: number;
  major: boolean;
  stale: boolean;
}

// proposeRelease commits the plan of the checked-out commit on BRANCH and
// opens or updates its pull request; undefined when nothing is due.
export async function proposeRelease(ctx: Proposer): Promise<Proposed | undefined> {
  const plan = await planReleases(ctx);
  if (plan.length === 0) {
    info("no module is due a release");
    return undefined;
  }
  await git(["switch", "--quiet", "--discard-changes", "-C", BRANCH], ctx.root);
  await writePlan(ctx.root, plan);
  const tags = plan.map((m) => m.tag);
  const title = releaseTitle(tags);
  const modFiles = [...plan.filter((m) => m.raise).map((m) => m.module.dir), ...FOLLOWERS].flatMap((dir) => [join(dir, GO_MOD), join(dir, GO_SUM)]);
  await git(["add", "--all", "--", CHANGELOGS, ...modFiles.filter((f) => existsSync(join(ctx.root, f)))], ctx.root);
  await git(["commit", "--quiet", "-m", title], ctx.root);
  await ctx.push(BRANCH);
  const major = plan.some((m) => m.major);
  const staled = await staleSincePlan(ctx);
  const stale = staled === undefined || staled.length > 0;
  // A major is opened, or made, a draft: merge-green.ts leaves it for the
  // maintainer to merge. So is a plan main has moved past already; any
  // other is made ready.
  const text = { title, body: releaseBody(plan, major), draft: major || stale };
  return { pullRequest: await openOrUpdate(ctx.github, text), major, stale };
}

// staleSincePlan is what stales the plan just committed on BRANCH against
// main as the remote holds it now; undefined when its base is not in main's
// history, which a plan cannot be judged against either.
async function staleSincePlan(ctx: Proposer): Promise<Staled[] | undefined> {
  await git(["fetch", "--quiet", REMOTE, BASE_BRANCH], ctx.root);
  const head = (await git(["rev-parse", "FETCH_HEAD"], ctx.root)).trim();
  const release = (await git(["rev-parse", "HEAD"], ctx.root)).trim();
  const based = await planBaseOf(release, head, ctx.root);
  if (based.base === undefined) {
    warning(`${based.unknown}: the release pull request is left a draft`);
    return undefined;
  }
  const staled = await staleModules({ root: ctx.root, release, base: based.base, head, commits: ctx.commits, policy: ctx.policy });
  if (staled.length === 0) {
    info(`${BASE_BRANCH} is at ${short(head)}; the plan, from ${short(based.base)}, is current`);
  } else {
    info(`${BASE_BRANCH} moved to ${short(head)} past the plan, from ${short(based.base)}; the release pull request is left a draft for the next plan:\n${staleLines(staled).join("\n")}`);
  }
  return staled;
}

// releaseBody is the release pull request's description of plan.
function releaseBody(plan: readonly Planned[], major: boolean): string {
  const tags = plan.map((m) => `- ${m.tag}${m.raise ? " (requires the limes above)" : ""}`).join("\n");
  const merge = major ? " It cuts a major." : "";
  return `Releases, once merged, every module below from the merge commit (docs/adr/0016-one-release-commit.md).${merge}\n\n${tags}`;
}

// openOrUpdate proposes text on BRANCH: the open pull request from it,
// updated, or a new one.
async function openOrUpdate(github: GitHub, text: PullRequestText): Promise<number> {
  const open = await github.sameRepoPullRequest(BRANCH, BASE_BRANCH);
  if (open !== undefined) {
    await github.editPullRequest(open, text);
    info(`updated #${open}: ${text.title}`);
    return open;
  }
  const number = await github.createPullRequest(BRANCH, BASE_BRANCH, text);
  info(`opened #${number}: ${text.title}`);
  return number;
}

// DRY_RUN_NOTES_PREFIX names the file a plan's dry run writes a module's
// notes to, apart from those a release writes.
const DRY_RUN_NOTES_PREFIX = "plan-notes-";

// dryRunNotes is the plan's dry run of a module through run, which writes
// the notes of module's next release to a file, or none: the notes, or
// undefined when it writes none.
export function dryRunNotes(run: (module: Module, notesFile: string) => Promise<void>, notesDir: string): Planner["dryRun"] {
  return async (module) => {
    const file = join(notesDir, `${DRY_RUN_NOTES_PREFIX}${module.name}.md`);
    rmSync(file, { force: true });
    await run(module, file);
    return existsSync(file) ? notesFrom(file) : undefined;
  };
}

// ISO_DATE_LENGTH is the length of YYYY-MM-DD at the start of an ISO time.
const ISO_DATE_LENGTH = 10;

// today is the date, UTC, as notes print it.
export function today(): string {
  return new Date().toISOString().slice(0, ISO_DATE_LENGTH);
}

// ALL_MODULES plans every module.
const ALL_MODULES = "all";

// draftNote is why a proposed release pull request is a draft, if it is.
function draftNote(p: Proposed): string {
  if (p.major) {
    return ", a draft: it cuts a major";
  }
  return p.stale ? ", a draft: main moved past its plan, which the next run makes again" : "";
}

async function main(): Promise<void> {
  const token = optionalEnv("GH_TOKEN");
  if (token === undefined) {
    warning("AUTOMERGE_TOKEN is not set; no release is proposed (see release.yaml)");
    return;
  }
  const repository = requireEnv("GITHUB_REPOSITORY");
  const root = (await git(["rev-parse", "--show-toplevel"])).trim();
  const module = optionalEnv("MODULE") ?? ALL_MODULES;
  const proposed = await proposeRelease({
    root,
    repository,
    policy: loadPolicy(root),
    commits: releaseCommits(),
    manual: optionalEnv("MANUAL") === "true",
    only: module === ALL_MODULES ? undefined : module,
    today: today(),
    dryRun: dryRunNotes(semanticRelease(root, token, [DRY_RUN_ARG]), requireEnv("RUNNER_TEMP")),
    buildsOnRequired: (m: Module) => buildsOnRequired(join(root, m.dir)),
    github: gitHubFor(token, repository),
    push: pushAs(token, repository, root),
  });
  summarize(`### Release proposed\n\n${proposed === undefined ? "Nothing is due." : `#${proposed.pullRequest}${draftNote(proposed)}.`}`);
}

if (import.meta.main) {
  await runMain(main);
}
