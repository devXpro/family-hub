/** repoURL turns a deployer repo ("github.com/owner/name") into an https link, or undefined for anything else. */
export function repoURL(repo: string): string | undefined {
  const m = /^github\.com\/([A-Za-z0-9-]+)\/([A-Za-z0-9._-]+)$/.exec(repo.trim())
  return m ? `https://github.com/${m[1]}/${m[2]}` : undefined
}

/**
 * normalizeRepo accepts "owner/name", "github.com/owner/name" or an https GitHub URL (with or without .git) and
 * returns the deployer's form "github.com/owner/name", or undefined.
 */
export function normalizeRepo(raw: string): string | undefined {
  let s = raw.trim().replace(/\.git$/, '').replace(/\/+$/, '')
  s = s.replace(/^https:\/\//, '')
  if (!s.startsWith('github.com/')) s = `github.com/${s}`
  return /^github\.com\/[A-Za-z0-9-]+\/[A-Za-z0-9._-]+$/.test(s) ? s : undefined
}
