// Which change does this CI run check, and which of the checks does it reach?
//
// A pull request names both ends of its diff (BASE, HEAD); a push names the
// branch's previous head (BEFORE) and its new one (AFTER). The step sets one
// output per group of checks (Group), true when the change reaches it, and
// `relevant`, false when every changed path is documentation, so the checks
// after it report as skipped; `verify-tasks` names what the Verify job runs.
//
// A path reaches the group whose directory holds it. One that decides what
// CI runs — a workflow, the setup action, a pinned tool, the root go.mod —
// reaches every group; the Taskfile and the lock of its library reach only
// the Verify job, whose gate runs their tasks. A path no group claims and
// that is not documentation reaches the root: it is that module's code, or
// something nobody has classified yet, and is checked by default, not skipped.
//
// A push that created the branch reports an all-zero BEFORE, a force-push can
// name a commit this clone does not have, and a run by hand names none at
// all. None of them is a diff, so each reaches everything.
//
// A push to main checks everything, whatever its diff reaches: its run is
// what a release is vouched for by (.github/ci/ci-run.ts) and what says
// whether main is green (main-health.ts), and a run that skipped a check
// would pass for code it never tested — the code commit under a
// documentation-only one, say, whose own run failed. The diff still decides
// `code`, whether the push changed anything but documentation, which is what
// a release is dispatched on.
//
// An edit of a pull request that leaves its title and base as they were —
// its description, or the event GitHub sends as a person merges it — changes
// nothing a check reads. When the run before it passed for the same head,
// title and base, nothing is checked again (repeatsPassedRun); otherwise
// everything the diff reaches is, so no edit turns a red pull request green.
//
// `floor` says whether the oldest supported Go is another than the
// toolchain every other job runs: when it is the same, the floor job would
// repeat them.

import { readFileSync } from "node:fs";

import { info, setOutput, summarize, table, warning } from "./lib/actions.ts";
import { optionalEnv, requireEnv } from "./lib/env.ts";
import { changedPaths, hasCommit } from "./lib/git.ts";
import { gitHubFor, type GitHub } from "./lib/github.ts";
import { matchesAny } from "./lib/glob.ts";
import { runMain } from "./lib/main.ts";
import { CI_WORKFLOW, COMPLETED, SUCCESS } from "./lib/runs.ts";
import { definesCi, isOwnRun } from "./merge-policy.ts";

// INERT are the paths that change nothing CI checks, as GitHub's path filters
// spell them. An EXCLUSION list, and the direction matters: a file type nobody
// has thought about yet is relevant by default. codeql.yaml's paths-ignore is
// this list and TASK_FILES; changes.test.ts fails when they disagree.
export const INERT: readonly string[] = [
  "**/*.md",
  "LICENSE",
  "NOTICE",
  ".gitignore",
  "**/*.png",
  "**/*.jpg",
  "**/*.jpeg",
  "**/*.svg",
  "**/*.gif",
];

// TASK_FILES are the Taskfile, Task's settings and the lock of the shared task
// library: they hold no code of a module, so the whole Verify gate checks
// them and no module's own jobs do. Only the names in use are listed: a
// Taskfile under another name Task reads reaches every group.
export const TASK_FILES: readonly string[] = ["Taskfile.yaml", ".taskrc.yml", ".task/**/*"];

// Group names a set of checks a change can reach, and the step output that
// says whether it does.
export const Group = {
  // Root is the limes module: its code, and anything unclassified.
  Root: "root",
  Pgstore: "pgstore",
  Redisreplay: "redisreplay",
  Otelmetric: "otelmetric",
  Exchange: "exchange",
  Biscuit: "biscuit",
  Examples: "examples",
  // Scripts is the TypeScript the workflows run and the release tooling.
  Scripts: "scripts",
  // Tasks is TASK_FILES. Of the jobs that build a module, Verify alone runs.
  Tasks: "tasks",
} as const;
export type Group = (typeof Group)[keyof typeof Group];

