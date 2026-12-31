# ADR-0016: Every module released from one release commit

**Status:** Accepted, amended on 2026-11-03, 2026-11-05, 2026-11-06 and
2026-12-31 (below)
**Date:** 2026-10-31
**Deciders:** Oleg Tkachuk

## Context

A nested module requires a released limes, and a version that is not
tagged cannot be required. So a release of every module is a chain of runs
and pull requests, each waiting for the one before:

1. A release run tags limes.
2. `require-limes.ts` opens a pull request raising each nested module's
   requirement to it; CI runs, `auto-merge.yaml` merges it.
3. CI runs on main, and a release run tags the nested modules.
4. `changelog.ts propose` opens a pull request with the new entries; CI
   runs, it merges, CI runs on main again.
5. A candidate of 1.0 adds a third: `candidates.ts propose`, its row in
   the migration guide.

That is five CI cycles and two or three bot pull requests for one release,
about forty minutes, and main is red in between: the "Released limes" jobs
fail from a limes release until the requirement is raised, which
`requiredConclusion`, `GATES` and `auto-merge.yaml` each work around. A pull
request cut while a proposal is open fails the changelog or candidates
check until the proposal merges.

The chain exists only because limes and its nested modules are tagged at
different commits. Go does not require that: a module may require a
version tagged on the same commit as itself, since the proxy resolves both
from the tags. OpenTelemetry-Go releases its modules this way (`multimod`).

Main's ruleset takes a change only through a pull request, and only the
release's deploy key creates a release tag (`repo-settings.ts`). Both stay.

## Decision

1. **One release pull request carries every module's release.** A plan
   step (`release-plan.ts`) runs where a release run starts now: after a
   green push, for the modules the policy finds due
   (`release-policy.json`), or by hand for those named. For each module it
   runs semantic-release as a dry run, for the next version and its notes
   alone. When limes is released, every nested module that requires it is
   raised to limes's next version and released at least as a patch. No
   commit carries that raise any more, so the plan applies the rule itself
   and writes the module's `### Dependencies` line, as the `build` commit
   of the requirement does now. One commit on
   `release/next` then holds, for every module released:
   - its `require` of limes, raised, and the followers (`examples`) tidied;
   - its changelog's new entry, from the notes of the dry run.

   Its pull request, `chore(release): …` naming the tags, is opened or
   rebuilt from main on every run, and `auto-merge.yaml` merges it once
   green, but one that cuts a major of a module: that waits for the
   maintainer's merge. A `chore` commit releases nothing itself.

2. **The merge commit is tagged, every module at once.** After CI passes
   on main, a tag step (`release-tag.ts`) runs first, then the plan, in the
   same run: the plan counts commits from the tags the step has just cut.
   The step finds the release pull request's merge commit and tags, with the deploy key, each module whose changelog
   opens with an entry no tag names yet: the changelog is the manifest of
   the release, so nothing is computed twice. Each tag is published as a
   GitHub release with that entry as its notes, then GitHub's list of merged
   pull requests, as now, and the Go proxy is told of it.

3. **Nothing waits on a released limes.** A nested module's requirement
   names the limes tagged on the same commit, and CI tests it against that
   commit through the `replace` in its `go.mod`, so the "Released limes"
   jobs, `GATES` and their workarounds go. CI instead holds every nested
   module's requirement to a version of limes not above the one the
   changelog last names.

4. **A candidate needs no commit.** A prerelease tags main's head as now.
   Its GitHub release lists each nested module's release at that commit,
   which the migration guide's table holds now; the guide links to the
   prereleases instead, keeping the table of the candidates cut before, and
   `candidates.ts` goes.

5. **The changelogs are checked strictly.** Every entry is written before
   its tag, so `changelog.ts check` holds each module's changelog to one
   rule, the one the tag step reads: every stable tag reachable from HEAD
   but a module's first has an entry, and every entry names such a tag but
   the newest, which may be the release still to be tagged.

## Consequences

- **A release takes two CI cycles,** the release pull request's and
  main's, then the tag step: about fifteen minutes, against forty. No bot
  pull request but the release one, and main is never red waiting for a
  release.
- **Removed:** `require-limes.ts` and its job, `changelog.ts propose` and
  its job, `candidates.ts` and the table's upkeep, the `released-limes` CI job,
  `GATES` and `requiredConclusion`'s exception for it, and `build` in the
  policy's `immediateTypes`. `release.ts` keeps
  publishing, the Go proxy warm-up and the policy, and loses its own
  `semantic-release` tag push.
- **A commit merged between the plan and the merge** is in the tagged
  code but not in the notes. The plan is rebuilt on every push to main, so
  the window is one CI cycle; the next release lists the commit.
- **A release pull request that fails CI** blocks no other merge. It
  stays open and is rebuilt on the next push, as `require-limes/modules`
  is now.
- **1.0 is cut the same way.** Once #42's breaking commit is on main,
  the next plan computes limes 1.0.0, and its release pull request waits
  for the maintainer's merge.
- **A nested module with nothing of its own is still released** when limes
  is, for its requirement, as now. Fewer modules would mean fewer such
  releases; which modules earn their own `go.mod` is outside this ADR.
  Amended below: no longer.

