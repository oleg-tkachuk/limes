// The pinned semantic-release, run dry for one module: its notes alone.
//
// It holds no credential. semantic-release tries a push before a dry run
// too, and stops where it may not push; that push goes to a throwaway copy
// of the checkout, so the tool and the hundreds of packages under it need
// no token, and are handed none.

import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import { withoutWorkflowCommands } from "./actions.ts";
import { git } from "./git.ts";
import { ROOT_MODULE, type Module } from "./modules.ts";
import { runInherited } from "./spawn.ts";

// RELEASE_DIR is where semantic-release runs, beside its config and lockfile.
const RELEASE_DIR = ".github/release";
// MODULE_ENV picks the module semantic-release releases (modules.cjs).
const MODULE_ENV = "RELEASE_MODULE";
// NOTES_ENV names the file release-notes-file.cjs writes the notes to.
const NOTES_ENV = "RELEASE_NOTES_FILE";

// SEMANTIC_RELEASE_BIN is the pinned semantic-release's executable, as npm
// ci installs it beside the release tooling's lockfile.
const SEMANTIC_RELEASE_BIN = ["node_modules", ".bin", "semantic-release"];
// SEMANTIC_RELEASE_ARGS run it outside the CI it would otherwise detect, and
// without tagging.
const SEMANTIC_RELEASE_ARGS = ["--no-ci", "--dry-run"];

// REPOSITORY_URL is the URL semantic-release pushes to, modules.cjs's
// (release.test.ts holds the two together), and RELEASE_REF the branch.
export const REPOSITORY_URL = "https://github.com/oleg-tkachuk/limes.git";
const RELEASE_REF = "refs/heads/main";
// CREDENTIALS are the variables that hold a token or a key in the steps
// that run it.
const CREDENTIALS: readonly string[] = ["GH_TOKEN", "GITHUB_TOKEN", "RELEASE_DEPLOY_KEY"];

// semanticReleaseCommand is the command that runs the pinned semantic-release
// in root's checkout: its installed executable, never npx, which would fetch
// one from the registry were it missing.
export function semanticReleaseCommand(root: string): [string, string[]] {
  return [join(root, RELEASE_DIR, ...SEMANTIC_RELEASE_BIN), [...SEMANTIC_RELEASE_ARGS]];
}

// dryRunEnv is env without its credentials, and with every push to
// REPOSITORY_URL sent to the repository at pushTo.
export function dryRunEnv(env: NodeJS.ProcessEnv, pushTo: string): NodeJS.ProcessEnv {
  const kept = Object.fromEntries(Object.entries(env).filter(([name]) => !CREDENTIALS.includes(name)));
  return { ...kept, GIT_CONFIG_COUNT: "1", GIT_CONFIG_KEY_0: `url.${pushTo}.pushInsteadOf`, GIT_CONFIG_VALUE_0: REPOSITORY_URL };
}

// withPushTarget runs fn with a bare copy of root's checkout whose main is
// its head, sharing its objects, and removes it after.
export async function withPushTarget<T>(root: string, fn: (dir: string) => Promise<T>): Promise<T> {
  const dir = mkdtempSync(join(tmpdir(), "limes-dry-run-"));
  try {
    const target = join(dir, "limes.git");
    await git(["clone", "--quiet", "--bare", "--shared", root, target]);
    await git(["update-ref", RELEASE_REF, (await git(["rev-parse", "HEAD"], root)).trim()], target);
    return await fn(target);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

// semanticRelease runs the pinned semantic-release dry for module, with the
// runner reading no workflow command from its log: it logs every commit
// message it reads.
export function semanticRelease(root: string): (module: Module, notesFile: string) => Promise<void> {
  const [file, args] = semanticReleaseCommand(root);
  return (module, notesFile) =>
    withPushTarget(root, (target) =>
      withoutWorkflowCommands(() =>
        runInherited(file, args, {
          cwd: join(root, RELEASE_DIR),
          env: {
            ...dryRunEnv(process.env, target),
            [NOTES_ENV]: notesFile,
            ...(module.name === ROOT_MODULE ? {} : { [MODULE_ENV]: module.name }),
          },
        }),
      ),
    );
}