// GROUP_DIRS is the directory each group but the root and the tasks holds.
// Every nested module of .github/release/modules.cjs has a group:
// module-lists.test.ts.
export const GROUP_DIRS: Readonly<Record<Exclude<Group, typeof Group.Root | typeof Group.Tasks>, readonly string[]>> = {
  pgstore: ["pgstore/"],
  redisreplay: ["redisreplay/"],
  otelmetric: ["otelmetric/"],
  exchange: ["exchange/"],
  biscuit: ["biscuit/"],
  examples: ["examples/"],
  scripts: [".github/ci/", ".github/release/"],
};

// ALL_GROUPS is every group, for a change that reaches everything.
export const ALL_GROUPS: readonly Group[] = Object.values(Group);

// OUTPUT_RELEVANT is the output that says the change is more than
// documentation; OUTPUT_VERIFY_TASKS, the tasks the Verify job runs.
export const OUTPUT_RELEVANT = "relevant";
// OUTPUT_CODE says the diff itself reaches more than documentation, whatever
// the run checks; ci.yaml's dispatch-release reads it.
export const OUTPUT_CODE = "code";
// OUTPUT_CHANGELOGS says the diff changes a module's changelog, which is how a
// release pull request's merge looks, whatever else it reaches: the release
// it planned is tagged once dispatch-release, which reads it, dispatches the
// release (docs/adr/0016-one-release-commit.md).
export const OUTPUT_CHANGELOGS = "changelogs";
// CHANGELOGS are every module's changelog, as a path filter spells them.
const CHANGELOGS = "**/CHANGELOG.md";
// PUSH_EVENT is the event of a run on main after a merge or a push.
export const PUSH_EVENT = "push";
export const OUTPUT_VERIFY_TASKS = "verify-tasks";
// OUTPUT_FLOOR says whether the floor job tests a Go no other job does.
export const OUTPUT_FLOOR = "floor";
// VERIFY_GATE is the whole gate but golangci-lint, which CI runs as a job of
// its own; SCRIPTS_TASKS, its part over the scripts.
export const VERIFY_GATE = "verify:gate";
export const SCRIPTS_TASKS = "verify:ci verify:release-rules";

// ZERO_SHA is the BEFORE of a push that created its branch.
const ZERO_SHA = "0".repeat(40);

// Range is the two commits a diff runs between.
export interface Range {
  from: string;
  to: string;
}

// DiffEnv is what the event says about the change.
export interface DiffEnv {
  base?: string | undefined;
  head?: string | undefined;
  before?: string | undefined;
  after?: string | undefined;
}

// reachesCode reports whether any of paths is outside INERT.
export function reachesCode(paths: readonly string[]): boolean {
  return paths.some((path) => !matchesAny(path, INERT));
}

// READ_BY_TESTS are the inert-looking paths a test reads, with the groups
// whose checks run those tests: the README's five-minute walkthrough runs as
// examples/internal/readme's test, docs/errors.md is held to the codes
// by the root's tests (the meter's among them) and the exchange's, and
// docs/defaults.md to every module's Config fields by the root's, which the
// Verify gate runs for a change to any module.
// changes.test.ts fails when a test reads a path of INERT that is not listed
// here.
export const READ_BY_TESTS: Readonly<Record<string, readonly Group[]>> = {
  "README.md": [Group.Examples],
  "docs/errors.md": [Group.Root, Group.Exchange],
  "docs/errors.json": [Group.Exchange],
  "docs/defaults.md": [Group.Root],
};

// GENERATED_DOCS is the directory of documentation a root test generates and
// holds to the doc comments of every module (internal/apidoc): a file of it
// edited by hand must reach that test, so it reaches the root.
export const GENERATED_DOCS = "docs/api/";

// groupsOf is the groups one path reaches.
export function groupsOf(path: string): readonly Group[] {
  const readBy = READ_BY_TESTS[path];
  if (readBy !== undefined) {
    return readBy;
  }
  if (path.startsWith(GENERATED_DOCS)) {
    return [Group.Root];
  }
  if (matchesAny(path, INERT)) {
    return [];
  }
  if (matchesAny(path, TASK_FILES)) {
    return [Group.Tasks];
  }
  for (const [group, dirs] of Object.entries(GROUP_DIRS)) {
    if (dirs.some((d) => path.startsWith(d))) {
      return [group as Group];
    }
  }
  return definesCi(path) ? ALL_GROUPS : [Group.Root];
}

