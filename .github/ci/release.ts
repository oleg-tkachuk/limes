// Cut a release candidate of a module, by hand: the version its next release
// would be, tagged -rc.N on main's head and published as a GitHub
// prerelease. After a release of limes, the next candidate of limes's next
// major (release-tag.ts, followWithCandidate).
//
// Usage: GITHUB_REPOSITORY=… RUNNER_TEMP=… CHANNEL=prerelease MANUAL=true [MODULE=all|<name>] [NEXT_MAJOR=true] node release.ts prepare <file>
//        GITHUB_REPOSITORY=… RUNNER_TEMP=… CHANNEL=prerelease FOLLOW_RELEASE=true node release.ts prepare <file>
//        GH_TOKEN=… GITHUB_REPOSITORY=… RELEASE_DEPLOY_KEY=… RUNNER_TEMP=… node release.ts publish <file>
//
// The two run in jobs of their own (release.yaml). prepare writes to file
// the candidates and their notes: it runs semantic-release and its
// packages, so its job holds no secret. publish tags and publishes them with
// the deploy key, and runs none of that tooling; it takes from
// the file nothing but candidates of the modules released here, on the commit
// checked out.
//
// A release is not cut here: release-plan.ts proposes it and release-tag.ts
// tags it (docs/adr/0016-one-release-commit.md). A candidate needs no commit,
// so it is still cut straight from main's head. For each module of
// .github/release/modules.cjs, in its order, a semantic-release dry run gives
// the notes of the release the candidate stands for; one that fails cuts no
// candidate at all. The tag is pushed with the deploy key, which alone may
// create a release tag, published as a prerelease and the Go proxy told of
// it. With NEXT_MAJOR it is a candidate of limes's next major, v1.0.0-rc.N,
// whose notes end with the 0.x releases it stands on
// (lib/candidate-releases.ts). One module's failure to publish leaves the
// others cut, and fails the run. Last, every recent tag an earlier run pushed
// and never published is published.

import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";

import { error, info, notice, setOutput, summarize, table } from "./lib/actions.ts";
import { withDeployKey } from "./lib/deploy-key.ts";
import { optionalEnv, requireEnv } from "./lib/env.ts";
import { git } from "./lib/git.ts";
import { gitHubFor, type GitHub } from "./lib/github.ts";
import { runMain } from "./lib/main.ts";
import { ROOT_MODULE, releaseCommits, releasedModules, selectModule, type Module, type ReleaseCommits } from "./lib/modules.ts";
import { candidateTag, previousCandidate, RC, releasesSince, sinceCandidate } from "./lib/prerelease.ts";
import { lastStableTag, pendingCommits } from "./lib/release-policy.ts";
import { notesFrom, publish, publishLeftBehind, warmGoProxy, type Fetch } from "./lib/releases.ts";
import { tagPusher } from "./lib/tag-push.ts";
import { candidateReleases } from "./lib/candidate-releases.ts";
import { semanticRelease } from "./lib/semantic-release.ts";

// Channel is what a run by hand asks for: a release, which release-plan.ts
// proposes, or release candidates, which this cuts.
export const Channel = { Release: "release", Prerelease: "prerelease" } as const;
export type Channel = (typeof Channel)[keyof typeof Channel];
// ALL_MODULES cuts a candidate of every module.
export const ALL_MODULES = "all";

// Command names what a step asks.
export const Command = { Prepare: "prepare", Publish: "publish" } as const;

// OUTPUT_ANY is the step output prepare sets: whether it wrote a candidate.
export const OUTPUT_ANY = "any";

// Preparation is everything preparing the candidates needs, its effects
// injected so a test can stand in for semantic-release.
export interface Preparation {
  repository: string;
  root: string;
  // candidateNotes writes to notesFile the notes module's next release
  // would have, from a dry run that tags nothing, and nothing when no
  // release is due.
  candidateNotes(module: Module, notesFile: string): Promise<void>;
  notesDir: string;
  // only names the one module to cut a candidate of; undefined for every one.
  only: string | undefined;
  // nextMajor: a candidate of limes's next major, v1.0.0-rc.N, rather than
  // of its next version by the pending commits. Between two such candidates
  // the API may still break: it is 0.x on main until the release that cuts
  // 1.0.
  nextMajor: boolean;
  commits: ReleaseCommits;
}