## Rollout

Each step is one pull request, tested in `.github/ci` before it is wired:

1. This ADR.
2. `release-plan.ts` and `release-tag.ts`, with tests, not yet called.
3. The plan run in shadow beside the old flow, for one real release: its
   versions and notes are compared with those the old flow cut.
4. `release.yaml` and `ci.yaml` switched to them; `require-limes.ts`,
   `changelog.ts propose`, the `released-limes` job and `GATES` removed.
   With them: the tag step seeds a new nested module's release line, as
   `release.ts` does now; the plan marks a release pull request that cuts
   a major so `auto-merge.yaml` leaves it, by a label, not a `!` the
   breaking-marker guards would read; and `pushAs` moves out of
   `require-limes.ts`.
5. Candidates: the nested modules' releases in the prerelease's notes,
   `candidates.ts` removed, the table kept for the candidates before.
6. `changelog.ts check` made strict: a release tag without an entry
   refused, but a module's first, which seeding cuts with no notes. Its
   other half — the newest entry may name the release still to be tagged —
   lands with step 4, which needs it.

## Amendment, 2026-11-03

Raising every nested module with each limes release released `exchange`
twelve times over nine candidates, nearly every time with nothing but its
requirement in the notes: a release a consumer must read to learn it changed
nothing. Such a release buys no compatibility. A nested module whose files
are unchanged since its last release is the code CI has just built and
tested against this limes, through the `replace`, and a consumer's build
selects the newer limes whatever the module requires.

So the plan raises a nested module only when one of its files changed since
its last release, as a patch when none of its commits is due, as before. One
unchanged keeps its requirement, which stays below the limes the changelog
last names, as point 3 holds it. When limes reaches v1.0.0, every nested
module still on 0.x follows it to its own v1.0.0, changed or not.

## Amendment, 2026-11-05

Point 3's check is `checkRequirement` in `.github/ci/changelog.ts`, run by
`changelog.ts check`: a nested module's requirement of limes is a release
of limes reachable from the commit, or the one the root changelog's newest
entry plans.

A release pull request that cuts a major is opened, or made, a draft
(`release-plan.ts`), which `merge-green.ts` leaves for the maintainer; no
label marks it, as rollout step 4 planned.

While a line of candidates of limes's next major is open, each release of
limes is followed by the next candidate: `release-tag.ts` sets the step
output `follow-candidate` (`followWithCandidate`), and `release.yaml` cuts
the candidate after the tags.

## Amendment, 2026-11-06: Stale plans

The consequence above, a commit merged between the plan and the merge, was
read as a gap in the notes alone. It is a gap in the versions too: a
`fix(pgstore)!:` merged after a plan of `pgstore/v0.69.1`, before the
release pull request, was tagged as that patch, since the tag goes on the
merge, whatever merged before it. main does not require a pull request to
be up to date, and must not, for `auto-merge.yaml`'s sake.

A plan's base is the parent of the one release commit on `release/next`. A
commit on main past it is staling (`.github/ci/lib/stale-plan.ts`) when it
releases a module the plan releases, or makes one the plan leaves out due;
documentation, chores and a module short of due are not. Two layers act on
it:

1. **The pull request is held.** `release-stale.yaml` runs on every push to
   main and makes a stale release pull request a draft, with a comment
   naming the commits (`release-stale.ts`). The next plan, after main's CI
   passes, makes it ready again unless it cuts a major, or unless main has
   moved past that plan too; the draft is now the plan's to set.
2. **The merge is refused.** `release-tag.ts` judges each merge it would
   tag: the release commit's parent against the merge's first parent. A
   stale one tags nothing and fails the run naming the commits and the
   versions; the release merge is reverted, and the next plan counts them.

## Amendment, 2026-12-31: Releases gathered

With both thresholds of `release-policy.json` at 1, every fix and feature was
a release: about 55 tags in December, 23 of them pgstore's. Each is a version a
consumer weighs, and each costs two CI cycles and a bot's pull request.

A module is now due once three features or five fixes are pending, or once
the oldest pending commit is a week old (`maxAgeDays`). `release.yaml` runs
once a day for the latter, so a module nobody pushes to is released too. A
breaking change and a security fix are still released at once, and so is a
Renovate update of a vulnerable dependency, whose subject ends in
`[security]`. A run by hand still releases whatever is pending.

The age is the plan's alone to weigh: a day passing does not stale a plan
already made.

## Amendment, 2026-12-31: Stale plans, held once

Layer 1 above took a workflow on every push to main, a script that judged
the plan with the release's own analyzer, a comment, and a draft that three
scripts set and read, and that meant two things, a major and a stale plan.

`merge-green.ts` now asks one question before it merges the release pull
request: does main hold a change of code past the commit it was cut from? If
so it does not merge, and the release run after that push makes the plan
again, whose CI run asks once more. The question is coarser: a test changed
since holds the plan too, for one more CI cycle. `release-stale.yaml` and
`release-stale.ts` are gone, and a draft means a major alone.

Layer 2 stays, for a merge by hand and for a commit that lands as the merge
does. It judges the modules the plan releases alone: one the plan leaves out
is not tagged, so a commit that makes it due makes no version wrong.