// reachedGroups is every group a change of paths reaches.
export function reachedGroups(paths: readonly string[]): Set<Group> {
  return new Set(paths.flatMap(groupsOf));
}

// verifyTasks is what the Verify job runs for groups: the scripts' part
// alone when nothing else is reached, else the whole gate.
export function verifyTasks(groups: ReadonlySet<Group>): string {
  return groups.size === 1 && groups.has(Group.Scripts) ? SCRIPTS_TASKS : VERIFY_GATE;
}

// candidateRange is the diff the event names: a pull request's ends win over a
// push's. Undefined when it names no two ends.
export function candidateRange(env: DiffEnv): Range | undefined {
  const [from, to] = env.base !== undefined ? [env.base, env.head] : [env.before, env.after];
  if (from === undefined || to === undefined || from === ZERO_SHA) {
    return undefined;
  }
  return { from, to };
}

// diffPaths is every path of the diff the event names, or undefined when
// there is no diff this clone can take.
async function diffPaths(env: DiffEnv, cwd?: string): Promise<string[] | undefined> {
  const range = candidateRange(env);
  if (range === undefined || !(await hasCommit(range.from, cwd))) {
    info(`no usable base (${range?.from ?? env.before ?? "none"}) — running everything`);
    return undefined;
  }
  const paths = await changedPaths(range.from, range.to, cwd);
  info(paths.join("\n"));
  return paths;
}

// Classified is what a change reaches: its groups, and whether it changes a
// changelog.
export interface Classified {
  groups: Set<Group>;
  changelogs: boolean;
}

// classify is what the change reaches: of every path of the diff the event
// names, or everything when there is no diff this clone can take.
export async function classify(env: DiffEnv, cwd?: string): Promise<Classified> {
  const paths = await diffPaths(env, cwd);
  if (paths === undefined) {
    return { groups: new Set(ALL_GROUPS), changelogs: true };
  }
  return { groups: reachedGroups(paths), changelogs: paths.some((p) => matchesAny(p, [CHANGELOGS])) };
}

// checkedGroups is the groups a run of event checks, given those its diff
// reaches: every one for a push, the reached ones otherwise.
export function checkedGroups(event: string | undefined, reached: ReadonlySet<Group>): Set<Group> {
  return event === PUSH_EVENT ? new Set(ALL_GROUPS) : new Set(reached);
}

// Edit is a run started by an edit of a pull request that changed neither its
// title nor its base.
export interface Edit {
  runId: number;
  number: number;
  headSha: string;
  title: string;
}

// repeatsPassedRun reports whether the newest run of CI for the edited pull
// request before this one passed at the same head and under the same title,
// into main. That run may itself have repeated one before it: each stands on
// one that checked everything the diff reaches. One still going, failed or
// cancelled stands for nothing, and neither does an answer GitHub does not
// give.
export async function repeatsPassedRun(github: GitHub, edit: Edit): Promise<boolean> {
  try {
    const runs = await github.pullRequestRuns(CI_WORKFLOW, edit.headSha);
    const at = runs.findIndex((r) => r.id === edit.runId);
    const before = at < 0 ? undefined : runs.slice(at + 1).find((r) => isOwnRun(r, edit.number));
    return before !== undefined && before.status === COMPLETED && before.conclusion === SUCCESS && before.title === edit.title;
  } catch (err) {
    warning(`the run before this edit could not be read, so everything is checked: ${err instanceof Error ? err.message : String(err)}`);
    return false;
  }
}

// TOOLCHAIN is go.mod's toolchain line.
const TOOLCHAIN = /^toolchain go(\S+)$/m;

// floorDiffers reports whether floor, the oldest Go CI tests on, is another
// than the toolchain of goMod, the root's go.mod, which every other job runs.
export function floorDiffers(floor: string | undefined, goMod: string): boolean {
  return floor === undefined || TOOLCHAIN.exec(goMod)?.[1] !== floor;
}