// Candidate is one candidate to cut: its module, its tag, its notes, and the
// candidate before it, if any, its list of pull requests starts from.
export interface Candidate {
  module: string;
  tag: string;
  notes: string;
  previous?: string;
}

// Candidates is what prepare hands publish: the candidates, and the commit
// they were read from.
export interface Candidates {
  commit: string;
  candidates: Candidate[];
}

// Publication is what cutting the candidates needs, its effects injected so
// a test can stand in for GitHub, the push and the Go proxy.
export interface Publication {
  github: GitHub;
  repository: string;
  root: string;
  fetchInfo: Fetch;
  // pushTag pushes a tag made in the checkout.
  pushTag(tag: string): Promise<void>;
}

// prepareModule is the module's next release candidate, or why it has none.
export async function prepareModule(r: Preparation, module: Module): Promise<Candidate | string> {
  if (r.nextMajor && module.name !== NEXT_MAJOR_MODULE) {
    return `a candidate of the next major is cut for ${NEXT_MAJOR_MODULE} alone`;
  }
  const last = await lastStableTag(module, "HEAD", r.root);
  if (last === undefined) {
    return "no release yet to cut a candidate after: the next release run starts its line";
  }
  const tag = await candidateTag(module, await pendingCommits(module, "HEAD", r.commits, r.root), r.root, r.nextMajor);
  if (tag === undefined) {
    return `no commit since ${last} cuts a release, so no candidate`;
  }
  // Read before the tag is made: the candidate's notes are those of the
  // release it stands for, from the last release on.
  const notesFile = join(r.notesDir, `release-notes-${module.name}-${RC}.md`);
  // A file from an earlier run would read as this dry run's notes.
  rmSync(notesFile, { force: true });
  await r.candidateNotes(module, notesFile);
  // No notes: semantic-release found nothing to release. For a candidate
  // of the next major that is the last release's code as it is, cut as the
  // 1.0 it stands for. For any other candidate the policy found one due and
  // the two disagree on what is pending: nothing is tagged rather than a
  // candidate published with no notes.
  let notes: string;
  if (existsSync(notesFile)) {
    notes = candidateNotesBody(notesFrom(notesFile));
  } else if (r.nextMajor) {
    notes = unchangedSince(last);
  } else {
    throw new Error(`semantic-release's dry run releases nothing, though ${tag} was due; no candidate tagged`);
  }
  const previous = await previousCandidate(tag, r.root);
  if (previous !== undefined) {
    notes = sinceCandidate(previous, await releasesSince(previous, module.prefix, r.root), r.repository) + notes;
  }
  // A candidate of the next major names, last, the 0.x releases it stands
  // on.
  if (r.nextMajor) {
    notes = `${notes}\n${await candidateReleases(r.root, "HEAD")}`;
  }
  return { module: module.name, tag, notes, ...(previous === undefined ? {} : { previous }) };
}

// prepareAll is the candidate of every module asked for that has one.
export async function prepareAll(r: Preparation): Promise<Candidates> {
  const candidates: Candidate[] = [];
  const notes: string[] = [];
  for (const module of modulesAsked(r)) {
    const prepared = await prepareModule(r, module);
    const note = typeof prepared === "string" ? prepared : `${prepared.tag} prepared`;
    info(`${module.name}: ${note}`);
    notes.push(`${module.name}: ${note}`);
    if (typeof prepared !== "string") {
      candidates.push(prepared);
    }
  }
  // A run that cuts nothing says so where it is seen: a green run with no
  // tag otherwise reads as a candidate that went missing.
  if (candidates.length === 0) {
    notice(`nothing pre-released: ${notes.join("; ")}`);
  }
  return { commit: await headOf(r.root), candidates };
}

// headOf is the commit checked out at root.
async function headOf(root: string): Promise<string> {
  return (await git(["rev-parse", "HEAD"], root)).trim();
}

// VERSION_HEADING is the heading semantic-release opens a release's notes
// with: the version, linked to a comparison with the last release.
const VERSION_HEADING = /^#{1,2} \[?[0-9]+\.[0-9]+\.[0-9]+[^\n]*\n+/;

