// Family Hub's own formatter; dates, times, quotes and counts are @devxpro/mcp-gatekeeper-ui's.

/** shortCommit is the first 12 characters of a commit, as the deployer tags images. */
export function shortCommit(commit: string) {
  return commit.slice(0, 12)
}