// SUMMARY_HEADER heads the summary table; YES and NO fill its cells.
const SUMMARY_HEADER = ["Group", "Reached by the diff", "Checked"];
const YES = "yes";
const NO = "no";

// changesSummary is the run's summary page section: why the run checks what
// it does, and for each group whether the diff reaches it and whether it is
// checked, so a skipped job says why on the page.
export function changesSummary(event: string | undefined, reached: ReadonlySet<Group>, checked: ReadonlySet<Group>): string {
  let why = "The groups the diff reaches are checked; the jobs of the others report as skipped.";
  if (event === PUSH_EVENT) {
    why = "A push to main checks every group, whatever its diff reaches.";
  } else if (checked.size === 0) {
    why = "Documentation only: every check reports as skipped.";
  }
  const rows = ALL_GROUPS.map((g) => [g, reached.has(g) ? YES : NO, checked.has(g) ? YES : NO]);
  return `### Changed paths\n\n${why}\n\n${table(SUMMARY_HEADER, rows)}`;
}

// REPEATED is the note, and the summary, of a run that checks nothing again.
const REPEATED = "Only the description was edited since the last run passed at this commit: nothing is checked again.";

// repeated reports whether this run is such an edit's, from the step's
// environment.
async function repeated(): Promise<boolean> {
  if (optionalEnv("EDITED") !== "true") {
    return false;
  }
  return repeatsPassedRun(gitHubFor(requireEnv("GH_TOKEN"), requireEnv("GITHUB_REPOSITORY")), {
    runId: Number(requireEnv("GITHUB_RUN_ID")),
    number: Number(requireEnv("PR_NUMBER")),
    headSha: requireEnv("HEAD"),
    title: requireEnv("PR_TITLE"),
  });
}

async function main(): Promise<void> {
  setOutput(OUTPUT_FLOOR, String(floorDiffers(optionalEnv("GO_FLOOR_VERSION"), readFileSync("go.mod", "utf8"))));
  if (await repeated()) {
    info(REPEATED);
    Object.entries(changesOutputs(new Set(), new Set(), false)).forEach(([name, value]) => setOutput(name, value));
    summarize(`### Changed paths\n\n${REPEATED}`);
    return;
  }
  const { groups: reached, changelogs } = await classify({
    base: optionalEnv("BASE"),
    head: optionalEnv("HEAD"),
    before: optionalEnv("BEFORE"),
    after: optionalEnv("AFTER"),
  });
  const event = optionalEnv("EVENT");
  const groups = checkedGroups(event, reached);
  changesNotes(event, groups).forEach((note) => info(note));
  Object.entries(changesOutputs(reached, groups, changelogs)).forEach(([name, value]) => setOutput(name, value));
  summarize(changesSummary(event, reached, groups));
}

// changesNotes are what the log says of the groups an event checks: a push
// to main checks everything, whatever its diff reaches; documentation alone
// reaches none, and the checks report as skipped.
export function changesNotes(event: string | undefined, groups: ReadonlySet<Group>): string[] {
  const notes = event === PUSH_EVENT ? ["a push to main checks everything, whatever its diff reaches"] : [];
  notes.push(groups.size === 0 ? "documentation only — the checks below will report as skipped" : `reaches: ${[...groups].join(", ")}`);
  return notes;
}

// changesOutputs are the step's outputs: whether anything is checked,
// whether code is reached, whether a changelog changed, each group checked,
// and the verify tasks.
export function changesOutputs(reached: ReadonlySet<Group>, groups: ReadonlySet<Group>, changelogs: boolean): Record<string, string> {
  const outputs: Record<string, string> = {
    [OUTPUT_RELEVANT]: String(groups.size > 0),
    [OUTPUT_CODE]: String(reached.size > 0),
    [OUTPUT_CHANGELOGS]: String(changelogs),
  };
  for (const group of ALL_GROUPS) {
    outputs[group] = String(groups.has(group));
  }
  outputs[OUTPUT_VERIFY_TASKS] = verifyTasks(groups);
  return outputs;
}

if (import.meta.main) {
  await runMain(main);
}