// candidateNotesBody is a dry run's notes without their heading: it names
// the next version by the rules on main — 0.118.0 for a candidate of
// 1.0.0 — and links a comparison with a tag that does not exist yet. The
// candidate's own tag titles its release.
export function candidateNotesBody(notes: string): string {
  return notes.replace(VERSION_HEADING, "");
}

// unchangedSince is the notes of a candidate of the next major cut from the
// code of the release last, which nothing since changes enough to release.
export function unchangedSince(last: string): string {
  return `No change since ${last} cuts a release: this candidate is ${last}'s code, as the next major.\n`;
}

// NEXT_MAJOR_MODULE is the one module a candidate of the next major is cut
// for: the nested modules stay on 0.x until the plan that releases limes
// v1.0.0 takes each to its own v1.0.0 (release-plan.ts).
const NEXT_MAJOR_MODULE = ROOT_MODULE;

// modulesAsked are the modules r prepares candidates of: every one, or the
// one it names, refusing a module that is none.
function modulesAsked(r: Preparation): Module[] {
  const names = releasedModules(r.root);
  if (r.only !== undefined && !names.includes(r.only)) {
    throw new Error(`no module ${r.only}; known: ${names.join(", ")}`);
  }
  return names.filter((n) => r.only === undefined || n === r.only).map((name) => selectModule(r.root, name));
}

// CANDIDATE_VERSION is a candidate's tag after its module's prefix.
const CANDIDATE_VERSION = new RegExp(`^v[0-9]+\\.[0-9]+\\.[0-9]+-${RC}\\.[0-9]+$`);

// isCandidateTag reports whether tag is a release candidate's of the module
// whose tags start with prefix.
function isCandidateTag(tag: unknown, prefix: string): tag is string {
  return typeof tag === "string" && tag.startsWith(prefix) && CANDIDATE_VERSION.test(tag.slice(prefix.length));
}

// parseCandidates reads what prepare wrote, refusing anything but
// candidates of the modules released from the checkout at root, on the
// commit checked out there: the job that wrote it ran the packages this one
// keeps the key from.
export async function parseCandidates(text: string, root: string): Promise<Candidates> {
  const { commit, candidates } = JSON.parse(text) as Partial<Record<keyof Candidates, unknown>>;
  const head = await headOf(root);
  if (commit !== head) {
    throw new Error(`the candidates are of ${JSON.stringify(commit)}, not of ${head}, the commit checked out`);
  }
  if (!Array.isArray(candidates)) {
    throw new Error("the candidates are no list");
  }
  const names = releasedModules(root);
  return { commit: head, candidates: candidates.map((c) => parseCandidate(c as Partial<Record<keyof Candidate, unknown>>, root, names)) };
}

// parseCandidate is one candidate of parseCandidates.
function parseCandidate(c: Partial<Record<keyof Candidate, unknown>>, root: string, names: readonly string[]): Candidate {
  if (typeof c.module !== "string" || !names.includes(c.module)) {
    throw new Error(`a candidate of ${JSON.stringify(c.module)}, no module released here`);
  }
  const { prefix } = selectModule(root, c.module);
  if (!isCandidateTag(c.tag, prefix)) {
    throw new Error(`${JSON.stringify(c.tag)} is no release candidate of ${c.module}`);
  }
  if (typeof c.notes !== "string") {
    throw new Error(`${c.tag} has no notes`);
  }
  if (c.previous === undefined) {
    return { module: c.module, tag: c.tag, notes: c.notes };
  }
  if (!isCandidateTag(c.previous, prefix)) {
    throw new Error(`${JSON.stringify(c.previous)}, before ${c.tag}, is no release candidate of ${c.module}`);
  }
  return { module: c.module, tag: c.tag, notes: c.notes, previous: c.previous };
}

// SUMMARY_HEADER heads the run's summary table.
const SUMMARY_HEADER = ["Module", "Tag", "What happened"];

