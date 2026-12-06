// What a module's release check means on the screens: the update row of a module, the ref its update plans
// by default, and whether a plan has anything to deploy.

import type { AdminModule, ModuleRelease, PlanResponse, ReleaseRef } from './types'

/** abbrevCommit is a commit as git abbreviates it, 7 characters: the name of a version without a release tag. */
export function abbrevCommit(commit: string) {
  return commit.slice(0, 7)
}

/** releaseName names a version: its release tag, else its commit. */
export function releaseName(ref: Pick<ReleaseRef, 'tag' | 'commit'>) {
  return ref.tag || abbrevCommit(ref.commit)
}

/** UpdateLook is the update row of a module page. */
export type UpdateLook =
  /** the deployer is still asked, or cannot tell: the plain «Обновить» */
  | { kind: 'plain' }
  /** «Обновить: from → to», and the release's page when it has one */
  | { kind: 'update'; from: string; to: string; url?: string }
  /** the latest version runs: by its tag, else by its commit */
  | { kind: 'latest'; tag?: string; commit: string }

export function updateLook(r: ModuleRelease | undefined): UpdateLook {
  if (!r || r.state === 'unknown' || !r.latest) return { kind: 'plain' }
  if (r.update) return { kind: 'update', from: releaseName(r.installed), to: releaseName(r.latest), url: r.latest.url || undefined }
  return { kind: 'latest', tag: r.installed.tag || undefined, commit: abbrevCommit(r.installed.commit) }
}

/**
 * updateRef is the ref an update plans by default: the latest release's tag, or for a repo without releases the
 * allowed branch whose head it compared. undefined when the deployer cannot tell (the form then starts at main).
 */
export function updateRef(r: ModuleRelease | undefined): string | undefined {
  if (!r || r.state === 'unknown' || !r.latest) return undefined
  return r.latest.tag || r.latest.branch || undefined
}

/**
 * isInstalled reports whether a plan resolves to the version module m runs: the same commit at the repo's root. Such a
 * plan has nothing to deploy (the deployer refuses it too). A module still deployed from a folder (by an earlier version)
 * moves to the root even at the same commit.
 */
export function isInstalled(p: Pick<PlanResponse, 'commit'>, m: Pick<AdminModule, 'commit' | 'path'> | undefined) {
  return !!m && !!p.commit && p.commit === m.commit && !m.path
}
