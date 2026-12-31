import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { beforeEach, describe, test } from "node:test";

import { parse } from "yaml";

import { fakeData, fakeGitHub, type FakeData } from "./lib/fake-github.ts";
import { issueTitle, reportSchedule, type ScheduledRun } from "./schedule-health.ts";

const WORKFLOWS = join(import.meta.dirname, "..", "workflows");
// REPORT_JOB is the job that runs the report, in every workflow with a
// schedule.
const REPORT_JOB = "report";
const PASSED: ScheduledRun = { workflow: "Fuzz", headSha: "1".repeat(40), url: "https://example.invalid/run/1", failed: [] };
const FAILED: ScheduledRun = { ...PASSED, failed: ["fuzz (failure)"] };

describe("reportSchedule", () => {
  let data: FakeData;
  beforeEach(() => {
    data = fakeData();
  });
  test("a failure opens one issue, then comments on it", async () => {
    await reportSchedule(fakeGitHub(data), FAILED);
    await reportSchedule(fakeGitHub(data), FAILED);
    const [issue, ...others] = [...data.issues.values()];
    assert.equal(others.length, 0);
    assert.equal(issue?.title, issueTitle("Fuzz"));
    assert.match(issue?.body ?? "", /`fuzz \(failure\)`/);
    assert.equal(issue?.comments.length, 1);
  });
  test("a run that passed closes its own workflow's issue alone", async () => {
    await reportSchedule(fakeGitHub(data), FAILED);
    await reportSchedule(fakeGitHub(data), { ...FAILED, workflow: "CodeQL" });
    await reportSchedule(fakeGitHub(data), PASSED);
    assert.deepEqual([...data.issues.values()].map((i) => i.title), [issueTitle("CodeQL")]);
    assert.equal(data.closed.length, 1);
  });
  test("a run that passed with no issue open says nothing", async () => {
    await reportSchedule(fakeGitHub(data), PASSED);
    assert.equal(data.issues.size + data.closed.length, 0);
  });
});

// A workflow that gains a schedule reports too, and on every job it has.
test("every workflow with a schedule reports on all its other jobs", () => {
  const scheduled = readdirSync(WORKFLOWS)
    .map((file) => ({ file, workflow: parse(readFileSync(join(WORKFLOWS, file), "utf8")) as { on: Record<string, unknown>; jobs: Record<string, { needs?: string[]; if?: string }> } }))
    .filter(({ workflow }) => "schedule" in workflow.on);
  assert.ok(scheduled.length > 0);
  for (const { file, workflow } of scheduled) {
    const { [REPORT_JOB]: report, ...others } = workflow.jobs;
    assert.deepEqual([...(report?.needs ?? [])].sort(), Object.keys(others).sort(), file);
    assert.match(report?.if ?? "", /^!cancelled\(\) && github\.ref == 'refs\/heads\/main'/, file);
  }
});
