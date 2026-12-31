// Say when a workflow that runs on a schedule fails, and when it passes again.
//
// Usage: ISSUES_TOKEN=… GITHUB_REPOSITORY=… WORKFLOW=… NEEDS=<json> HEAD_SHA=… RUN_URL=… node schedule-health.ts
//
// Nobody waits on such a run, so a failure is only read by whoever looks:
// the last job of each workflow with a schedule runs this with NEEDS, the
// results of the jobs before it as Actions gives them. A failure opens an
// issue naming the workflow and its failed jobs, or comments on the one
// still open; a run that passed closes it. A job that ran out of time ends as
// cancelled and is a failure here: the report is not run for a run somebody
// cancelled.

import { failedJobs, parseNeeds } from "./checks.ts";
import { info, summarize, warning } from "./lib/actions.ts";
import { requireEnv } from "./lib/env.ts";
import { gitHubFor, type GitHub } from "./lib/github.ts";
import { runMain } from "./lib/main.ts";
import { short } from "./lib/stale-plan.ts";

// ScheduledRun is the run this reports on; failed is each of its jobs
// that did not pass, with its result.
export interface ScheduledRun {
  workflow: string;
  headSha: string;
  url: string;
  failed: string[];
}

// issueTitle is the title of the issue that stands open while workflow
// fails.
export function issueTitle(workflow: string): string {
  return `${workflow} is failing`;
}

// reportSchedule opens, comments on or closes the workflow's issue for run.
export async function reportSchedule(issues: GitHub, run: ScheduledRun): Promise<void> {
  const title = issueTitle(run.workflow);
  const open = await issues.openIssueTitled(title);
  const at = `${short(run.headSha)} (${run.url})`;
  if (run.failed.length === 0) {
    if (open !== undefined) {
      await issues.commentOnIssue(open, `Passed at ${at}.`);
      await issues.closeIssue(open);
    }
    info(`${run.workflow} passed at ${at}`);
    return;
  }
  const failed = run.failed.map((id) => `\`${id}\``).join(", ");
  if (open === undefined) {
    await issues.createIssue(title, `Failed at ${at}: ${failed}. The run's summary page says what failed. This closes itself once a run passes.`);
  } else {
    await issues.commentOnIssue(open, `Failed at ${at}: ${failed}.`);
  }
  warning(`${run.workflow} failed at ${at}`);
  summarize(`### Reported\n\n${title}: ${failed}.\n`);
}

async function main(): Promise<void> {
  await reportSchedule(gitHubFor(requireEnv("ISSUES_TOKEN"), requireEnv("GITHUB_REPOSITORY")), {
    workflow: requireEnv("WORKFLOW"),
    headSha: requireEnv("HEAD_SHA"),
    url: requireEnv("RUN_URL"),
    failed: failedJobs(parseNeeds(requireEnv("NEEDS"))),
  });
}

if (import.meta.main) {
  await runMain(main);
}