// publishAll tags and publishes every candidate, then publishes what earlier
// runs left behind, and reports whether each one's went through.
export async function publishAll(r: Publication, { candidates }: Candidates): Promise<boolean> {
  const rows: string[][] = [];
  let ok = true;
  for (const c of candidates) {
    try {
      await publishCandidate(r, c);
      rows.push([c.module, c.tag, "release candidate published"]);
    } catch (err) {
      const message = messageOf(err);
      error(`${c.module}: ${message}`);
      rows.push([c.module, "", `failed: ${message}`]);
      ok = false;
    }
  }
  for (const { module } of candidates) {
    try {
      await publishLeftBehind(r.github, selectModule(r.root, module).prefix, r.root);
    } catch (err) {
      error(`${module}: publishing what an earlier run left behind: ${messageOf(err)}`);
      ok = false;
    }
  }
  summarize(`### Release candidates\n\n${table(SUMMARY_HEADER, rows)}`);
  return ok;
}

// publishCandidate tags c on the commit checked out, and publishes it.
async function publishCandidate(r: Publication, c: Candidate): Promise<void> {
  await git(["tag", c.tag], r.root);
  await r.pushTag(c.tag);
  await publish(r.github, c.tag, selectModule(r.root, c.module).prefix, c.notes, false, r.root, true, c.previous);
  await warmGoProxy(c.tag, r.repository, r.fetchInfo);
  info(`${c.module}: ${c.tag} published`);
}

// messageOf is what err says.
function messageOf(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

async function main(): Promise<boolean> {
  const { command, file } = releaseArgs(process.argv.slice(2));
  const root = (await git(["rev-parse", "--show-toplevel"])).trim();
  return command === Command.Prepare ? prepare(root, file) : publishPrepared(root, file);
}

// releaseArgs reads the command and its file from args, refusing a command
// this script does not run.
export function releaseArgs(args: readonly string[]): { command: (typeof Command)[keyof typeof Command]; file: string } {
  const [command, file, ...rest] = args;
  if ((command !== Command.Prepare && command !== Command.Publish) || file === undefined || rest.length > 0) {
    throw new Error(`usage: release.ts ${Command.Prepare}|${Command.Publish} <file>`);
  }
  return { command, file };
}

// prepare writes the candidates to file.
async function prepare(root: string, file: string): Promise<boolean> {
  const prepared = await prepareAll({
    ...releaseOptions(optionalEnv),
    commits: releaseCommits(),
    repository: requireEnv("GITHUB_REPOSITORY"),
    root,
    candidateNotes: semanticRelease(root),
    notesDir: requireEnv("RUNNER_TEMP"),
  });
  writeFileSync(file, JSON.stringify(prepared));
  setOutput(OUTPUT_ANY, String(prepared.candidates.length > 0));
  return true;
}

// publishPrepared cuts the candidates of file.
async function publishPrepared(root: string, file: string): Promise<boolean> {
  const repository = requireEnv("GITHUB_REPOSITORY");
  const github = gitHubFor(requireEnv("GH_TOKEN"), repository);
  const candidates = await parseCandidates(readFileSync(file, "utf8"), root);
  return withDeployKey(repository, (push) =>
    publishAll({ github, repository, root, fetchInfo: (url) => fetch(url), pushTag: tagPusher(push, root) }, candidates),
  );
}

// ReleaseOptions are what a run asks: whether it cuts a candidate of the
// next major, and the one module it cuts, if not all.
export type ReleaseOptions = Pick<Preparation, "nextMajor" | "only">;

// releaseOptions reads a run's ReleaseOptions from env (CHANNEL, MANUAL,
// NEXT_MAJOR, MODULE, FOLLOW_RELEASE), refusing any channel but the
// prerelease one, and a candidate neither cut by hand nor following a
// release. One following a release is of limes's next major alone.
export function releaseOptions(env: (name: string) => string | undefined): ReleaseOptions {
  const channel = env("CHANNEL");
  if (channel !== Channel.Prerelease) {
    throw new Error(`CHANNEL ${channel ?? "unset"}: release.ts cuts candidates alone; a release goes through release-plan.ts and release-tag.ts`);
  }
  if (env("FOLLOW_RELEASE") === "true") {
    return { nextMajor: true, only: NEXT_MAJOR_MODULE };
  }
  if (env("MANUAL") !== "true") {
    throw new Error("a prerelease is cut by hand, or after a release of limes, only");
  }
  const module = env("MODULE") ?? ALL_MODULES;
  return { nextMajor: env("NEXT_MAJOR") === "true", only: module === ALL_MODULES ? undefined : module };
}

if (import.meta.main) {
  await runMain(main);
}
